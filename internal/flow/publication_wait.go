package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// publicationJournalBlock preserves the blanket guard while identifying the
// single row that prevented its completion.
type publicationJournalBlock struct{ id int64 }

func (e publicationJournalBlock) Error() string {
	return fmt.Sprintf("saved job %d has an interrupted publication journal", e.id)
}

// Only evidence conflicts become holds. Operational failures leave the saved
// worker row and any publication journal untouched for recovery.
func publicationGuardFailure(err error) error {
	var conflict publicationGuardConflict
	if errors.As(err, &conflict) {
		return safetyHold{err}
	}
	return jobSaveError{err}
}

type publicationRetryDeferred struct{}

func (publicationRetryDeferred) Error() string {
	return "publication deferred until the pending journal retry finishes"
}

type publicationAttempt struct {
	done        chan struct{}
	journalBody string              // exact bytes saved by this attempt, under Store.mu
	retryBody   string              // exact bytes committed when this attempt scheduled a retry
	next        *publicationAttempt // next attempt reserved from retryBody, under Store.mu
	succeeded   bool
}

func (s *Store) finishPublicationAttempt(id int64, attempt int, p *publicationAttempt, succeeded bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.processing[id]; ok && current.attempt == attempt && current.publication == p {
		delete(s.processing, id)
		s.jobsGeneration++
	}
	p.succeeded = succeeded
	close(p.done)
}

// Only bounded, unheld records can authorize waiting for another worker or
// deferring queued work. Filter them before SQLite returns the saved body.
const publicationWaitRecord = `SELECT j.body, j.source FROM jobs j
	WHERE j.id=? AND octet_length(j.body)<=?
	AND NOT EXISTS (SELECT 1 FROM edition_capacity_holds h WHERE h.job=j.id)`

// waitForPublication holds Store.mu on entry and return. Only a fresh,
// unjournaled worker may wait for the exact journal saved by a live attempt.
func (s *Store) waitForPublication(ctx context.Context, waiter *Job) error {
	if waiter.Pending != nil {
		return safetyHold{errors.New("a journaled worker cannot wait for publication")}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := s.checkOtherPublications(waiter.ID)
		if err == nil {
			return nil
		}
		var block publicationJournalBlock
		if !errors.As(err, &block) {
			return publicationGuardFailure(err)
		}
		// A changed or already-journaled waiter cannot safely enter a wait.
		var waiterRaw, waiterSource string
		if e := s.db.QueryRow(publicationWaitRecord, waiter.ID, MaxInitialRecordBytes).Scan(&waiterRaw, &waiterSource); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return safetyHold{err}
			}
			return jobSaveError{e}
		}
		if waiterRaw != waiter.observedBody || rejectRepeatedLayoutFields([]byte(waiterRaw), "ID", "Source", "Pending") != nil {
			return safetyHold{err}
		}
		current, e := decodeJob(waiter.ID, waiterRaw)
		if e != nil || current.State != "active" || current.Attempt != waiter.Attempt || current.Revision != waiter.Revision || current.Source != waiterSource || current.Pending != nil {
			return safetyHold{err}
		}
		activeWaiter, ok := s.processing[waiter.ID]
		if !ok || activeWaiter.attempt != waiter.Attempt || activeWaiter.publication == nil {
			return safetyHold{err}
		}
		p, ok := s.processing[block.id]
		if !ok || p.publication == nil || p.publication.journalBody == "" {
			return safetyHold{err}
		}
		live := p.publication
		var raw, source string
		if e := s.db.QueryRow(publicationWaitRecord, block.id, MaxInitialRecordBytes).Scan(&raw, &source); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return safetyHold{err}
			}
			return jobSaveError{e}
		}
		if raw != live.journalBody || !validJSONUnicode([]byte(raw)) {
			return safetyHold{err}
		}
		if rejectRepeatedLayoutFields([]byte(raw), "ID", "Source", "Pending") != nil {
			return safetyHold{err}
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &fields) != nil {
			return safetyHold{err}
		}
		for key := range fields {
			if strings.ContainsRune(key, 0) {
				return safetyHold{err}
			}
		}
		job, e := decodeJob(block.id, raw)
		if e != nil || job.Source != source || job.State != "active" || job.Attempt != p.attempt || job.Pending == nil {
			return safetyHold{err}
		}
		if diagnostic, e := checkRawPendingJournal(s.db, block.id, raw); e != nil {
			var read rawJournalReadError
			if errors.As(e, &read) {
				return jobSaveError{e}
			}
			return safetyHold{err}
		} else if diagnostic.ID != 0 {
			return safetyHold{err}
		}
		// The original guard remains unchanged: this second complete scan
		// checks every row including the waiter, excluding only the live row.
		if e := s.checkOtherPublications(block.id); e != nil {
			return publicationGuardFailure(e)
		}
		activeWaiter.name = "Waiting for publication"
		s.processing[waiter.ID] = activeWaiter
		s.mu.Unlock()
		var waitErr error
		select {
		case <-ctx.Done():
			waitErr = ctx.Err()
		case <-live.done:
		}
		s.mu.Lock()
		if current, ok := s.processing[waiter.ID]; ok && current.attempt == waiter.Attempt && current.publication == activeWaiter.publication {
			current.name = "Publication journal"
			s.processing[waiter.ID] = current
		}
		if waitErr != nil {
			return waitErr
		}
		if !live.succeeded {
		retryOutcome:
			// Follow only attempts reserved from the preceding committed retry.
			for live.next != nil {
				live = live.next
			}
			if live.succeeded {
				continue
			}
			if live.retryBody == "" {
				// A linked attempt may have committed but not yet recorded its
				// result. Wait for that exact attempt before deciding.
				if current, ok := s.processing[block.id]; ok && current.publication == live && live.journalBody != "" {
					waiting, ok := s.processing[waiter.ID]
					if !ok || waiting.attempt != waiter.Attempt || waiting.publication != activeWaiter.publication {
						return safetyHold{err}
					}
					waiting.name = "Waiting for retry completion"
					s.processing[waiter.ID] = waiting
					s.mu.Unlock()
					select {
					case <-ctx.Done():
						waitErr = ctx.Err()
					case <-live.done:
					}
					s.mu.Lock()
					if current, ok := s.processing[waiter.ID]; ok && current.attempt == waiter.Attempt && current.publication == activeWaiter.publication {
						current.name = "Publication journal"
						s.processing[waiter.ID] = current
					}
					if waitErr != nil {
						return waitErr
					}
					goto retryOutcome
				}
				return safetyHold{err}
			}
			var owner int64
			var retry bool
			var raw string
			e := s.update(func(tx *sql.Tx) error {
				if _, e := tx.Exec("DELETE FROM job_changes WHERE 0"); e != nil {
					return e
				}
				var e error
				owner, _, retry, e = s.retryJournalOwner(tx)
				if e == nil && retry && owner == block.id {
					e = tx.QueryRow("SELECT body FROM jobs WHERE id=?", owner).Scan(&raw)
				}
				return e
			})
			if e != nil {
				return jobSaveError{e}
			}
			if retry && owner == block.id && raw == live.retryBody {
				return publicationRetryDeferred{}
			}
			return safetyHold{err}
		}
		// Re-run the entire guard. The caller repeats filesystem preflight
		// outside the lock, then repeats the guard before saving its journal.
	}
}
