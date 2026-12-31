package flow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const DiscoveryInterval = 5 * time.Minute

// Discovery records a traversal, not import completion. Cursor is the last
// attempted path in WalkDir order. Errors belong to the whole traversal.
// A traversal that reaches its end sets LastComplete, unless a check failed.
// Refused is the part of Errors that a file itself caused. Unchecked is the
// latest error of the other part. Links counts the symbolic links that the
// traversal skipped; they are no errors.
type Discovery struct {
	State, Problem                 string
	Cursor                         string `json:"-"`
	Visited, Changed, Errors       int
	Started, Updated, LastComplete time.Time
	Outputs                        OutputDiscovery
	Refused                        int    `json:",omitempty"`
	Unchecked                      string `json:",omitempty"`
	Links                          int    `json:",omitempty"`
}

// Failures counts the errors that are no refused files.
func (d Discovery) Failures() int { return d.Errors - d.Refused }

// JSON text replaces invalid UTF-8 bytes. Store the filesystem cursor as
// bytes instead; the standard encoder preserves them with base64 encoding.
// Earlier records without CursorBytes restart traversal rather than reuse
// a cursor whose original bytes cannot be established.
type discoveryRecord struct {
	Discovery
	CursorBytes []byte
}

func (s *Store) Discovery() Discovery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.discovery
}

// Healthy reports if the database worked in the latest scan. It takes no lock.
func (s *Store) Healthy() bool { return !s.databaseFailed.Load() }

// databaseError returns the database failure in err, if any. A read that the
// end of a pass interrupted is no failure.
func databaseError(err error) error {
	var failure *sqlite.Error
	if errors.As(err, &failure) && failure.Code()&0xff != sqlite3.SQLITE_INTERRUPT {
		return failure
	}
	return nil
}

// JobsProgress reads live progress without reading the saved track list.
type JobsProgress struct {
	Discovery  Discovery
	Generation uint64
	Scanning   bool
	Processing map[int64]string
	Queued     int
	Paused     bool
}

func (s *Store) JobsProgress() JobsProgress {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := JobsProgress{Discovery: s.discovery, Generation: s.jobsGeneration, Scanning: s.scanning, Queued: len(s.queued), Paused: s.settings.Paused}
	if len(s.processing) != 0 {
		p.Processing = make(map[int64]string, len(s.processing))
		for id, stage := range s.processing {
			p.Processing[id] = stage.name
		}
	}
	return p
}

func (p JobsProgress) Busy() bool {
	return p.Scanning || len(p.Processing) > 0
}

func (p JobsProgress) PollQuickly() bool {
	return p.Busy() || (p.Queued > 0 && !p.Paused)
}

func (s *Store) loadDiscovery() error {
	var raw string
	e := s.db.QueryRow("SELECT body FROM discovery WHERE id=1").Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		s.discovery.State = "not started"
		return nil
	}
	if e != nil {
		return e
	}
	var record discoveryRecord
	if e = json.Unmarshal([]byte(raw), &record); e != nil {
		return e
	}
	s.discovery = record.Discovery
	s.discovery.Cursor = string(record.CursorBytes)
	if s.discovery.State == "running" {
		s.discovery.State = "partial"
		s.discovery.Problem = withLatestError(scanInterrupted, s.discovery.Problem)
	}
	if s.discovery.Outputs.State == "running" {
		s.discovery.Outputs.State = "partial"
		if s.discovery.Outputs.Problem == "" {
			s.discovery.Outputs.Problem = "Output check interrupted; the next pass continues after the last admitted job."
		}
	}
	return nil
}

func (s *Store) saveDiscovery(d Discovery) error {
	d.Updated = time.Now().UTC()
	b, e := json.Marshal(discoveryRecord{Discovery: d, CursorBytes: []byte(d.Cursor)})
	if e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e = s.db.Exec("INSERT INTO discovery VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(b)); e != nil {
		s.discovery.State, s.discovery.Problem = "error", "Cannot save scan progress; the next pass retries from the last saved path."
		return e
	}
	s.discovery = d
	return nil
}

// Discover runs independently of the publication worker and its pause setting.
// Scan failures stay visible on Jobs; later passes retry without provider calls.
func (s *Store) Discover(ctx context.Context) error {
	if !s.awaitStartup(ctx) {
		return nil
	}
	return s.discover(ctx, DiscoveryInterval)
}

// A scan hold keeps the service and this loop running. Acknowledgement in
// Scan recovery wakes the next pass; the timer covers every other case.
func (s *Store) discover(ctx context.Context, interval time.Duration) error {
	var dryRunDone chan struct{}
	defer func() {
		if dryRunDone != nil {
			<-dryRunDone
		}
	}()
	for ctx.Err() == nil {
		if _, err := s.Scan(ctx); err != nil && ctx.Err() == nil {
			log.Printf("scheduled discovery: %v", err)
		}
		if ctx.Err() != nil {
			break
		}
		timer := time.NewTimer(interval)
		select {
		case <-dryRunDone:
			dryRunDone = nil
		default:
		}
		if dryRunDone == nil {
			dryRunDone = make(chan struct{})
			go func(done chan struct{}) {
				defer close(done)
				if _, err := s.EvaluateAutomation(ctx); err != nil && ctx.Err() == nil {
					log.Printf("automatic-intake dry-run: %v", err)
				}
			}(dryRunDone)
		}
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-s.scanWake:
			timer.Stop()
		case <-timer.C:
		}
	}
	return nil
}

