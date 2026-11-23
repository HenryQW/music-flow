package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

const DiscoveryInterval = 5 * time.Minute

// Discovery records a traversal, not import completion. Cursor is the last
// attempted path in WalkDir order. Errors belong to the whole traversal.
// Only a traversal that reaches its end without errors sets LastComplete.
type Discovery struct {
	State, Problem                 string
	Cursor                         string `json:"-"`
	Visited, Changed, Errors       int
	Started, Updated, LastComplete time.Time
	Outputs                        OutputDiscovery
}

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
		s.discovery.Problem = "Scan interrupted; the next pass continues after the last saved path."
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
	return s.discover(ctx, DiscoveryInterval)
}

func (s *Store) discover(ctx context.Context, interval time.Duration) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		if _, err := s.Scan(ctx); errors.Is(err, errLidarrCleanupPersistence) {
			return err
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-s.lidarrCleanupFailed:
			timer.Stop()
			s.mu.Lock()
			err := s.lidarrCleanupFailure
			s.mu.Unlock()
			return err
		case <-timer.C:
		}
	}
}

var errScanPartial = errors.New("scan pass limit reached; the next pass continues from the saved path")

// Scan shares one admission gate with scheduled discovery. Before source
// traversal it admits at most 100 saved jobs for independent output checks
// when sources are absent or regular files deny read permission, in 15 seconds.
// Source traversal attempts at most 500 supported paths or
// 2000 new directory entries in two minutes. File errors advance the cursor, so
// one invalid source cannot prevent the rest of the library from being read.
func (s *Store) Scan(ctx context.Context) (int, error) {
	if !s.scanMu.TryLock() {
		return 0, errors.New("a scan is already running")
	}
	defer s.scanMu.Unlock()
	s.mu.Lock()
	failure := s.lidarrCleanupFailure
	s.mu.Unlock()
	if failure != nil {
		return 0, failure
	}
	outputErr := s.scanAbsentOutputs(ctx)
	n, e := s.scanDirectory(ctx)
	return n, errors.Join(outputErr, e, s.drainLidarrHints(ctx))
}

