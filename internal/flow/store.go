package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite"
)

type Job struct {
	ID                                                         int64
	Revision                                                   int
	Source, SourceHash, State, Message, Warning, PublishedStem string
	Proposed                                                   Metadata
	Approved                                                   *Metadata
	ApprovedSourceHash                                         string
	ApprovalNote                                               string
	Profile                                                    int
	Owned                                                      []OwnedFile
	Pending                                                    *Journal
	// Attempt counts worker runs. FullHistory is false for jobs created before
	// history was recorded; their earlier events are unavailable.
	Attempt     int
	FullHistory bool
	// Lookup, Selected and Draft belong to the current source version of a
	// track awaiting its first approval; a new source version clears them.
	// Draft holds unapproved manual corrections of core fields; imported tags
	// stay in Proposed and the chosen catalogue values in Selected.
	Lookup   *Lookup           `json:",omitempty"`
	Selected *Selection        `json:",omitempty"`
	Draft    map[string]string `json:",omitempty"`
	// DraftNote is the unapproved identity note; Query holds the storefront
	// and search field of the latest lookup attempt. Lookup.Store and
	// Lookup.By instead name the search that returned the kept candidates.
	DraftNote string `json:",omitempty"`
	Query     *Query `json:",omitempty"`
	// Duration is the source length in seconds; 0 until measured.
	Duration float64 `json:",omitempty"`
	// FieldSources records where each approved core field came from:
	// iTunes, imported or manual.
	FieldSources map[string]string `json:",omitempty"`
}

// Lookup is the latest metadata search for one source version. A failed
// attempt keeps the earlier candidates and records the failure beside them.
type Lookup struct {
	Number     int
	SourceHash string
	Store, By  string
	At         time.Time
	Fresh      bool
	Candidates []Candidate
	Skipped    int
	Failure    string
	FailedAt   time.Time
}

// Selection is a candidate confirmed against its release lookup. It proposes
// values only; approval remains a separate, explicit decision.
type Selection struct {
	Candidate
	AlbumArtist   string
	SourceHash    string
	At            time.Time
	Listed, Total int
}

// Value is the proposed core field from the catalogue.
func (s Selection) Value(k string) string {
	position := func(n, total int) string {
		if total >= n {
			return fmt.Sprintf("%d/%d", n, total)
		}
		return fmt.Sprint(n)
	}
	switch k {
	case "TITLE":
		return s.Title
	case "ARTIST":
		return s.Artist
	case "ALBUM":
		return s.Album
	case "ALBUMARTIST":
		return s.AlbumArtist
	case "DISCNUMBER":
		return position(s.Disc, s.Discs)
	case "TRACKNUMBER":
		return position(s.Track, s.Tracks)
	}
	return ""
}

// CanLookup reports whether a catalogue lookup may change this job's proposal.
// Approved identities are not refreshed by lookup.
func (j Job) CanLookup() bool {
	return j.State == "review" && j.Approved == nil && j.Pending == nil
}

// Is reports whether the selection is this candidate: the same track in the
// same release and storefront.
func (s *Selection) Is(c Candidate) bool {
	return s != nil && s.Store == c.Store && s.CollectionID == c.CollectionID && s.TrackID == c.TrackID
}

// Selection is the chosen candidate for the current source version, if any.
func (j Job) Selection() *Selection {
	if j.Approved == nil && j.Selected != nil && j.Selected.SourceHash == j.SourceHash {
		return j.Selected
	}
	return nil
}

// Default is a core field's proposal without manual corrections: saved
// approval, then the chosen candidate, then the imported tag.
func (j Job) Default(k string) string {
	if j.Approved != nil {
		return j.Approved.Value(k)
	}
	if s := j.Selection(); s != nil {
		return s.Value(k)
	}
	return j.Proposed.Value(k)
}

// Shown is the value offered for review: a manual correction, else the default.
func (j Job) Shown(k string) string {
	if v, ok := j.Draft[k]; ok {
		return v
	}
	return j.Default(k)
}

