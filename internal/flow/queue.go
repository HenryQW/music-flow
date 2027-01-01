package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"time"
)

func decodeJob(id int64, raw string) (Job, error) {
	var j Job
	if e := unmarshalJob([]byte(raw), &j); e != nil {
		return j, e
	}
	if j.ID != id {
		return j, fmt.Errorf("stored job identifier %d does not match row key %d", j.ID, id)
	}
	return j, nil
}

// listedRecord decodes a record for a page. A record that names another file is as
// bad as one that does not decode: the worker holds it, and each approval refuses it.
func listedRecord(id int64, source, raw string) (Job, error) {
	j, err := decodeJob(id, raw)
	if err == nil && j.Source != source {
		err = fmt.Errorf("the record names another file than its row: %w", errJobMembership)
	}
	return j, err
}

func incompatiblePublishedGenreType(err error) bool {
	var typeErr *json.UnmarshalTypeError
	if !errors.As(err, &typeErr) {
		return false
	}
	fields := strings.Split(typeErr.Field, ".")
	root := fields[0]
	return strings.EqualFold(root, "PublishedChineseGenrePreview") || strings.EqualFold(root, "PublishedChineseGenreRequest") || strings.EqualFold(root, "PublishedChineseGenreHistory") ||
		len(fields) >= 3 && strings.EqualFold(root, "LinkPrior") && strings.EqualFold(fields[1], "Review") && strings.EqualFold(fields[2], "PublishedChineseGenreHistory")
}

// queuedJob keeps what selection needs, so that waiting work is not decoded again.
type queuedJob struct {
	due       time.Time
	journal   bool // an interrupted publication to finish
	publishes bool // processing would start a new publication
}

func queueEntry(j Job) queuedJob {
	return queuedJob{due: queueDeadline(j), journal: j.Pending != nil, publishes: j.Pending == nil && j.requireSourceApproval() == nil}
}

func queueDeadline(j Job) time.Time {
	if j.Retry != nil {
		return j.Retry.Due
	}
	return time.Time{}
}

