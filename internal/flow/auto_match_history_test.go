package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAutoMatchHistoryKeepsExactCompletedEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := autoQueueJob(t, s, "history.flac")
	originalHash := j.SourceHash
	long := strings.Repeat("candidate", 100)
	want := AutoMatchResult{Status: "matched", Summary: long, Attempts: []string{long}, Candidates: []string{long}}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		return AutoMatchResult{Status: want.Status, Summary: want.Summary, Attempts: append([]string(nil), want.Attempts...), Candidates: append([]string(nil), want.Candidates...)}, nil
	}
	if err := s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Invalidating the disposable result must leave its history intact.
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("new source"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" {
		t.Fatalf("status after source change: %+v", got)
	}
	j.SourceHash, _ = fileHash(filepath.Join(s.InputPath, j.Source))
	j.Proposed.Tags["TITLE"] = []string{"new title"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	wantSecond := AutoMatchResult{Status: "exhausted", Summary: "no match", Attempts: []string{"provider search"}}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) { return wantSecond, nil }
	for i := 0; i < 2; i++ {
		if err := s.autoMatchOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	s = reopen()
	_, entries, older, err := s.AutoMatchHistory(j.ID, 0)
	if err != nil || older || len(entries) != 2 {
		t.Fatalf("history: %+v older=%v error=%v", entries, older, err)
	}
	if entries[0].SourceHash != j.SourceHash || entries[1].SourceHash != originalHash || entries[0].Revision != j.Revision || entries[0].At.IsZero() || entries[1].At.IsZero() || !reflect.DeepEqual(entries[0].Result, wantSecond) || !reflect.DeepEqual(entries[1].Result, want) {
		t.Fatalf("history lost evidence: %+v", entries)
	}
}

func TestAutoMatchHistorySaveIsAtomic(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "atomic.flac")
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		return AutoMatchResult{Status: "matched", Summary: "complete"}, nil
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_match_history BEFORE INSERT ON auto_match_history BEGIN SELECT RAISE(ABORT, 'history failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.autoMatchOne(t.Context()); err == nil {
		t.Fatal("expected history write failure")
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" {
		t.Fatalf("queue save escaped rollback: %+v", got)
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_match_history"); err != nil {
		t.Fatal(err)
	}
	if err := s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, entries, _, err := s.AutoMatchHistory(j.ID, 0)
	if err != nil || len(entries) != 1 {
		t.Fatalf("history after retry: %+v %v", entries, err)
	}
}

func TestAutoMatchHistoryPaginationAndLegacy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "pages.flac")
	// Existing disposable results have no trustworthy historical revision or time.
	if _, err := s.db.Exec("INSERT INTO auto_match_results VALUES(?,?,?,?,?,?,?,?)", j.ID, "legacy", "matched", `{"Status":"matched"}`, 1, 0, 0, "legacy"); err != nil {
		t.Fatal(err)
	}
	_, entries, older, err := s.AutoMatchHistory(j.ID, 0)
	if err != nil || older || len(entries) != 0 {
		t.Fatalf("legacy result presented as history: %+v %v", entries, err)
	}
	for i := 0; i < autoMatchHistoryPageSize+1; i++ {
		if _, err := s.db.Exec("INSERT INTO auto_match_history(lifetime,source_hash,revision,at,body) VALUES((SELECT id FROM job_lifetimes WHERE job=?),?,?,?,?)", j.ID, j.SourceHash, j.Revision, i+1, fmt.Sprintf(`{"Status":"exhausted","Summary":"%d"}`, i)); err != nil {
			t.Fatal(err)
		}
	}
	_, entries, older, err = s.AutoMatchHistory(j.ID, 0)
	if err != nil || !older || len(entries) != autoMatchHistoryPageSize {
		t.Fatalf("first page: %d %v %v", len(entries), older, err)
	}
	_, next, older, err := s.AutoMatchHistory(j.ID, entries[len(entries)-1].ID)
	if err != nil || older || len(next) != 1 || next[0].Result.Summary != "0" {
		t.Fatalf("second page: %+v %v %v", next, older, err)
	}
}