var scanPassLimit = 2 * time.Minute

// scanIdle is the problem of a pass that ended where it started. Such a
// library is never read to its end.
const scanIdle = "The last pass reached no new file or folder before its time limit. The next pass tries again. If this message stays, the storage is too slow or one folder has too many entries."

// scanInterrupted is the problem after a restart, until a pass goes on.
const scanInterrupted = "Scan interrupted; the next pass continues after the last saved path."

var errScanPartial = errors.New("scan pass limit reached; the next pass continues from the saved path")

// Scan shares one admission gate with scheduled discovery. Before source
// traversal it admits at most 100 saved jobs for independent output checks
// when sources are absent, oversized or inaccessible, in 15 seconds.
// Source traversal attempts at most 500 supported paths or
// 2000 new directory entries in two minutes. File errors advance the cursor, so
// one invalid source cannot prevent the rest of the library from being read.
func (s *Store) Scan(ctx context.Context) (n int, e error) {
	if err := s.StartupValidationError(); err != nil {
		return 0, err
	}
	if !s.scanMu.TryLock() {
		return 0, errors.New("a scan is already running")
	}
	s.mu.Lock()
	s.scanning = true
	s.mu.Unlock()
	defer func() {
		s.databaseFailed.Store(databaseError(e) != nil)
		s.mu.Lock()
		s.scanning = false
		s.jobsGeneration++
		s.autoMatchChanged = true // The matcher checks the files of all saved searches.
		s.wakeAutoMatch()
		s.mu.Unlock()
		s.scanMu.Unlock()
	}()
	// Check durable scan intents before every stage of the pass.
	if e = s.scanHold(); e == nil {
		e = s.holdInvalidLidarrReports()
	}
	if e != nil {
		// This pass saves no progress. After a failure, only a write that works
		// proves the database again; it changes no value.
		if !s.Healthy() {
			_, writeErr := s.db.Exec("UPDATE discovery SET body=body")
			e = errors.Join(e, writeErr)
		}
		return 0, e
	}
	outputErr := s.scanAbsentOutputs(ctx)
	n, e = s.scanDirectory(ctx)
	if errors.Is(e, errScanHeld) || errors.Is(e, errScanNotInspected) {
		return n, errors.Join(outputErr, e)
	}
	hintErr := s.drainLidarrHints(ctx)
	if outputErr == nil && hintErr == nil {
		return n, e
	}
	return n, errors.Join(outputErr, e, hintErr)
}

// ScanRefused reports a traversal that reached its end and checked each file,
// but refused some of them.
// Scan returns it alone only when nothing else failed.
type ScanRefused struct {
	Files  int
	latest string
}

func (e ScanRefused) Error() string {
	return fmt.Sprintf("the scan finished; refused files: %d; latest: %s", e.Files, e.latest)
}

// latestError returns the error in the problem of a traversal, if any. Only
// such an error has a quoted name, and it stands last.
func latestError(problem string) string {
	if i := strings.IndexByte(problem, '"'); i >= 0 {
		return problem[i:]
	}
	return ""
}

// withLatestError adds the error in the problem of a traversal, if any, to text.
func withLatestError(text, problem string) string {
	if latest := latestError(problem); latest != "" {
		return text + " Latest error: " + latest
	}
	return text
}

// withoutPrivate removes tool addresses and staging paths from a text that a
// person sees. Below another folder, only generated names count as staging: a
// source path can contain ".staging" too.
func (s *Store) withoutPrivate(text string) string {
	private := regexp.MustCompile(regexp.QuoteMeta(s.OutputPath) + `/\.staging\b(?:/[^\s:"]*)?|` +
		`(^|[\s"'])\.staging/(?:(?:scan|check|lookup|fingerprint)-[0-9a-f]{32}|job-[0-9]+-[0-9]+)(?:/[^\s:"]*)?`)
	return private.ReplaceAllString(toolAddress.ReplaceAllString(text, "]"), "${1}the private copy")
}

