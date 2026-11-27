package flow

import (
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
	"time"
)

// JournalRecovery checks the current arrangement, not its history. The caller
// must stop other filesystem writers before preview and confirmation.
func (s *Store) JournalRecovery(id int64) (Job, []string, error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return j, nil, nil, e
	}
	tags, blocked := s.checkJournalRecovery(j)
	return j, tags, blocked, nil
}

func (s *Store) checkJournalRecovery(j Job) ([]string, error) {
	if j.State != "held" || j.Pending == nil {
		return nil, errors.New("only a held track with an active publication journal can archive that journal")
	}
	if !s.settings.Paused {
		return nil, errors.New("pause the worker in Settings before checking this journal")
	}
	// Typed decoding can hide duplicate source or ownership fields. Validate
	// the complete current job before relying on any of those fields.
	var raw sql.NullString
	if err := s.db.QueryRow("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?", MaxInitialRecordBytes, j.ID).Scan(&raw); err != nil {
		return nil, err
	}
	if !raw.Valid || !validJSONUnicode([]byte(raw.String)) {
		return nil, errors.New("saved job cannot be safely checked for archive")
	}
	if _, err := checkRawPendingJournal(s.db, j.ID, raw.String); err != nil {
		return nil, fmt.Errorf("saved job cannot be safely checked for archive: %w", err)
	}
	if err := checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(Job{}), 0); err != nil {
		return nil, fmt.Errorf("saved job cannot be safely checked for archive: %w", err)
	}
	if err := s.checkRecoveryActiveJobs(); err != nil {
		return nil, err
	}
	otherPending, e := s.otherJournalForArchive(j)
	if e != nil {
		return nil, e
	}
	if j.Approved == nil || j.ApprovedSourceHash == "" || j.ApprovedSourceHash != j.SourceHash {
		return nil, errors.New("the current source has no matching saved approval")
	}
	if e := s.checkClassicalPublication(j); e != nil {
		return nil, e
	}
	if !slices.Equal(j.Owned, j.Pending.Old) {
		return nil, errors.New("owned files and external markers differ from the journal old set")
	}
	var archived int
	if e = s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", j.Pending.Directory).Scan(&archived); e != nil {
		return nil, e
	}
	if archived != 0 {
		return nil, errors.New("this staging directory already belongs to an archived journal")
	}
	check := func() error {
		if e := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved source changed or is missing"); e != nil {
			return e
		}
		return unusedJournal(s.output, *j.Pending)
	}
	if e = check(); e != nil {
		return nil, e
	}
	var tags []string
	// A saved lyric policy conflict is an independent reason, not a claim
	// about staged tags. Never clear that policy while Pending still exists.
	if j.LyricPolicyConflict() == "" {
		tags, e = s.stagedUnverified(*j.Pending, *j.Approved)
		if e != nil {
			return nil, e
		}
		if len(tags) == 0 && !otherPending {
			return nil, errors.New("the hash-matched staged audio has no currently prohibited identifier or fingerprint and no other journal blocks recovery; this action does not apply")
		}
	}
	// Tag inspection uses a private snapshot. Recheck every path afterwards;
	// never treat that snapshot as evidence that the paths still match.
	if e = check(); e != nil {
		return nil, e
	}
	return tags, nil
}

// checkRecoveryActiveJobs uses held-profile diagnostics only to inspect state.
// otherJournalForArchive separately inspects every original pending journal.
func (s *Store) checkRecoveryActiveJobs() error {
	return checkRecoveryActiveJobsFrom(s.db)
}

