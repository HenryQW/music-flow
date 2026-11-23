package flow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

func staleRead() error {
	return fmt.Errorf("local read: %w", &os.PathError{Op: "read", Path: "synthetic.m4a", Err: syscall.ESTALE})
}

// Reuse the journal-recovery fixture, but make its new audio publishable.
func retryFixture(t *testing.T, replacement bool) (*Store, func() *Store, Job) {
	t.Helper()
	s, reopen, j := recoveryFixture(t, replacement)
	j.Approved.Tags["ISRC"] = []string{"USAAA2600001"}
	j.Approved.Verified = map[string]Verification{"ISRC": {Values: []string{"USAAA2600001"}, Evidence: "Synthetic identifier decision"}}
	stage := j.Pending.New[0].Stage
	if e := taglib.WriteTags(filepath.Join(s.OutputPath, stage), j.Approved.Published(), taglib.Clear); e != nil {
		t.Fatal(e)
	}
	h, e := rootHash(s.output, stage)
	if e != nil {
		t.Fatal(e)
	}
	j.Pending.New[0].Hash = h
	j.Profile = 2
	j.queue()
	if e = s.save(&j); e != nil {
		t.Fatal(e)
	}
	if e = s.SetSettings(0, false); e != nil {
		t.Fatal(e)
	}
	return s, reopen, j
}

func retryDue(t *testing.T, s *Store, j Job) {
	t.Helper()
	// Move only the saved deadline to the past. No clock or worker substitute.
	j.Retry.Due = time.Now().Add(-time.Second)
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
}

func TestPublicationRetryWaitRestartAndFairness(t *testing.T) {
	s, reopen, before := retryFixture(t, true)
	defer func() { s.Close() }()
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	inspectStaged = func(string) (Metadata, error) { return Metadata{}, staleRead() }
	files := recoveryFiles(t, s)
	start := time.Now()
	j := runJob(t, s)
	if j.State != "queued" || j.Retry == nil || j.Retry.Count != 1 || j.Retry.Due.Before(start.Add(5*time.Second)) || j.Retry.Due.After(time.Now().Add(5*time.Second)) {
		t.Fatalf("retry wait was not saved: %+v", j)
	}
	if !strings.Contains(j.Retry.Cause, "Identifier check: local read:") || !reflect.DeepEqual(j.Pending, before.Pending) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("failure lost the stage, cause or files")
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("worker ran before the saved deadline", e)
	}
	if e := s.Action(j.ID, before.Revision, "cancel"); e == nil {
		t.Fatal("stale cancel accepted")
	}
	if e := s.Action(j.ID, j.Revision, "cancel"); e == nil {
		t.Fatal("pending journal cancelled")
	}
	// Discovery must not change a queued retry or its deadline.
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	got := mustJob(t, s)
	if !reflect.DeepEqual(got, j) {
		t.Fatal("restart or discovery changed the saved retry")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if e := s.Run(ctx); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(mustJob(t, s), j) {
		t.Fatal("shutdown changed the saved wait")
	}
	// A fresh job waits until the saved journal has recovered.
	other := Job{Source: "other.m4a", SourceHash: before.SourceHash, ApprovedSourceHash: before.SourceHash, Approved: before.Approved, Profile: 2}
	b, e := s.input.ReadFile(before.Source)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.input.WriteFile(other.Source, b, 0600); e != nil {
		t.Fatal(e)
	}
	other.queue()
	if e = s.save(&other); e != nil {
		t.Fatal(e)
	}
	inspectStaged = inspect
	if e = s.SetSettings(0, true); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("paused worker started work", e)
	}
	if e = s.SetSettings(0, false); e != nil {
		t.Fatal(e)
	}
	otherBefore := recoveryBody(t, s, other.ID)
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("fresh job ran before the journal retry", e)
	}
	if recoveryBody(t, s, other.ID) != otherBefore {
		t.Fatal("deferral changed the fresh job")
	}
	got, e = s.Get(j.ID)
	if e != nil || !reflect.DeepEqual(got, j) {
		t.Fatal("deferral changed delayed work", e)
	}
	// Exercise the real first wait, then recover without any encoding tools.
	time.Sleep(time.Until(j.Retry.Due))
	path := os.Getenv("PATH")
	t.Setenv("PATH", "/no-audio-tools")
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
		t.Fatal("due retry did not run", e)
	}
	got, e = s.Get(j.ID)
	if e != nil || got.State != "published" || got.Attempt != 2 || got.Pending != nil || got.Profile != before.Profile || !reflect.DeepEqual(got.Approved, before.Approved) || !reflect.DeepEqual(got.FieldSources, before.FieldSources) {
		t.Fatalf("retry changed approval, corrections or profile: %+v %v", got, e)
	}
	if h, e := rootHash(s.input, got.Source); e != nil || h != before.SourceHash {
		t.Fatal("source changed", e)
	}
	if h, e := rootHash(s.output, before.Pending.New[0].Stage); e != nil || h != before.Owned[0].Hash {
		t.Fatal("retained external bytes lost", e)
	}
	events, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, event := range events {
		found = found || event.State == "queued" && strings.Contains(event.Message, "Automatic retry 1 of 3") && strings.Contains(event.Message, j.Retry.Due.Format(time.RFC3339Nano)) && strings.Contains(event.Message, j.Retry.Cause)
	}
	if !found {
		t.Fatal("history lost retry count, due time or cause")
	}
	t.Setenv("PATH", path)
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
		t.Fatal("fresh job did not run after recovery", e)
	}
	ready, e := s.Get(other.ID)
	if e != nil || ready.State != "published" {
		t.Fatal("fresh job did not publish", e, ready.Message)
	}
}