func (s *Store) scanDirectory(outer context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(outer, scanPassLimit)
	defer cancel()
	d := s.Discovery()
	if d.Cursor == "" {
		// The latest file error stays until its file is read or a traversal ends without an error.
		latest := latestError(d.Problem)
		if strings.HasPrefix(latest, `"Scan stopped": `) {
			latest = ""
		}
		d = Discovery{LastComplete: d.LastComplete, Started: time.Now().UTC(), Outputs: d.Outputs, Problem: latest}
	}
	d.State = "running"
	if e := s.saveDiscovery(d); e != nil {
		return 0, e
	}
	cursor, count, attempted, entries := d.Cursor, 0, 0, 0
	renames := renameScan{files: make(map[string]renameFile), directories: make(map[string]fs.FileInfo), complete: cursor == ""}
	ctx = context.WithValue(ctx, renameScanKey{}, &renames)
	shorten := func(text string) string {
		text = strings.ReplaceAll(s.withoutPrivate(text), "\n", "; ")
		if len(text) > 1024 {
			text = strings.ToValidUTF8(text[:1024], "") + " [truncated]"
		}
		return text
	}
	var broken error // The list and the problem keep only the text of a failure.
	problem := func(rel string, e error) {
		broken = cmp.Or(broken, databaseError(e))
		d.Errors++
		d.Problem = shorten(fmt.Sprintf("%q: %v", rel, e))
	}
	refuse := func(rel string, e error) error {
		problem(rel, e)
		if errors.As(e, new(fileRefusal)) {
			d.Refused++
		} else {
			d.Unchecked = d.Problem
		}
		_, err := s.db.Exec("INSERT OR REPLACE INTO scan_refusals(path, reason, traversal) VALUES(?, ?, ?)", []byte(rel), shorten(e.Error()), d.Started.UnixNano())
		return err
	}
	// settled drops an error of an earlier scan at a path that has none now.
	settled := func(rel string) error {
		if strings.HasPrefix(latestError(d.Problem), fmt.Sprintf("%q: ", rel)) {
			d.Problem = ""
		}
		_, err := s.db.Exec("DELETE FROM scan_refusals WHERE path=?", []byte(rel))
		return err
	}
	e := fs.WalkDir(s.input.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if entry != nil && entry.IsDir() && strings.HasPrefix(entry.Name(), ".") && rel != "." {
			return fs.SkipDir
		}
		// WalkDir orders path components, not whole path strings. Prune only
		// subtrees entirely before the saved path, never its parent folders.
		if walkErr == nil && rel != "." && cursor != "" && slices.Compare(strings.Split(rel, "/"), strings.Split(cursor, "/")) <= 0 {
			if entry != nil && entry.IsDir() && rel != cursor && !strings.HasPrefix(cursor, rel+"/") {
				return fs.SkipDir
			}
			return nil
		}
		if entries == 2000 {
			return errScanPartial
		}
		entries++
		if walkErr != nil {
			d.Cursor = rel
			return errors.Join(refuse(rel, walkErr), s.saveDiscovery(d))
		}
		if entry.IsDir() {
			f, err := openDirectory(s.input, rel)
			if err != nil {
				renames.complete = false
			} else {
				info, statErr := f.Stat()
				if errors.Join(statErr, f.Close()) != nil {
					renames.complete = false
				} else {
					renames.directories[rel] = info
				}
			}
			if rel != "." {
				d.Cursor = rel
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(rel))
		audio := ext == ".m4a" || ext == ".mp3" || ext == ".flac" || ext == ".wav"
		if entry.Type()&fs.ModeSymlink != 0 {
			d.Cursor = rel
			reason := s.skippedLink(rel, audio)
			if reason == "" {
				return nil
			}
			d.Links++
			_, err := s.db.Exec("INSERT OR REPLACE INTO scan_links(path, reason, traversal) VALUES(?, ?, ?)", []byte(rel), reason, d.Started.UnixNano())
			return errors.Join(err, settled(rel), s.saveDiscovery(d))
		}
		if !audio {
			d.Cursor = rel
			return nil
		}
		if attempted == 500 {
			return errScanPartial
		}
		attempted++
		changed, fileErr := s.scanFile(ctx, rel, ext)
		// A file refused before inspection is neither counted nor passed:
		// the next admitted pass tries it again.
		if errors.Is(fileErr, errScanNotInspected) {
			return fileErr
		}
		// A stopped pass keeps the cursor before this file so the next pass reads it,
		// but a second stop in a row at the same file moves on so it cannot stall the scan.
		if fileErr != nil && ctx.Err() != nil && s.scanStoppedAt != rel {
			s.scanStoppedAt = rel
			return errors.Join(ctx.Err(), fileErr)
		}
		s.scanStoppedAt = ""
		var refusalErr error
		if fileErr != nil {
			if errors.Is(fileErr, context.DeadlineExceeded) {
				fileErr = fmt.Errorf("the check of this file did not finish in time; slow storage or a very large file can cause this: %w", fileErr)
			}
			refusalErr = refuse(rel, fileErr)
			if r, ok := s.refused[rel]; ok {
				r.traversal = d.Started
				s.refused[rel] = r
			}
		} else {
			refusalErr = settled(rel)
		}
		_, linkErr := s.db.Exec("DELETE FROM scan_links WHERE path=?", []byte(rel))
		if changed {
			count++
			d.Changed++
		}
		d.Visited++
		d.Cursor = rel
		saveErr := errors.Join(refusalErr, linkErr, s.saveDiscovery(d))
		if errors.Is(fileErr, errScanHeld) {
			// A new unresolved scan copy stops this traversal as well.
			return errors.Join(fileErr, saveErr)
		}
		return saveErr
	})
	if e == nil {
		// Drop refusals and links left from earlier traversals.
		_, e = s.db.Exec("DELETE FROM scan_refusals WHERE traversal<>?", d.Started.UnixNano())
		_, linkErr := s.db.Exec("DELETE FROM scan_links WHERE traversal<>?", d.Started.UnixNano())
		e = errors.Join(e, linkErr)
		maps.DeleteFunc(s.refused, func(_ string, r refusedFile) bool { return !r.traversal.Equal(d.Started) })
	} else if ctx.Err() != nil && outer.Err() == nil && !errors.Is(e, errScanHeld) && !errors.Is(e, errScanNotInspected) {
		e = errScanPartial
	}
	if errors.Is(e, errScanPartial) && d.Cursor == cursor {
		d.Problem, e = withLatestError(scanIdle, d.Problem), fmt.Errorf("%s: %w", scanIdle, errScanPartial)
	} else if (strings.HasPrefix(d.Problem, scanIdle) || strings.HasPrefix(d.Problem, scanInterrupted)) && (e == nil || d.Cursor != cursor) {
		d.Problem = latestError(d.Problem)
	}
	switch {
	case e != nil:
		d.State = "partial"
		if !errors.Is(e, errScanPartial) && outer.Err() == nil {
			problem("Scan stopped", e)
			d.Unchecked = d.Problem
		}
	case d.Failures() > 0:
		d.State, d.Cursor = "error", ""
	default:
		d.State, d.Cursor = "complete", ""
		d.LastComplete = time.Now().UTC()
		if d.Refused == 0 {
			d.Problem = ""
		}
	}
	if saveErr := s.saveDiscovery(d); saveErr != nil {
		return count, saveErr
	}
	if e != nil {
		return count, errors.Join(e, broken)
	}
	if d.Refused > 0 && d.Failures() == 0 {
		return count, ScanRefused{d.Refused, d.Problem}
	}
	if d.Errors > 0 {
		problems := "1 problem"
		if d.Failures() != 1 {
			problems = fmt.Sprintf("%d problems", d.Failures())
		}
		return count, errors.Join(fmt.Errorf("%s prevented a complete check; latest: %s; refused files: %d", problems, cmp.Or(d.Unchecked, d.Problem), d.Refused), broken)
	}
	if renames.complete && len(renames.files) == attempted {
		if err := s.linkScannedRenames(ctx, renames); err != nil {
			return count, fmt.Errorf("automatic source rename check: %w", err)
		}
	}
	return count, nil
}