func checkRecoveryActiveJobsFrom(q holdQuery) error {
	var orphan bool
	if err := q.QueryRow(`SELECT EXISTS(SELECT 1 FROM edition_capacity_holds h LEFT JOIN jobs j ON j.id=h.job WHERE j.id IS NULL)`).Scan(&orphan); err != nil {
		return err
	}
	if orphan {
		return errors.New("held job evidence has no saved body; archive refused")
	}
	rows, err := q.Query(`SELECT j.id, j.source, j.body, h.body_hash, h.cause
		FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id ORDER BY j.id DESC`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var source, raw string
		var hold, cause sql.NullString
		if err := rows.Scan(&id, &source, &raw, &hold, &cause); err != nil {
			return err
		}
		if hold.Valid {
			if err := checkHoldHash(hold.String); err != nil {
				return err
			}
			if !cause.Valid {
				return errors.New("held job evidence has no cause")
			}
			if err := checkHoldCause(cause.String); err != nil {
				return err
			}
			if hold.String != editionBodyDigest(raw) {
				return errors.New("held job evidence does not match the saved body; archive refused")
			}
		}
		var j Job
		if err := unmarshalJob([]byte(raw), &j); err != nil {
			j, err = readHeldProfileDiagnostic(id, source, raw, hold, cause, err)
			if err != nil {
				return err
			}
		}
		// Typed decoding can hide duplicate or ambiguous state keys. An
		// ambiguous peer must not appear inactive during recovery.
		if hold.Valid {
			if _, err := readHeldJobState([]byte(raw)); err != nil {
				return err
			}
		} else if !validJSONUnicode([]byte(raw)) || rejectRepeatedLayoutFields([]byte(raw), "State") != nil || !slices.Contains([]string{"queued", "active", "review", "held", "published", "failed", "skipped", "replaced"}, j.State) {
			return errors.New("cannot safely read held job state")
		}
		if j.State == "active" {
			return errors.New("wait for all active publication work to stop before checking this journal")
		}
	}
	return rows.Err()
}

// otherJournalForArchive checks raw root fields because typed decoding can hide
// an earlier journal when a duplicate field follows it.
func journalDirectory(raw string) (string, error) {
	if !validJSONUnicode([]byte(raw)) {
		return "", errors.New("invalid journal text")
	}
	if err := checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Journal{}), 0); err != nil {
		return "", err
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return "", err
	}
	var directory string
	count := 0
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return "", err
		}
		key, ok := token.(string)
		if !ok || strings.ContainsRune(key, 0) {
			return "", errors.New("unsafe journal field name")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return "", err
		}
		if strings.EqualFold(key, "Directory") {
			count++
			if err := json.Unmarshal(value, &directory); err != nil {
				return "", err
			}
		}
	}
	if _, err := decoder.Token(); err != nil {
		return "", err
	}
	if count != 1 || directory == "" {
		return "", errors.New("ambiguous journal directory")
	}
	return directory, nil
}

func (s *Store) otherJournalForArchive(j Job) (bool, error) {
	return otherJournalForArchiveFrom(s.db, j)
}

func otherJournalForArchiveFrom(q holdQuery, j Job) (bool, error) {
	rows, err := q.Query(`SELECT other.id, e.key, e.type,
 CASE WHEN e.type='object' AND octet_length(e.value)<=? THEN e.value END
 FROM jobs AS other, json_each(other.body) AS e
 WHERE length(e.key)<=256`, MaxInitialRecordBytes)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var id int64
		var key, kind string
		var raw sql.NullString
		if err = rows.Scan(&id, &key, &kind, &raw); err != nil {
			return false, err
		}
		if strings.ContainsRune(key, 0) {
			return false, errors.New("another saved job contains a field name unsafe for SQLite paths")
		}
		if !strings.EqualFold(key, "Pending") || kind == "null" {
			continue
		}
		if kind != "object" || !raw.Valid {
			return false, errors.New("another saved journal cannot be inspected safely")
		}
		directory, err := journalDirectory(raw.String)
		if err != nil {
			return false, errors.New("saved journal cannot be inspected safely")
		}
		if id == j.ID {
			if directory != j.Pending.Directory {
				return false, errors.New("saved journal directory changed")
			}
			continue
		}
		if directory == j.Pending.Directory {
			return false, errors.New("another journal uses this staging directory")
		}
		found = true
	}
	return found, rows.Err()
}

type recoveryHold struct {
	job         int64
	hash, cause sql.NullString
}

func recoveryHolds(q holdQuery) ([]recoveryHold, error) {
	rows, err := q.Query("SELECT job, body_hash, cause FROM edition_capacity_holds ORDER BY job")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var holds []recoveryHold
	for rows.Next() {
		var hold recoveryHold
		if err := rows.Scan(&hold.job, &hold.hash, &hold.cause); err != nil {
			return nil, err
		}
		holds = append(holds, hold)
	}
	return holds, rows.Err()
}

