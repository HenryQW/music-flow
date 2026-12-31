package flow

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// CapacityHoldReview identifies the exact hold shown to the administrator.
type CapacityHoldReview struct {
	Source, Cause, Digest, Token string
}

// CapacityHoldRefusal provides a path-free reason for the response and keeps
// the detailed cause for the server log.
type CapacityHoldRefusal struct {
	Reason string
	// Final means that the saved bytes cause the refusal, so no retry can
	// succeed.
	Final bool
	cause error
}

func (e CapacityHoldRefusal) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Reason, e.cause)
	}
	return e.Reason
}

func (e CapacityHoldRefusal) Unwrap() error { return e.cause }

func (s *Store) CapacityHoldReview(id int64) (CapacityHoldReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reviewCapacityHold(s.db, id)
}

func reviewCapacityHold(q holdQuery, id int64) (CapacityHoldReview, error) {
	review, raw, err := readCapacityHold(q, id)
	if err == nil {
		_, err = readHeldJob(q, id, review.Source, raw)
	}
	return review, err
}

// readHeldJob depends only on the saved row, which a hold never changes.
func readHeldJob(q holdQuery, id int64, source, raw string) (Job, error) {
	if _, err := readHeldJobState([]byte(raw)); err != nil {
		return Job{}, CapacityHoldRefusal{Reason: "the saved job state is uncertain", Final: true, cause: err}
	}
	if err := rejectRepeatedLayoutFields([]byte(raw), "ID", "Source", "SourceHash", "ApprovedSourceHash"); err != nil {
		return Job{}, CapacityHoldRefusal{Reason: "the saved job has ambiguous identity or source evidence", Final: true, cause: err}
	}
	j, unusable, err := readQueueRecord(q, id, source, raw)
	if err != nil {
		return Job{}, CapacityHoldRefusal{Reason: "the saved job could not be read; try again", cause: err}
	}
	if unusable != nil {
		reason := "the saved job cannot be used safely"
		if errors.Is(unusable, errUnsupportedPendingJournal) || errors.Is(unusable, errAmbiguousJournal) {
			reason = "the saved journal still needs review"
		}
		return Job{}, CapacityHoldRefusal{Reason: reason, Final: true, cause: unusable}
	}
	if j.Source == "" {
		return Job{}, CapacityHoldRefusal{Reason: "the saved job has no source path", Final: true}
	}
	if j.Pending != nil {
		if !slices.Equal(j.Owned, j.Pending.Old) {
			return Job{}, CapacityHoldRefusal{Reason: "the saved journal does not match the owned file set", Final: true}
		}
		approval := j
		if err := approval.requireSourceApproval(); err != nil {
			return Job{}, CapacityHoldRefusal{Reason: "the saved journal has no matching source approval", Final: true, cause: err}
		}
	}
	return j, nil
}

func readCapacityHold(q holdQuery, id int64) (CapacityHoldReview, string, error) {
	var review CapacityHoldReview
	var raw, source, hash, cause sql.NullString
	var lastEvent int64
	err := q.QueryRow(`SELECT CASE WHEN octet_length(j.body) <= ? THEN j.body END,
		CASE WHEN octet_length(j.source) <= ? THEN j.source END,
		CASE WHEN octet_length(h.body_hash) <= 64 THEN h.body_hash END,
		CASE WHEN octet_length(h.cause) <= 3012 THEN h.cause END,
		COALESCE((SELECT max(id) FROM history WHERE job=j.id), 0)
		FROM edition_capacity_holds h JOIN jobs j ON j.id=h.job WHERE j.id=?`,
		MaxInitialRecordBytes, MaxInitialRecordBytes, id).Scan(&raw, &source, &hash, &cause, &lastEvent)
	if errors.Is(err, sql.ErrNoRows) {
		return review, "", CapacityHoldRefusal{Reason: "this job has no capacity hold to release; reload Songs"}
	}
	if err != nil {
		return review, "", err
	}
	if !hash.Valid || checkHoldHash(hash.String) != nil || !cause.Valid || checkHoldCause(cause.String) != nil {
		return review, "", CapacityHoldRefusal{Reason: "the saved capacity hold is invalid", Final: true}
	}
	if !raw.Valid || !source.Valid {
		return review, "", CapacityHoldRefusal{Reason: "the saved job or source path exceeds the safe review size", Final: true}
	}
	if hash.String != editionBodyDigest(raw.String) {
		return review, "", CapacityHoldRefusal{Reason: "the saved job changed and no longer matches the hold", Final: true}
	}
	// A new History event invalidates an old form even if a later hold has
	// the same bytes and cause. Also bind the separately stored source path.
	token := editionBodyDigest(fmt.Sprintf("%d:%d:%s:%q:%s", id, lastEvent, hash.String, source.String, cause.String))
	return CapacityHoldReview{Source: source.String, Cause: cause.String, Digest: hash.String, Token: token}, raw.String, nil
}