// toolAddress is the memory address that FFmpeg adds to the name of a part.
var toolAddress = regexp.MustCompile(` @ 0x[0-9a-f]+\]`)

const scanRefusalSchema = `CREATE TABLE IF NOT EXISTS scan_refusals(path BLOB PRIMARY KEY, reason TEXT NOT NULL, traversal INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS scan_links(path BLOB PRIMARY KEY, reason TEXT NOT NULL, traversal INTEGER NOT NULL);`

// skippedLink says why the scan skips the symbolic link at rel, or nothing for
// a link that hides no music: a hidden folder, or a file that is no audio by
// its name. It reads only the type of the target, for this text. The scan never
// opens or walks a target, so a link to a parent folder makes no loop.
func (s *Store) skippedLink(rel string, audio bool) string {
	hidden := strings.HasPrefix(filepath.Base(rel), ".")
	info, err := os.Stat(filepath.Join(s.InputPath, rel))
	switch {
	case hidden && (!audio || err == nil && info.IsDir()):
		return ""
	case err != nil:
		return "This is a link, and the service cannot reach its target. The scan does not follow links."
	case info.IsDir():
		return "This is a linked folder. The scan does not follow links."
	case audio:
		return "This is a linked file. The scan does not follow links."
	}
	return ""
}

// ScanRefusal names one path that the latest scan refused or skipped, and why.
type ScanRefusal struct{ Path, Reason string }

// ScanRefusals returns at most limit paths in order, and the number of all.
func (s *Store) ScanRefusals(limit int) ([]ScanRefusal, int, error) {
	return s.scanPaths("scan_refusals", limit)
}

// ScanLinks returns at most limit skipped links in order, and the number of all.
func (s *Store) ScanLinks(limit int) ([]ScanRefusal, int, error) {
	return s.scanPaths("scan_links", limit)
}

func (s *Store) scanPaths(table string, limit int) (list []ScanRefusal, total int, err error) {
	rows, err := s.db.Query("SELECT path, reason, count(*) OVER () FROM "+table+" ORDER BY path LIMIT ?", limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var path []byte
		var r ScanRefusal
		if err = rows.Scan(&path, &r.Reason, &total); err != nil {
			return nil, 0, err
		}
		if r.Path = string(path); !utf8.ValidString(r.Path) {
			r.Path = fmt.Sprintf("%q", r.Path)
		}
		list = append(list, r)
	}
	return list, total, rows.Err()
}

// contextReader stops local copying and hashing between reads on shutdown.
// Like all filesystem reads, a single kernel read can still wait for storage.
type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.r.Read(p)
}

func sameSource(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime() == b.ModTime() &&
		a.Sys().(*syscall.Stat_t).Ctim == b.Sys().(*syscall.Stat_t).Ctim
}

const maxScanFileBytes = 512 << 20

// scanHash binds a content check to a stable open file. The short final check
// under the store lock compares its inode, size and modification/change times.
func scanHash(ctx context.Context, root *os.Root, rel string) (string, fs.FileInfo, error) {
	return scanHashAtInputOpen(ctx, root, rel, false)
}

type scanHashCloseError struct{ error }

func (e scanHashCloseError) Unwrap() error { return e.error }

// Only the first confined input open can schedule a missing-source retry.
func scanHashAtInputOpen(ctx context.Context, root *os.Root, rel string, markMissing bool) (string, fs.FileInfo, error) {
	f, e := openRegular(root, rel)
	if e != nil {
		if p, ok := e.(*fs.PathError); markMissing && ok && p.Op == "open" && p.Path == rel && p.Err == syscall.ENOENT {
			if err := ctx.Err(); err != nil {
				return "", nil, err
			}
			return "", nil, missingLidarrSource{e}
		}
		return "", nil, e
	}
	if w, ok := ctx.Value(statWitnessKey{}).(*statWitness); ok {
		return w.hash(ctx, root, rel, f)
	}
	return scanHashOpened(ctx, f)
}