func TestPublicationRetryExhaustionAndManualReset(t *testing.T) {
	s, reopen, before := retryFixture(t, true)
	defer func() { s.Close() }()
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	inspectStaged = func(string) (Metadata, error) { return Metadata{}, staleRead() }
	files := recoveryFiles(t, s)
	for attempt := 1; attempt <= 4; attempt++ {
		start := time.Now()
		j := runJob(t, s)
		if j.Attempt != attempt || j.Retry == nil || j.Retry.Count != min(attempt, 3) {
			t.Fatalf("budget changed: %+v", j)
		}
		if attempt <= 3 {
			wait := []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}[attempt-1]
			if j.State != "queued" || j.Retry.Due.Before(start.Add(wait)) || j.Retry.Due.After(time.Now().Add(wait)) {
				t.Fatalf("wrong wait: %+v", j.Retry)
			}
		} else if j.State != "failed" || !strings.Contains(j.Message, "budget exhausted") || !strings.Contains(j.Message, "Check and retry") || !strings.Contains(j.Message, j.Retry.Cause) {
			t.Fatalf("exhaustion lost actionable cause: %+v", j)
		}
		s.Close()
		s = reopen()
		if !reflect.DeepEqual(mustJob(t, s), j) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
			t.Fatal("restart changed budget, deadline or evidence")
		}
		if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
			t.Fatal("delayed or exhausted job ran", e)
		}
		if attempt <= 3 {
			retryDue(t, s, j)
		}
	}
	j := mustJob(t, s)
	if e := s.Action(j.ID, before.Revision, "retry"); e == nil {
		t.Fatal("stale retry reset budget")
	}
	if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Retry != nil || j.State != "queued" || !reflect.DeepEqual(j.Approved, before.Approved) || j.Profile != before.Profile {
		t.Fatal("manual retry lost approval or failed to reset budget")
	}
	j = runJob(t, s)
	if j.Retry.Count != 1 {
		t.Fatal("new explicit operation did not get a fresh budget")
	}
	retryDue(t, s, j)
	inspectStaged = inspect
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Retry != nil || j.Profile != s.Settings().Profile || !reflect.DeepEqual(j.Approved, before.Approved) {
		t.Fatal("rebuild did not reset only its retry budget and profile")
	}
}

