package flow

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"
)

// Observe the actual descriptor, as sourceCopyContext does, but only in the
// named integrity stage. Earlier copy reads cannot trigger cancellation.
type integrityReadContext struct {
	context.Context
	t          *testing.T
	s          *Store
	id         int64
	stage      string
	target     string
	cancel     context.CancelFunc
	boundaries int
	offset     int64
}

func (c *integrityReadContext) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		c.t.Fatal(err)
	}
	for _, entry := range entries {
		p, _ := os.Readlink("/proc/self/fd/" + entry.Name())
		if p != c.target || processingStages(c.t, c.s)[c.id] != c.stage {
			continue
		}
		fd, err := strconv.Atoi(entry.Name())
		if err != nil {
			c.t.Fatal(err)
		}
		offset, err := unix.Seek(fd, 0, io.SeekCurrent)
		if err != nil {
			c.t.Fatal(err)
		}
		c.boundaries++
		if c.boundaries == 1 {
			if offset != 0 {
				c.t.Fatal("missed first actual hash read", offset)
			}
			return nil
		}
		info, err := os.Stat(c.target)
		if err != nil {
			c.t.Fatal(err)
		}
		if offset <= 0 || offset >= info.Size() {
			c.t.Fatal("hash cancellation did not follow a real partial read", offset, err)
		}
		c.offset = offset
		c.cancel()
		return c.Context.Err()
	}
	return nil
}

func TestProcessingIntegrityShutdown(t *testing.T) {
	for _, stage := range []string{"Ownership check", "Source recheck"} {
		t.Run(stage, func(t *testing.T) {
			s, reopen, before := sourceCopyReplacement(t)
			defer func() { s.Close() }()
			files := recoveryFiles(t, s)
			history := jobHistory(t, s, before.ID)
			target := filepath.Join(s.InputPath, before.Source)
			if stage == "Ownership check" {
				target = filepath.Join(s.OutputPath, before.Owned[0].Path)
			}
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &integrityReadContext{Context: base, t: t, s: s, id: before.ID, stage: stage, target: target, cancel: cancel}
			if ctx.Err() != nil || ctx.boundaries != 0 {
				t.Fatal("context was not live before work")
			}
			if ran, err := s.ProcessOne(ctx); !ran || err != nil {
				t.Fatal("interrupted result was not saved", ran, err)
			}
			if ctx.boundaries != 2 || ctx.offset <= 0 || base.Err() != context.Canceled {
				t.Fatalf("worker ignored %s hash context: boundaries=%d offset=%d cancelled=%v", stage, ctx.boundaries, ctx.offset, base.Err())
			}
			got := mustJob(t, s)
			want := before
			want.State = "queued"
			want.Message = "Interrupted during shutdown. Saved approval will resume after restart."
			want.Attempt++
			want.Revision += 2
			if !reflect.DeepEqual(got, want) || len(s.processing) != 0 {
				t.Fatal("shutdown changed approval, identity, ownership, profile, retry budget or journal", got.State, got.Message)
			}
			events := jobHistory(t, s, got.ID)
			if len(events) != len(history)+2 || !reflect.DeepEqual(events[:len(history)], history) || events[len(history)].State != "active" || events[len(history)+1].State != "queued" || events[len(history)+1].Message != want.Message {
				t.Fatal("unexpected History or journal save")
			}
			after := recoveryFiles(t, s)
			for path, original := range files {
				if after[path] != original {
					t.Fatal("source or published bytes, mode or modification time changed", path)
				}
				delete(after, path)
			}
			if stage == "Ownership check" && len(after) != 0 {
				t.Fatal("ownership interruption started preparation")
			}
			if stage == "Source recheck" {
				if len(after) != 2 {
					t.Fatal("source recheck did not retain exactly its prepared private files", len(after))
				}
				for path, f := range after {
					if filepath.Dir(filepath.Dir(path)) != filepath.Join(s.OutputPath, ".staging") || filepath.Base(path) != "source.flac" && filepath.Base(path) != "audio.m4a" {
						t.Fatal("interruption progressed into journal staging or publication", path)
					}
					if filepath.Base(path) == "source.flac" && f.Bytes != files[target].Bytes {
						t.Fatal("retained source copy differs from actual source")
					}
				}
			}
			snapshot := recoveryFiles(t, s)
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(mustJob(t, s), want) || !reflect.DeepEqual(jobHistory(t, s, got.ID), events) || !reflect.DeepEqual(recoveryFiles(t, s), snapshot) {
				t.Fatal("restart changed queued state, approval, History or retained files")
			}
			finished := runJob(t, s)
			want.State = "published"
			want.Message = "Validated independent copy published with the approved metadata."
			want.Attempt++
			want.Revision += 3
			if !reflect.DeepEqual(finished, want) {
				t.Fatal("fresh attempt changed approved state or retry budget", finished.State, finished.Message)
			}
			resumed := recoveryFiles(t, s)
			for path, f := range after {
				if resumed[path] != f {
					t.Fatal("fresh attempt discarded interrupted private evidence", path)
				}
			}
			if resumed[filepath.Join(s.InputPath, before.Source)] != files[filepath.Join(s.InputPath, before.Source)] {
				t.Fatal("fresh attempt changed source")
			}
			t.Logf("cancelled %s after an actual %d-byte hash read; restart and validated resume passed", stage, ctx.offset)
		})
	}
}

