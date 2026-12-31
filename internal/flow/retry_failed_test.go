package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

// failedTracks publishes n synthetic tracks, then makes a rebuild of each one fail.
func failedTracks(t *testing.T, s *Store, n int) []Job {
	t.Helper()
	data, err := os.ReadFile(source(t, s, "flac"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= n; i++ {
		p := filepath.Join(s.InputPath, "Artist", "Album", fmt.Sprintf("track-%d.flac", i))
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := taglib.WriteTags(p, map[string][]string{"TITLE": {fmt.Sprintf("Invented %d", i)}}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= int64(n); id++ {
		j := getJob(t, s, id)
		if err := s.Approve(id, j.Revision, metadata(), "", false, false, false, true, 0); err != nil {
			t.Fatal(err)
		}
	}
	work(t, s, n, "published")
	path := os.Getenv("PATH")
	breakEncoder(t)
	for id := int64(1); id <= int64(n); id++ {
		if err := s.Action(id, getJob(t, s, id).Revision, "rebuild"); err != nil {
			t.Fatal(err)
		}
	}
	work(t, s, n, "failed")
	t.Setenv("PATH", path)
	var jobs []Job
	for id := int64(1); id <= int64(n); id++ {
		jobs = append(jobs, getJob(t, s, id))
	}
	return jobs
}

func breakEncoder(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\necho synthetic fault >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func getJob(t *testing.T, s *Store, id int64) Job {
	t.Helper()
	j, err := s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func work(t *testing.T, s *Store, n int, state string) {
	t.Helper()
	for range n {
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatal(ran, err)
		}
	}
	for id := int64(1); id <= int64(n); id++ {
		if j := getJob(t, s, id); j.State != state {
			t.Fatalf("job %d is %s, want %s: %s", id, j.State, state, j.Message)
		}
	}
}

func TestRetryFailedPublishesUnchangedTracks(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	before := failedTracks(t, s, 3)
	for _, j := range before {
		if !strings.Contains(j.Message, "Play the source file") || !strings.Contains(j.Message, "Check and retry") || !strings.Contains(j.Message, "synthetic fault") {
			t.Fatal("the failure does not say what to do:", j.Message)
		}
	}
	if n, err := s.SongCounts(); err != nil || n.States["failed"] != 3 {
		t.Fatal(n, err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Queued: 3}) {
		t.Fatal(done, err)
	}
	// A second press finds nothing to do, and a restart keeps the queue.
	queued := getJob(t, s, 1)
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{}) {
		t.Fatal(done, err)
	}
	if !reflect.DeepEqual(queued, getJob(t, s, 1)) {
		t.Fatal("the second press changed a queued track")
	}
	s.Close()
	s = reopen()
	work(t, s, 3, "published")
	for _, old := range before {
		j := getJob(t, s, old.ID)
		if !reflect.DeepEqual(j.Approved, old.Approved) || j.Profile != old.Profile || j.Owned[0].Path != old.Owned[0].Path {
			t.Fatal("the retry changed the approval or the place of the copy")
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRetryFailedStopsAndContinues(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	before := failedTracks(t, s, 2)
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if done, err := s.RetryFailed(stopped); err != nil || done != (RetriedJobs{Left: 2}) {
		t.Fatal(done, err)
	}
	for _, j := range before {
		if !reflect.DeepEqual(j, getJob(t, s, j.ID)) {
			t.Fatal("a stopped retry changed a track")
		}
	}
	// The first track was taken by another action.
	if err := s.Action(1, before[0].Revision, "skip"); err != nil {
		t.Fatal(err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Queued: 1}) {
		t.Fatal(done, err)
	}
	if j := getJob(t, s, 1); j.State != "skipped" {
		t.Fatal("the retry took a skipped track:", j.State)
	}
	s.retryFailedMu.Lock()
	defer s.retryFailedMu.Unlock()
	if _, err := s.RetryFailed(t.Context()); !errors.Is(err, ErrRetryRunning) {
		t.Fatal(err)
	}
}

func TestRetryFailedKeepsCopiesAndNamesTheReason(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	before := failedTracks(t, s, 5)
	input := func(j Job) string { return filepath.Join(s.InputPath, j.Source) }
	output := func(j Job) string { return filepath.Join(s.OutputPath, j.Owned[0].Path) }
	copies := make(map[int64]string)
	for _, j := range before {
		b, err := os.ReadFile(output(j))
		if err != nil {
			t.Fatal(err)
		}
		copies[j.ID] = string(b)
	}
	// 1: changed source. 2: missing source. 3: a copy that somebody edited. 4: unchanged.
	// 5: the approval does not belong to this source version.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body, '$.ApprovedSourceHash') WHERE id=5`); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(input(before[0]), map[string][]string{"COMMENT": {"new version"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(input(before[1]), input(before[1])+".away"); err != nil {
		t.Fatal(err)
	}
	copies[3] = "edited outside the app"
	if err := os.WriteFile(output(before[2]), []byte(copies[3]), 0600); err != nil {
		t.Fatal(err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Queued: 1, Review: 2, Held: 1, Refused: 1}) {
		t.Fatal(done, err)
	}
	for id, want := range map[int64][2]string{1: {"review", changedSource}, 2: {"failed", "the source file is missing. Put it back"}, 3: {"held", "owned output changed"}, 4: {"queued", ""}, 5: {"review", "The current source has no saved approval"}} {
		if j := getJob(t, s, id); j.State != want[0] || !strings.Contains(j.Message, want[1]) {
			t.Errorf("job %d: %s: %s", id, j.State, j.Message)
		}
	}
	for _, j := range before {
		if b, err := os.ReadFile(output(j)); err != nil || string(b) != copies[j.ID] {
			t.Errorf("the retry changed the copy of job %d: %v", j.ID, err)
		}
		if now := getJob(t, s, j.ID); !reflect.DeepEqual(now.Approved, j.Approved) || !reflect.DeepEqual(now.Owned, j.Owned) {
			t.Errorf("the retry changed the approval or the ownership of job %d", j.ID)
		}
	}
	// The same refusal adds no second History event.
	events := len(jobHistory(t, s, 2))
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Refused: 1}) {
		t.Fatal(done, err)
	}
	if len(jobHistory(t, s, 2)) != events {
		t.Error("a repeated refusal added a History event")
	}
	if err := os.Rename(input(before[1])+".away", input(before[1])); err != nil {
		t.Fatal(err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Queued: 1}) {
		t.Fatal(done, err)
	}
}

func TestRetryFailedLeavesTheRestAfterTheTimeLimit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	failedTracks(t, s, 2)
	limit := retryFailedLimit
	retryFailedLimit = time.Nanosecond
	defer func() { retryFailedLimit = limit }()
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Left: 2}) {
		t.Fatal(done, err)
	}
	if n, err := s.SongCounts(); err != nil || n.States["failed"] != 2 {
		t.Fatal(n, err)
	}
}

func TestRetryFailedKeepsTracksThatItCannotCheck(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	before := failedTracks(t, s, 4)
	// 1: the new source file is no audio. 2: the copy cannot be read now.
	// 3: the saved record is damaged. 4: unchanged.
	if err := os.WriteFile(filepath.Join(s.InputPath, before[0].Source), []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(s.OutputPath, before[1].Owned[0].Path)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Attempt', 'damaged') WHERE id=3`); err != nil {
		t.Fatal(err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Queued: 1, Refused: 2, Unusable: 1}) {
		t.Fatal(done, err)
	}
	for id, want := range map[int64]string{1: "the source file changed, and the app cannot use the new file", 2: "the app cannot read a published copy"} {
		if j := getJob(t, s, id); j.State != "failed" || !strings.HasPrefix(j.Message, "Not retried: "+want) || !reflect.DeepEqual(j.Owned, before[id-1].Owned) {
			t.Errorf("job %d: %s: %s", id, j.State, j.Message)
		}
	}
	if err := os.Chmod(locked, 0600); err != nil {
		t.Fatal(err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done != (RetriedJobs{Queued: 1, Refused: 1, Unusable: 1}) {
		t.Fatal(done, err)
	}
}

func TestRetryFailedStopsWithTheService(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	failedTracks(t, s, 2)
	service, stop := context.WithCancel(t.Context())
	stop()
	if err := s.Run(service); err != nil {
		t.Fatal(err)
	}
	if done, err := s.RetryFailed(t.Context()); err != nil || done.Left == 0 {
		t.Fatal("the end of the service did not stop the retry", done, err)
	}
}

func TestFailureAdviceNamesTheCause(t *testing.T) {
	killed := exec.Command("sh", "-c", "kill -KILL $$").Run()
	exited := exec.Command("false").Run()
	for want, err := range map[string]error{
		"Replace it":             fmt.Errorf("x: %w", errFLACDamaged),
		"disk is full":           fmt.Errorf("x: %w", syscall.ENOSPC),
		"may not read or write":  fmt.Errorf("x: %w", fs.ErrPermission),
		"storage reported":       fmt.Errorf("x: %w: Input/output error", exited),
		"stopped the audio tool": fmt.Errorf("x: %w", killed),
		"source file is good":    fmt.Errorf("%w: %w", errGoodSource, exited),
		"Play the source file":   fmt.Errorf("x: %w", exited),
		"not at the audio":       fmt.Errorf("x: %w: [flac @ ] Unknown attached picture mimetype: image/x.", exited),
		"technical fault":        errors.New("x"),
		// The message that the app shows has no memory address any more.
		"cover picture in this file": fmt.Errorf("x: %w: %s", exited, toolAddress.ReplaceAllString("[mjpeg @ 0x55d0c0ffee] No JPEG data found in image", "]")),
	} {
		if got := failureAdvice(err); !strings.Contains(got, want) {
			t.Errorf("%v: %s", err, got)
		}
	}
}