// NoteField is the form key of the identity note in a submitted draft.
const NoteField = "note"

// setDraft keeps submitted core values that differ from the default as manual
// corrections. A correction submitted unchanged stays, even when a candidate
// now proposes the same value; changing it to the default removes it. The
// submitted note is kept as the unapproved note.
func (j *Job) setDraft(values map[string]string) error {
	if note, ok := values[NoteField]; ok {
		if len(note) > 2000 {
			return errors.New("identity evidence can have up to 2000 characters")
		}
		j.DraftNote = note
	}
	tags := map[string][]string{}
	for _, k := range Core {
		if v, ok := values[k]; ok {
			tags[k] = strings.Split(v, "\n")
		}
	}
	if e := validateTags(tags); e != nil {
		return e
	}
	for _, k := range Core {
		v, ok := values[k]
		old, drafted := j.Draft[k]
		switch {
		case !ok:
		case drafted && v == old:
		case v == j.Default(k):
			delete(j.Draft, k)
		default:
			if j.Draft == nil {
				j.Draft = map[string]string{}
			}
			j.Draft[k] = v
		}
	}
	return nil
}

// Event is one saved job state from the durable history.
type Event struct {
	Time           time.Time
	Attempt        int
	State, Message string
	Profile        int
	SourceHash     string
	Outputs        []string
}

const maxEventMessage = 4096

// Saved metadata can remain available for corrections without authorizing a
// different source. Missing source-version evidence never grants permission.
func (j *Job) requireSourceApproval() error {
	if j.Approved != nil && j.ApprovedSourceHash != "" && j.ApprovedSourceHash == j.SourceHash {
		return nil
	}
	j.State = "review"
	j.Message = "The current source has no saved approval. Review it and explicitly approve before processing."
	if j.Pending != nil {
		j.State = "held"
		j.Message = "Publication has no matching approved source version. Files and journal are retained for manual recovery."
	}
	return errors.New(j.Message)
}

type Settings struct {
	Profile  int
	Paused   bool
	Priority []string
}
type Store struct {
	mu                    sync.Mutex
	db                    *sql.DB
	input, output         *os.Root
	InputPath, OutputPath string
	locks                 []*os.File
	settings              Settings
	// Catalogue is the iTunes client; requests run outside the store lock.
	Catalogue *ITunes
}