type statWitnessKey struct{}

type statWitness struct {
	db *sql.DB
	// Startup collects rows and commits them in one transaction: one fsync, not one per file.
	batch   bool
	pending [][]any
	// seen answers from memory on each file system and for new files too, but not
	// for a file that a process holds open for writing. Only the dry run and one
	// pass of automatic intake use it: neither publishes bytes, and a publication
	// reads its source again.
	seen map[string]earlyHash
}

// A write through a dirty mapped page, or one write call that spans the read, changes bytes
// without a new ctime. Only a file whose ctime is older than the default 30-second dirty
// page expiry, with a wide margin, gets a row.
var witnessSettle = 10 * time.Minute

// openForWriting reports a write descriptor or writable mapping held by any process. The
// kernel grants a read lease only when there is none, so each later write changes ctime.
// Without CAP_LEASE it refuses the probe for another user's file; only the settle time
// protects such a file.
func openForWriting(f *os.File) bool {
	c, err := f.SyscallConn()
	if err != nil {
		return true
	}
	if ctlErr := c.Control(func(fd uintptr) {
		if _, err = unix.FcntlInt(fd, unix.F_SETLEASE, unix.F_RDLCK); err == nil {
			_, err = unix.FcntlInt(fd, unix.F_SETLEASE, unix.F_UNLCK)
		}
	}); ctlErr != nil {
		return true
	}
	return errors.Is(err, unix.EAGAIN)
}

// Witness-sound file systems update ctime on every write fault after writeback, keep it
// apart from mtime, and keep inode numbers stable. vfat and exfat set ctime with mtime;
// tmpfs never writes back a mapped page. All other types hash in full every time.
var witnessFileSystems = map[int64]bool{unix.EXT4_SUPER_MAGIC: true, unix.XFS_SUPER_MAGIC: true, unix.BTRFS_SUPER_MAGIC: true}

func (w *statWitness) hash(ctx context.Context, root *os.Root, rel string, f *os.File) (string, fs.FileInfo, error) {
	if w.seen == nil {
		return w.saved(ctx, root, rel, f)
	}
	key := root.Name() + "\x00" + rel
	// A writer that holds the file can change bytes without a new ctime.
	writing := openForWriting(f)
	if known, ok := w.seen[key]; ok {
		if info, e := f.Stat(); e == nil && !writing && sameSource(known.info, info) {
			if e := f.Close(); e != nil {
				return "", nil, scanHashCloseError{fmt.Errorf("close hashed file: %w", e)}
			}
			return known.hash, info, nil
		}
		delete(w.seen, key)
	}
	hash, info, e := w.saved(ctx, root, rel, f)
	if e == nil && !writing {
		w.seen[key] = earlyHash{hash, info}
	}
	return hash, info, e
}

// saved answers from the table that the scan and the startup check fill.
func (w *statWitness) saved(ctx context.Context, root *os.Root, rel string, f *os.File) (string, fs.FileInfo, error) {
	if !witnessSound(f) {
		return scanHashOpened(ctx, f)
	}
	if info, e := f.Stat(); e == nil {
		st := info.Sys().(*syscall.Stat_t)
		var dev, ino, size, mtime, ctime int64
		var hash string
		e = w.db.QueryRowContext(ctx, "SELECT dev, ino, size, mtime_ns, ctime_ns, hash FROM file_witness WHERE root=? AND path=?", root.Name(), rel).
			Scan(&dev, &ino, &size, &mtime, &ctime, &hash)
		if e == nil && dev == int64(st.Dev) && ino == int64(st.Ino) && size == info.Size() && mtime == info.ModTime().UnixNano() && ctime == st.Ctim.Nano() {
			if e := f.Close(); e != nil {
				return "", nil, scanHashCloseError{fmt.Errorf("close hashed file: %w", e)}
			}
			return hash, info, nil
		}
	}
	start := time.Now()
	writing := openForWriting(f)
	hash, after, e := scanHashOpened(ctx, f)
	if e != nil {
		return "", nil, e
	}
	st := after.Sys().(*syscall.Stat_t)
	if !writing && start.Sub(time.Unix(0, st.Ctim.Nano())) >= witnessSettle {
		row := []any{root.Name(), rel, int64(st.Dev), int64(st.Ino), after.Size(), after.ModTime().UnixNano(), st.Ctim.Nano(), hash}
		if w.batch {
			w.pending = append(w.pending, row)
		} else {
			// A failed write only costs a full hash at the next check.
			_, _ = w.db.ExecContext(ctx, witnessInsert, row...)
		}
	}
	return hash, after, nil
}

func witnessSound(f *os.File) bool {
	c, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var st unix.Statfs_t
	var statErr error
	if err = c.Control(func(fd uintptr) { statErr = unix.Fstatfs(int(fd), &st) }); err != nil || statErr != nil {
		return false
	}
	return witnessFileSystems[int64(st.Type)]
}

const witnessInsert = "INSERT OR REPLACE INTO file_witness VALUES(?, ?, ?, ?, ?, ?, ?, ?)"