// checkProfileDiagnosticKeys rejects unsafe names at any depth. Duplicate
// fields and nesting are checked before decoding this diagnostic value.
func checkProfileDiagnosticKeys(raw []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	var visit func(any) error
	visit = func(value any) error {
		switch value := value.(type) {
		case map[string]any:
			for key, child := range value {
				if strings.ContainsRune(key, 0) {
					return errUnsafeJSONKey
				}
				if err := visit(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range value {
				if err := visit(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return visit(value)
}

// diagnoseNonIntegerProfile validates the whole record with only its
// unrepresentable profile masked in memory. The diagnostic is never saved.
func diagnoseNonIntegerProfile(id int64, raw string, cause error) (Job, error) {
	if id <= 0 {
		return Job{}, errors.New("cannot safely identify job with damaged saved output profile")
	}
	if len(raw) > MaxInitialRecordBytes || !json.Valid([]byte(raw)) || !validJSONUnicode([]byte(raw)) {
		return Job{}, cause
	}
	var typeErr *json.UnmarshalTypeError
	var typed Job
	if err := json.Unmarshal([]byte(raw), &typed); !errors.As(err, &typeErr) || !strings.EqualFold(typeErr.Field, "Profile") {
		return Job{}, cause
	}
	if err := checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0); err != nil {
		return Job{}, err
	}
	if err := checkProfileDiagnosticKeys([]byte(raw)); err != nil {
		return Job{}, err
	}
	masked, changed, err := maskInvalidImportedDecisions([]byte(raw), [][]string{{"Profile"}}, func(value []byte) bool {
		var profile int
		return json.Unmarshal(value, &profile) != nil
	})
	if err != nil {
		return Job{}, err
	}
	if !changed {
		return Job{}, cause
	}
	j, err := decodeJob(id, string(masked))
	if err != nil {
		return Job{}, err
	}
	return j, nil
}

// readHeldJobState accepts only an unambiguous, supported saved state.
func readHeldJobState(raw []byte) (string, error) {
	bad := errors.New("cannot safely read held job state")
	if !validJSONUnicode(raw) || rejectRepeatedLayoutFields(raw, "State") != nil {
		return "", bad
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", bad
	}
	for key := range fields {
		if strings.EqualFold(key, "State") && key != "State" {
			return "", bad
		}
	}
	var state string
	if value, ok := fields["State"]; !ok || json.Unmarshal(value, &state) != nil {
		return "", bad
	}
	switch state {
	case "queued", "active", "review", "held", "published", "failed", "skipped", "replaced":
		return state, nil
	default:
		return "", bad
	}
}

// readHeldProfileDiagnostic is only for read-only independence checks. It
// validates the original row and its membership and journal before decoding a
// diagnostic Job. The diagnostic must never be saved.
func readHeldProfileDiagnostic(id int64, source, raw string, hold, cause sql.NullString, original error) (Job, error) {
	if !hold.Valid || !cause.Valid || checkHoldHash(hold.String) != nil || checkHoldCause(cause.String) != nil || hold.String != editionBodyDigest(raw) || id <= 0 || len(raw) > MaxInitialRecordBytes || !json.Valid([]byte(raw)) || !validJSONUnicode([]byte(raw)) {
		return Job{}, original
	}
	if err := checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0); err != nil {
		return Job{}, err
	}
	if err := checkProfileDiagnosticKeys([]byte(raw)); err != nil {
		return Job{}, err
	}
	var identity struct {
		ID     int64
		Source string
	}
	if err := json.Unmarshal([]byte(raw), &identity); err != nil || identity.ID != id || source == "" || identity.Source != source {
		return Job{}, errors.New("held job identifier or source does not match its row")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return Job{}, err
	}
	if _, err := readHeldJobState([]byte(raw)); err != nil {
		return Job{}, err
	}
	for key, value := range fields {
		switch {
		case strings.EqualFold(key, "Release"):
			var membership Membership
			if checkEditionRawEvidence(value, reflect.TypeOf(Membership{}), 0) != nil || readSavedMediumFormat(value, []string{"ID", "Note", "At"}, "", &membership) != nil || membership.ID < 1 || strings.TrimSpace(membership.Note) == "" || membership.At.IsZero() {
				return Job{}, errors.New("cannot safely read held release membership")
			}
		case strings.EqualFold(key, "Pending"):
			if !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				if _, err := journalDirectory(string(value)); err != nil {
					return Job{}, fmt.Errorf("cannot safely read held journal: %w", err)
				}
			}
		}
	}
	return diagnoseNonIntegerProfile(id, raw, original)
}

// readQueue takes the writer lock before reading. A later read-to-write
// upgrade can fail with a stale snapshot despite the database busy timeout.
// Decode complete records, including nonqueued jobs; SQL field extraction
// does not have Go's duplicate-key and case-insensitive decoding rules.
// Held records are skipped here; the publication guard checks them itself.
func readQueue(tx *sql.Tx, query string, queued map[int64]queuedJob) error {
	if _, e := tx.Exec("DELETE FROM job_changes WHERE 0"); e != nil {
		return e
	}
	rows, e := tx.Query(query)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var source, raw, hold sql.NullString
		if e = rows.Scan(&id, &source, &raw, &hold); e != nil {
			return e
		}
		delete(queued, id)
		if !raw.Valid || hold.Valid { // A deleted row, the old key of a key change, or a held record.
			continue
		}
		j, unusable, e := readQueueRecord(tx, id, source.String, raw.String)
		if e != nil {
			return e
		}
		if unusable != nil {
			if j.ID == id {
				e = holdEditionCapacity(tx, j, raw.String, unusable)
			} else { // Without a readable record there is nothing true to add to History.
				_, e = saveEditionCapacityHold(tx, id, raw.String, unusable)
			}
			if e != nil {
				return e
			}
			continue
		}
		if j.State == "queued" {
			queued[id] = queueEntry(j)
		}
	}
	return rows.Err()
}

// readQueueRecord reports a bad record as unusable and a failed read as e.
// The review of a hold uses it too: a release never makes the record usable.
func readQueueRecord(tx holdQuery, id int64, source, raw string) (j Job, unusable, e error) {
	if _, e = checkRawPendingJournal(tx, id, raw); e != nil {
		var read rawJournalReadError
		if errors.As(e, &read) {
			return Job{}, nil, e
		}
		return Job{}, e, nil
	}
	if j, e = decodeJob(id, raw); e != nil {
		return Job{}, fmt.Errorf("cannot decode saved edition, search or recording evidence, or another field in the same job; actions that need all saved jobs may also be unavailable: %w", e), nil
	}
	if j.Source != source {
		return Job{}, errors.New("the saved source path does not match the row of the job"), nil
	}
	if e = checkSavedProfile([]byte(raw), j); e != nil {
		return j, e, nil
	}
	if e = guardDuplicateJournal(tx, &j); errors.Is(e, errAmbiguousJournal) || errors.Is(e, errAmbiguousClassical) || errors.Is(e, errUnsafeJSONKey) {
		return j, editionHoldReason(e, nil), nil
	}
	return j, nil, e
}

// initializeQueue validates all rows. Recovery saves leave new marks for the first worker poll.
func (s *Store) initializeQueue() error {
	queued := make(map[int64]queuedJob)
	e := s.update(func(tx *sql.Tx) error {
		if e := readQueue(tx, "SELECT j.id, j.source, j.body, h.body_hash FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id ORDER BY j.id DESC", queued); e != nil {
			return e
		}
		_, e := tx.Exec("DELETE FROM job_changes")
		return e
	})
	if e == nil {
		s.queued = queued
	}
	return e
}

// retryJournalOwner grants queue priority only to one unambiguous, saved
// automatic retry. The normal publication guards remain authoritative.
func (s *Store) retryJournalOwner(tx *sql.Tx) (int64, time.Time, bool, error) {
	err := s.checkOtherPublicationsIn(tx, 0)
	var block publicationJournalBlock
	if err == nil {
		return 0, time.Time{}, false, nil
	}
	if !errors.As(err, &block) {
		var conflict publicationGuardConflict
		if errors.As(err, &conflict) {
			return 0, time.Time{}, false, nil
		}
		return 0, time.Time{}, false, err
	}
	var raw, source string
	if err = tx.QueryRow(publicationWaitRecord, block.id, MaxInitialRecordBytes).Scan(&raw, &source); errors.Is(err, sql.ErrNoRows) {
		return 0, time.Time{}, false, nil
	} else if err != nil {
		return 0, time.Time{}, false, err
	}
	if !validJSONUnicode([]byte(raw)) ||
		checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0) != nil ||
		checkProfileDiagnosticKeys([]byte(raw)) != nil {
		return 0, time.Time{}, false, nil
	}
	j, err := decodeJob(block.id, raw)
	if err != nil || source == "" || j.Source != source || j.Pending == nil || j.Retry == nil ||
		j.Retry.Count < 1 || j.Retry.Count > len(publicationRetryWaits) || j.Retry.Due.IsZero() || j.Retry.Cause == "" ||
		j.Retry.Due.After(time.Now().Add(publicationRetryWaits[len(publicationRetryWaits)-1])) ||
		(j.State != "queued" && j.State != "active") || checkSavedProfile([]byte(raw), j) != nil || j.requireSourceApproval() != nil {
		return 0, time.Time{}, false, nil
	}
	if diagnostic, err := checkRawPendingJournal(tx, j.ID, raw); err != nil {
		var read rawJournalReadError
		if errors.As(err, &read) {
			return 0, time.Time{}, false, err
		}
		return 0, time.Time{}, false, nil
	} else if diagnostic.ID != 0 {
		return 0, time.Time{}, false, nil
	}
	// An active retry is authoritative only while this store owns its exact
	// reserved bytes. A stale active row follows the existing recovery path.
	if j.State == "active" {
		p, ok := s.processing[j.ID]
		if !ok || p.attempt != j.Attempt || p.publication == nil || p.publication.journalBody != raw {
			return 0, time.Time{}, false, nil
		}
	}
	if admitJournal(j.Owned, *j.Pending) != nil {
		return 0, time.Time{}, false, nil
	}
	if err = s.checkOtherPublicationsIn(tx, j.ID); err != nil {
		var conflict publicationGuardConflict
		if errors.As(err, &conflict) {
			return 0, time.Time{}, false, nil
		}
		return 0, time.Time{}, false, err
	}
	return j.ID, j.Retry.Due, true, nil
}

// publicationConflict returns the saved evidence that prevents a new
// publication, except the journal of a publication that is running now.
func (s *Store) publicationConflict(q publicationQuery) (*publicationGuardConflict, error) {
	err := s.checkOtherPublicationsIn(q, 0)
	var block publicationJournalBlock
	if errors.As(err, &block) {
		if p := s.processing[block.id].publication; p != nil && p.journalBody != "" {
			err = s.checkOtherPublicationsIn(q, block.id)
		}
	}
	var conflict publicationGuardConflict
	if errors.As(err, &conflict) {
		return &conflict, nil
	}
	return nil, err
}

// PublicationBlock names the job whose saved evidence keeps approved work queued.
type PublicationBlock struct {
	JobID  int64
	Reason string
	// Final means that no action in the service can end the block.
	Final bool
}

func (s *Store) PublicationBlock() (*PublicationBlock, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	conflict, err := s.publicationConflict(s.db)
	if conflict == nil {
		return nil, err
	}
	var refusal CapacityHoldRefusal
	_, err = reviewCapacityHold(s.db, conflict.id)
	return &PublicationBlock{JobID: conflict.id, Reason: conflict.Error(), Final: errors.As(err, &refusal) && refusal.Final}, nil
}

func (j *Job) prepareReservation() {
	if j.requireSourceApproval() == nil {
		j.Attempt++
		j.State = "active"
		j.Message = "Preparing and validating a private listening copy."
	}
}

// reserveJob runs under Store.mu. Jobs remain authoritative; the projection
// contains only queued keys and deadlines. All marked rows must validate
// before selection, acknowledgement or reservation. No tentative projection
// becomes visible until the reservation and History commit together.
func (s *Store) reserveJob() (*Job, error) {
	queued := maps.Clone(s.queued)
	var job *Job
	var held bool
	e := s.update(func(tx *sql.Tx) error {
		if e := readQueue(tx, `SELECT c.id, j.source, j.body, h.body_hash FROM job_changes c
			LEFT JOIN jobs j ON j.id=c.id LEFT JOIN edition_capacity_holds h ON h.job=c.id ORDER BY c.id DESC`, queued); e != nil {
			return e
		}
		// Take the cutoff after validation. The smallest due row key wins,
		// not the earliest deadline; keep exact time.Time comparisons.
		now := time.Now()
		var owner int64
		var due time.Time
		var deferQueue, ready bool
		var conflict *publicationGuardConflict
		for id, waiting := range queued {
			if _, busy := s.processing[id]; !busy && !now.Before(waiting.due) {
				ready = true
				break
			}
		}
		if ready {
			var err error
			owner, due, deferQueue, err = s.retryJournalOwner(tx)
			if err != nil {
				return err
			}
			if conflict, err = s.publicationConflict(tx); err != nil {
				return err
			}
		}
		for {
			var id int64
			found := false
			if deferQueue {
				if _, queuedOwner := queued[owner]; queuedOwner && !now.Before(due) {
					_, busy := s.processing[owner]
					id, found = owner, !busy
				}
			} else {
				// Jobs with a journal go first. New publications stay queued while
				// publicationConflict reports evidence; other work continues.
				for key, waiting := range queued {
					if _, busy := s.processing[key]; busy || now.Before(waiting.due) || waiting.publishes && conflict != nil {
						continue
					}
					first := queued[id]
					if !found || waiting.journal && !first.journal || waiting.journal == first.journal && key < id {
						id, found = key, true
					}
				}
			}
			if !found {
				break
			}
			var raw string
			if e := tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); e != nil {
				return e
			}
			j, e := decodeJob(id, raw)
			if e != nil {
				return e
			}
			if e = checkSavedProfile([]byte(raw), j); e != nil {
				return e
			}
			original := j
			if j.State != "queued" || now.Before(queueDeadline(j)) {
				return errors.New("stored job is no longer eligible for its queued reservation")
			}
			j.prepareReservation()
			job = &j
			job.reservedFrom = raw
			if e = saveJobs(tx, job); e != nil {
				if !requiresEditionHold(e) {
					return e
				}
				failure := editionHoldReason(e, nil)
				if e = holdEditionCapacity(tx, original, raw, failure); e != nil {
					return e
				}
				held = true
				delete(queued, id)
				job = nil
				continue
			}
			if j.State == "active" {
				if e = tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&job.observedBody); e != nil {
					return e
				}
			}
			delete(queued, id)
			if j.State == "queued" {
				queued[id] = queueEntry(j)
			}
			break
		}
		// The writer lock excludes other writes. Include our own reservation
		// in the projection before acknowledging its new trigger mark. A
		// row-wise delete avoids rewriting an empty table on idle polls.
		_, e := tx.Exec("DELETE FROM job_changes WHERE id IS NOT NULL")
		return e
	})
	if e == nil {
		s.queued = queued
		if held {
			s.jobsGeneration++
		}
	}
	return job, e
}
