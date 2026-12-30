package flow

import (
	"context"
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// failedJobs selects the jobs that RetryFailed can use. The first condition
// avoids parsing each saved job. A record on capacity hold is not usable.
const failedJobs = ` FROM jobs WHERE instr(body, '"State":"failed"') > 0
	AND json_extract(CASE WHEN json_valid(body) THEN body END, '$.State') = 'failed'
	AND id NOT IN (SELECT job FROM edition_capacity_holds)`

// retryFailedLimit ends one press before the web server ends the request.
var retryFailedLimit = 2 * time.Minute

// RetriedJobs counts what RetryFailed did with the failed jobs.
type RetriedJobs struct {
	Queued, Review, Held, Refused int
	// Left counts the jobs that were not checked before the time limit.
	Left int
}

// FailedCount counts the failed jobs on all pages.
func (s *Store) FailedCount() (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.db.QueryRow("SELECT count(*)" + failedJobs).Scan(&n)
	return n, err
}

// RetryFailed runs Check and retry for each failed job. It saves each job
// alone, so an interruption leaves the other jobs failed and unchanged. A job
// that another action took in the meantime is left alone. A job with a changed
// source goes back to review through the normal scan of that file.
func (s *Store) RetryFailed(ctx context.Context) (done RetriedJobs, err error) {
	if err = s.StartupValidationError(); err != nil {
		return done, err
	}
	if !s.retryFailedMu.TryLock() {
		return done, errors.New("a retry of the failed tracks is already running; reload Jobs to see its result")
	}
	defer s.retryFailedMu.Unlock()
	ids, err := s.failedIDs()
	if err != nil {
		return done, err
	}
	defer func() {
		s.mu.Lock()
		s.jobsGeneration++
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, retryFailedLimit)
	defer cancel()
	for i, id := range ids {
		state, err := "", ctx.Err()
		if err == nil {
			state, err = s.retryFailedJob(ctx, id)
		}
		if ctx.Err() != nil && err != nil {
			done.Left = len(ids) - i
			return done, nil
		}
		if err != nil {
			return done, err
		}
		switch state {
		case "queued":
			done.Queued++
		case "review":
			done.Review++
		case "held":
			done.Held++
		case "failed":
			done.Refused++
		}
	}
	return done, nil
}

func (s *Store) failedIDs() (ids []int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query("SELECT id" + failedJobs + " ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// retryFailedJob returns the new state of the job, or no state when another
// action took it. An error is a failure of the database or the end of ctx.
func (s *Store) retryFailedJob(ctx context.Context, id int64) (string, error) {
	s.mu.Lock()
	j, err := s.get(id)
	s.mu.Unlock()
	if err != nil || j.State != "failed" {
		return "", err
	}
	// Read the source before the lock. The check under the lock reads it again
	// when the file changed since then.
	var refusal error
	early := context.Background()
	if j.Pending == nil {
		hash, info, err := scanHash(ctx, s.input, j.Source)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if errors.Is(err, fs.ErrNotExist) {
			refusal = errors.New("the source file is missing. Put it back, then retry")
		} else if err != nil {
			refusal = err
		} else if hash != j.SourceHash {
			refusal = s.reviewChangedSource(ctx, j.Source)
		} else {
			early = context.WithValue(early, earlyHashesKey{}, earlyHashes{s.input, map[string]earlyHash{j.Source: {hash, info}}})
			refusal = s.act(early, id, j.Revision, "retry")
		}
	} else {
		refusal = s.act(early, id, j.Revision, "retry")
	}
	if databaseError(refusal) != nil {
		return "", refusal
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now, err := s.get(id)
	if err != nil {
		return "", err
	}
	if refusal == nil || now.State != "failed" {
		return now.State, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if now.Revision != j.Revision {
		return "", nil
	}
	if message := "Not retried: " + s.withoutPrivate(refusal.Error()); now.Message != message {
		now.Message = message
		return now.State, s.save(&now)
	}
	return now.State, nil
}

// reviewChangedSource scans one changed source file now, as the next scan would.
func (s *Store) reviewChangedSource(ctx context.Context, source string) error {
	if !s.scanMu.TryLock() {
		return errors.New("the source file changed, and a scan is running. A scan returns the track to review")
	}
	defer s.scanMu.Unlock()
	_, err := s.scanFile(ctx, source, strings.ToLower(filepath.Ext(source)))
	return err
}

// failureAdvice says in plain words what is wrong and what a person can do.
func failureAdvice(err error) string {
	var exit *exec.ExitError
	switch text := err.Error(); {
	case errors.Is(err, errFLACDamaged):
		return "The source file is damaged or incomplete. Replace it; the next scan then returns the track to review."
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT), strings.Contains(text, "No space left on device"):
		return "The disk is full. Free some space, then select Check and retry."
	case errors.Is(err, fs.ErrPermission), strings.Contains(text, "Permission denied"):
		return "The app may not read or write a file. Correct the permissions, then select Check and retry."
	case errors.As(err, &exit):
		return "The audio tool could not process this file. Play the source file to its end. If it has a fault, replace it; the next scan then returns the track to review. If it is good, select Check and retry after the next update of the app."
	}
	return "The work stopped with a technical fault. Select Check and retry. If the same fault returns, read the details."
}