// A failed flush only costs full hashes at the next start.
func (w *statWitness) flush() {
	tx, err := w.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	for _, row := range w.pending {
		if _, err = tx.Exec(witnessInsert, row...); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

func scanHashOpened(ctx context.Context, f *os.File) (hash string, witness fs.FileInfo, resultErr error) {
	defer func() {
		if err := f.Close(); err != nil {
			hash, witness = "", nil
			closeErr := scanHashCloseError{fmt.Errorf("close hashed file: %w", err)}
			if resultErr == nil {
				resultErr = closeErr
			} else {
				resultErr = errors.Join(resultErr, closeErr)
			}
		}
	}()
	before, e := f.Stat()
	if e != nil {
		return "", nil, e
	}
	if before.Size() > maxScanFileBytes {
		return "", nil, safetyHold{fileRefusal{errors.New("file exceeds 512 MiB")}}
	}
	contents := &io.LimitedReader{R: f, N: maxScanFileBytes + 1}
	h, e := digest(contextReader{ctx, contents})
	if e != nil {
		return "", nil, e
	}
	if contents.N == 0 {
		return "", nil, safetyHold{fileRefusal{errors.New("file exceeds 512 MiB")}}
	}
	after, e := f.Stat()
	if e != nil {
		return "", nil, e
	}
	if !sameSource(before, after) {
		return "", nil, safetyHold{errFileChangedDuringScan}
	}
	return h, after, nil
}

func (s *Store) sourceJob(rel string) (Job, error) {
	var raw string
	var j Job
	e := s.db.QueryRow("SELECT body FROM jobs WHERE source=?", rel).Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		return j, nil
	}
	if e == nil {
		e = unmarshalJob([]byte(raw), &j)
	}
	return j, e
}

func scanBusy(j Job) bool { return j.State == "active" || j.State == "queued" || j.Pending != nil }

func (s *Store) scanFile(ctx context.Context, rel, ext string) (bool, error) {
	return s.inspectSource(ctx, rel, ext, nil)
}

// fileRefusal marks an error that the file itself causes, and no failed check.
type fileRefusal struct{ error }

func (e fileRefusal) Unwrap() error { return e.error }

// checkCopy inspects the private copy of a source with this hash.
func checkCopy(ctx context.Context, snapshot, hash string) (info audioInfo, m Metadata, e error) {
	if info, e = inspect(ctx, snapshot); e == nil {
		m, e = readMetadataContext(ctx, snapshot)
	}
	// TagLib gives one error for a damaged file and for a file that it cannot
	// open. Only a failure between two good reads of the copy is about the file.
	if errors.As(e, new(tagLibError)) {
		if e = sameCopy(ctx, snapshot, hash); e == nil {
			if m, e = readMetadataContext(ctx, snapshot); errors.As(e, new(tagLibError)) {
				if readErr := sameCopy(ctx, snapshot, hash); readErr != nil {
					e = readErr
				}
			}
		}
	}
	if e != nil && ctx.Err() == nil && !checkFailed(e) {
		e = fileRefusal{e}
	}
	return info, m, e
}

func sameCopy(ctx context.Context, snapshot, hash string) error {
	f, e := os.Open(snapshot)
	if e != nil {
		return fmt.Errorf("cannot read the private copy: %w", e)
	}
	defer f.Close()
	actual, e := digest(contextReader{ctx, f})
	if e == nil && actual != hash {
		e = syscall.EIO
	}
	if e != nil {
		return fmt.Errorf("cannot read the private copy: %w", e)
	}
	return nil
}

// refusedFile remembers why the content of one source was refused, so that an
// unchanged file needs no new private copy. It is lost at a restart: another
// release can accept more files.
type refusedFile struct {
	hash   string
	info   fs.FileInfo
	reason error
	// traversal is the start of the last one that refused the file.
	traversal time.Time
}

// copyScanSource is replaced only by a test that simulates a full disk.
var copyScanSource = copySourceTracked

type scanCleanupError struct{ error }

func (e scanCleanupError) Unwrap() error { return e.error }

func classifyScannedOutput(f OwnedFile, actual string, err error) (hold, inconclusive error) {
	var closeErr scanHashCloseError
	if errors.As(err, &closeErr) {
		return nil, err
	}
	if err != nil {
		return err, nil
	}
	if actual != f.Hash {
		return fmt.Errorf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", f.Path), nil
	}
	return nil, nil
}

func (s *Store) inspectSource(ctx context.Context, rel, ext string, hint *LidarrHint) (saved bool, resultErr error) {
	if !utf8.ValidString(rel) {
		return false, fileRefusal{errors.New("source path is not valid UTF-8; skipped without saving a job")}
	}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, statWitnessKey{}, &statWitness{db: s.db}), 30*time.Second)
	defer cancel()
	s.mu.Lock()
	if e := s.scanHold(); e != nil {
		s.mu.Unlock()
		return false, errors.Join(errScanNotInspected, e)
	}
	j, e := s.sourceJob(rel)
	if e == nil && hint != nil {
		e = s.lidarrCurrent(*hint)
		if e == nil && (scanBusy(j) || s.lidarrInspections[hint.ID]) {
			e = errHintBusy
		}
		if e == nil {
			e = s.reserveMissingRetry(ctx, hint)
		}
		if e == nil {
			if s.lidarrInspections == nil {
				s.lidarrInspections = make(map[int64]bool)
			}
			s.lidarrInspections[hint.ID] = true
			// Later cleanup defers run first, including failure recording.
			defer func() {
				s.mu.Lock()
				delete(s.lidarrInspections, hint.ID)
				s.mu.Unlock()
			}()
		}
	}
	s.mu.Unlock()
	if e != nil || scanBusy(j) {
		return false, e
	}
	sourceHash, witness, e := scanHashAtInputOpen(ctx, s.input, rel, hint != nil)
	if e != nil {
		return false, e
	}
	changed := sourceHash != j.SourceHash
	var m Metadata
	var duration float64
	copiedForInspection := changed && j.State != "replaced"
	if copiedForInspection {
		if r, ok := s.refused[rel]; ok && r.hash == sourceHash && sameSource(r.info, witness) {
			return false, r.reason
		}
		var report int64
		if hint != nil {
			report = hint.ID
		}
		// Commit the durable intent first; then create its exact directory.
		intent, e := s.createScanIntent(rel, report)
		if e != nil {
			return false, errors.Join(errScanNotInspected, e)
		}
		dir, e := s.createScanDirectory(intent)
		if e != nil {
			return false, e
		}
		s.activeScanIntent.Store(intent.id)
		snapshot := filepath.Join(dir, "source"+ext)
		var created *os.File
		defer func() {
			var cleanupErr error
			var removal bool
			cleanup := func() {
				removal, cleanupErr = s.cleanupScanCopy(intent, "source"+ext, created)
				s.activeScanIntent.CompareAndSwap(intent.id, 0)
				if cleanupErr == nil {
					return
				}
				// The intent stays committed: it is the durable hold, even
				// when the report update below fails.
				resultErr = errors.Join(resultErr, cleanupErr, errScanHeld)
				if hint != nil {
					if e := s.recordLidarrCleanupFailure(*hint, resultErr); e != nil {
						resultErr = errors.Join(resultErr, fmt.Errorf("%w: %w", errLidarrCleanupPersistence, e))
					} else {
						resultErr = errors.Join(errLidarrCleanupRecorded, errScanHeld)
					}
				}
			}
			if hint != nil {
				func() {
					s.mu.Lock()
					defer s.mu.Unlock()
					cleanup()
				}()
			} else {
				cleanup()
			}
			if cleanupErr != nil {
				if removal {
					logPrivateStagingRemoval("scan", dir, cleanupErr)
				}
				logScanCopyHold(intent.name, cleanupErr)
				if hint != nil && errors.Is(resultErr, errLidarrCleanupPersistence) {
					log.Printf("Lidarr cleanup failure could not be recorded: %v", resultErr)
				}
				select {
				case s.scanWake <- struct{}{}:
				default:
				}
			}
		}()
		copied, created, e := copyScanSource(ctx, s.input, rel, snapshot)
		if e != nil {
			return false, e
		}
		if copied != sourceHash {
			return false, errSourceChangedBeforeInspection
		}
		var info audioInfo
		if info, m, e = checkCopy(ctx, snapshot, sourceHash); e != nil {
			if errors.As(e, new(fileRefusal)) {
				if s.refused == nil {
					s.refused = make(map[string]refusedFile)
				}
				s.refused[rel] = refusedFile{hash: sourceHash, info: witness, reason: e}
			}
			return false, e
		}
		duration = info.Duration
	}
	var ownedErr error
	var suspect int
	for i, f := range j.Owned {
		actual, _, err := scanHash(ctx, s.output, f.Path)
		var inconclusive error
		ownedErr, inconclusive = classifyScannedOutput(f, actual, err)
		if inconclusive != nil {
			return false, errors.Join(inconclusive, ctx.Err())
		}
		if ownedErr != nil {
			suspect = i
			break
		}
	}
	// Recheck the bytes after inspecting a copy or reading owned outputs.
	// With neither operation, the first hash already supplies the stat witness.
	if copiedForInspection || len(j.Owned) != 0 {
		var actual string
		actual, witness, e = scanHash(ctx, s.input, rel)
		if e != nil {
			return false, e
		}
		if actual != sourceHash {
			return false, errSourceChangedDuringInspection
		}
	}
	// A repair can happen during the source recheck. Read the suspect and
	// unseen outputs before taking the store lock.
	var ownedWitness fs.FileInfo
	var ownedReadErr error
	if ownedErr != nil {
		for i := suspect; i < len(j.Owned); i++ {
			f := j.Owned[i]
			var actual string
			actual, ownedWitness, ownedReadErr = scanHash(ctx, s.output, f.Path)
			var inconclusive error
			ownedErr, inconclusive = classifyScannedOutput(f, actual, ownedReadErr)
			if err := errors.Join(inconclusive, ctx.Err()); err != nil {
				return false, err
			}
			if ownedErr != nil {
				suspect = i
				break
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e = ctx.Err(); e != nil {
		return false, e
	}
	current, e := s.sourceJob(rel)
	if e == nil && hint != nil {
		e = s.lidarrCurrent(*hint)
	}
	if e != nil {
		return false, e
	}
	if hint != nil && scanBusy(current) {
		return false, errHintBusy
	}
	if current.ID != j.ID || current.Revision != j.Revision || scanBusy(current) {
		return false, errors.New("track changed during scan; the result was discarded")
	}
	if ownedErr != nil && (ownedWitness != nil || errors.Is(ownedReadErr, fs.ErrNotExist)) {
		f, err := openRegular(s.output, j.Owned[suspect].Path)
		if err != nil {
			if ownedWitness != nil || !errors.Is(err, fs.ErrNotExist) {
				return false, fmt.Errorf("cannot confirm owned output; result discarded: %w", err)
			}
		} else {
			now, statErr := f.Stat()
			if err := errors.Join(statErr, f.Close()); err != nil {
				return false, err
			}
			if ownedWitness == nil || !sameSource(ownedWitness, now) {
				return false, errors.New("owned output changed during check; result discarded")
			}
		}
	}
	f, e := openRegular(s.input, rel)
	if e != nil {
		return false, e
	}
	now, e := f.Stat()
	f.Close()
	if e != nil {
		return false, e
	}
	if !sameSource(witness, now) {
		return false, errSourceChangedBeforeSave
	}
	if scan, ok := ctx.Value(renameScanKey{}).(*renameScan); ok {
		scan.files[rel] = renameFile{hash: sourceHash, info: now}
	}
	save := func(jobs ...*Job) error {
		var review func(*sql.Tx) error
		if changed && current.ID != 0 && current.Approved == nil && j.State == "review" {
			review = func(tx *sql.Tx) error { return swapManualReview(tx, current, &j) }
		}
		if hint == nil {
			if len(jobs) == 0 {
				return nil
			}
			return s.update(review, jobs...)
		}
		h := *hint
		h.Revision++
		h.State, h.Problem, h.SourceHash = "observed", "", sourceHash
		h.SourceChangeFailures = 0
		h.SourceChangeProblem = ""
		h.MissingRetries, h.MissingRetryDue, h.MissingExhausted = 0, time.Time{}, false
		h.Attempted, h.Observed = time.Now().UTC(), time.Now().UTC()
		e := s.update(func(tx *sql.Tx) error {
			if review != nil {
				if err := review(tx); err != nil {
					return err
				}
			}
			return putLidarrHint(tx, h)
		}, jobs...)
		if e == nil {
			*hint = h
		}
		return e
	}
	if !changed {
		if ownedErr == nil && j.readLyricsAgain() {
			var held bool // A held record takes no save. Its lyrics wait for the release.
			if e = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM edition_capacity_holds WHERE job=?)", j.ID).Scan(&held); e != nil {
				return false, e
			}
			if held {
				return false, save()
			}
			return false, save(&j)
		}
		if ownedErr == nil || (j.State == "held" && j.Message == ownedErr.Error()) {
			return false, save()
		}
		j.State, j.Message = "held", ownedErr.Error()
		return false, save(&j)
	}
	if j.State == "replaced" {
		message := fmt.Sprintf("Replaced by job %d. A different file was found at this source path after the replacement. It is not reviewed or published, because this path stays linked to the replaced track; the replacement keeps the published copy.", j.ReplacedBy)
		if j.Message == message {
			return false, save()
		}
		j.Message = message
		return false, save(&j)
	}
	if e = j.retireImportedTitles(); e != nil {
		return false, e
	}
	if e = j.retireImportedArtists(); e != nil {
		return false, e
	}
	j.Source, j.SourceHash, j.SkippedSourceHash = rel, sourceHash, ""
	retiredITunesGenre := j.ITunesGenreReview() != nil
	j.discardITunesGenre = retiredITunesGenre
	j.Retry = nil
	j.Duration, j.Proposed, j.State, j.Warning = duration, m, "review", m.Warnings()
	j.RecordingSearch = nil
	j.LRCLIBSearch, j.LRCLIBLyrics = nil, nil
	j.QQMusicSearch = nil
	j.DraftEditionReuse = nil
	j.Lookup, j.Selected, j.Draft, j.DraftNote, j.Query, j.MusicBrainz, j.AcoustID, j.NewIdentity, j.Refresh, j.ChosenLyrics, j.LyricRefresh = nil, nil, nil, "", nil, nil, nil, "", nil, nil, nil
	j.DraftTitle, j.DraftITunesTitle, j.DraftResolution = nil, nil, nil
	j.FirstChineseTitle, j.FirstChinesePreview = nil, nil
	j.FirstChineseArtist, j.FirstChineseArtistPreview = nil, nil
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
	j.retireRecordingAlbumTitleConversion()
	j.DraftITunesArtist = nil
	j.DraftGenre = nil
	j.DraftDate = nil
	j.DraftArtistResolution = nil
	j.RelationshipPreview, j.DraftRelationships, j.DraftRelease = nil, nil, nil
	j.DraftClassical = nil
	j.Message = "Import completion is not established. Confirm completed import, recording, edition, original credits and track position before approval."
	if j.Approved != nil {
		j.Message = changedSource
	} else if j.Release != nil {
		p, err := s.composerRecord(j.Release.ID)
		if err != nil {
			return false, err
		}
		if p.AcceptedAt.IsZero() {
			j.Message += fmt.Sprintf(" Association with release %d removed: it confirmed an earlier source version that was never approved. Associate this source again explicitly if it belongs.", j.Release.ID)
			j.Release = nil
		} else {
			j.Message += " Accepted Classical release protection stays. Review this source's own exact identity and mapping before approval."
		}
	}
	if retiredITunesGenre {
		j.Message += " Unapproved iTunes genre review cleared because the source changed."
	}
	if j.ID == 0 {
		j.Profile = s.settings.Profile
	}
	if ownedErr != nil {
		j.State, j.Message = "held", ownedErr.Error()
	}
	if j.DraftClassification != nil {
		j.DraftClassification = nil
		j.Message += " Unapproved classification draft cleared because the source changed; metadata and output stay unchanged."
	}
	if e = save(&j); e != nil {
		return false, e
	}
	return true, nil
}
