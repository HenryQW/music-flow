package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os/exec"
	"path/filepath"
	"regexp"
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
	// Unusable counts the saved records that the app cannot read.
	Unusable int
	// Left counts the jobs that were not checked before the time limit.
	Left int
}

// ErrRetryRunning refuses a second press; the first one continues.
var ErrRetryRunning = errors.New("a retry of the failed tracks is already running. Refresh the tracks to see its result")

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
// source goes back to review through the normal scan of that file. The end of
// ctx or of the service stops it between two jobs.
func (s *Store) RetryFailed(ctx context.Context) (done RetriedJobs, err error) {
	if err = s.StartupValidationError(); err != nil {
		return done, err
	}
	if !s.retryFailedMu.TryLock() {
		return done, ErrRetryRunning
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
	s.mu.Lock()
	service := s.service
	s.mu.Unlock()
	if service != nil {
		defer context.AfterFunc(service, cancel)()
		if service.Err() != nil {
			cancel()
		}
	}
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
		case "unusable":
			done.Unusable++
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
	if err != nil && databaseError(err) == nil {
		log.Printf("retry of failed tracks: cannot use saved job %d: %v", id, err)
		return "unusable", nil
	}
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
			refusal = errors.New("the source file is missing. Put it back, then select Check and retry")
		} else if err != nil {
			refusal = fmt.Errorf("the app cannot read the source file (%w). Check the permissions and the storage, then select Check and retry", err)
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
	err := s.holdInvalidLidarrReports()
	if err == nil {
		_, err = s.scanFile(ctx, source, strings.ToLower(filepath.Ext(source)))
	}
	switch {
	case err == nil || databaseError(err) != nil:
		return err
	case errors.As(err, new(fileRefusal)):
		return fmt.Errorf("the source file changed, and the app cannot use the new file (%w). Replace it with a good audio file; the next scan then returns the track to review", err)
	case errors.Is(err, errScanHeld):
		return fmt.Errorf("the source file changed, but scans are on hold (%w). Open Scan recovery; a scan after it returns the track to review", err)
	}
	return fmt.Errorf("the source file changed, but the check of the new file did not finish (%w). The next scan checks it again", err)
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
	case errors.Is(err, syscall.EIO), strings.Contains(text, "Input/output error"):
		return "The storage reported a fault. Check the disk or the network share, then select Check and retry."
	case errors.As(err, &exit) && stoppedBySignal(exit):
		return "The system or the time limit stopped the audio tool. Check the free memory and the load, then select Check and retry."
	case errors.Is(err, errGoodSource):
		return "The source file is good, but the app could not write its copy. Check the free space and the storage, then select Check and retry."
	case errors.As(err, &exit) && pictureFault.MatchString(text) && !strings.Contains(text, "Error while decoding stream"):
		return "The audio tool stopped at the cover picture in this file, not at the audio. Save the cover again as JPEG or PNG in the source file, or remove it; the next scan then returns the track to review."
	case errors.As(err, &exit):
		return "The audio tool could not process this file. Play the source file to its end. If it has a fault, replace it; the next scan then returns the track to review. If it is good, check the free space and the storage, then select Check and retry."
	}
	return "The work stopped with a technical fault. Select Check and retry. If the same fault returns, read the details."
}

// pictureFault finds the messages of FFmpeg about embedded pictures.
var pictureFault = regexp.MustCompile(`(?i)attached picture|picture type|picture metadata|\[(mjpeg|png|webp|gif|bmp|tiff)( @|\])`)

func stoppedBySignal(exit *exec.ExitError) bool {
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled()
}
