package flow

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeMissingRetryDue(t *testing.T, s *Store, h LidarrHint) {
	t.Helper()
	h.MissingRetryDue = time.Now().UTC().Add(-time.Minute)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) }); err != nil {
		t.Fatal(err)
	}
}

func TestLidarrMissingArrivalRestartAndManualScan(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := hintStatus(t, s).Hints[0]
	if h.State != "deferred" || h.MissingRetries != 0 || time.Until(h.MissingRetryDue) < 4*time.Minute || h.SourceHash != "" {
		t.Fatalf("missing: %+v", h)
	}
	recordReport(t, s, "/reported/"+rel)
	redelivery := hintStatus(t, s).Hints[0]
	if redelivery.Revision <= h.Revision || redelivery.MissingRetries != 0 || !redelivery.MissingRetryDue.Equal(h.MissingRetryDue) || redelivery.State != "deferred" {
		t.Fatalf("redelivery: %+v", redelivery)
	}
	if err := s.LidarrAction(h.ID, h.Revision, "retry"); err == nil {
		t.Fatal("stale revision accepted")
	}
	s.Close()
	s = reopen()
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.MissingRetries != 0 || !got.MissingRetryDue.Equal(h.MissingRetryDue) {
		t.Fatalf("restart: %+v", got)
	}
	source(t, s, "flac")
	// A manual scan may discover the file independently, but must not observe
	// the deferred hint before its due time.
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "deferred" || got.SourceHash != "" {
		t.Fatalf("early scan: %+v", got)
	}
	makeMissingRetryDue(t, s, hintStatus(t, s).Hints[0])
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := hintStatus(t, s).Hints[0]
	j := mustJob(t, s)
	if got.State != "observed" || got.MissingRetries != 0 || !got.MissingRetryDue.IsZero() || j.State != "review" || j.Approved != nil {
		t.Fatalf("arrival: %+v job: %+v", got, j)
	}
}