// ArchiveJournal keeps the raw pre-action database record, including Pending
// and unknown fields, with the observed prohibited keys. The archive, journal
// removal and history event commit together. No file or queue is changed.
func (s *Store) ArchiveJournal(id int64, rev int, consent bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	holds, e := recoveryHolds(s.db)
	if e != nil {
		return e
	}
	if e := checkNoEditionHold(s.db, id); e != nil {
		return e
	}
	var raw string
	if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); e != nil {
		return e
	}
	var j Job
	if e := unmarshalJob([]byte(raw), &j); e != nil {
		return e
	}
	if !consent {
		return errors.New("confirm the archive effect and that no other process writes the source, output or staging files")
	}
	if j.Revision != rev {
		return errors.New("track changed; preview the journal again before confirming")
	}
	tags, e := s.checkJournalRecovery(j)
	if e != nil {
		return e
	}
	directory := j.Pending.Directory
	j.Pending = nil
	j.Message = "Publication journal archived by the administrator after checks of its current unused arrangement, not historical proof. All files are kept; the track stays held. Nothing was queued. A separate Check and retry can build a fresh validated copy."
	if len(tags) == 0 && j.LyricPolicyConflict() == "" {
		j.Message = "Publication journal archived after checks of its current unused arrangement because another journal blocks publication, not as historical proof. All files and approval are kept; the track stays held. Nothing was queued. A separate Check and retry can build a fresh validated copy."
	}
	if j.LyricPolicyConflict() != "" {
		j.Message = "Publication journal archived because the saved approval has a lyric policy conflict, not because of a prohibited staged tag. Its current unused arrangement passed all checks. All files and approval are kept; the track stays held. Nothing was queued. Separate lyric policy confirmation is required before retry can publish a fresh validated copy."
	}
	return s.update(func(tx *sql.Tx) error {
		// Take the writer lock before checking the evidence used by the preview.
		if _, e := tx.Exec("DELETE FROM job_changes WHERE 0"); e != nil {
			return e
		}
		var current, source string
		if e := tx.QueryRow("SELECT body, source FROM jobs WHERE id=?", id).Scan(&current, &source); e != nil {
			return e
		}
		if source == "" || source != j.Source || j.ID != id {
			return errors.New("track source changed or does not match its saved identity; preview again")
		}
		if current != raw {
			return errors.New("track changed; preview the journal again before confirming")
		}
		if len(current) > MaxInitialRecordBytes || !validJSONUnicode([]byte(current)) {
			return errors.New("saved job cannot be safely checked for archive")
		}
		settings, _, e := readSettingsUsing(tx)
		if e != nil {
			return e
		}
		if !settings.Paused || settings.SettingsEpoch != s.settings.SettingsEpoch {
			return errors.New("pause the worker and preview the journal again before confirming")
		}
		currentHolds, e := recoveryHolds(tx)
		if e != nil {
			return e
		}
		if !slices.Equal(currentHolds, holds) {
			return errors.New("held job evidence changed; preview the journal again before confirming")
		}
		if _, e := checkRawPendingJournal(tx, id, current); e != nil {
			return e
		}
		if e := checkEditionRawEvidence([]byte(current), reflect.TypeOf(Job{}), 0); e != nil {
			return e
		}
		if e := checkRecoveryActiveJobsFrom(tx); e != nil {
			return e
		}
		otherPending, e := otherJournalForArchiveFrom(tx, Job{ID: j.ID, Pending: &Journal{Directory: directory}})
		if e != nil {
			return e
		}
		if len(tags) == 0 && j.LyricPolicyConflict() == "" && !otherPending {
			return errors.New("another journal no longer blocks recovery; preview again")
		}
		if e := checkClassicalPublicationFrom(tx, j); e != nil {
			return e
		}
		// Go accepts case variants of JSON field names. Update existing keys
		// so a native update cannot leave duplicate action fields behind.
		if e := checkNoEditionHold(tx, id); e != nil {
			return e
		}
		rows, e := tx.Query(`SELECT key FROM jobs, json_each(jobs.body) WHERE jobs.id=? AND length(key)<=256`, id)
		if e != nil {
			return e
		}
		pendingKey, revisionKey, messageKey := "", "Revision", "Message"
		for rows.Next() {
			var key string
			if e = rows.Scan(&key); e != nil {
				break
			}
			if strings.ContainsRune(key, 0) {
				e = errors.New("saved job contains a field name unsafe for SQLite paths; archive refused")
				break
			}
			if strings.EqualFold(key, "Pending") {
				pendingKey = key
			} else if strings.EqualFold(key, "Revision") {
				revisionKey = key
			} else if strings.EqualFold(key, "Message") {
				messageKey = key
			}
		}
		if e == nil {
			e = rows.Err()
		}
		if closeErr := rows.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			return e
		}
		if pendingKey == "" {
			return errors.New("saved journal field is missing; preview again")
		}
		keys, e := json.Marshal(tags)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(`INSERT INTO journal_archives(job, revision, directory, at, prohibited, body)
 SELECT id, ?, ?, ?, ?, body FROM jobs WHERE id=?`, rev, directory, time.Now().UTC().Format(time.RFC3339Nano), string(keys), id); e != nil {
			return e
		}
		// Change only the active reference and action fields, including when
		// the saved job contains evidence this version does not understand.
		j.Revision++
		if _, e = tx.Exec(`UPDATE jobs SET body=json_set(body, ?, NULL, ?, ?, ?, ?) WHERE id=?`, "$."+pendingKey, "$."+revisionKey, j.Revision, "$."+messageKey, j.Message, id); e != nil {
			return e
		}
		return record(tx, &j)
	})
}

