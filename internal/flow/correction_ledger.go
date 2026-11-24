package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"
)

// The release correction ledger keeps every original-credit note of a
// release-wide correction outside the job body. A later correction replaces
// the job's Correction but never a ledger row.
//
// Rows belong to an immutable job lifetime, not only to the numeric job ID,
// because SQLite can reuse the ID of a deleted job. job_lifetimes maps the job
// row that currently holds an ID to a lifetime; AUTOINCREMENT never reuses a
// lifetime, and the jobs triggers remove the mapping when the row is inserted,
// deleted, so a later job with a reused ID receives a new lifetime. Renumbering
// is rejected because job bodies and references also contain the ID. A lifetime is assigned on first use. Later approval checks can
// record it in a preview and compare it under the writer lock to detect a
// deleted and recreated job with the same ID.
const correctionLedgerSchema = `
 CREATE TABLE IF NOT EXISTS job_lifetimes(id INTEGER PRIMARY KEY AUTOINCREMENT, job INTEGER NOT NULL UNIQUE);
 CREATE TRIGGER IF NOT EXISTS job_lifetimes_insert AFTER INSERT ON jobs BEGIN
  DELETE FROM job_lifetimes WHERE job=NEW.id;
 END;
 CREATE TRIGGER IF NOT EXISTS job_lifetimes_delete AFTER DELETE ON jobs BEGIN
  DELETE FROM job_lifetimes WHERE job=OLD.id;
 END;
 DROP TRIGGER IF EXISTS job_lifetimes_renumber;
 CREATE TRIGGER IF NOT EXISTS job_lifetimes_no_renumber BEFORE UPDATE ON jobs WHEN OLD.id IS NOT NEW.id BEGIN
  SELECT RAISE(ABORT, 'job renumbering is not supported');
 END;
 CREATE TABLE IF NOT EXISTS release_correction_notes(id INTEGER PRIMARY KEY AUTOINCREMENT, lifetime INTEGER NOT NULL, job INTEGER NOT NULL,
  kind TEXT NOT NULL, release INTEGER NOT NULL, preview INTEGER, fields TEXT NOT NULL, note TEXT NOT NULL, at TEXT NOT NULL,
  source_hash TEXT NOT NULL, captured_at TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS release_correction_notes_lifetime ON release_correction_notes(lifetime, id);`

const (
	// maxCorrectionNoteBytes matches the limit of a new correction note.
	maxCorrectionNoteBytes = 2000
	// maxShownCorrectionNotes bounds one read; earlier rows stay stored.
	maxShownCorrectionNotes = 64
	// maxCorrectionNoteFieldBytes bounds the stored field list, and
	// maxCorrectionNoteTextBytes bounds each kind, time and source hash.
	maxCorrectionNoteFieldBytes = 256
	maxCorrectionNoteTextBytes  = 128
)

// CorrectionNote is one release correction note kept for a job lifetime. Kind
// "applied" is a note approved with a correction of this job, from preview
// Preview. Kind "prior" is a note observed on the saved job when a later
// correction replaced it, such as a note saved before the ledger existed or
// copied by a source link; its Preview is zero. At is when the note was
// approved; SourceHash is the source version observed at Captured. A note is
// evidence for the values approved at its time, never authority for later
// values or another source.
type CorrectionNote struct {
	Kind       string
	Release    int64
	Preview    int64
	Fields     []string
	Note       string
	At         time.Time
	SourceHash string
	Captured   time.Time
}

// CorrectionNotes lists the latest notes of one job lifetime, newest first.
// More says that earlier notes are stored but not shown.
type CorrectionNotes struct {
	Notes      []CorrectionNote
	Current    *CorrectionNote
	More       bool
	NextBefore int64
	NextLow    *int64
	Damaged    *int64
	Lifetime   int64
}

// jobLifetime returns the lifetime of the job row that holds id, and assigns
// one on first use. Call it in a write transaction.
func jobLifetime(tx *sql.Tx, id int64) (int64, error) {
	if _, err := tx.Exec("INSERT OR IGNORE INTO job_lifetimes(job) SELECT id FROM jobs WHERE id=?", id); err != nil {
		return 0, err
	}
	var lifetime int64
	if err := tx.QueryRow("SELECT id FROM job_lifetimes WHERE job=?", id).Scan(&lifetime); err != nil {
		return 0, fmt.Errorf("job %d has no lifetime: %w", id, err)
	}
	return lifetime, nil
}

