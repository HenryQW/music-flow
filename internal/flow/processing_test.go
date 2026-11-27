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
	reached := make(chan string, 2)
	firstGate, secondGate := make(chan struct{}), make(chan struct{})
	releaseFirst := sync.OnceFunc(func() { close(firstGate) })
	releaseSecond := sync.OnceFunc(func() { close(secondGate) })
	inspectStaged = func(path string) (Metadata, error) {
		m, err := inspect(path)
		reached <- m.Value("TITLE")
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
	var firstTitle string
	select {
	case firstTitle = <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("worker never entered identifier check")
	}
	// The second worker keeps its prepared stage and waits without a journal.
	firstID, secondID := first.ID, second.ID
	if firstTitle == "Second synthetic track" {
		firstID, secondID = secondID, firstID
	}
	waitProcessing(t, func() bool {
		stages := processingStages(t, s)
		return stages[firstID] == "Identifier check" && stages[secondID] == "Waiting for publication"
	})
	one, e1 := s.Get(firstID)
	two, e2 := s.Get(secondID)
	originalRevision := map[int64]int{first.ID: first.Revision, second.ID: second.Revision}
	historyOne, h1 := s.History(firstID)
	historyTwo, h2 := s.History(secondID)
	if e1 != nil || e2 != nil || h1 != nil || h2 != nil || one.Pending == nil || two.Pending != nil || one.Revision != originalRevision[firstID]+2 || two.Revision != originalRevision[secondID]+1 || len(historyOne) != before[firstID]+2 || len(historyTwo) != before[secondID]+1 || !strings.HasPrefix(one.Message, "Validated output:") || !strings.HasPrefix(two.Message, "Preparing and validating") {
		t.Fatal("journal wait lost stage accounting", e1, e2, h1, h2, one.Revision, two.Revision, len(historyOne), len(historyTwo))
	}
	if firstID == first.ID {
		releaseFirst()
	} else {
		releaseSecond()
	}
	if err = <-results; err != nil {
		t.Fatal(err)
	}
	workers--
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("waiting worker never resumed identifier check")
	}
	if stage := processingStages(t, s)[secondID]; stage != "Identifier check" {
		t.Fatal("resumed stage missing", stage)
	}
	s.mu.Lock()
	_, firstExists := s.processing[firstID]
	s.mu.Unlock()
	one, e1 = s.Get(firstID)
	two, e2 = s.Get(secondID)
	historyOne, h1 = s.History(firstID)
	historyTwo, h2 = s.History(secondID)
	if firstExists || e1 != nil || e2 != nil || h1 != nil || h2 != nil || one.State != "published" || two.Pending == nil || one.Revision != originalRevision[firstID]+3 || two.Revision != originalRevision[secondID]+2 || len(historyOne) != before[firstID]+3 || len(historyTwo) != before[secondID]+2 || !strings.HasPrefix(two.Message, "Validated output:") {
		t.Fatal("completion or resumed journal lost processing and history accounting", firstExists, e1, e2, h1, h2, one.Revision, two.Revision, len(historyOne), len(historyTwo))
	}
	// An older completion must not clear a newer attempt's entry.
	s.mu.Lock()
	s.processing[secondID] = processingStage{attempt: two.Attempt + 1, name: "Ownership check"}
	s.mu.Unlock()
	if stage := processingStages(t, s)[secondID]; stage != "" {
		t.Fatal("visitor exposed another attempt", stage)
	}
	if secondID == first.ID {
		releaseFirst()
	} else {
		releaseSecond()
	}
	if err = <-results; err != nil {
		t.Fatal(err)
	}
	workers--
	s.mu.Lock()
	newer, exists := s.processing[secondID]
	s.mu.Unlock()
	if !exists || newer.attempt != two.Attempt+1 {
		t.Fatal("old cleanup erased a newer attempt", newer, exists)
	}
	s.mu.Lock()
	delete(s.processing, secondID)
	s.mu.Unlock()

	for _, j := range jobs {
		saved, err := s.Get(j.ID)
		if err != nil || saved.State != "published" || saved.Pending != nil || processingStages(t, s)[j.ID] != "" {
			t.Fatal("pause changed completion or visitor overlaid a nonactive job", err, saved.Message)
		}
	}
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
