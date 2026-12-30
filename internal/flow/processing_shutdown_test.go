package flow

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

// Start with an actual validated publication, then queue its replacement.
func sourceCopyReplacement(t *testing.T) (*Store, func() *Store, Job) {
	t.Helper()
	s, reopen := testStore(t)
	t.Cleanup(func() { s.Close() })
	path := filepath.Join(s.InputPath, "track.flac")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=10", "-ac", "2", path); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(path, metadata().Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatal("synthetic source discovery", n, err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic recording and exact edition checked for this test", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Pending != nil || len(j.Owned) != 2 || j.Owned[0].External {
		t.Fatal("fixture did not publish task-generated audio and lyrics", j.State, j.Message)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.Retry = &PublicationRetry{Count: 2, Due: time.Now().UTC().Add(-time.Second), Cause: "Earlier synthetic local read failure"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return s, reopen, j
}

// Like outputPassContext, observe the real descriptor at contextReader.Err.
// Require a completed read and a partial destination before cancelling.
// No poll, sleep, substitute reader or production hook drives this boundary.
type sourceCopyContext struct {
	context.Context
	t          *testing.T
	s          *Store
	j          Job
	input      []byte
	cancel     context.CancelFunc
	boundaries int
	partial    string
}

func (c *sourceCopyContext) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		c.t.Fatal(err)
	}
	for _, entry := range entries {
		p, _ := os.Readlink("/proc/self/fd/" + entry.Name())
		if p != filepath.Join(c.s.InputPath, c.j.Source) {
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
		if stage := processingStages(c.t, c.s)[c.j.ID]; stage != "Source copy" {
			c.t.Fatalf("source descriptor observed outside Source copy: %q", stage)
		}
		c.boundaries++
		if c.boundaries == 1 {
			if offset != 0 {
				c.t.Fatalf("missed the first copy read boundary: offset=%d", offset)
			}
			return nil // Let the actual first read and destination write finish.
		}
		if offset <= 0 || offset >= int64(len(c.input)) {
			c.t.Fatalf("cancellation was not between partial copy reads: offset=%d size=%d", offset, len(c.input))
		}
		paths, err := filepath.Glob(filepath.Join(c.s.OutputPath, ".staging", "job-*", "source.flac"))
		if err != nil || len(paths) != 1 {
			c.t.Fatal("missing unique in-progress private copy", paths, err)
		}
		part, err := os.ReadFile(paths[0])
		if err != nil || int64(len(part)) != offset || !bytes.Equal(part, c.input[:offset]) {
			c.t.Fatal("descriptor position did not match an actual partial destination", offset, len(part), err)
		}
		c.partial = paths[0]
		c.cancel()
		return c.Context.Err()
	}
	return nil
}

func TestProcessingSourceCopyShutdown(t *testing.T) {
	s, reopen, before := sourceCopyReplacement(t)
	defer func() { s.Close() }()
	files := recoveryFiles(t, s)
	history := jobHistory(t, s, before.ID)
	input, err := s.input.ReadFile(before.Source)
	if err != nil || len(input) <= 64<<10 {
		t.Fatal("fixture needs multiple actual copy reads", len(input), err)
	}
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &sourceCopyContext{Context: base, t: t, s: s, j: before, input: input, cancel: cancel}
	if ctx.Err() != nil || ctx.boundaries != 0 {
		t.Fatal("context did not start live before work")
	}
	if ran, err := s.ProcessOne(ctx); !ran || err != nil {
		t.Fatal("interrupted result was not saved", ran, err)
	}
	if ctx.boundaries != 2 || ctx.partial == "" || base.Err() != context.Canceled {
		t.Fatalf("worker ignored live source-copy context: boundaries=%d partial=%q cancelled=%v", ctx.boundaries, ctx.partial, base.Err())
	}
	got := mustJob(t, s)
	want := before
	want.State = "queued"
	want.Message = "Interrupted during shutdown. Saved approval will resume after restart."
	want.Attempt++
	want.Revision += 2 // Reservation and shutdown result, without a journal save.
	if !reflect.DeepEqual(got, want) || len(s.processing) != 0 {
		t.Fatal("shutdown changed approval, identity, source, ownership or retry budget", got.State, got.Message)
	}
	events := jobHistory(t, s, got.ID)
	if len(events) != len(history)+2 || !reflect.DeepEqual(events[:len(history)], history) || events[len(history)].State != "active" || events[len(history)+1].State != "queued" || events[len(history)+1].Message != want.Message {
		t.Fatal("shutdown saved unexpected History or attempted publication", events)
	}
	part, err := os.ReadFile(ctx.partial)
	if err != nil || len(part) == 0 || len(part) >= len(input) || !bytes.Equal(part, input[:len(part)]) {
		t.Fatal("partial private stage was not retained", len(part), err)
	}
	info, err := os.Stat(ctx.partial)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("partial source is not private", err)
	}
	after := recoveryFiles(t, s)
	for path, original := range files {
		if after[path] != original {
			t.Fatal("source or previous published file changed", path)
		}
		delete(after, path)
	}
	if len(after) != 1 || after[ctx.partial].Bytes != string(part) {
		t.Fatal("worker created output or progressed beyond source copy", after)
	}
	s.Close()
	s = reopen()
	if !reflect.DeepEqual(mustJob(t, s), want) || !reflect.DeepEqual(jobHistory(t, s, got.ID), events) {
		t.Fatal("restart changed shutdown state, approval or retry budget")
	}
	if b, err := os.ReadFile(ctx.partial); err != nil || !bytes.Equal(b, part) {
		t.Fatal("restart discarded partial stage", err)
	}
	// A fresh real attempt reuses the saved approval, not a new consent.
	finished := runJob(t, s)
	want.State = "published"
	want.Message = "Validated independent copy published with the approved metadata."
	want.Attempt++
	want.Revision += 3 // Reservation, validated journal, completion.
	if !reflect.DeepEqual(finished, want) {
		t.Fatal("fresh attempt changed approval, identity, retry budget or validated output", finished.State, finished.Message)
	}
	if b, err := s.input.ReadFile(before.Source); err != nil || !bytes.Equal(b, input) {
		t.Fatal("fresh attempt altered source", err)
	}
	// Each byte of the cut copy is in the verified copy of the fresh attempt.
	if _, err := os.Stat(filepath.Dir(ctx.partial)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("fresh attempt kept the cut copy", err)
	}
}

func TestProcessingSourceCopyNonCancellationFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("source-copy permission control requires a non-root test user")
	}
	for _, failure := range []string{"technical", "safety"} {
		t.Run(failure, func(t *testing.T) {
			s, reopen, before := sourceCopyReplacement(t)
			defer func() { s.Close() }()
			state, cause := "failed", "permission denied"
			if failure == "technical" {
				stage := filepath.Join(s.OutputPath, ".staging")
				if err := os.Chmod(stage, 0500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(stage, 0700) })
			} else {
				if err := s.input.Remove(before.Source); err != nil {
					t.Fatal(err)
				}
				state, cause = "held", "no such file"
			}
			files := recoveryFiles(t, s)
			// A live context reaches Source copy; prior cancellation now stops
			// earlier, while hashing the existing owned output.
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal("non-cancellation failure was not saved", ran, err)
			}
			got := mustJob(t, s)
			prefix := "Source copy:"
			if state == "failed" {
				prefix = failureAdvice(fs.ErrPermission) + " Details: " + prefix
			}
			if got.State != state || !strings.HasPrefix(got.Message, prefix) || !strings.Contains(got.Message, cause) {
				t.Fatal("unrelated failure became a shutdown retry", got.State, got.Message)
			}
			want := before
			want.State, want.Message = got.State, got.Message
			want.Attempt++
			want.Revision += 2
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("failure changed approval, budget or file evidence")
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(mustJob(t, s), want) {
				t.Fatal("restart changed non-cancellation failure")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("non-cancellation failure retried automatically", ran, err)
			}
		})
	}
}