// ReleaseCapacityHold keeps the exact job in place. Interrupted active jobs
// resume through startup recovery. The returned flag tells the operator this.
func (s *Store) ReleaseCapacityHold(id int64, token, note string, consent bool) (restart bool, err error) {
	if !consent {
		return false, CapacityHoldRefusal{Reason: "confirm that you reviewed the saved reason and want to release this hold"}
	}
	note = strings.TrimSpace(note)
	if len(note) == 0 || len(note) > 800 || !utf8.ValidString(note) || strings.ContainsRune(note, 0) {
		return false, CapacityHoldRefusal{Reason: "enter a rationale of 1 to 800 bytes of valid text without null characters"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
			return err
		}
		review, raw, err := readCapacityHold(tx, id)
		if err != nil {
			return err
		}
		if review.Token != token {
			return CapacityHoldRefusal{Reason: "the saved hold changed; review it again before confirming"}
		}
		if _, busy := s.processing[id]; busy {
			return CapacityHoldRefusal{Reason: "this job is still processing; wait for it to stop and try again"}
		}
		j, err := readHeldJob(tx, id, review.Source, raw)
		if err != nil {
			return err
		}
		if j.Pending != nil {
			if err := unusedJournal(s.output, *j.Pending); err != nil {
				return CapacityHoldRefusal{Reason: "the saved journal still needs review", cause: err}
			}
		} else if j.State == "published" || j.State == "skipped" || j.State == "active" || j.State == "queued" {
			if err := checkOwned(s.output, j.Owned); err != nil {
				return CapacityHoldRefusal{Reason: "the saved output still needs attention", cause: err}
			}
		}
		if j.Pending != nil || j.State == "active" || j.State == "queued" {
			approval := j
			if err := approval.requireSourceApproval(); err == nil {
				if err := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved source changed or is missing"); err != nil {
					return CapacityHoldRefusal{Reason: "the live source could not be verified against its approval", cause: err}
				}
				if err := checkClassicalPublicationFrom(tx, j); err != nil {
					return CapacityHoldRefusal{Reason: "the saved classical approval still needs attention", cause: err}
				}
				if err := j.Approved.checkLyricContent(); err != nil {
					return CapacityHoldRefusal{Reason: "the saved lyric approval still needs attention", cause: err}
				}
			}
		}
		if _, err := tx.Exec("DELETE FROM edition_capacity_holds WHERE job=?", id); err != nil {
			return err
		}

		// Trial saves run the existing wire, journal and capacity checks.
		// Roll back their entire effect, including revision and History changes.
		if _, err := tx.Exec("SAVEPOINT capacity_hold_trial"); err != nil {
			return err
		}
		trial := j
		saveTrial := func() error {
			const sizeReason = "the saved job or its next update exceeds the safe stored-size limit"
			if err := saveJobs(tx, &trial); err != nil {
				if errors.Is(err, ErrEditionRecipientCapacity) || errors.Is(err, errSearchVariantCapacity) {
					return CapacityHoldRefusal{Reason: sizeReason, cause: err}
				}
				return CapacityHoldRefusal{Reason: "the job still cannot be saved safely", cause: err}
			}
			var trialSize int
			if err := tx.QueryRow("SELECT octet_length(body) FROM jobs WHERE id=?", id).Scan(&trialSize); err != nil {
				return err
			}
			if trialSize > MaxInitialRecordBytes {
				return CapacityHoldRefusal{Reason: sizeReason}
			}
			return nil
		}
		switch trial.State {
		case "active":
			trial.State = "queued"
			trial.Message = "Recovered after interruption; saved approval is unchanged."
			if err := saveTrial(); err != nil {
				return err
			}
			fallthrough
		case "queued":
			trial.prepareReservation()
		case "skipped":
			if trial.Pending == nil && trial.SkippedSourceHash == "" {
				trial.SkippedSourceHash = trial.SourceHash
			}
		}
		if err := saveTrial(); err != nil {
			return err
		}
		if _, err := tx.Exec("ROLLBACK TO capacity_hold_trial"); err != nil {
			return err
		}
		if _, err := tx.Exec("RELEASE capacity_hold_trial"); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT OR IGNORE INTO job_changes(id) VALUES(?)", id); err != nil {
			return err
		}
		// The full diagnostic and rationale fit within the History text limit.
		j.decision = fmt.Sprintf("Capacity hold released by administrator.\nSaved job digest: %s\nReview reference: %s\nSaved cause: %s\nRationale: %s", review.Digest, review.Token, review.Cause, note)
		restart = j.State == "active"
		return record(tx, &j)
	})
	if err == nil {
		s.jobsGeneration++
	}
	return err == nil && restart, err
}
