package flow

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// A capacity hold never rewrites the job. Its digest binds it to every byte,
// including fields this version cannot interpret and any publication journal.
const editionCapacityMessage = "The saved job cannot be updated safely. Processing is held. The hold did not change the saved job or journal. Review the capacity hold on Jobs. An interrupted publication may already have changed output. If you suspect an interruption, stop the service and preserve the saved job, private staging and output using the operations guide."

func checkHoldHash(hash string) error {
	if len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" {
		return errors.New("invalid edition capacity hold; processing refused")
	}
	return nil
}

type holdQuery interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}

// A matching hold blocks both ordinary saves and native field-only recovery.
func checkNoEditionHold(q holdQuery, id int64) error {
	return checkNoEditionHoldWithSourceLimit(q, id, 0)
}

// A positive limit bounds source transfer while retaining hold and journal errors.
func checkNoEditionHoldWithSourceLimit(q holdQuery, id int64, sourceLimit int) error {
	var hash, cause sql.NullString
	var raw string
	err := q.QueryRow(`SELECT CASE WHEN octet_length(h.body_hash)<=64 THEN h.body_hash END, j.body,
 CASE WHEN octet_length(h.cause)<=3012 THEN h.cause END
 FROM edition_capacity_holds h JOIN jobs j ON j.id=h.job WHERE h.job=?`, id).Scan(&hash, &raw, &cause)
	if errors.Is(err, sql.ErrNoRows) {
		return checkUnheldSavedProfile(q, id, sourceLimit)
	}
	if err != nil {
		return boundedHoldReadError(err, sourceLimit)
	}
	if !hash.Valid {
		return errors.New("invalid edition capacity hold; processing refused")
	}
	if err = checkHoldHash(hash.String); err != nil {
		return err
	}
	if !cause.Valid {
		return errors.New("invalid edition capacity hold cause; processing refused")
	}
	if err = checkHoldCause(cause.String); err != nil {
		return err
	}
	if hash.String == editionBodyDigest(raw) {
		return errors.New(editionHoldMessage(cause.String))
	}
	return checkUnheldSavedProfile(q, id, sourceLimit)
}

// Preserve database error identities when a bounded History read checks a hold.
func boundedHoldReadError(err error, sourceLimit int) error {
	if sourceLimit > 0 {
		return rawJournalReadError{err}
	}
	return err
}

// Check the original profile before any ordinary save or field-only action.
// When another field cannot decode, report that error instead of hiding it.
func checkUnheldSavedProfile(q holdQuery, id int64, sourceLimit int) error {
	if err := guardDuplicateJournal(q, &Job{ID: id}); err != nil {
		if errors.Is(err, errAmbiguousJournal) || errors.Is(err, errAmbiguousClassical) || errors.Is(err, errUnsafeJSONKey) {
			return err
		}
		return boundedHoldReadError(err, sourceLimit)
	}
	var raw string
	var source sql.NullString
	query := "SELECT body, source FROM jobs WHERE id=?"
	args := []any{id}
	if sourceLimit > 0 {
		query = "SELECT body, CASE WHEN octet_length(source) <= ? THEN source END FROM jobs WHERE id=?"
		args = []any{sourceLimit, id}
	}
	err := q.QueryRow(query, args...).Scan(&raw, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return boundedHoldReadError(err, sourceLimit)
	}
	if _, err = checkRawPendingJournalWithSourceLimit(q, id, raw, sourceLimit); err != nil {
		return err
	}
	if !source.Valid {
		return errors.New("saved job source exceeds the safe size or is missing; no changes were saved")
	}
	if err = checkSavedProfileRecord([]byte(raw), source.String); err != nil {
		if _, decodeErr := decodeJob(id, raw); decodeErr != nil {
			return decodeErr
		}
		return err
	}
	return nil
}

// A changed or damaged hold still holds its job. Nothing rewrites the job or
// the hold, and only offline investigation can settle them.
const changedHoldMessage = "The saved job or its capacity hold changed after the hold was created. The job stays held and neither record was changed. Preserve the database for offline investigation."