func TestPublicationRetryRejectsNonTransient(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		state string
	}{
		{"message", errors.New("ESTALE: stale file handle, changed missing collision"), "failed"},
		{"permission", &os.PathError{Op: "read", Path: "synthetic", Err: syscall.EACCES}, "failed"},
		{"disk-full", syscall.ENOSPC, "failed"},
		{"mixed", errors.Join(staleRead(), syscall.EIO), "failed"},
		{"hold", fmt.Errorf("outer: %w", safetyHold{staleRead()}), "held"},
		{"joined-hold", errors.Join(staleRead(), safetyHold{errors.New("source changed")}), "held"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen, before := retryFixture(t, false)
			defer func() { s.Close() }()
			inspect := inspectStaged
			defer func() { inspectStaged = inspect }()
			inspectStaged = func(string) (Metadata, error) { return Metadata{}, tc.err }
			files := recoveryFiles(t, s)
			j := runJob(t, s)
			if j.State != tc.state || j.Retry != nil || !reflect.DeepEqual(j.Pending, before.Pending) || !strings.Contains(j.Message, tc.err.Error()) {
				t.Fatalf("non-transient retried or lost cause: %+v", j)
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(mustJob(t, s), j) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("restart changed failed work or files")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("non-transient failure retried", e)
			}
		})
	}
}

func TestPublicationRetryJournalBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name        string
		replacement bool
		moves       int
	}{
		{"first-unused", false, 0}, {"first-audio", false, 1},
		{"replacement-unused", true, 0}, {"replacement-audio", true, 1},
		{"new-set", true, 2}, {"retired", true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen, before := retryFixture(t, tc.replacement)
			defer func() { s.Close() }()
			if e := s.SetSettings(7, false); e != nil {
				t.Fatal(e)
			}
			inspect := inspectStaged
			defer func() { inspectStaged = inspect }()
			inspectStaged = func(string) (Metadata, error) {
				for i := 0; i < min(tc.moves, 2); i++ {
					f := before.Pending.New[i]
					flag := uint(unix.RENAME_NOREPLACE)
					if tc.replacement && i == 0 {
						flag = unix.RENAME_EXCHANGE
					}
					if e := move(s.output, f.Stage, f.Path, flag); e != nil {
						t.Fatal(e)
					}
				}
				if tc.moves == 3 {
					if e := move(s.output, before.Pending.Old[1].Path, filepath.Join(before.Pending.Directory, "obsolete-1"), unix.RENAME_NOREPLACE); e != nil {
						t.Fatal(e)
					}
				}
				return Metadata{}, staleRead()
			}
			j := runJob(t, s)
			if j.State != "queued" || j.Retry == nil || !reflect.DeepEqual(j.Pending, before.Pending) || !reflect.DeepEqual(j.Owned, before.Owned) {
				t.Fatalf("boundary lost journal: %+v", j)
			}
			files := recoveryFiles(t, s)
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(mustJob(t, s), j) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("restart changed interrupted evidence")
			}
			retryDue(t, s, j)
			inspectStaged = inspect
			// New mono Settings must not change the saved stages or require an encode.
			t.Setenv("PATH", "/no-audio-tools")
			j = runJob(t, s)
			if j.State != "published" || j.Pending != nil || j.Attempt != 2 || !reflect.DeepEqual(j.Approved, before.Approved) || j.Profile != before.Profile {
				t.Fatalf("journal did not recover: %+v", j)
			}
			for _, f := range before.Pending.New {
				if e := checkHash(s.output, f.Path, f.Hash, "new bytes changed"); e != nil {
					t.Fatal(e)
				}
			}
			if tc.replacement {
				if e := checkHash(s.output, before.Pending.New[0].Stage, before.Owned[0].Hash, "external backup lost"); e != nil {
					t.Fatal(e)
				}
			}
			for _, path := range []string{"library/unrelated", ".staging/held/unknown"} {
				full := filepath.Join(s.OutputPath, path)
				if b, e := os.ReadFile(full); e != nil || string(b) != files[full].Bytes {
					t.Fatal("unrelated bytes changed", e)
				}
			}
		})
	}
}