func (s *Store) scanDirectory(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	d := s.Discovery()
	if d.Cursor == "" {
		d = Discovery{LastComplete: d.LastComplete, Started: time.Now().UTC(), Outputs: d.Outputs}
	}
	d.State = "running"
	if e := s.saveDiscovery(d); e != nil {
		return 0, e
	}
	cursor, count, attempted, entries := d.Cursor, 0, 0, 0
	problem := func(rel string, e error) {
		d.Errors++
		d.Problem = fmt.Sprintf("%q: %v", rel, e)
		if len(d.Problem) > 1024 {
			d.Problem = strings.ToValidUTF8(d.Problem[:1024], "") + " [truncated]"
		}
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
			problem(rel, walkErr)
			d.Cursor = rel
			return s.saveDiscovery(d)
		}
		if entry.IsDir() {
			if rel != "." {
				d.Cursor = rel
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if ext != ".m4a" && ext != ".mp3" && ext != ".flac" {
			d.Cursor = rel
			return nil
		}
		if attempted == 500 {
			return errScanPartial
		}
		attempted++
		changed, fileErr := s.scanFile(ctx, rel, ext)
		if fileErr != nil {
			problem(rel, fileErr)
		}
		if changed {
			count++
			d.Changed++
		}
		d.Visited++
		d.Cursor = rel
		return s.saveDiscovery(d)
	})
	switch {
	case e != nil:
		d.State = "partial"
		if !errors.Is(e, errScanPartial) {
			problem("Scan stopped", e)
		}
	case d.Errors > 0:
		d.State, d.Cursor = "error", ""
	case e == nil:
		d.State, d.Cursor, d.Problem = "complete", "", ""
		d.LastComplete = time.Now().UTC()
	}
	if saveErr := s.saveDiscovery(d); saveErr != nil {
		return count, saveErr
	}
	if e != nil {
		return count, e
	}
	if d.Errors > 0 {
		return count, fmt.Errorf("scan has %d errors; latest: %s", d.Errors, d.Problem)
	}
	return count, nil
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

// scanHash binds a content check to a stable open file. The short final check
// under the store lock compares its inode, size and modification/change times.
func scanHash(ctx context.Context, root *os.Root, rel string) (string, fs.FileInfo, error) {
	return scanHashAtInputOpen(ctx, root, rel, false)
}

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
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return "", nil, e
	}
	if before.Size() > 512<<20 {
		return "", nil, safetyHold{errors.New("file exceeds 512 MiB")}
	}
	h, e := digest(contextReader{ctx, io.LimitReader(f, (512<<20)+1)})
	if e != nil {
		return "", nil, e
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

type scanCleanupError struct{ error }

func (e scanCleanupError) Unwrap() error { return e.error }

func (s *Store) inspectSource(ctx context.Context, rel, ext string, hint *LidarrHint) (saved bool, resultErr error) {
	if !utf8.ValidString(rel) {
		return false, errors.New("source path is not valid UTF-8; skipped without saving a job")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s.mu.Lock()
	if s.lidarrCleanupFailure != nil {
		e := s.lidarrCleanupFailure
		s.mu.Unlock()
		return false, e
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
	h, _, e := scanHashAtInputOpen(ctx, s.input, rel, hint != nil)
	if e != nil {
		return false, e
	}
	changed := h != j.SourceHash
	var m Metadata
	var duration float64
	if changed && j.State != "replaced" {
		dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), "scan-")
		if e != nil {
			return false, e
		}
		snapshot := filepath.Join(dir, "source"+ext)
		created := false
		defer func() {
			var copyErr, dirErr error
			cleanup := func() {
				if created {
					if copyErr = os.Remove(snapshot); copyErr != nil {
						resultErr = errors.Join(resultErr, scanCleanupError{fmt.Errorf("remove private scan copy: %w", copyErr)})
					}
				}
				if dirErr = os.Remove(dir); dirErr != nil {
					resultErr = errors.Join(resultErr, scanCleanupError{fmt.Errorf("remove private scan directory: %w", dirErr)})
				}
				if hint != nil && hasScanCleanupError(resultErr) {
					if e := s.recordLidarrCleanupFailure(*hint, resultErr); e != nil {
						resultErr = errors.Join(resultErr, fmt.Errorf("%w: %w", errLidarrCleanupPersistence, e))
						if s.lidarrCleanupFailure == nil {
							s.lidarrCleanupFailure = resultErr
							close(s.lidarrCleanupFailed)
						}
					} else {
						resultErr = errLidarrCleanupRecorded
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
			if copyErr != nil {
				logPrivateStagingRemoval("scan", dir, copyErr)
			}
			if dirErr != nil {
				logPrivateStagingRemoval("scan", dir, dirErr)
			}
		}()
		copied, created, e := copySourceTracked(ctx, s.input, rel, snapshot)
		if e != nil {
			return false, e
		}
		if copied != h {
			return false, errSourceChangedBeforeInspection
		}
		info, e := inspect(ctx, snapshot)
		if e != nil {
			return false, e
		}
		if m, e = readMetadata(snapshot); e != nil {
			return false, e
		}
		duration = info.Duration
	}
	var ownedErr error
	for _, f := range j.Owned {
		actual, _, err := scanHash(ctx, s.output, f.Path)
		if err != nil {
			ownedErr = err
			break
		}
		if actual != f.Hash {
			ownedErr = fmt.Errorf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", f.Path)
			break
		}
	}
	actual, witness, e := scanHash(ctx, s.input, rel)
	if e != nil {
		return false, e
	}
	if actual != h {
		return false, errSourceChangedDuringInspection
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
	save := func(jobs ...*Job) error {
		if hint == nil {
			if len(jobs) == 0 {
				return nil
			}
			return s.save(jobs...)
		}
		h := *hint
		h.Revision++
		h.State, h.Problem, h.SourceHash = "observed", "", actual
		h.SourceChangeFailures = 0
		h.SourceChangeProblem = ""
		h.MissingRetries, h.MissingRetryDue, h.MissingExhausted = 0, time.Time{}, false
		h.Attempted, h.Observed = time.Now().UTC(), time.Now().UTC()
		e := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) }, jobs...)
		if e == nil {
			*hint = h
		}
		return e
	}
	if !changed {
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
	j.Source, j.SourceHash, j.SkippedSourceHash = rel, h, ""
	retiredITunesGenre := j.ITunesGenreReview() != nil
	j.discardITunesGenre = retiredITunesGenre
	j.Retry = nil
	j.Duration, j.Proposed, j.State, j.Warning = duration, m, "review", m.Warnings()
	j.RecordingSearch = nil
	j.LRCLIBSearch = nil
	j.DraftEditionReuse = nil
	j.Lookup, j.Selected, j.Draft, j.DraftNote, j.Query, j.MusicBrainz, j.AcoustID, j.NewIdentity, j.Refresh, j.ChosenLyrics, j.LyricRefresh = nil, nil, nil, "", nil, nil, nil, "", nil, nil, nil
	j.DraftTitle, j.DraftITunesTitle, j.DraftResolution = nil, nil, nil
	j.FirstChineseTitle, j.FirstChinesePreview = nil, nil
	j.FirstChineseArtist, j.FirstChineseArtistPreview = nil, nil
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.FirstChineseAlbumArtistRequest = nil, nil, nil
	j.retireRecordingAlbumTitleConversion()
	j.DraftITunesArtist, j.DraftInstrumental = nil, nil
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