func holdIntact(raw string, hash, cause sql.NullString) bool {
	return hash.String == editionBodyDigest(raw) && cause.Valid && checkHoldCause(cause.String) == nil
}

func editionBodyDigest(raw string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(raw))) }

func checkHoldCause(cause string) error {
	if len(cause) > 3012 || !utf8.ValidString(cause) {
		return errors.New("invalid edition capacity hold cause; processing refused")
	}
	return nil
}

func editionHoldMessage(cause string) string {
	if cause == "" {
		return editionCapacityMessage
	}
	return editionCapacityMessage + " Reason: " + cause
}

func saveEditionCapacityHold(tx *sql.Tx, id int64, raw string, failure error) (string, error) {
	cause := ""
	if failure != nil {
		cause = strings.ToValidUTF8(failure.Error(), "")
		if len(cause) > 3000 {
			cause = strings.ToValidUTF8(cause[:3000], "") + " [truncated]"
		}
	}
	_, err := tx.Exec(`INSERT INTO edition_capacity_holds(job, body_hash, cause) VALUES(?, ?, ?)
		ON CONFLICT(job) DO UPDATE SET body_hash=excluded.body_hash, cause=excluded.cause`, id, editionBodyDigest(raw), cause)
	return cause, err
}

func holdEditionCapacity(tx *sql.Tx, j Job, raw string, failure error) error {
	cause, err := saveEditionCapacityHold(tx, j.ID, raw, failure)
	if err != nil {
		return err
	}
	j.State, j.Message = "held", editionHoldMessage(cause)
	return record(tx, &j)
}

// The caller holds Store.mu during worker use. The transaction compares the
// observed row before adding the hold and its History event.
func (s *Store) holdCurrentEditionCapacity(observed Job, expectedRaw string, failure error) error {
	return s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		var raw string
		if err := tx.QueryRow("SELECT body FROM jobs WHERE id=?", observed.ID).Scan(&raw); err != nil {
			return err
		}
		current, err := decodeJob(observed.ID, raw)
		if err != nil {
			return err
		}
		if raw != expectedRaw {
			return errors.New("job changed before capacity hold; recovery stopped")
		}
		return holdEditionCapacity(tx, current, raw, failure)
	})
}

var errAmbiguousJournal = errors.New("saved job has ambiguous duplicate publication journal fields")
var errAmbiguousClassical = errors.New("saved job has ambiguous duplicate classical mapping or release membership fields")
var errUnsafeJSONKey = errors.New("saved job contains a field name unsafe for SQLite paths")

// guardDuplicateJournal also protects classical mapping and release membership:
// typed decoding can otherwise hide earlier values before a job is saved.
func guardDuplicateJournal(tx holdQuery, jobs ...*Job) error {
	for _, j := range jobs {
		if j.ID == 0 {
			continue
		}
		rows, err := tx.Query(`SELECT CASE WHEN length(key) <= 256 THEN key END FROM json_each((SELECT body FROM jobs WHERE id=?))`, j.ID)
		if err != nil {
			return err
		}
		count, classical, release := 0, 0, 0
		for rows.Next() {
			var key sql.NullString
			if err = rows.Scan(&key); err != nil {
				rows.Close()
				return err
			}
			if key.Valid && strings.ContainsRune(key.String, 0) {
				rows.Close()
				return fmt.Errorf("%w: job %d", errUnsafeJSONKey, j.ID)
			}
			if key.Valid && strings.EqualFold(key.String, "Pending") {
				count++
			}
			if key.Valid && strings.EqualFold(key.String, "Classical") {
				classical++
			}
			if key.Valid && strings.EqualFold(key.String, "Release") {
				release++
			}
		}
		err = rows.Err()
		if closeErr := rows.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		if count > 1 {
			return fmt.Errorf("%w: job %d", errAmbiguousJournal, j.ID)
		}
		if classical > 1 || release > 1 {
			return fmt.Errorf("%w: job %d", errAmbiguousClassical, j.ID)
		}
	}
	return nil
}