func TestPublicationRetryShutdownBudget(t *testing.T) {
	for _, result := range []string{"transient", "hold", "permanent", "interrupted", "tool", "active-restart"} {
		t.Run(result, func(t *testing.T) {
			s, reopen, j := retryFixture(t, false)
			defer func() { s.Close() }()
			j.Retry = &PublicationRetry{Count: 2, Due: time.Now().UTC().Add(-time.Second), Cause: "Earlier local failure"}
			if result == "active-restart" {
				j.State = "active"
			}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			if result != "active-restart" {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				inspect := inspectStaged
				defer func() { inspectStaged = inspect }()
				inspectStaged = func(string) (Metadata, error) {
					if result == "tool" {
						timer := time.AfterFunc(100*time.Millisecond, cancel)
						defer timer.Stop()
						_, e := tool(ctx, "sleep", "30")
						return Metadata{}, e
					}
					cancel()
					switch result {
					case "transient":
						return Metadata{}, staleRead()
					case "hold":
						return Metadata{}, safetyHold{staleRead()}
					case "permanent":
						return Metadata{}, syscall.EACCES
					default:
						return Metadata{}, ctx.Err()
					}
				}
				if ran, e := s.ProcessOne(ctx); !ran || e != nil {
					t.Fatal("shutdown result was not saved", e)
				}
				j = mustJob(t, s)
			}
			s.Close()
			s = reopen()
			got := mustJob(t, s)
			wantState, wantCount := "queued", 2
			if result == "transient" {
				wantCount = 3
				if !got.Retry.Due.After(time.Now()) {
					t.Fatal("shutdown bypassed transient backoff")
				}
			}
			if result == "hold" {
				wantState = "held"
			}
			if result == "permanent" {
				wantState = "failed"
			}
			if got.State != wantState || got.Retry.Count != wantCount || !reflect.DeepEqual(got.Retry, j.Retry) || result != "active-restart" && got.Message != j.Message {
				t.Fatalf("shutdown or restart changed budget or hold: %+v", got)
			}
		})
	}
}

func TestPublicationRetrySaveFailureStops(t *testing.T) {
	for _, point := range []string{"active", "journal", "retry", "history"} {
		t.Run(point, func(t *testing.T) {
			s, reopen, j := retryFixture(t, false)
			defer func() { s.Close() }()
			if point == "journal" {
				j.Pending = nil
				if e := s.save(&j); e != nil {
					t.Fatal(e)
				}
			}
			inspect := inspectStaged
			defer func() { inspectStaged = inspect }()
			calls := 0
			inspectStaged = func(string) (Metadata, error) { calls++; return Metadata{}, staleRead() }
			when := "json_extract(NEW.body, '$.State') = 'active'"
			switch point {
			case "journal":
				when = "json_extract(NEW.body, '$.Pending') IS NOT NULL"
			case "retry":
				when = "json_extract(NEW.body, '$.Retry') IS NOT NULL"
			}
			query := "CREATE TRIGGER retry_failure BEFORE UPDATE ON jobs WHEN " + when + " BEGIN SELECT RAISE(ABORT, 'synthetic save failure'); END"
			if point == "history" {
				query = "CREATE TRIGGER retry_failure BEFORE INSERT ON history WHEN NEW.state = 'queued' BEGIN SELECT RAISE(ABORT, 'synthetic history failure'); END"
			}
			if _, e := s.db.Exec(query); e != nil {
				t.Fatal(e)
			}
			if _, e := s.ProcessOne(t.Context()); e == nil || !strings.Contains(e.Error(), "synthetic") {
				t.Fatal("database failure did not stop worker", e)
			}
			if len(s.processing) != 0 || processingStages(t, s)[j.ID] != "" {
				t.Fatal("failed reservation, journal or result save leaked a live stage")
			}
			got := mustJob(t, s)
			if got.Retry != nil || (point != "active" && got.State != "active") || point == "journal" && (got.Pending != nil || calls != 0) {
				t.Fatalf("failed save scheduled in-memory work: %+v calls=%d", got, calls)
			}
			if point != "active" {
				if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
					t.Fatal("unsaved retry ran", e)
				}
			}
			if _, e := s.db.Exec("DROP TRIGGER retry_failure"); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			got = mustJob(t, s)
			if got.State != "queued" || got.Retry != nil || len(s.processing) != 0 {
				t.Fatal("restart did not use last committed state without live progress")
			}
		})
	}
}

// Seed a previous operation's spent budget without changing its state.
func savedRetry(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	j.Retry = &PublicationRetry{Count: 3, Due: time.Now().Add(time.Hour), Cause: staleRead().Error()}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	return j
}