func TestLidarrMissingExhaustionAndManualRetry(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	for attempt := 0; attempt <= maxMissingSourceRetries; attempt++ {
		if err := s.drainLidarrHints(t.Context()); err != nil {
			t.Fatal(err)
		}
		h := hintStatus(t, s).Hints[0]
		if attempt < maxMissingSourceRetries {
			if h.State != "deferred" || h.MissingRetries != attempt {
				t.Fatalf("attempt %d: %+v", attempt, h)
			}
			recordReport(t, s, "/reported/"+rel)
			h = hintStatus(t, s).Hints[0]
			if h.MissingRetries != attempt || h.State != "deferred" {
				t.Fatalf("redelivery: %+v", h)
			}
			makeMissingRetryDue(t, s, h)
			if attempt == 1 {
				s.Close()
				s = reopen()
			}
		} else if h.State != "error" || !h.MissingExhausted || h.MissingRetries != maxMissingSourceRetries || !strings.Contains(h.Problem, "exhausted") {
			t.Fatalf("exhaustion: %+v", h)
		}
	}
	recordReport(t, s, "/reported/"+rel)
	h := hintStatus(t, s).Hints[0]
	if h.State != "error" || !h.MissingExhausted {
		t.Fatalf("redelivery reset exhaustion: %+v", h)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	source(t, s, "flac")
	if err := s.LidarrAction(h.ID, h.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "observed" || got.MissingRetries != 0 || got.MissingExhausted {
		t.Fatalf("manual retry: %+v", got)
	}
}

func TestLidarrMissingBoundaryRejectsOtherFailures(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := os.Symlink("absent", filepath.Join(s.InputPath, "link.flac")); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/link.flac")
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "error" || got.MissingRetries != 0 {
		t.Fatalf("symlink: %+v", got)
	}
	missing := missingLidarrSource{os.ErrNotExist}
	if _, ok := any(errors.Join(missing, errors.New("cleanup failed"))).(missingLidarrSource); ok {
		t.Fatal("joined failure classified as missing source")
	}
	if singleHintError(errors.Join(context.Canceled, errors.New("cleanup failed"))) {
		t.Fatal("joined cancellation classified as an interrupt")
	}
	if !singleHintError(context.Canceled) {
		t.Fatal("cancellation was not recognized")
	}
	source(t, s, "flac")
	if err := os.Remove(filepath.Join(s.OutputPath, ".staging")); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	if err := s.drainLidarrHints(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[1]; got.State != "error" || got.MissingRetries != 0 {
		t.Fatalf("missing staging: %+v", got)
	}
}

func TestLidarrMissingRetryReservationSurvivesRedelivery(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	makeMissingRetryDue(t, s, hintStatus(t, s).Hints[0])
	source(t, s, "flac")
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	h := hintStatus(t, s).Hints[0]
	if h.MissingRetries != 1 || time.Until(h.MissingRetryDue) < 4*time.Minute {
		release()
		<-done
		t.Fatalf("retry not reserved: %+v", h)
	}
	recordReport(t, s, "/reported/"+rel)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	got := hintStatus(t, s).Hints[0]
	if got.State != "deferred" || got.MissingRetries != 1 || !got.MissingRetryDue.Equal(h.MissingRetryDue) || got.SourceHash != "" {
		t.Fatalf("redelivery lost reservation or accepted stale evidence: %+v", got)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "deferred" || got.MissingRetries != 1 {
		t.Fatalf("early retry: %+v", got)
	}
}

func TestLidarrMissingRetryDoesNotChargeBusyJob(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, "/reported/"+j.Source)
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	makeMissingRetryDue(t, s, hintStatus(t, s).Hints[0])
	j.State = "queued"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		if err := s.drainLidarrHints(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	h := hintStatus(t, s).Hints[0]
	if h.State != "deferred" || h.MissingRetries != 0 || h.MissingExhausted || h.MissingRetryDue.IsZero() {
		t.Fatalf("busy job consumed missing budget: %+v", h)
	}
}

func TestLidarrRedeliveryKeepsCleanupFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	inFlight := hintStatus(t, s).Hints[0]
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	staging := filepath.Join(s.OutputPath, ".staging")
	if err := os.Chmod(staging, 0500); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	defer os.Chmod(staging, 0700)
	recordReport(t, s, "/reported/"+rel)
	newer := hintStatus(t, s).Hints[0]
	newer.Received = inFlight.Received.Add(-time.Minute)
	s.mu.Lock()
	err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, newer) })
	s.mu.Unlock()
	if err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	release()
	if err := <-done; !errors.Is(err, errLidarrCleanupRecorded) || !errors.Is(err, errScanHeld) {
		t.Fatalf("cleanup failure must retain its durable hold: %v", err)
	}
	h := hintStatus(t, s).Hints[0]
	expected := newer
	expected.Revision++
	expected.State, expected.Problem = "error", h.Problem
	expected.InspectionFailure = h.Problem
	expected.MissingRetryDue = time.Time{}
	if !strings.Contains(h.Problem, "remove private scan directory") || !reflect.DeepEqual(h, expected) {
		t.Fatalf("redelivery hid cleanup failure or changed evidence: %+v", h)
	}
	// Simulate a failure saved before InspectionFailure was introduced.
	if _, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_remove(body,'$.InspectionFailure')`); err != nil {
		t.Fatal(err)
	}
	report, err := ParseLidarr([]byte(lidarrDownload("/reported/" + rel)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordLidarr(report, "/different"); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "unmapped" || !strings.Contains(got.Problem, "remove private scan directory") {
		t.Fatalf("mapping change hid cleanup failure: %+v", got)
	}
	recordReport(t, s, "/reported/"+rel)
	repeated := hintStatus(t, s).Hints[0]
	if repeated.State != "error" || repeated.Problem != h.Problem {
		t.Fatalf("later delivery hid cleanup failure: %+v", repeated)
	}
	if err := s.LidarrAction(repeated.ID, repeated.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "pending" || got.Problem != "" {
		t.Fatalf("manual retry did not clear failure: %+v", got)
	}
}

func TestLidarrStaleMissingUsesRevisionOrder(t *testing.T) {
	for _, offset := range []time.Duration{0, -time.Minute} {
		t.Run(offset.String(), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			const rel = "missing.flac"
			recordReport(t, s, "/reported/"+rel)
			inFlight := hintStatus(t, s).Hints[0]
			_, observedErr := s.inspectSource(t.Context(), rel, ".flac", &inFlight)
			if _, ok := observedErr.(missingLidarrSource); !ok {
				t.Fatalf("expected missing source: %v", observedErr)
			}
			recordReport(t, s, "/reported/"+rel)
			newer := hintStatus(t, s).Hints[0]
			newer.Received = inFlight.Received.Add(offset)
			s.mu.Lock()
			if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, newer) }); err != nil {
				s.mu.Unlock()
				t.Fatal(err)
			}
			err := s.reconcileStaleLidarr(t.Context(), inFlight, observedErr, true)
			s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			got := hintStatus(t, s).Hints[0]
			expected := newer
			expected.Revision++
			expected.State, expected.Problem, expected.MissingRetryDue = "deferred", got.Problem, got.MissingRetryDue
			if got.MissingRetryDue.IsZero() || !strings.Contains(got.Problem, "source missing") || !reflect.DeepEqual(got, expected) {
				t.Fatalf("missing outcome or report evidence lost: %+v", got)
			}
		})
	}
}

func TestLidarrStaleMissingPreservesNewerManualRetry(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const rel = "missing.flac"
	recordReport(t, s, "/reported/"+rel)
	inFlight := hintStatus(t, s).Hints[0]
	_, observedErr := s.inspectSource(t.Context(), rel, ".flac", &inFlight)
	if _, ok := observedErr.(missingLidarrSource); !ok {
		t.Fatalf("expected missing source: %v", observedErr)
	}
	recordReport(t, s, "/reported/"+rel)
	newer := hintStatus(t, s).Hints[0]
	newer.State = "deferred"
	newer.Received = inFlight.Received
	s.mu.Lock()
	if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, newer) }); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	if err := s.LidarrAction(newer.ID, newer.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	manual := hintStatus(t, s).Hints[0]
	for _, staleErr := range []error{observedErr, errors.Join(errHintStale, errors.New("remove private scan directory: permission denied"))} {
		s.mu.Lock()
		err := s.reconcileStaleLidarr(t.Context(), inFlight, staleErr, true)
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if got := hintStatus(t, s).Hints[0]; !reflect.DeepEqual(got, manual) {
			t.Fatalf("stale error overrode manual retry: %+v", got)
		}
	}
}

func TestLidarrInitialOpenReservationSurvivesRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	recordReport(t, s, "/reported/missing.flac")
	h := hintStatus(t, s).Hints[0]
	s.mu.Lock()
	err := s.reserveMissingRetry(t.Context(), &h)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after the confined open but before its result is saved.
	_, _, err = scanHashAtInputOpen(t.Context(), s.input, h.Relative, true)
	if _, ok := err.(missingLidarrSource); !ok {
		t.Fatalf("expected missing input: %v", err)
	}
	s.Close()
	s = reopen()
	before := hintStatus(t, s).Hints[0]
	if before.MissingRetryDue.IsZero() || time.Until(before.MissingRetryDue) < 4*time.Minute {
		t.Fatalf("first open left no durable delay: %+v", before)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := hintStatus(t, s).Hints[0]
	if got.MissingRetryDue.IsZero() || time.Until(got.MissingRetryDue) < 4*time.Minute || got.MissingRetries != 0 || got.SourceHash != "" {
		t.Fatalf("first attempt was not durably delayed: %+v", got)
	}
}

func TestLidarrInvalidMissingRetryEvidenceFailsClosed(t *testing.T) {
	for _, mutation := range []string{
		`'$.MissingRetries',-1`,
		`'$.MissingRetries',4`,
		`'$.MissingExhausted',json('true')`,
		`'$.MissingRetries',3,'$.MissingExhausted',json('true')`,
		`'$.MissingRetries',3,'$.MissingExhausted',json('true'),'$.MissingRetryDue','2099-01-01T00:00:00Z'`,
	} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			recordReport(t, s, "/reported/missing.flac")
			if _, err := s.db.Exec("UPDATE lidarr_hints SET body=json_set(body," + mutation + ")"); err != nil {
				t.Fatal(err)
			}
			var before, after string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if status, err := s.LidarrStatus(); err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
				t.Fatalf("invalid retry evidence was not visibly held: %+v %v", status, err)
			}
			if err := s.drainLidarrHints(t.Context()); err == nil {
				t.Fatal("invalid retry evidence drained")
			}
			if err := s.LidarrAction(1, 1, "retry"); err == nil || !strings.Contains(err.Error(), "invalid persisted") {
				t.Fatalf("invalid retry evidence accepted by manual action: %v", err)
			}
			report, err := ParseLidarr([]byte(lidarrDownload("/reported/missing.flac")))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.RecordLidarr(report, "/reported"); err == nil {
				t.Fatal("invalid retry evidence overwritten")
			}
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&after); err != nil {
				t.Fatal(err)
			}
			if before != after {
				t.Fatal("invalid evidence was modified")
			}
		})
	}
}

func TestLidarrCleanupFailureAfterManualRetry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	s, _ := testStore(t)
	defer s.Close()
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	makeMissingRetryDue(t, s, hintStatus(t, s).Hints[0])
	source(t, s, "flac")
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	staging := filepath.Join(s.OutputPath, ".staging")
	if err := os.Chmod(staging, 0500); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	defer os.Chmod(staging, 0700)
	current := hintStatus(t, s).Hints[0]
	if err := s.LidarrAction(current.ID, current.Revision, "retry"); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	manual := hintStatus(t, s).Hints[0]
	release()
	if err := <-done; !errors.Is(err, errLidarrCleanupRecorded) || !errors.Is(err, errScanHeld) {
		t.Fatalf("cleanup failure must retain its durable hold: %v", err)
	}
	got := hintStatus(t, s).Hints[0]
	if got.State != "error" || !strings.Contains(got.Problem, "remove private scan directory") || got.ManualRevision != manual.ManualRevision || got.MissingRetries != 0 || got.SourceHash != "" || !got.Observed.IsZero() {
		t.Fatalf("later cleanup failure hid evidence or replaced manual decision: %+v", got)
	}
}

func TestLidarrLongJoinedErrorKeepsCleanupEvidence(t *testing.T) {
	err := errors.Join(errors.New(strings.Repeat("x", 2000)), scanCleanupError{errors.New("remove private scan copy: permission denied")}, scanCleanupError{errors.New("remove private scan directory: permission denied")})
	if got := boundedHintError(err); len(got) > 1024+len(" [truncated]") || !strings.Contains(got, "remove private scan copy: permission denied") || !strings.Contains(got, "remove private scan directory: permission denied") {
		t.Fatalf("cleanup evidence lost: %q", got)
	}
}

func TestLidarrInterruptedReservationDoesNotClaimMissing(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	h := hintStatus(t, s).Hints[0]
	h.State, h.MissingRetries, h.MissingRetryDue = "deferred", maxMissingSourceRetries, time.Now().Add(-time.Minute)
	s.mu.Lock()
	err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := hintStatus(t, s).Hints[0]
	if got.State != "error" || !got.MissingExhausted || strings.Contains(strings.ToLower(got.Problem), "missing") || got.SourceHash != "" || !got.Observed.IsZero() {
		t.Fatalf("interrupted open claimed an outcome: %+v", got)
	}
}

type lidarrCleanupLogGate struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *lidarrCleanupLogGate) Write(p []byte) (int, error) {
	g.once.Do(func() { close(g.entered); <-g.release })
	return len(p), nil
}

func TestLidarrCleanupFailureOrdersConcurrentManualRetry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	s, _ := testStore(t)
	defer s.Close()
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	makeMissingRetryDue(t, s, hintStatus(t, s).Hints[0])
	source(t, s, "flac")
	entered, releaseInspection := holdScanInspection(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(ctx) }()
	waitFor(t, entered)
	defer releaseInspection()
	current := hintStatus(t, s).Hints[0]
	staging := filepath.Join(s.OutputPath, ".staging")
	if err := os.Chmod(staging, 0500); err != nil {
		cancel()
		<-done
		t.Fatal(err)
	}
	defer os.Chmod(staging, 0700)
	gate := &lidarrCleanupLogGate{entered: make(chan struct{}), release: make(chan struct{})}
	oldOutput := log.Writer()
	log.SetOutput(gate)
	defer log.SetOutput(oldOutput)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate.release) }) }
	defer release()
	cancel()
	select {
	case <-gate.entered: // The directory removal has failed.
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup did not reach its failure log")
	}
	if !s.mu.TryLock() {
		release()
		<-done
		t.Fatal("logging held the store lock")
	}
	s.mu.Unlock()
	failed := hintStatus(t, s).Hints[0]
	if failed.State != "error" || !strings.Contains(failed.Problem, "remove private scan directory") {
		err := s.LidarrAction(current.ID, current.Revision, "retry")
		release()
		if drainErr := <-done; drainErr != nil {
			t.Fatal(drainErr)
		}
		if err != nil {
			t.Fatalf("unexpected manual retry error in gap: %v", err)
		}
		t.Fatalf("cleanup recording overwrote a successful manual retry: %+v", hintStatus(t, s).Hints[0])
	}
	staleErr := s.LidarrAction(current.ID, current.Revision, "retry")
	retryErr := s.LidarrAction(failed.ID, failed.Revision, "retry")
	release()
	if err := <-done; !errors.Is(err, errLidarrCleanupRecorded) || !errors.Is(err, errScanHeld) {
		t.Fatalf("cleanup failure must retain its durable hold: %v", err)
	}
	if staleErr == nil || !strings.Contains(staleErr.Error(), "path report changed") {
		t.Fatalf("stale retry not rejected: %v", staleErr)
	}
	if retryErr != nil {
		t.Fatalf("retry of visible cleanup failure failed: %v", retryErr)
	}
	if failed.SourceHash != "" || !failed.Observed.IsZero() {
		t.Fatalf("cleanup failure claimed source observation: %+v", failed)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "pending" || got.ManualRevision != got.Revision || got.InspectionFailure != "" {
		t.Fatalf("retry of visible cleanup failure lost: %+v", got)
	}
}

func TestLidarrCleanupFailureAfterSuccessfulObservation(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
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
	failed := hintStatus(t, s).Hints[0]
	if failed.State != "error" || !strings.Contains(failed.Problem, "remove private scan directory") || failed.SourceHash == "" || failed.Observed.IsZero() {
		t.Fatalf("successful observation or later cleanup error lost: %+v", failed)
	}
	if err := s.LidarrAction(failed.ID, failed.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "pending" || got.InspectionFailure != "" {
		t.Fatalf("manual retry did not persist: %+v", got)
	}
}

// cleanupMessages observes scheduler notifications without blocking the logger.
type cleanupMessages chan string

func (messages cleanupMessages) Write(p []byte) (int, error) {
	select {
	case messages <- string(p):
	default:
	}
	return len(p), nil
}

func TestLidarrCleanupFailureCannotBeRecorded(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	for _, mode := range []string{"database", "scheduled-database"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			const rel = "Artist/Album/03 Track.flac"
			recordReport(t, s, "/reported/"+rel)
			if err := s.drainLidarrHints(t.Context()); err != nil {
				t.Fatal(err)
			}
			makeMissingRetryDue(t, s, hintStatus(t, s).Hints[0])
			source(t, s, "flac")
			entered, release := holdScanInspection(t)
			d := s.Discovery()
			d.Cursor, d.State = "zzzz", "partial"
			if err := s.saveDiscovery(d); err != nil {
				t.Fatal(err)
			}
			messages := make(cleanupMessages, 32)
			oldOutput := log.Writer()
			log.SetOutput(messages)
			defer log.SetOutput(oldOutput)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			manualDone := make(chan error, 1)
			scheduledDone := make(chan error, 1)
			if mode == "database" {
				go func() { _, err := s.Scan(ctx); manualDone <- err }()
				waitFor(t, entered)
			}
			go func() { scheduledDone <- s.discover(ctx, time.Hour) }()
			if mode == "scheduled-database" {
				waitFor(t, entered)
			}
			staging := filepath.Join(s.OutputPath, ".staging")
			if err := os.Chmod(staging, 0500); err != nil {
				release()
				t.Fatal(err)
			}
			defer os.Chmod(staging, 0700)
			if _, err := s.db.Exec(`CREATE TRIGGER reject_lidarr_cleanup BEFORE UPDATE ON lidarr_hints WHEN json_extract(NEW.body,'$.InspectionFailure') IS NOT NULL BEGIN SELECT RAISE(ABORT,'synthetic cleanup persistence failure'); END`); err != nil {
				release()
				t.Fatal(err)
			}
			release()
			if mode == "database" {
				firstErr := <-manualDone
				if !errors.Is(firstErr, errLidarrCleanupPersistence) || !errors.Is(firstErr, os.ErrPermission) || !strings.Contains(firstErr.Error(), "synthetic cleanup persistence failure") {
					t.Fatalf("manual scan lost cleanup evidence: %v", firstErr)
				}
				// The first wake can meet the end of the manual scan and find it busy.
				select {
				case s.scanWake <- struct{}{}:
				default:
				}
			}
			var sawFailure, sawScheduledHold bool
			timer := time.NewTimer(5 * time.Second)
			defer timer.Stop()
			for !sawFailure || !sawScheduledHold {
				select {
				case message := <-messages:
					sawFailure = sawFailure || strings.Contains(message, "synthetic cleanup persistence failure")
					sawScheduledHold = sawScheduledHold || strings.Contains(message, "scheduled discovery:") && strings.Contains(message, errScanHeld.Error())
				case err := <-scheduledDone:
					t.Fatalf("scheduler stopped during recovery hold: %v", err)
				case <-timer.C:
					t.Fatalf("cleanup notification missing: failure=%t scheduled hold=%t", sawFailure, sawScheduledHold)
				}
			}
			// The cleanup failure wakes the scheduler once more. Its pass must not
			// overlap the later scan.
			cancel()
			if err := <-scheduledDone; err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(staging, 0700); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`DROP TRIGGER reject_lidarr_cleanup`); err != nil {
				t.Fatal(err)
			}
			before := hintStatus(t, s).Hints[0]
			beforeDiscovery := s.Discovery()
			if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
				t.Fatalf("later scan escaped the durable hold: %v", err)
			}
			if got := s.Discovery(); got != beforeDiscovery {
				t.Fatalf("held scan changed discovery: before %+v, after %+v", beforeDiscovery, got)
			}
			if after := hintStatus(t, s).Hints[0]; after != before {
				t.Fatalf("held scan changed the report: before %+v, after %+v", before, after)
			}
			if got := s.ScanStaging(); got.Matches == 0 {
				t.Fatalf("cleanup evidence disappeared from staging: %+v", got)
			}
			if err := s.LidarrAction(before.ID, before.Revision, "dismiss"); err == nil {
				t.Fatal("dismissal escaped unresolved cleanup")
			}
			recovery, err := s.ScanRecovery()
			if err != nil || len(recovery.Intents) != 1 {
				t.Fatalf("expected one durable intent: %+v, %v", recovery, err)
			}
			_, preview, err := s.PreviewScanIntent(recovery.Intents[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeScanPreview(preview, true); err != nil {
				t.Fatal(err)
			}
			if got := s.ScanStaging(); got.Matches == 0 {
				t.Fatal("acknowledgement removed staging evidence")
			}
			if err := s.LidarrAction(before.ID, before.Revision, "dismiss"); err != nil {
				t.Fatalf("dismissal after acknowledgement failed: %v", err)
			}
		})
	}
}