func Open(data, input, output string) (*Store, error) {
	paths := []string{data, input, output}
	for i, p := range paths {
		a, e := filepath.Abs(p)
		if e != nil {
			return nil, e
		}
		a, e = resolveRoot(a)
		if e != nil {
			return nil, e
		}
		paths[i] = a
	}
	for i, a := range paths {
		for k, b := range paths {
			rel, e := filepath.Rel(b, a)
			if i != k && e == nil && filepath.IsLocal(rel) {
				return nil, errors.New("data, input and output roots must be separate, not nested")
			}
		}
	}
	for _, p := range []string{paths[0], paths[2]} {
		if e := os.MkdirAll(p, 0750); e != nil {
			return nil, e
		}
	}
	s := &Store{InputPath: paths[1], OutputPath: paths[2], settings: Settings{Priority: []string{"iTunes", "MusicBrainz", "QQ Music", "NetEase", "Cover Art Archive", "LRCLIB"}}, Catalogue: NewITunes("https://itunes.apple.com")}
	fail := func(e error) (*Store, error) { s.Close(); return nil, e }
	for _, p := range []string{paths[0], paths[2]} {
		f, e := os.OpenFile(filepath.Join(p, ".music-flow.lock"), os.O_CREATE|os.O_RDWR, 0600)
		if e != nil {
			return fail(e)
		}
		s.locks = append(s.locks, f)
		if e = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); e != nil {
			return fail(errors.New("another process owns the data or output root"))
		}
	}
	var e error
	s.input, e = os.OpenRoot(paths[1])
	if e != nil {
		return fail(e)
	}
	s.output, e = os.OpenRoot(paths[2])
	if e != nil {
		return fail(e)
	}
	for _, p := range []string{".staging", "library"} {
		mode := fs.FileMode(0755)
		if p == ".staging" {
			mode = 0700
		}
		if e = s.output.MkdirAll(p, mode); e != nil {
			return fail(e)
		}
		info, e := s.output.Lstat(p)
		if e != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fail(errors.New("staging and library must be real directories"))
		}
	}
	a, e := s.output.Stat(".staging")
	if e != nil {
		return fail(e)
	}
	b, e := s.output.Stat("library")
	if e != nil {
		return fail(e)
	}
	if a.Sys().(*syscall.Stat_t).Dev != b.Sys().(*syscall.Stat_t).Dev {
		return fail(errors.New("staging and library must share one filesystem"))
	}
	s.db, e = sql.Open("sqlite", filepath.Join(paths[0], "music-flow.sqlite"))
	if e != nil {
		return fail(e)
	}
	s.db.SetMaxOpenConns(1)
	_, e = s.db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS jobs(id INTEGER PRIMARY KEY, source TEXT NOT NULL UNIQUE, body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS settings(id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS history(id INTEGER PRIMARY KEY, job INTEGER NOT NULL, at TEXT NOT NULL, attempt INTEGER NOT NULL,
  state TEXT NOT NULL, message TEXT NOT NULL, profile INTEGER NOT NULL, source TEXT NOT NULL, outputs TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS history_job ON history(job, id);`)
	if e != nil {
		return fail(e)
	}
	var raw string
	e = s.db.QueryRow("SELECT body FROM settings WHERE id=1").Scan(&raw)
	if e == nil {
		if e = json.Unmarshal([]byte(raw), &s.settings); e != nil {
			return fail(e)
		}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return fail(e)
	}
	// Active jobs without a publication journal restart from their approved source.
	jobs, e := s.list()
	if e != nil {
		return fail(e)
	}
	for _, j := range jobs {
		if j.State == "published" {
			if err := checkOwned(s.output, j.Owned); err != nil {
				j.State = "held"
				j.Message = err.Error()
				if e = s.save(&j); e != nil {
					return fail(e)
				}
			}
		}
		if j.State == "active" {
			j.State = "queued"
			j.Message = "Recovered after interruption; saved approval is unchanged."
			if e = s.save(&j); e != nil {
				return fail(e)
			}
		}
	}
	return s, nil
}

// Resolve existing parents before creating anything, so invalid roots cannot
// create an output directory inside the read-only source tree.
func resolveRoot(p string) (string, error) {
	resolved, e := filepath.EvalSymlinks(p)
	if e == nil {
		return resolved, nil
	}
	if !errors.Is(e, fs.ErrNotExist) {
		return "", e
	}
	parent, e := resolveRoot(filepath.Dir(p))
	if e != nil {
		return "", e
	}
	return filepath.Join(parent, filepath.Base(p)), nil
}

func (s *Store) Close() {
	if s.db != nil {
		s.db.Close()
	}
	if s.input != nil {
		s.input.Close()
	}
	if s.output != nil {
		s.output.Close()
	}
	for _, f := range s.locks {
		f.Close()
	}
}

// save stores the job and appends its history event in one transaction, so a
// state change never commits without its event, and a failed history write
// fails the save like any other database error.
func (s *Store) save(j *Job) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if j.ID == 0 {
		res, e := tx.Exec("INSERT INTO jobs(source,body) VALUES(?, '{}')", j.Source)
		if e != nil {
			return e
		}
		j.ID, e = res.LastInsertId()
		if e != nil {
			return e
		}
		j.FullHistory = true
	}
	j.Revision++
	b, e := json.Marshal(j)
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); e != nil {
		return e
	}
	if e = record(tx, j); e != nil {
		return e
	}
	return tx.Commit()
}

// record appends the saved state with bounded text. Approval notes and tag
// values are not recorded. A save that repeats the previous event, such as a
// rescan of an unchanged hold, adds nothing.
func record(tx *sql.Tx, j *Job) error {
	message := j.Message
	if len(message) > maxEventMessage {
		message = strings.ToValidUTF8(message[:maxEventMessage], "") + " [truncated]"
	}
	var outputs []string
	for _, f := range j.Owned {
		outputs = append(outputs, f.Path)
	}
	row := []any{j.Attempt, j.State, message, j.Profile, j.SourceHash, strings.Join(outputs, "\n")}
	var last []any
	var attempt, profile int
	var state, text, source, files string
	e := tx.QueryRow("SELECT attempt, state, message, profile, source, outputs FROM history WHERE job=? ORDER BY id DESC LIMIT 1", j.ID).Scan(&attempt, &state, &text, &profile, &source, &files)
	if e == nil {
		last = []any{attempt, state, text, profile, source, files}
	} else if !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if reflect.DeepEqual(row, last) {
		return nil
	}
	_, e = tx.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(?, ?, ?, ?, ?, ?, ?, ?)",
		append([]any{j.ID, time.Now().UTC().Format(time.RFC3339Nano)}, row...)...)
	return e
}

// History returns every recorded event for a job, oldest first.
func (s *Store) History(id int64) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query("SELECT at, attempt, state, message, profile, source, outputs FROM history WHERE job=? ORDER BY id", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var events []Event
	for rows.Next() {
		var v Event
		var at, outputs string
		if e = rows.Scan(&at, &v.Attempt, &v.State, &v.Message, &v.Profile, &v.SourceHash, &outputs); e != nil {
			return nil, e
		}
		if v.Time, e = time.Parse(time.RFC3339Nano, at); e != nil {
			return nil, e
		}
		if outputs != "" {
			v.Outputs = strings.Split(outputs, "\n")
		}
		events = append(events, v)
	}
	return events, rows.Err()
}
func (s *Store) get(id int64) (Job, error) {
	var j Job
	var b string
	e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&b)
	if e != nil {
		return j, e
	}
	e = json.Unmarshal([]byte(b), &j)
	return j, e
}
func (s *Store) list() ([]Job, error) {
	rows, e := s.db.Query("SELECT body FROM jobs ORDER BY id DESC")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var jobs []Job
	for rows.Next() {
		var b string
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		var j Job
		if e = json.Unmarshal([]byte(b), &j); e != nil {
			return nil, e
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}
func (s *Store) List() ([]Job, error)      { s.mu.Lock(); defer s.mu.Unlock(); return s.list() }
func (s *Store) Get(id int64) (Job, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.get(id) }
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.settings
	v.Priority = append([]string(nil), v.Priority...)
	return v
}
func (s *Store) SetSettings(profile int, paused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if profile < 0 || profile >= len(Profiles) {
		return errors.New("select a supported output profile")
	}
	v := s.settings
	v.Profile = profile
	v.Paused = paused
	return s.saveSettings(v)
}

// SetPriority saves a complete source order. It must name every configured
// source exactly once; other settings are unchanged.
func (s *Store) SetPriority(order []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.settings
	// With equal lengths, containing every source rules out duplicates and unknown names.
	if len(order) != len(v.Priority) {
		return errors.New("submit every metadata source exactly once")
	}
	for _, n := range v.Priority {
		if !slices.Contains(order, n) {
			return errors.New("submit every metadata source exactly once")
		}
	}
	v.Priority = slices.Clone(order)
	return s.saveSettings(v)
}
func (s *Store) saveSettings(v Settings) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	if _, e = s.db.Exec("INSERT INTO settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(b)); e != nil {
		return e
	}
	s.settings = v
	return nil
}
func (s *Store) Scan(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, e := s.list()
	if e != nil {
		return 0, e
	}
	bySource := map[string]Job{}
	for _, j := range jobs {
		bySource[j.Source] = j
	}
	count := 0
	visited := 0
	e = fs.WalkDir(s.input.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if e := ctx.Err(); e != nil {
			return e
		}
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") && rel != "." {
				return fs.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(rel))
		if ext != ".m4a" && ext != ".mp3" && ext != ".flac" {
			return nil
		}
		visited++
		if visited > 500 {
			return errors.New("scan limit is 500 audio files; use a smaller completed-input directory")
		}
		j, exists := bySource[rel]
		if exists && (j.State == "active" || j.State == "queued" || j.Pending != nil) {
			return nil
		}
		hash, e := rootHash(s.input, rel)
		if e != nil {
			return fmt.Errorf("%s: %w", rel, e)
		}
		if exists && hash == j.SourceHash {
			if len(j.Owned) > 0 {
				if e = checkOwned(s.output, j.Owned); e != nil {
					j.State = "held"
					j.Message = e.Error()
					return s.save(&j)
				}
			}
			return nil
		}
		dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), "scan-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		snapshot := filepath.Join(dir, "source"+ext)
		hash, e = copySource(s.input, rel, snapshot)
		if e != nil {
			return e
		}
		info, e := inspect(ctx, snapshot)
		if e != nil {
			return fmt.Errorf("%s: %w", rel, e)
		}
		m, e := readMetadata(snapshot)
		if e != nil {
			return fmt.Errorf("%s: %w", rel, e)
		}
		j.Source = rel
		j.SourceHash = hash
		j.Duration = info.Duration
		j.Lookup, j.Selected, j.Draft, j.DraftNote, j.Query = nil, nil, nil, "", nil
		j.Proposed = m
		j.State = "review"
		j.Warning = m.Warnings()
		j.Message = "No provider or fingerprint verification. Confirm the recording, edition, original credits and track position before approval."
		if j.Approved != nil {
			j.Message = "Source bytes changed. Confirm the same recording and edition before carrying saved corrections forward. A different identity is not supported in this milestone."
		}
		j.Profile = s.settings.Profile
		if e = s.save(&j); e != nil {
			return e
		}
		count++
		return nil
	})
	return count, e
}
func (s *Store) Approve(id int64, rev int, m Metadata, note string, sameIdentity bool) error {
	if e := m.Validate(); e != nil {
		return e
	}
	note = strings.TrimSpace(note)
	if len(note) > 2000 {
		return errors.New("identity evidence can have up to 2000 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	if j.Revision != rev || j.State != "review" || j.Pending != nil {
		return errors.New("review changed; reload before approval")
	}
	// A chosen candidate for this source version is recorded evidence; without
	// one, the manual decision needs a written note.
	selected := j.Selection()
	if note == "" && selected == nil {
		return errors.New("record the evidence used for this manual identity decision (up to 2000 characters), or choose an iTunes candidate")
	}
	if j.Approved != nil && !sameIdentity {
		return errors.New("confirm the unchanged recording and edition to carry corrections forward")
	}
	// Only the six core fields can be edited. Keep all other evidence unchanged.
	base := j.Proposed
	if j.Approved != nil {
		base = *j.Approved
	}
	tags := map[string][]string{}
	for k, v := range base.Tags {
		tags[k] = v
	}
	for _, k := range Core {
		tags[k] = m.Tags[k]
	}
	base.Tags = tags
	if e = base.Validate(); e != nil {
		return e
	}
	jobs, e := s.list()
	if e != nil {
		return e
	}
	for _, other := range jobs {
		if other.ID != j.ID && other.Approved != nil && filepath.Dir(other.Source) == filepath.Dir(j.Source) {
			for _, k := range []string{"ALBUM", "ALBUMARTIST"} {
				if !reflect.DeepEqual(base.Tags[k], other.Approved.Tags[k]) {
					return fmt.Errorf("%s must agree with approved track %s; release-wide corrections are not implemented", k, other.Source)
				}
			}
		}
	}
	if e = checkOwned(s.output, j.Owned); e != nil {
		return e
	}
	h, e := rootHash(s.input, j.Source)
	if e != nil {
		return e
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it again")
	}
	j.FieldSources = map[string]string{}
	fromCatalogue := 0
	for _, k := range Core {
		v := base.Value(k)
		_, drafted := j.Draft[k]
		switch {
		case drafted && v == j.Draft[k]:
			j.FieldSources[k] = "manual"
		case selected != nil && v == selected.Value(k):
			j.FieldSources[k] = "iTunes"
			fromCatalogue++
		case v == j.Proposed.Value(k):
			j.FieldSources[k] = "imported"
		default:
			j.FieldSources[k] = "manual"
		}
	}
	j.Approved = &base
	j.ApprovedSourceHash = h
	j.ApprovalNote = note
	j.Draft, j.DraftNote, j.Query, j.Lookup = nil, "", nil, nil
	j.State = "queued"
	j.Message = "Explicit manual approval saved. Waiting for the worker."
	if selected != nil {
		j.Message = fmt.Sprintf("Explicit approval saved with iTunes candidate evidence: track %d in release %d (%s storefront); %d of %d fields from iTunes. Waiting for the worker.",
			selected.TrackID, selected.CollectionID, selected.Store, fromCatalogue, len(Core))
	}
	j.Warning = base.Warnings()
	return s.save(&j)
}
func (s *Store) Action(id int64, action string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	switch action {
	case "skip":
		if j.State != "review" && j.State != "failed" {
			return errors.New("only review or failed jobs can be skipped")
		}
		if j.Pending != nil {
			return errors.New("publication recovery must finish before skipping")
		}
		j.State = "skipped"
		j.Message = "Skipped by the administrator. Scans keep this decision until the source changes."
	case "review":
		if j.State != "skipped" {
			return errors.New("only skipped jobs can return to review")
		}
		j.State = "review"
		j.Message = "Review the identity and metadata before approval."
	case "cancel":
		if j.State != "queued" || j.Pending != nil {
			return errors.New("only queued jobs before publication can be cancelled")
		}
		j.State = "skipped"
		j.Message = "Queued work cancelled. Existing output is unchanged."
	case "retry", "rebuild":
		if action == "retry" && j.State != "failed" && j.State != "held" {
			return errors.New("only failed or held jobs can be checked and retried")
		}
		if action == "rebuild" && j.State != "published" {
			return errors.New("only published jobs can be rebuilt")
		}
		message := "Retry queued after checks. Saved approval and corrections will be reused; no metadata refresh."
		if action == "rebuild" {
			message = "Rebuild queued with the current output profile. Saved approval and corrections will be reused; no metadata refresh."
		}
		if j.Pending == nil {
			if e = checkOwned(s.output, j.Owned); e != nil {
				j.State = "held"
				j.Message = e.Error()
				if saveErr := s.save(&j); saveErr != nil {
					return saveErr
				}
				return e
			}
			h, e := rootHash(s.input, j.Source)
			if e != nil {
				return e
			}
			if h != j.SourceHash {
				return errors.New("source changed; scan and confirm its identity first")
			}
			if action == "rebuild" {
				j.Profile = s.settings.Profile
			}
		}
		if e = j.requireSourceApproval(); e != nil {
			if saveErr := s.save(&j); saveErr != nil {
				return saveErr
			}
			return e
		}
		j.State = "queued"
		j.Message = message
	default:
		return errors.New("unsupported action")
	}
	return s.save(&j)
}
func (s *Store) Run(ctx context.Context) error {
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			if _, e := s.ProcessOne(ctx); e != nil {
				return e
			}
		}
	}
}
func (s *Store) ProcessOne(ctx context.Context) (bool, error) {
	s.mu.Lock()
	if s.settings.Paused {
		s.mu.Unlock()
		return false, nil
	}
	jobs, e := s.list()
	if e != nil {
		s.mu.Unlock()
		return false, e
	}
	var job *Job
	for i := len(jobs) - 1; i >= 0; i-- {
		if jobs[i].State == "queued" {
			job = &jobs[i]
			break
		}
	}
	if job == nil {
		s.mu.Unlock()
		return false, nil
	}
	if job.requireSourceApproval() != nil {
		e = s.save(job)
		s.mu.Unlock()
		return true, e
	}
	job.Attempt++
	job.State = "active"
	job.Message = "Preparing and validating a private listening copy."
	e = s.save(job)
	s.mu.Unlock()
	if e != nil {
		return false, e
	}
	e = s.process(ctx, job)
	completed := job.Pending
	if e == nil {
		job.Pending = nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e != nil {
		job.State = "failed"
		job.Message = e.Error()
		if strings.Contains(e.Error(), "changed") || strings.Contains(e.Error(), "missing") || strings.Contains(e.Error(), "collision") {
			job.State = "held"
		}
		if ctx.Err() != nil {
			job.State = "queued"
			job.Message = "Interrupted during shutdown. Saved approval will resume after restart."
		}
	}
	if saveErr := s.save(job); saveErr != nil {
		return true, saveErr
	}
	if e == nil && completed != nil {
		cleanupStage(s.output, *completed, job.Source, job.ApprovedSourceHash)
	}
	return true, nil
}

// process names the stage of any failure for the job message and history.
// Stage names avoid the words that classify a failure as held.
func (s *Store) process(ctx context.Context, j *Job) (err error) {
	stage := "Ownership check"
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", stage, err)
		}
	}()
	if j.Pending == nil {
		if e := checkOwned(s.output, j.Owned); e != nil {
			return e
		}
		stage = "Source copy"
		dir, e := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), fmt.Sprintf("job-%d-", j.ID))
		if e != nil {
			return e
		}
		// Failed and interrupted stages are retained for inspection, never exposed.
		src := filepath.Join(dir, "source"+strings.ToLower(filepath.Ext(j.Source)))
		hash, e := copySource(s.input, j.Source, src)
		if e != nil {
			return e
		}
		if hash != j.ApprovedSourceHash {
			return errors.New("approved source changed; scan and review again")
		}
		stage = "Audio preparation"
		audio, summary, e := renderAudio(ctx, src, dir, *j.Approved, Profiles[j.Profile])
		if e != nil {
			return e
		}
		stage = "Source recheck"
		current, e := rootHash(s.input, j.Source)
		if e != nil {
			return e
		}
		if current != hash {
			return errors.New("source changed during processing")
		}
		stem := j.PublishedStem
		if stem == "" {
			stem = filepath.Join("library", strings.TrimSuffix(j.Source, filepath.Ext(j.Source)))
		}
		stage = "Output staging"
		relDir, e := filepath.Rel(s.OutputPath, dir)
		if e != nil {
			return e
		}
		journal := &Journal{Old: j.Owned, Directory: relDir}
		add := func(path, dest string) error {
			if e := os.Chmod(path, 0644); e != nil {
				return e
			}
			if e := syncFile(path); e != nil {
				return e
			}
			h, e := fileHash(path)
			if e != nil {
				return e
			}
			stage, e := filepath.Rel(s.OutputPath, path)
			if e != nil {
				return e
			}
			journal.New = append(journal.New, NewFile{dest, h, stage})
			return nil
		}
		if e = add(audio, stem+filepath.Ext(audio)); e != nil {
			return e
		}
		if lyrics, ext := j.Approved.LyricSidecar(); lyrics != "" {
			p := filepath.Join(dir, "lyrics"+ext)
			if e = os.WriteFile(p, []byte(lyrics+"\n"), 0600); e != nil {
				return e
			}
			if e = add(p, stem+ext); e != nil {
				return e
			}
		}
		if e = syncDir(s.output, relDir); e != nil {
			return e
		}
		stage = "Publication check"
		if e = preflight(s.output, *journal); e != nil {
			return e
		}
		stage = "Publication journal"
		j.Pending = journal
		j.PublishedStem = stem
		j.Message = "Validated output: " + summary + ". Publication journal saved before file changes."
		s.mu.Lock()
		e = s.save(j)
		s.mu.Unlock()
		if e != nil {
			return e
		}
	}
	stage = "Publication"
	if e := publish(s.output, *j.Pending); e != nil {
		return e
	}
	j.Owned = nil
	for _, f := range j.Pending.New {
		j.Owned = append(j.Owned, OwnedFile{f.Path, f.Hash})
	}
	j.State = "published"
	j.Message = "Validated independent copy published. Saved manual approval is unchanged."
	return nil
}