// correctionNoteFields encodes a field list that the ledger can read back.
func correctionNoteFields(fields []string) (string, error) {
	if err := checkCorrectionNoteFields(fields); err != nil {
		return "", err
	}
	if fields == nil {
		fields = []string{}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	if len(b) > maxCorrectionNoteFieldBytes {
		return "", errors.New("the corrected field list exceeds its size limit")
	}
	return string(b), nil
}

func checkCorrectionNoteFields(fields []string) error {
	for i, f := range fields {
		if !slices.Contains(Correctable, f) || slices.Contains(fields[:i], f) {
			return fmt.Errorf("unsupported or repeated corrected field %q", f)
		}
	}
	return nil
}

// recordCorrectionNotes appends the note that j now carries. When the saved
// correction that it replaces is not already the latest row of this lifetime,
// it first appends that prior note, so a note saved before the ledger existed
// or copied by a source link survives. It refuses a prior note that the ledger
// could not read back, which leaves the correction unsaved. Call it in the
// correction's transaction after the writer lock is taken.
func recordCorrectionNotes(tx *sql.Tx, j Job, prior *Correction, preview int64, captured time.Time) error {
	if j.Correction == nil {
		return errors.New("a corrected job has no correction note")
	}
	lifetime, err := jobLifetime(tx, j.ID)
	if err != nil {
		return err
	}
	if err := retainCorrectionNote(tx, lifetime, j, prior, captured); err != nil {
		return err
	}
	c := j.Correction
	fields, err := correctionNoteFields(c.Fields)
	if err != nil {
		return err
	}
	if len(c.Note) > maxCorrectionNoteBytes {
		return errors.New("the correction note exceeds its size limit")
	}
	at, err := correctionNoteTimestamp(c.At)
	if err != nil {
		return err
	}
	return insertCorrectionNote(tx, lifetime, j, "applied", c.Release, preview, fields, c.Note, at, captured)
}

// retainCorrectionNote records the exact saved note before a typed save can
// remove it. The last two rows cover a correction transaction that already
// recorded the prior note and the new approval before the save guard runs.
func retainCorrectionNote(tx *sql.Tx, lifetime int64, before Job, prior *Correction, captured time.Time) error {
	if prior == nil {
		return nil
	}
	fields, err := correctionNoteFields(prior.Fields)
	if err != nil {
		return fmt.Errorf("the saved correction note of job %d cannot be kept: %w; the change was not saved", before.ID, err)
	}
	if len(prior.Note) > maxCorrectionNoteBytes {
		return fmt.Errorf("the saved correction note of job %d exceeds %d bytes and cannot be kept; the change was not saved", before.ID, maxCorrectionNoteBytes)
	}
	at, err := correctionNoteTimestamp(prior.At)
	if err != nil {
		return fmt.Errorf("the saved correction note of job %d cannot be kept: %w; the change was not saved", before.ID, err)
	}
	rows, err := tx.Query(`SELECT id FROM release_correction_notes WHERE lifetime=? ORDER BY id DESC LIMIT 2`, lifetime)
	if err != nil {
		return err
	}
	var recent []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		recent = append(recent, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	for _, id := range recent {
		notes, readErr := correctionNotesPage(tx, before.ID, lifetime, nil, &id)
		if errors.Is(readErr, ErrHistoryLedgerUnavailable) {
			// History stops here, so a matching older row is not immediately visible.
			break
		}
		if readErr != nil {
			return readErr
		}
		if len(notes.Notes) == 1 {
			n := notes.Notes[0]
			if n.Release == prior.Release && slices.Equal(n.Fields, prior.Fields) && n.Note == prior.Note && n.At.Equal(prior.At) && n.SourceHash == before.SourceHash {
				return nil
			}
		}
	}
	return insertCorrectionNote(tx, lifetime, before, "prior", prior.Release, nil, fields, prior.Note, at, captured)
}

// Keep UTC for ordinary timestamps, but retain an extreme offset when UTC
// would require a year that RFC3339 cannot read back.
func correctionNoteTimestamp(t time.Time) (string, error) {
	for _, candidate := range []time.Time{t.UTC(), t} {
		value := candidate.Format(time.RFC3339Nano)
		parsed, err := time.Parse(time.RFC3339Nano, value)
		if err == nil && parsed.Equal(t) {
			return value, nil
		}
	}
	return "", errors.New("correction note timestamp cannot be stored safely")
}

func insertCorrectionNote(tx *sql.Tx, lifetime int64, j Job, kind string, release int64, preview any, fields, note, at string, captured time.Time) error {
	if len(j.SourceHash) > maxCorrectionNoteTextBytes {
		return errors.New("the source version exceeds its size limit")
	}
	capturedAt, err := correctionNoteTimestamp(captured)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO release_correction_notes(lifetime, job, kind, release, preview, fields, note, at, source_hash, captured_at)
 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, lifetime, j.ID, kind, release, preview, fields, note, at, j.SourceHash, capturedAt)
	return err
}

// ReleaseCorrectionNotes returns the first bounded page for the current job.
func (s *Store) ReleaseCorrectionNotes(id int64) (CorrectionNotes, error) {
	_, notes, err := s.CorrectionHistoryJob(id, 0, 0)
	return notes, err
}

// ErrHistoryJobUnavailable marks a bounded History view with no job details.
var ErrHistoryJobUnavailable = errors.New("Job details and current correction cannot be read safely")

// ErrHistoryCurrentUnavailable marks a current note that cannot be read safely.
var ErrHistoryCurrentUnavailable = errors.New("Current correction cannot be read safely")

// ErrHistoryLedgerUnavailable marks malformed ledger data, not a database failure.
var ErrHistoryLedgerUnavailable = errors.New("release correction ledger contains unreadable data")

// CorrectionHistoryJob reads the job and its ledger in one SQLite snapshot.
// A later page must identify both the last row and the original lifetime.
func (s *Store) CorrectionHistoryJob(id, before, lifetime int64) (Job, CorrectionNotes, error) {
	return s.CorrectionHistoryPage(id, before, lifetime, nil, nil)
}

// CorrectionHistoryPage validates continuation cursors and rechecks any damaged
// row behind the warning in the same snapshot as the page.
func (s *Store) CorrectionHistoryPage(id, before, lifetime int64, low, damaged *int64) (Job, CorrectionNotes, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if before < 0 || lifetime < 0 || (before == 0) != (lifetime == 0) || (low != nil && (before != 1 || *low > 0)) {
		return Job{}, CorrectionNotes{}, errors.New("invalid correction note page")
	}
	var cursor *int64
	if before != 0 {
		cursor = &before
	}
	if low != nil {
		cursor = low
	}
	if damaged != nil && (cursor == nil || *damaged < *cursor) {
		return Job{}, CorrectionNotes{}, errors.New("invalid correction note warning")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Job{}, CorrectionNotes{}, err
	}
	defer tx.Rollback()
	var raw, source sql.NullString
	if err = tx.QueryRow(`SELECT CASE WHEN length(CAST(body AS BLOB))<=? THEN body END,
 CASE WHEN length(CAST(source AS BLOB))<=? THEN source END FROM jobs WHERE id=?`,
		MaxInitialRecordBytes, MaxInitialRecordBytes, id).Scan(&raw, &source); err != nil {
		return Job{}, CorrectionNotes{}, err
	}
	readNotes := func() (CorrectionNotes, error) {
		var warning error
		if damaged != nil {
			probe, probeErr := correctionNotesPage(tx, id, lifetime, nil, damaged)
			if probeErr != nil && !errors.Is(probeErr, ErrHistoryLedgerUnavailable) {
				return CorrectionNotes{}, probeErr
			}
			if !errors.Is(probeErr, ErrHistoryLedgerUnavailable) || probe.Damaged == nil || *probe.Damaged != *damaged {
				return CorrectionNotes{}, errors.New("the correction note warning changed; reload history")
			}
			warning = probeErr
		}
		notes, readErr := correctionNotesPage(tx, id, lifetime, cursor, nil)
		if readErr != nil && !errors.Is(readErr, ErrHistoryLedgerUnavailable) {
			return CorrectionNotes{}, readErr
		}
		if damaged != nil {
			notes.Damaged = damaged
		}
		return notes, errors.Join(warning, readErr)
	}
	partial := func(reason error) (Job, CorrectionNotes, error) {
		if raw.Valid {
			reason = errors.Join(reason, checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(Job{}), 0), checkCorrectionWire([]byte(raw.String)))
		}
		notes, readErr := readNotes()
		if readErr != nil && !errors.Is(readErr, ErrHistoryLedgerUnavailable) {
			return Job{}, CorrectionNotes{}, readErr
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return Job{}, CorrectionNotes{}, commitErr
		}
		return Job{ID: id}, notes, errors.Join(ErrHistoryJobUnavailable, reason, readErr)
	}
	if !raw.Valid {
		var held bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM edition_capacity_holds WHERE job=?)", id).Scan(&held); err != nil {
			return Job{}, CorrectionNotes{}, err
		}
		message := "The saved job is too large to check its publication journal."
		if held {
			message += " A capacity hold exists; its match cannot be checked safely."
		}
		return partial(errors.New(message))
	}
	if err = rejectRepeatedLayoutFields([]byte(raw.String), "ID"); err != nil {
		return Job{}, CorrectionNotes{}, err
	}
	var identity struct{ ID int64 }
	if err = json.Unmarshal([]byte(raw.String), &identity); err != nil {
		return Job{}, CorrectionNotes{}, err
	}
	if identity.ID != id {
		return Job{}, CorrectionNotes{}, fmt.Errorf("stored job identifier %d does not match row key %d", identity.ID, id)
	}
	if err = checkNoEditionHoldWithSourceLimit(tx, id, MaxInitialRecordBytes); err != nil {
		var readErr rawJournalReadError
		if !source.Valid && !errors.As(err, &readErr) {
			return partial(err)
		}
		return Job{}, CorrectionNotes{}, err
	}
	if !source.Valid {
		return partial(errors.New("The saved job source exceeds its safe size."))
	}
	j, err := decodeJob(id, raw.String)
	if err != nil {
		// A malformed current correction can prevent decoding the rest of the
		// job. Show the ledger only when that specific field fails by itself.
		var fields struct{ Correction json.RawMessage }
		var correction Correction
		_, rawErr := checkRawEditionFields(raw.String, true)
		if rawErr == nil && validJSONUnicode([]byte(raw.String)) && json.Unmarshal([]byte(raw.String), &fields) == nil && len(fields.Correction) > 0 {
			if correctionErr := json.Unmarshal(fields.Correction, &correction); correctionErr != nil {
				masked, maskErr := maskTopLevelField([]byte(raw.String), "Correction")
				if maskErr != nil {
					return Job{}, CorrectionNotes{}, maskErr
				}
				wireUnknown, wireInvalid := correctionWireIssues(masked)
				currentUnknown, _ := correctionWireIssues([]byte(raw.String))
				if rawErr := checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(Job{}), 0); rawErr != nil {
					return Job{}, CorrectionNotes{}, errors.Join(rawErr, wireUnknown, currentUnknown)
				}
				if wireInvalid != nil {
					return Job{}, CorrectionNotes{}, errors.Join(wireInvalid, wireUnknown, currentUnknown)
				}
				if _, otherErr := decodeJob(id, string(masked)); otherErr != nil {
					return Job{}, CorrectionNotes{}, errors.Join(otherErr, wireUnknown, currentUnknown)
				}
				return partial(fmt.Errorf("current correction is malformed: %w", correctionErr))
			}
		}
		unknown, _ := correctionWireIssues([]byte(raw.String))
		return Job{}, CorrectionNotes{}, errors.Join(err, unknown)
	}
	notes, ledgerErr := readNotes()
	if ledgerErr != nil && !errors.Is(ledgerErr, ErrHistoryLedgerUnavailable) {
		return Job{}, CorrectionNotes{}, ledgerErr
	}
	currentErr := checkCorrectionWire([]byte(raw.String))
	if before == 0 && currentErr == nil {
		if !validJSONUnicode([]byte(raw.String)) {
			currentErr = ErrEditionUnsupported
		} else {
			_, currentErr = checkRawEditionFields(raw.String, true)
		}
		if currentErr == nil && j.Correction != nil {
			currentErr = checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(Job{}), 0)
			c := j.Correction
			if currentErr == nil {
				_, currentErr = correctionNoteFields(c.Fields)
			}
			if currentErr == nil && (len(c.Note) > maxCorrectionNoteBytes || len(j.SourceHash) > maxCorrectionNoteTextBytes) {
				currentErr = errors.New("saved correction note exceeds its size limit")
			}
			if currentErr == nil {
				kept := len(notes.Notes) > 0 && notes.Notes[0].Release == c.Release && slices.Equal(notes.Notes[0].Fields, c.Fields) && notes.Notes[0].Note == c.Note && notes.Notes[0].At.Equal(c.At) && notes.Notes[0].SourceHash == j.SourceHash
				if !kept {
					notes.Current = &CorrectionNote{Kind: "current", Release: c.Release, Fields: c.Fields, Note: c.Note, At: c.At, SourceHash: j.SourceHash}
				}
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return Job{}, CorrectionNotes{}, err
	}
	if currentErr != nil {
		currentErr = errors.Join(ErrHistoryCurrentUnavailable, currentErr)
	}
	return j, notes, errors.Join(ledgerErr, currentErr)
}