// A malformed new observation must not conceal a publication journal. Check
// the identity and root keys independently when that observation cannot decode.
func checkHeldObservationJournal(id int64, raw string, cause error) error {
	var collection *collectionWireDecodeError
	var plan *collectionPlanEvidenceError
	var medium *mediumFormatEvidenceError
	var releaseLinks *releaseLinksEvidenceError
	var inspection *releaseInspectionEvidenceError
	var genre *recordingGenreEvidenceError
	var timeErr *time.ParseError
	var correctionErr *trackCorrectionEvidenceError
	var imported *importedAlbumArtistWireError
	if errors.As(cause, &imported) {
		if err := checkImportedHeldRemainder(id, raw); err != nil {
			return err
		}
	}
	if incompatiblePublishedGenreType(cause) || errors.As(cause, &timeErr) || errors.As(cause, &correctionErr) {
		genreDecode, err := checkPublishedGenreDecode([]byte(raw))
		if err != nil {
			return err
		}
		if genreDecode {
			cause = &releaseInspectionEvidenceError{}
		}
	}
	if !errors.As(cause, &imported) && !errors.As(cause, &collection) && !errors.As(cause, &plan) && !errors.As(cause, &medium) && !errors.As(cause, &releaseLinks) && !errors.As(cause, &inspection) && !errors.As(cause, &genre) && !errors.Is(cause, errAmbiguousClassical) {
		return cause
	}
	if !validJSONUnicode([]byte(raw)) || rejectRepeatedLayoutFields([]byte(raw), "ID", "Pending") != nil {
		return errors.New("held observation has ambiguous or invalid root evidence")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return errors.New("held observation is not an object")
	}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		name, ok := key.(string)
		if !ok || strings.ContainsRune(name, 0) {
			return errUnsafeJSONKey
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return err
		}
	}
	var identity struct{ ID int64 }
	if err := json.Unmarshal([]byte(raw), &identity); err != nil || identity.ID != id {
		return errors.New("held observation has an invalid job identifier")
	}
	return nil
}

// The caller holds Store.mu through publication. Every other saved job can
// reserve an output path, including an ordinary hold or an unreadable hold.
func (s *Store) checkOtherPublications(currentID int64) error {
	return s.checkOtherPublicationsIn(s.db, currentID)
}

// Both a database and its writer transaction run the same blanket guard.
func (s *Store) checkOtherPublicationsIn(q publicationQuery, currentID int64) error {
	return checkPublicationRows(q, publicationGuardSQL, currentID, s.hasPublicationStage)
}

// hasPublicationStage reports whether a publication of this job may have
// started. Every journal follows its own staging directory.
func (s *Store) hasPublicationStage(id int64) bool {
	parent, err := openDirectory(s.output, ".staging")
	if err != nil {
		return true
	}
	defer parent.Close()
	names, err := parent.Readdirnames(-1)
	return err != nil || slices.ContainsFunc(names, func(name string) bool {
		owner, ok := stageJobID(name)
		return ok && owner == id
	})
}

// publicationGuardConflict identifies evidence that makes publication unsafe.
// Database query, scan and iteration failures remain operational errors.
type publicationGuardConflict struct {
	id int64
	error
}

func (e publicationGuardConflict) Unwrap() error { return e.error }

// lower equals strings.EqualFold here because "pending" folds only in ASCII;
// instr on a BLOB finds a NUL that text functions stop at.
const publicationGuardJob = `CASE WHEN json_valid(NEW.body) THEN json_type(NEW.body) <> 'object' OR EXISTS(SELECT 1
	FROM json_each(CASE WHEN json_valid(NEW.body) THEN NEW.body ELSE '{}' END)
	WHERE instr(CAST(key AS BLOB), x'00') > 0 OR (lower(key) = 'pending' AND type <> 'null')) ELSE 1 END`