// absent refuses links and non-regular paths too, including dangling links.
func absent(root *os.Root, path string) error {
	_, e := root.Lstat(path)
	if e == nil {
		return safetyHold{fmt.Errorf("reserved path is not absent: %s", path)}
	}
	if !errors.Is(e, fs.ErrNotExist) {
		return fmt.Errorf("reserved path cannot be checked: %w", e)
	}
	return nil
}

// journalPath accepts only canonical descendants, so aliases cannot hide
// duplicates or point cleanup at another private directory.
func journalPath(path, parent string) bool {
	return filepath.IsLocal(path) && filepath.Clean(path) == path && strings.HasPrefix(path, parent+string(filepath.Separator))
}

// checkJournalLayout accepts only the exact layout this service saves: one
// private stage directory, one staged audio file and at most one lyric
// sidecar with the same stem, canonical library paths and no repeats. It does
// not read files, so recovery can still accept partial publication progress.
func checkJournalLayout(j Journal) error {
	if !journalPath(j.Directory, ".staging") || filepath.Dir(j.Directory) != ".staging" || len(j.New) < 1 || len(j.New) > 2 {
		return errors.New("journal layout is uncertain")
	}
	old := map[string]bool{}
	for _, f := range j.Old {
		if !journalPath(f.Path, "library") || f.Hash == "" || old[f.Path] {
			return errors.New("journal old paths are uncertain or repeated")
		}
		old[f.Path] = true
	}
	destinations, stages := map[string]bool{}, map[string]bool{}
	for i, f := range j.New {
		ext := filepath.Ext(f.Path)
		name := "audio" + ext
		if i == 0 && ext != ".m4a" && ext != ".mp3" {
			return errors.New("journal has no supported staged audio")
		}
		if i == 1 {
			audio := j.New[0].Path
			if (ext != ".lrc" && ext != ".txt") || strings.TrimSuffix(f.Path, ext) != strings.TrimSuffix(audio, filepath.Ext(audio)) {
				return errors.New("journal sidecar type or filename stem is uncertain")
			}
			name = "lyrics" + ext
		}
		if !journalPath(f.Path, "library") || f.Hash == "" || f.Stage != filepath.Join(j.Directory, name) || destinations[f.Path] || stages[f.Stage] {
			return errors.New("journal new paths are uncertain or repeated")
		}
		destinations[f.Path], stages[f.Stage] = true, true
	}
	return nil
}

// admitJournal runs before any file action of a journal: the exact layout,
// and an old set equal to the prior owned files and external markers.
// Publication retires every old path absent from the new set, so a journal
// that lost or changed entries must never reach it.
func admitJournal(owned []OwnedFile, j Journal) error {
	if !slices.Equal(owned, j.Old) {
		return safetyHold{errors.New("owned files and external markers differ from the journal old set")}
	}
	if err := checkJournalLayout(j); err != nil {
		return safetyHold{err}
	}
	return nil
}

// unusedJournal accepts only the complete unused arrangement produced by
// this service. Equal hashes on an overlapping path cannot show which side
// of an exchange is present, so even an otherwise unchanged set is refused.
func unusedJournal(root *os.Root, j Journal) error {
	if err := checkJournalLayout(j); err != nil {
		return err
	}
	old := map[string]string{}
	for i, f := range j.Old {
		old[f.Path] = f.Hash
		backup := filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i))
		if e := regularPath(root, backup); e != nil {
			return e
		}
		if e := absent(root, backup); e != nil {
			return e
		}
	}
	for _, f := range j.New {
		if old[f.Path] == f.Hash {
			return fmt.Errorf("equal old and new hashes cannot exclude an exchange: %s", f.Path)
		}
		if e := checkHash(root, f.Stage, f.Hash, fmt.Sprintf("new stage changed or is missing: %s", f.Stage)); e != nil {
			return e
		}
	}
	// preflight checks all old hashes and the absence of every new-only path.
	return preflight(root, j)
}