// correctionNotesPage performs bounded reads within the caller's snapshot.
func correctionNotesPage(tx *sql.Tx, id, lifetime int64, cursor, exact *int64) (CorrectionNotes, error) {
	var out CorrectionNotes
	err := tx.QueryRow("SELECT l.id FROM jobs j JOIN job_lifetimes l ON l.job=j.id WHERE j.id=?", id).Scan(&out.Lifetime)
	if errors.Is(err, sql.ErrNoRows) {
		if lifetime != 0 {
			return out, errors.New("the job changed; reload its history")
		}
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if lifetime != 0 && out.Lifetime != lifetime {
		return out, errors.New("the job changed; reload its history")
	}
	text, list, note := maxCorrectionNoteTextBytes, maxCorrectionNoteFieldBytes, maxCorrectionNoteBytes
	query := `SELECT id,
 CASE WHEN length(CAST(kind AS BLOB))<=? THEN kind END,
 CASE WHEN typeof(release)='integer' THEN release END,
 CASE WHEN typeof(preview)='integer' THEN preview END, typeof(preview),
 CASE WHEN length(CAST(fields AS BLOB))<=? THEN fields END,
 CASE WHEN length(CAST(note AS BLOB))<=? THEN note END,
 CASE WHEN length(CAST(at AS BLOB))<=? THEN at END,
 CASE WHEN length(CAST(source_hash AS BLOB))<=? THEN source_hash END,
 CASE WHEN length(CAST(captured_at AS BLOB))<=? THEN captured_at END
 FROM release_correction_notes WHERE lifetime=?`
	args := []any{text, list, note, text, text, text, out.Lifetime}
	if exact != nil {
		query += " AND id=?"
		args = append(args, *exact)
	} else if cursor != nil {
		query += " AND id<?"
		args = append(args, *cursor)
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, maxShownCorrectionNotes+1)
	rows, err := tx.Query(query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	setCursor := func(row int64) {
		out.NextBefore, out.NextLow = row, nil
		if row <= 0 {
			out.NextBefore, out.NextLow = 1, &row
		}
	}
	invalidRow := func(row int64, reason error) (CorrectionNotes, error) {
		if err := rows.Err(); err != nil {
			return CorrectionNotes{}, err
		}
		if err := rows.Close(); err != nil {
			return CorrectionNotes{}, err
		}
		out.More, out.Damaged = true, &row
		setCursor(row)
		return out, errors.Join(ErrHistoryLedgerUnavailable, reason)
	}
	for rows.Next() {
		if len(out.Notes) == maxShownCorrectionNotes {
			out.More = true
			break
		}
		var row int64
		var release, preview sql.NullInt64
		var kind, fields, text, at, hash, captured sql.NullString
		var previewType string
		var n CorrectionNote
		if err = rows.Scan(&row, &kind, &release, &preview, &previewType, &fields, &text, &at, &hash, &captured); err != nil {
			return CorrectionNotes{}, fmt.Errorf("release correction note %d is unreadable: %w", row, err)
		}
		if !kind.Valid || !fields.Valid || !text.Valid || !at.Valid || !hash.Valid || !captured.Valid {
			return invalidRow(row, fmt.Errorf("release correction note %d exceeds its size limit", row))
		}
		if !utf8.ValidString(kind.String) || !validJSONUnicode([]byte(fields.String)) || !utf8.ValidString(text.String) ||
			!utf8.ValidString(at.String) || !utf8.ValidString(hash.String) || !utf8.ValidString(captured.String) {
			return invalidRow(row, fmt.Errorf("release correction note %d contains invalid Unicode", row))
		}
		if !release.Valid || (previewType != "integer" && previewType != "null") {
			return invalidRow(row, fmt.Errorf("release correction note %d has invalid identifiers", row))
		}
		n.Kind, n.Release, n.Note, n.SourceHash, n.Preview = kind.String, release.Int64, text.String, hash.String, preview.Int64
		if (n.Kind != "applied" || !preview.Valid) && (n.Kind != "prior" || preview.Valid) {
			return invalidRow(row, fmt.Errorf("release correction note %d has an unsupported kind", row))
		}
		if err = json.Unmarshal([]byte(fields.String), &n.Fields); err == nil {
			err = checkCorrectionNoteFields(n.Fields)
		}
		if err == nil {
			n.At, err = time.Parse(time.RFC3339Nano, at.String)
		}
		if err == nil {
			n.Captured, err = time.Parse(time.RFC3339Nano, captured.String)
		}
		if err != nil {
			return invalidRow(row, fmt.Errorf("release correction note %d is malformed: %w", row, err))
		}
		out.Notes = append(out.Notes, n)
		setCursor(row)
	}
	if err = rows.Err(); err != nil {
		return CorrectionNotes{}, err
	}
	if err = rows.Close(); err != nil {
		return CorrectionNotes{}, err
	}
	return out, nil
}
