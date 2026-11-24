package flow

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestLidarrSourceChangeRetriesAfterRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := mustJob(t, s)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"First change"}}, 0); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/"+original.Source)
	changeDuringInspection(t, s, src, "Stable change")
	if hint := hintStatus(t, s).Hints[0]; hint.State != "deferred" || hint.SourceHash != "" {
		t.Fatalf("changed source must be retried without recording stale evidence: %+v", hint)
	}
	if job := mustJob(t, s); job.SourceHash != original.SourceHash {
		t.Fatal("stale source observation changed job")
	}
	s.Close()
	s = reopen()
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if hint := hintStatus(t, s).Hints[0]; hint.State != "observed" || hint.SourceHash == "" || hint.SourceChangeFailures != 0 {
		t.Fatalf("stable source was not observed after restart: %+v", hint)
	}
	if job := mustJob(t, s); job.SourceHash == original.SourceHash || job.State != "review" || job.Approved != nil {
		t.Fatal("stable observation must require review", job)
	}
}

func TestLidarrSourceChangeRetryLimit(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := mustJob(t, s)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"First change"}}, 0); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/"+original.Source)
	for attempt := 1; attempt <= maxSourceChangeRetries+1; attempt++ {
		changeDuringInspection(t, s, src, fmt.Sprintf("Change %d", attempt))
		hint := hintStatus(t, s).Hints[0]
		want := "deferred"
		if attempt == maxSourceChangeRetries+1 {
			want = "error"
		}
		if hint.State != want || hint.SourceChangeFailures != attempt || hint.SourceHash != "" {
			t.Fatalf("attempt %d: unexpected hint %+v", attempt, hint)
		}
		if attempt == 1 {
			recordReport(t, s, "/reported/"+original.Source)
			s.Close()
			s = reopen()
		}
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	hint := hintStatus(t, s).Hints[0]
	if hint.State != "error" || mustJob(t, s).SourceHash != original.SourceHash {
		t.Fatal("exhausted retry unexpectedly observed a source", hint)
	}
	recordReport(t, s, "/reported/"+original.Source)
	hint = hintStatus(t, s).Hints[0]
	if hint.State != "error" || hint.SourceChangeFailures != maxSourceChangeRetries+1 {
		t.Fatalf("redelivery bypassed exhausted source-change retries: %+v", hint)
	}
	if err := s.LidarrAction(hint.ID, hint.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if hint := hintStatus(t, s).Hints[0]; hint.State != "observed" || hint.SourceChangeFailures != 0 {
		t.Fatalf("manual retry did not recover stable source: %+v", hint)
	}
}

func TestLidarrSourceChangeCleanupFailureRequiresManualRetry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	var logs bytes.Buffer
	oldOutput := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldOutput)
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := mustJob(t, s)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"First change"}}, 0); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/"+original.Source)
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Second change"}}, 0); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	staging := filepath.Join(s.OutputPath, ".staging")
	if err := os.Chmod(staging, 0500); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	defer os.Chmod(staging, 0700)
	release()
	if err := <-done; !errors.Is(err, errLidarrCleanupRecorded) || !errors.Is(err, errScanHeld) {
		t.Fatalf("cleanup failure must retain its durable hold: %v", err)
	}
	hint := hintStatus(t, s).Hints[0]
	if hint.State != "error" || !strings.Contains(hint.Problem, "remove private scan directory") || hint.SourceHash != "" {
		t.Fatalf("cleanup failure must remain visible: %+v", hint)
	}
	assertLoggedCleanupFailure(t, staging, s.OutputPath, logs.String())
}

func TestLidarrCancelledInspectionLogsCleanupFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	var logs bytes.Buffer
	oldOutput := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(oldOutput)
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := mustJob(t, s)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed"}}, 0); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/"+original.Source)
	entered, release := holdScanInspection(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(ctx) }()
	waitFor(t, entered)
	staging := filepath.Join(s.OutputPath, ".staging")
	if err := os.Chmod(staging, 0500); err != nil {
		cancel()
		release()
		<-done
		t.Fatal(err)
	}
	defer os.Chmod(staging, 0700)
	cancel()
	release()
	<-done
	assertLoggedCleanupFailure(t, staging, s.OutputPath, logs.String())
}

func assertLoggedCleanupFailure(t *testing.T, staging, output, logs string) {
	t.Helper()
	entries, err := os.ReadDir(staging)
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "scan-") {
		t.Fatalf("expected one private scan entry, got %v: %v", entries, err)
	}
	if !strings.Contains(logs, "remove private scan copy "+entries[0].Name()+": permission denied") {
		t.Fatalf("cleanup log must identify the scan and error: %q", logs)
	}
	if strings.Contains(logs, output) {
		t.Fatalf("cleanup log must not expose the output path: %q", logs)
	}
}

