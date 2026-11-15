package flow

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// PublicationRetry is the last automatic retry scheduled for this operation.
// Count includes the queued retry. A new explicit operation clears the budget.
type PublicationRetry struct {
	Count int
	Due   time.Time
	Cause string
}

var publicationRetryWaits = [...]time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

func (j *Job) queue() {
	j.State, j.Retry = "queued", nil
}

// staleHandle accepts only a single wrapped ESTALE operating-system error.
// Joined errors are not unambiguously transient. Holds always need review.
func staleHandle(err error) bool {
	var hold safetyHold
	if errors.As(err, &hold) {
		return false
	}
	for err != nil {
		if cause, ok := err.(syscall.Errno); ok {
			return cause == syscall.ESTALE
		}
		err = errors.Unwrap(err)
	}
	return false
}

// retryPublication reports whether this was a transient failure, including an
// exhausted budget. The caller must save the result before any further run.
func (j *Job) retryPublication(err error, now time.Time) bool {
	if !staleHandle(err) {
		return false
	}
	if j.Retry == nil {
		j.Retry = &PublicationRetry{}
	}
	cause := err.Error()
	if len(cause) > 3000 {
		cause = strings.ToValidUTF8(cause[:3000], "") + " [truncated]"
	}
	j.Retry.Cause = cause
	if j.Retry.Count >= len(publicationRetryWaits) {
		j.State = "failed"
		j.Message = fmt.Sprintf("Automatic retry budget exhausted after %d retries. Check the local filesystem, then select Check and retry. Last cause: %s", j.Retry.Count, cause)
		return true
	}
	j.Retry.Due = now.UTC().Add(publicationRetryWaits[j.Retry.Count])
	j.Retry.Count++
	j.State = "queued"
	j.Message = fmt.Sprintf("Automatic retry %d of %d queued; not before %s. Cause: %s", j.Retry.Count, len(publicationRetryWaits), j.Retry.Due.Format(time.RFC3339Nano), cause)
	return true
}

// Shutdown can resume an interrupted command, not an unrelated permanent
// failure that happened while the context was cancelled. CommandContext kills
// a running child with SIGKILL; an already cancelled start returns ctx.Err().
func shutdownInterrupted(ctx context.Context, err error) bool {
	if ctx.Err() == nil {
		return false
	}
	if errors.Is(err, ctx.Err()) {
		return true
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status, ok := exit.Sys().(syscall.WaitStatus)
		return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
	}
	return false
}

// A failed journal save stops the worker. It is never a filesystem retry.
type jobSaveError struct{ error }

func (e jobSaveError) Unwrap() error { return e.error }