func TestPublicationRetryBeforeJournalSafetyAndCancel(t *testing.T) {
	for _, change := range []string{"cancel", "source", "output", "approval"} {
		t.Run(change, func(t *testing.T) {
			s, reopen, j := retryFixture(t, true)
			defer func() { s.Close() }()
			j.Pending = nil
			j = savedRetry(t, s, j)
			before := j
			if change == "cancel" {
				retryDue(t, s, j)
				j = mustJob(t, s)
				if e := s.SetSettings(0, true); e != nil {
					t.Fatal(e)
				}
				if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
					t.Fatal("paused due retry started", e)
				}
				if e := s.Action(j.ID, before.Revision, "cancel"); e == nil {
					t.Fatal("stale cancel accepted")
				}
				if e := s.Action(j.ID, j.Revision, "cancel"); e != nil {
					t.Fatal(e)
				}
				s.Close()
				s = reopen()
				j = mustJob(t, s)
				if j.State != "skipped" || j.Retry != nil || j.SkippedSourceHash != before.SourceHash {
					t.Fatal("cancel did not persist or reset budget")
				}
				if e := s.Action(j.ID, j.Revision, "review"); e != nil {
					t.Fatal(e)
				}
				j = savedRetry(t, s, mustJob(t, s))
				if e := s.Approve(j.ID, j.Revision, *j.Approved, "Same synthetic release", true, false, false, true, j.Profile); e != nil {
					t.Fatal(e)
				}
				j = mustJob(t, s)
				if j.State != "queued" || j.Retry != nil || j.Profile != before.Profile || !reflect.DeepEqual(j.Approved, before.Approved) {
					t.Fatal("new approval did not reset the retry or preserve metadata")
				}
				return
			}
			switch change {
			case "source":
				if e := s.input.WriteFile(j.Source, []byte("unapproved source"), 0600); e != nil {
					t.Fatal(e)
				}
			case "output":
				if e := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); e != nil {
					t.Fatal(e)
				}
			case "approval":
				j.ApprovedSourceHash = "another version"
			}
			retryDue(t, s, j)
			j = runJob(t, s)
			want := "held"
			if change == "approval" {
				want = "review"
			}
			if j.State != want || !reflect.DeepEqual(j.Owned, before.Owned) || !reflect.DeepEqual(j.Approved, before.Approved) || j.Profile != before.Profile {
				t.Fatalf("retry bypassed safety: %+v", j)
			}
			if change == "output" {
				if b, e := s.output.ReadFile(j.Owned[0].Path); e != nil || string(b) != "external edit" {
					t.Fatal("external edit lost", e)
				}
			} else if e := checkOwned(s.output, before.Owned); e != nil {
				t.Fatal("previous output lost", e)
			}
		})
	}
}

func TestPublicationRetryRechecksJournalSafety(t *testing.T) {
	for _, change := range []string{"identifiers", "edited-output", "collision", "stage"} {
		t.Run(change, func(t *testing.T) {
			s, reopen, j := retryFixture(t, change != "collision")
			defer func() { s.Close() }()
			if change == "identifiers" {
				// An older journal can contain an identifier without verification.
				j.Approved.Verified = nil
				if e := s.save(&j); e != nil {
					t.Fatal(e)
				}
			}
			inspect := inspectStaged
			defer func() { inspectStaged = inspect }()
			inspectStaged = func(string) (Metadata, error) { return Metadata{}, staleRead() }
			j = runJob(t, s)
			if j.State != "queued" || j.Retry == nil {
				t.Fatal("transient not queued")
			}
			switch change {
			case "edited-output", "collision":
				if e := s.output.WriteFile(j.Pending.New[0].Path, []byte("external bytes"), 0600); e != nil {
					t.Fatal(e)
				}
			case "stage":
				if e := s.output.Remove(j.Pending.New[0].Stage); e != nil {
					t.Fatal(e)
				}
			}
			files := recoveryFiles(t, s)
			retryDue(t, s, j)
			inspectStaged = inspect
			got := runJob(t, s)
			if got.State != "held" || !reflect.DeepEqual(got.Pending, j.Pending) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatalf("retry bypassed journal safety: %+v", got)
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(mustJob(t, s), got) {
				t.Fatal("restart released hold")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("hold automatically retried", e)
			}
		})
	}
}