func changeDuringInspection(t *testing.T, s *Store, src, title string) {
	t.Helper()
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {title}}, 0); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLidarrSourceChangeOvertakenByDelivery(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	for attempt := 1; attempt <= maxSourceChangeRetries+1; attempt++ {
		entered, release := holdScanInspection(t)
		done := make(chan error, 1)
		go func() { done <- s.drainLidarrHints(t.Context()) }()
		waitFor(t, entered)
		if err := taglib.WriteTags(src, map[string][]string{"TITLE": {fmt.Sprintf("Overtaken %d", attempt)}}, 0); err != nil {
			release()
			<-done
			t.Fatal(err)
		}
		recordReport(t, s, "/reported/"+rel)
		release()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		h := hintStatus(t, s).Hints[0]
		want := "deferred"
		if attempt == maxSourceChangeRetries+1 {
			want = "error"
		}
		if h.State != want || h.SourceChangeFailures != attempt || h.SourceHash != "" || !h.Observed.IsZero() || !strings.Contains(h.Problem, "source changed") {
			t.Fatalf("overtaken failure not charged, attempt %d: %+v", attempt, h)
		}
		if attempt == 1 {
			s.Close()
			s = reopen()
		}
	}
}

func TestLidarrInvalidSourceChangeEvidenceFailsClosed(t *testing.T) {
	for _, value := range []int{-1, maxSourceChangeRetries + 1, maxSourceChangeRetries + 2} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			recordReport(t, s, "/reported/missing.flac")
			if _, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_set(body,'$.SourceChangeFailures',?)`, value); err != nil {
				t.Fatal(err)
			}
			var before, after string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if status, err := s.LidarrStatus(); err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
				t.Fatalf("invalid source-change evidence was not visibly held: %+v %v", status, err)
			}
			if err := s.drainLidarrHints(t.Context()); err == nil {
				t.Fatal("invalid source-change count drained")
			}
			report, err := ParseLidarr([]byte(lidarrDownload("/reported/missing.flac")))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.RecordLidarr(report, "/reported"); err == nil {
				t.Fatal("invalid source-change count overwritten")
			}
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&after); err != nil {
				t.Fatal(err)
			}
			if before != after {
				t.Fatal("invalid evidence changed")
			}
		})
	}
}

func TestLidarrSourceChangeHoldsAfterDelivery(t *testing.T) {
	for _, cause := range []error{errFileChangedDuringScan, errSourceChangedDuringCopy} {
		t.Run(cause.Error(), func(t *testing.T) {
			var hold safetyHold
			if !errors.As(safetyHold{cause}, &hold) || isLidarrSourceChange(errors.Join(safetyHold{cause}, errors.New("cleanup failed"))) {
				t.Fatal("source change lost its safety hold or hid a joined failure")
			}
			s, _ := testStore(t)
			defer s.Close()
			recordReport(t, s, "/reported/missing.flac")
			inFlight := hintStatus(t, s).Hints[0]
			recordReport(t, s, "/reported/missing.flac")
			s.mu.Lock()
			err := s.reconcileStaleLidarr(t.Context(), inFlight, safetyHold{cause}, true)
			s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			h := hintStatus(t, s).Hints[0]
			if h.State != "deferred" || h.SourceChangeFailures != 1 || !strings.Contains(h.Problem, cause.Error()) {
				t.Fatalf("source-change hold was not retried: %+v", h)
			}
		})
	}
}

func TestLidarrStaleMissingWaitsFromOutcome(t *testing.T) {
	for _, delay := range []time.Duration{time.Minute, 10 * time.Minute} {
		t.Run(delay.String(), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			recordReport(t, s, "/reported/missing.flac")
			inFlight := hintStatus(t, s).Hints[0]
			_, observedErr := s.inspectSource(t.Context(), "missing.flac", ".flac", &inFlight)
			if _, ok := observedErr.(missingLidarrSource); !ok {
				t.Fatalf("expected missing: %v", observedErr)
			}
			recordReport(t, s, "/reported/missing.flac")
			latest := hintStatus(t, s).Hints[0]
			latest.MissingRetryDue = time.Now().Add(delay)
			s.mu.Lock()
			if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, latest) }); err != nil {
				s.mu.Unlock()
				t.Fatal(err)
			}
			before := time.Now()
			err := s.reconcileStaleLidarr(t.Context(), inFlight, observedErr, true)
			s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			got := hintStatus(t, s).Hints[0]
			if got.MissingRetryDue.Before(before.Add(DiscoveryInterval)) || got.MissingRetryDue.Before(latest.MissingRetryDue) {
				t.Fatalf("retry deadline too early: %+v", got)
			}
		})
	}
}
