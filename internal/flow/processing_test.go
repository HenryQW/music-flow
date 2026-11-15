package flow

import (
	"context"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func processingStages(t *testing.T, s *Store) map[int64]string {
	t.Helper()
	stages := make(map[int64]string)
	if err := s.VisitJobs(func(j Job, stage string) { stages[j.ID] = stage }); err != nil {
		t.Fatal(err)
	}
	return stages
}

func waitProcessing(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("worker did not reach the blocked stage")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestProcessingStagesAndConcurrentJobs(t *testing.T) {
	s, _, first := retryFixture(t, false)
	defer s.Close()
	// Exercise normal preparation, not only journal recovery.
	first.Pending = nil
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	m := *first.Approved
	m.Tags = maps.Clone(m.Tags)
	m.Tags["TITLE"] = []string{"Second synthetic track"}
	second := Job{Source: "second.m4a", SourceHash: first.SourceHash, ApprovedSourceHash: first.SourceHash, Approved: &m, Profile: first.Profile}
	bytes, err := s.input.ReadFile(first.Source)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.input.WriteFile(second.Source, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	second.queue()
	if err = s.save(&second); err != nil {
		t.Fatal(err)
	}
	jobs := []Job{first, second}
	before := make(map[int64]int)
	for _, j := range jobs {
		events, err := s.History(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		before[j.ID] = len(events)
	}
	if err = s.SetSettings(0, true); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil || len(s.processing) != 0 {
		t.Fatal("paused queue installed a live stage", ran, err)
	}
	if err = s.SetSettings(0, false); err != nil {
		t.Fatal(err)
	}
	entered, resume := holdScanInspection(t)
	inspect := inspectStaged
	reached := make(chan struct{}, 2)
	firstGate, secondGate := make(chan struct{}), make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(firstGate) })
	releaseSecond := sync.OnceFunc(func() { close(secondGate) })
	inspectStaged = func(path string) (Metadata, error) {
		m, err := inspect(path)
		reached <- struct{}{}
		if m.Value("TITLE") == "Second synthetic track" {
			<-secondGate
		} else {
			<-firstGate
		}
		return m, err
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan error, 2)
	workers := 0
	defer func() {
		resume()
		releaseFirst()
		releaseSecond()
		for range workers {
			select {
			case err := <-results:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(10 * time.Second):
				cancel()
				t.Error("worker did not finish")
			}
		}
		inspectStaged = inspect
	}()
	start := func() {
		workers++
		go func() { _, err := s.ProcessOne(ctx); results <- err }()
	}
	start()
	waitProcessing(t, entered)
	start()
	waitProcessing(t, func() bool {
		stages := processingStages(t, s)
		return stages[first.ID] == "Audio preparation" && stages[second.ID] == "Audio preparation"
	})
	// Several stage transitions have occurred, but only reservation saved.
	checkSaved := func(saves int, message string) {
		t.Helper()
		for _, original := range jobs {
			j, err := s.Get(original.ID)
			events, historyErr := s.History(original.ID)
			if err != nil || historyErr != nil || j.Revision != original.Revision+saves || len(events) != before[j.ID]+saves || !strings.HasPrefix(j.Message, message) {
				t.Fatalf("stage transitions wrote a job or History: revision=%d events=%d: %v %v", j.Revision, len(events), err, historyErr)
			}
		}
	}
	checkSaved(1, "Preparing and validating")
	if err = s.SetSettings(0, true); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(ctx); ran || err != nil {
		t.Fatal("paused worker reserved work", ran, err)
	}
	if stages := processingStages(t, s); stages[first.ID] != "Audio preparation" || stages[second.ID] != "Audio preparation" {
		t.Fatal("pause hid entered stages", stages)
	}
	resume()
	for range 2 {
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			t.Fatal("worker never entered identifier check")
		}
	}
	if stages := processingStages(t, s); stages[first.ID] != "Identifier check" || stages[second.ID] != "Identifier check" {
		t.Fatal("distinct workers lost their stages", stages)
	}
	checkSaved(2, "Validated output:") // Only the existing journal save is new.
	// Force the completion race: an older worker must not remove a later
	// attempt's entry after releasing the save lock. Never alter reservation.
	s.mu.Lock()
	s.processing[first.ID] = processingStage{attempt: first.Attempt + 2, name: "Ownership check"}
	s.mu.Unlock()
	if stage := processingStages(t, s)[first.ID]; stage != "" {
		t.Fatal("visitor exposed a stage from another attempt", stage)
	}
	releaseFirst()
	if err = <-results; err != nil {
		t.Fatal(err)
	}
	workers--
	s.mu.Lock()
	newer, exists := s.processing[first.ID]
	s.mu.Unlock()
	if !exists || newer.attempt != first.Attempt+2 || processingStages(t, s)[second.ID] != "Identifier check" {
		t.Fatal("old cleanup erased a newer attempt or a distinct running job", newer, exists)
	}
	releaseSecond()
	if err = <-results; err != nil {
		t.Fatal(err)
	}
	workers--
	s.mu.Lock()
	_, otherExists := s.processing[second.ID]
	s.mu.Unlock()
	if otherExists {
		t.Fatal("completed distinct worker leaked a stage")
	}
	for _, j := range jobs {
		saved, err := s.Get(j.ID)
		if err != nil || saved.State != "published" || saved.Pending != nil || processingStages(t, s)[j.ID] != "" {
			t.Fatal("pause changed completion or visitor overlaid a nonactive job", err, saved.Message)
		}
	}
	s.clearProcessing(first.ID, newer.attempt)
}

func TestProcessingJournalRetryAndRestart(t *testing.T) {
	s, reopen, j := retryFixture(t, false)
	defer func() { s.Close() }()
	// Reopen an interrupted journal before exercising the actual worker.
	j.State = "active"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if len(s.processing) != 0 || processingStages(t, s)[j.ID] != "" {
		t.Fatal("restart restored live progress before reservation")
	}
	files := recoveryFiles(t, s)
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	for attempt := 1; attempt <= 2; attempt++ {
		inspectStaged = func(string) (Metadata, error) {
			if stage := processingStages(t, s)[j.ID]; stage != "Identifier check" {
				t.Errorf("journal recovery reported an unentered stage: %q", stage)
			}
			return Metadata{}, staleRead()
		}
		// Recovery never requires audio preparation, even after restart/retry.
		t.Setenv("PATH", "/no-audio-tools")
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatal(ran, err)
		}
		got, err := s.Get(j.ID)
		if err != nil || got.State != "queued" || got.Attempt != attempt || got.Retry == nil || got.Retry.Count != attempt || !strings.Contains(got.Retry.Cause, "Identifier check:") {
			t.Fatal("recovery changed retry classification or error stage", err, got.Message)
		}
		if len(s.processing) != 0 || processingStages(t, s)[j.ID] != "" || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
			t.Fatal("retry leaked live state or changed journal evidence")
		}
		s.Close()
		s = reopen()
		if len(s.processing) != 0 || processingStages(t, s)[j.ID] != "" {
			t.Fatal("restart restored transient progress")
		}
		if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
			t.Fatal("retry ran before its saved deadline", err)
		}
		retryDue(t, s, got)
	}
}
