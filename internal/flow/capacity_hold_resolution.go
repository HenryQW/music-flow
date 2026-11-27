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

func (s *Store) CapacityHoldReview(id int64) (CapacityHoldReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	review, _, err := readCapacityHold(s.db, id)
	return review, err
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
		return review, "", errors.New("this job has no capacity hold to release; reload Jobs")
	}
	if err != nil {
		return review, "", err
	}
	if !hash.Valid || checkHoldHash(hash.String) != nil || !cause.Valid || checkHoldCause(cause.String) != nil {
		return review, "", errors.New("the saved capacity hold is invalid; preserve the database for offline investigation")
	}
	if !raw.Valid || !source.Valid {
		return review, "", errors.New("the saved job or source path exceeds the safe review size; preserve the database for offline investigation")
	}
	if hash.String != editionBodyDigest(raw.String) {
		return review, "", errors.New("the saved job changed and no longer matches the hold; preserve the database for offline investigation")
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
		return false, errors.New("confirm that you reviewed the saved reason and want to release this hold")
	}
	note = strings.TrimSpace(note)
	if len(note) == 0 || len(note) > 800 || !utf8.ValidString(note) || strings.ContainsRune(note, 0) {
		return false, errors.New("enter a rationale of 1 to 800 bytes of valid text without null characters")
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
			return errors.New("the saved hold changed; review it again before confirming")
		}
		if _, busy := s.processing[id]; busy {
			return errors.New("this job is still processing; wait for it to stop and try again")
		}
		if _, err := readHeldJobState([]byte(raw)); err != nil {
			return err
		}
		if err := rejectRepeatedLayoutFields([]byte(raw), "ID", "Source", "SourceHash", "ApprovedSourceHash"); err != nil {
			return fmt.Errorf("the saved job has ambiguous identity or source evidence: %w", err)
		}
		j, err := decodeJob(id, raw)
		if err != nil {
			return fmt.Errorf("the saved job still cannot be read safely: %w", err)
		}
		if j.Source == "" || j.Source != review.Source {
			return errors.New("the saved source path does not match the job; preserve the database for offline investigation")
		}
		if j.Pending != nil {
			if !slices.Equal(j.Owned, j.Pending.Old) {
				return errors.New("the saved journal does not match the owned file set; keep the hold for offline recovery")
			}
			if err := unusedJournal(s.output, *j.Pending); err != nil {
				return fmt.Errorf("the saved journal still needs review: %w", err)
			}
		} else if j.State == "published" || j.State == "skipped" || j.State == "active" || j.State == "queued" {
			if err := checkOwned(s.output, j.Owned); err != nil {
				return fmt.Errorf("the saved output still needs attention: %w", err)
			}
		}
		if j.Pending != nil || j.State == "active" || j.State == "queued" {
			approval := j
			if err := approval.requireSourceApproval(); err == nil {
				if err := checkHash(s.input, j.Source, j.ApprovedSourceHash, "approved source changed or is missing"); err != nil {
					return err
				}
				if err := checkClassicalPublicationFrom(tx, j); err != nil {
					return err
				}
				if err := j.Approved.checkLyricContent(); err != nil {
					return err
				}
			} else if j.Pending != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM edition_capacity_holds WHERE job=?", id); err != nil {
			return err
		}

		// A trial save runs the existing wire, journal and capacity checks.
		// Roll back its entire effect, including revision and History changes.
		if _, err := tx.Exec("SAVEPOINT capacity_hold_trial"); err != nil {
			return err
		}
		trial := j
		switch j.State {
		case "active":
			trial.State = "queued"
			trial.Message = "Recovered after interruption; saved approval is unchanged."
		case "queued":
			if trial.requireSourceApproval() == nil {
				trial.State = "active"
				trial.Attempt++
				trial.Message = "Preparing and validating a private listening copy."
			}
		case "skipped":
			if trial.Pending == nil && trial.SkippedSourceHash == "" {
				trial.SkippedSourceHash = trial.SourceHash
			}
		}
		if err := saveJobs(tx, &trial); err != nil {
			return fmt.Errorf("the job still cannot be saved safely: %w", editionHoldReason(err, nil))
		}
		var trialSize int
		if err := tx.QueryRow("SELECT octet_length(body) FROM jobs WHERE id=?", id).Scan(&trialSize); err != nil {
			return err
		}
		if trialSize > MaxInitialRecordBytes {
			return editionHoldReason(ErrEditionRecipientCapacity, nil)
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