// The audio tools use only the private copy. Change the real input when
// their context is attached, after copying but before the source recheck.
type preparationActionContext struct {
	context.Context
	t      *testing.T
	s      *Store
	id     int64
	once   sync.Once
	fired  atomic.Bool
	action func()
}

func (c *preparationActionContext) Done() <-chan struct{} {
	if !c.fired.Load() && processingStages(c.t, c.s)[c.id] == "Audio preparation" {
		c.once.Do(func() {
			c.action()
			c.fired.Store(true)
		})
	}
	return c.Context.Done()
}

func integrityFault(t *testing.T, path, fault string) {
	t.Helper()
	var err error
	switch fault {
	case "missing":
		err = os.Remove(path)
	case "permission":
		err = os.Chmod(path, 0000)
	case "changed":
		var f *os.File
		f, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err == nil {
			_, err = f.Write([]byte("changed after approval"))
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
	default:
		t.Fatal("unknown integrity fault", fault)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestProcessingIntegrityFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("integrity permission controls require a non-root test user")
	}
	for _, stage := range []string{"Ownership check", "Source recheck"} {
		for _, fault := range []string{"missing", "changed", "permission"} {
			t.Run(stage+"/"+fault, func(t *testing.T) {
				s, reopen, before := sourceCopyReplacement(t)
				defer func() { s.Close() }()
				files := recoveryFiles(t, s)
				history := jobHistory(t, s, before.ID)
				target := filepath.Join(s.InputPath, before.Source)
				if stage == "Ownership check" {
					target = filepath.Join(s.OutputPath, before.Owned[0].Path)
				}
				if fault == "permission" {
					t.Cleanup(func() { _ = os.Chmod(target, 0600) })
				}
				ctx := &preparationActionContext{Context: t.Context(), t: t, s: s, id: before.ID, action: func() { integrityFault(t, target, fault) }}
				if stage == "Ownership check" {
					integrityFault(t, target, fault)
				}
				if ran, err := s.ProcessOne(ctx); !ran || err != nil {
					t.Fatal("integrity failure was not saved", ran, err)
				}
				if ctx.Err() != nil || ctx.fired.Load() != (stage == "Source recheck") {
					t.Fatal("failure did not use a live context at the intended stage")
				}
				got := mustJob(t, s)
				state, cause := "held", "no such file"
				if fault == "permission" {
					state, cause = "failed", "permission denied"
				} else if fault == "changed" {
					cause = "source changed during processing"
					if stage == "Ownership check" {
						cause = "owned output changed or is missing: "
					}
				}
				prefix := stage + ": "
				if state == "failed" {
					prefix = failureAdvice(fs.ErrPermission) + " Details: " + prefix
				}
				if got.State != state || !strings.HasPrefix(got.Message, prefix) || !strings.Contains(got.Message, cause) {
					t.Fatal("integrity failure lost classification, cause or stage", got.State, got.Message)
				}
				want := before
				want.State, want.Message = got.State, got.Message
				want.Attempt++
				want.Revision += 2
				if !reflect.DeepEqual(got, want) {
					t.Fatal("failure changed approval, ownership, profile, retry budget or journal")
				}
				events := jobHistory(t, s, got.ID)
				if len(events) != len(history)+2 || !reflect.DeepEqual(events[:len(history)], history) || events[len(history)].State != "active" || events[len(history)+1].Message != got.Message {
					t.Fatal("failure changed History or created a journal")
				}
				if fault == "permission" {
					if err := os.Chmod(target, 0600); err != nil {
						t.Fatal(err)
					}
				}
				after := recoveryFiles(t, s)
				for path, f := range files {
					if path != target && after[path] != f {
						t.Fatal("failure changed an unrelated source or published file", path)
					}
				}
				s.Close()
				s = reopen()
				if !reflect.DeepEqual(mustJob(t, s), want) {
					t.Fatal("restart released or changed the integrity failure")
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatal("integrity failure retried automatically", ran, err)
				}
			})
		}
	}
}

func TestIntegrityCheckCancelledFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("integrity permission controls require a non-root test user")
	}
	for _, fault := range []string{"missing", "changed", "permission"} {
		t.Run(fault, func(t *testing.T) {
			s, _, j := sourceCopyReplacement(t)
			path := filepath.Join(s.InputPath, j.Source)
			integrityFault(t, path, fault)
			if fault == "permission" {
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// Open/stat errors must remain real errors with an already cancelled
			// context. A mismatch requires a completed live hash instead.
			if fault != "changed" {
				cancel()
			}
			err := checkHashContext(ctx, s.input, j.Source, j.SourceHash, "source changed during processing")
			cancel() // A completed mismatch remains a hold during shutdown.
			var hold safetyHold
			if err == nil || errors.As(err, &hold) != (fault != "permission") || errors.Is(err, context.Canceled) || shutdownInterrupted(ctx, err) {
				t.Fatal("actual integrity error became shutdown cancellation", err)
			}
			if fault == "missing" && !errors.Is(err, os.ErrNotExist) || fault == "permission" && !errors.Is(err, os.ErrPermission) {
				t.Fatal("integrity error lost its operating-system cause", err)
			}
			if fault != "changed" && !strings.HasPrefix(err.Error(), "check file integrity "+j.Source+": ") {
				t.Fatal("integrity error lost its path", err)
			}
			// Existing no-context callers keep the exact error and hold contract.
			original := checkHash(s.input, j.Source, j.SourceHash, "source changed during processing")
			if original == nil || original.Error() != err.Error() || errors.As(original, &hold) != (fault != "permission") {
				t.Fatal("context-aware check changed the existing contract", err, original)
			}
		})
	}
}

func TestProcessingIntegrityCancelledOpenFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("integrity permission controls require a non-root test user")
	}
	for _, fault := range []string{"missing", "permission"} {
		t.Run(fault, func(t *testing.T) {
			s, reopen, before := sourceCopyReplacement(t)
			defer func() { s.Close() }()
			path := filepath.Join(s.OutputPath, before.Owned[0].Path)
			integrityFault(t, path, fault)
			if fault == "permission" {
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if ran, err := s.ProcessOne(ctx); !ran || err != nil {
				t.Fatal("actual open failure was not saved", ran, err)
			}
			got := mustJob(t, s)
			state, cause := "held", "no such file"
			if fault == "permission" {
				state, cause = "failed", "permission denied"
			}
			prefix := "Ownership check: check file integrity "
			if state == "failed" {
				prefix = failureAdvice(fs.ErrPermission) + " Details: " + prefix
			}
			if got.State != state || !strings.HasPrefix(got.Message, prefix) || !strings.Contains(got.Message, cause) {
				t.Fatal("cancelled context relabelled a real open failure", got.State, got.Message)
			}
			want := before
			want.State, want.Message = got.State, got.Message
			want.Attempt++
			want.Revision += 2
			if !reflect.DeepEqual(got, want) {
				t.Fatal("cancelled open failure changed approval, ownership, profile, retry or journal")
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(mustJob(t, s), want) {
				t.Fatal("restart changed cancelled open failure")
			}
		})
	}
}