// INSERT OR REPLACE skips the delete trigger, so the insert trigger clears NEW.id.
const publicationGuardSchema = `
 CREATE TABLE IF NOT EXISTS publication_guard(job INTEGER PRIMARY KEY);
 CREATE TRIGGER IF NOT EXISTS publication_guard_insert AFTER INSERT ON jobs BEGIN
  DELETE FROM publication_guard WHERE job=NEW.id;
  INSERT INTO publication_guard(job) SELECT NEW.id WHERE ` + publicationGuardJob + `;
 END;
 CREATE TRIGGER IF NOT EXISTS publication_guard_update AFTER UPDATE ON jobs BEGIN
  DELETE FROM publication_guard WHERE job IN (OLD.id, NEW.id);
  INSERT INTO publication_guard(job) SELECT NEW.id WHERE ` + publicationGuardJob + `;
 END;
 CREATE TRIGGER IF NOT EXISTS publication_guard_delete AFTER DELETE ON jobs BEGIN
  DELETE FROM publication_guard WHERE job=OLD.id;
 END;
`

func createPublicationGuard(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var present int
	if err = tx.QueryRow(`SELECT count(*) FROM sqlite_master WHERE (type='table' AND name='publication_guard')
		OR (type='trigger' AND tbl_name='jobs' AND name IN ('publication_guard_insert','publication_guard_update','publication_guard_delete'))`).Scan(&present); err != nil {
		return err
	}
	if _, err = tx.Exec(publicationGuardSchema); err != nil {
		return err
	}
	if present < 4 { // the table and its three triggers
		if _, err = tx.Exec(`INSERT OR IGNORE INTO publication_guard(job) SELECT NEW.id FROM jobs AS NEW WHERE ` + publicationGuardJob); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const publicationGuardSQL = `SELECT j.id, j.source, json_valid(j.body),
		CASE WHEN json_valid(j.body) THEN json_type(j.body) END,
		h.body_hash,
		CASE WHEN h.body_hash IS NOT NULL AND octet_length(j.body) <= ? THEN j.body END,
		CASE WHEN length(k.key) <= 256 THEN k.key END, k.type
		FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id
		LEFT JOIN json_each(CASE WHEN json_valid(j.body) THEN j.body ELSE '{}' END) k ON true
		WHERE j.id IN (SELECT job FROM publication_guard UNION SELECT job FROM edition_capacity_holds) AND j.id<>? ORDER BY j.id`

type publicationQuery interface {
	Query(string, ...any) (*sql.Rows, error)
}

func checkPublicationRows(q publicationQuery, query string, currentID int64, staged func(int64) bool) error {
	rows, err := q.Query(query, MaxInitialRecordBytes, currentID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lastID int64 = -1
	for rows.Next() {
		var id int64
		var source string
		var valid bool
		var root, hash, raw, key, kind sql.NullString
		if err := rows.Scan(&id, &source, &valid, &root, &hash, &raw, &key, &kind); err != nil {
			return err
		}
		if id != lastID {
			lastID = id
			if !valid || !root.Valid || root.String != "object" {
				return publicationGuardConflict{id, fmt.Errorf("saved job %d cannot be checked for an interrupted publication", id)}
			}
			if hash.Valid {
				if !raw.Valid {
					return publicationGuardConflict{id, fmt.Errorf("held job %d is too large to check for an interrupted publication", id)}
				}
				// An edit can remove a journal, but not the staging that came before it.
				if hash.String != editionBodyDigest(raw.String) && staged(id) {
					return publicationGuardConflict{id, fmt.Errorf("held job %d changed before its publication journal was checked", id)}
				}
				if _, err := decodeJob(id, raw.String); err != nil {
					if checkSavedProfileRecord([]byte(raw.String), source) != nil {
						j, checkErr := diagnoseNonIntegerProfile(id, raw.String, err)
						if checkErr != nil {
							return publicationGuardConflict{id, fmt.Errorf("held job %d cannot be checked for an interrupted publication: %w", id, checkErr)}
						}
						if j.Source != source || rejectRepeatedLayoutFields([]byte(raw.String), "ID", "Source", "Pending", "Classical", "Release") != nil {
							return publicationGuardConflict{id, fmt.Errorf("held job %d has ambiguous identity or journal evidence", id)}
						}
					} else if checkErr := checkHeldObservationJournal(id, raw.String, err); checkErr != nil {
						return publicationGuardConflict{id, fmt.Errorf("held job %d cannot be checked for an interrupted publication: %w", id, checkErr)}
					}
				}
			}
		}
		if key.Valid && strings.ContainsRune(key.String, 0) {
			return publicationGuardConflict{id, fmt.Errorf("saved job %d has a field name unsafe for publication checks", id)}
		}
		if key.Valid && strings.EqualFold(key.String, "Pending") && kind.Valid && kind.String != "null" {
			return publicationGuardConflict{id, publicationJournalBlock{id: id}}
		}
	}
	return rows.Err()
}

var errSearchVariantCapacity = errors.New("saved review evidence would make the job exceed 524288 encoded bytes; earlier state was kept")

func requiresEditionHold(err error) bool {
	return errors.Is(err, ErrEditionRecipientCapacity) || errors.Is(err, ErrEditionUnsupported) || errors.Is(err, errSearchVariantCapacity) || errors.Is(err, errAmbiguousJournal) || errors.Is(err, errAmbiguousClassical) || errors.Is(err, errUnsafeJSONKey)
}

func editionHoldReason(err, failure error) error {
	if errors.Is(err, ErrEditionRecipientCapacity) || errors.Is(err, errSearchVariantCapacity) {
		err = errors.New("The saved job or its next update exceeds the safe stored-size limit.")
	}
	return errors.Join(err, failure)
}

var errEditionCapacityHeld = errors.New("edition capacity hold saved")

// The caller holds Store.mu. Capture the exact durable active record before a
// worker save under the writer lock, then bind any hold to those bytes.
func (s *Store) saveWorkerJob(j *Job, failure error) error {
	return s.saveWorkerJobChecked(j, failure, false)
}

// journalGuardHold distinguishes the late guard from other save failures.
type journalGuardHold struct{ safetyHold }

func (e journalGuardHold) Unwrap() error { return e.safetyHold }

// Journal creation repeats the blanket guard under the database writer lock.
func (s *Store) saveWorkerJournal(j *Job) error {
	return s.saveWorkerJobChecked(j, nil, true)
}

func (s *Store) saveWorkerJobChecked(j *Job, failure error, checkPublication bool) error {
	var saved string
	err := s.update(func(tx *sql.Tx) error {
		// Take the SQLite writer lock before comparing and saving.
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		var raw, source string
		if err := tx.QueryRow("SELECT body, source FROM jobs WHERE id=?", j.ID).Scan(&raw, &source); err != nil {
			return err
		}
		if j.observedBody == "" || raw != j.observedBody || source != j.Source {
			return errors.New("job changed during processing; save refused")
		}
		current, err := decodeJob(j.ID, raw)
		if err != nil {
			return err
		}
		if current.Source != source || current.State != "active" || current.Revision != j.Revision || current.Attempt != j.Attempt {
			return errors.New("job changed during processing; save refused")
		}
		if checkPublication {
			if err = s.checkOtherPublicationsIn(tx, j.ID); err != nil {
				var conflict publicationGuardConflict
				if errors.As(err, &conflict) {
					return journalGuardHold{safetyHold{err}}
				}
				return err
			}
		}
		if err = saveJobs(tx, j); err != nil {
			return err
		}
		return tx.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&saved)
	})
	var journalHold journalGuardHold
	if errors.As(err, &journalHold) {
		return err
	}
	if requiresEditionHold(err) {
		failure = editionHoldReason(err, failure)
		if err = s.holdCurrentEditionCapacity(*j, j.observedBody, failure); err != nil {
			return err
		}
		return errEditionCapacityHeld
	}
	if err == nil {
		j.observedBody = saved
	}
	return err
}
