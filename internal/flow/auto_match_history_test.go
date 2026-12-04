package flow

import (
	"context"
	"encoding/json"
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

func TestAutoMatchOversizedHistoryKeepsActionableResults(t *testing.T) {
	for _, tc := range []struct {
		provider string
		size     int
	}{
		{"iTunes", autoMatchHistoryBytes + 1},
		{"MusicBrainz", autoMatchHistoryListBytes + 1},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			provider := tc.provider
			s, _ := testStore(t)
			defer s.Close()
			j := autoQueueJob(t, s, "large-history.flac")
			huge := strings.Repeat("x", tc.size)
			search := AutoMatchSearch{Provider: provider, Store: "US", Title: "Song", Artist: "Artist", Query: "Song Artist"}
			if provider == "iTunes" {
				search.ITunes = []Candidate{{Title: huge}, {Title: "kept", Artist: "Artist", TrackID: 1, CollectionID: 2, Store: "US"}}
			} else {
				search.Recordings = []RecordingSearchResult{{Title: huge}, {ID: "11111111-1111-4111-8111-111111111111", Title: "kept", Artist: "Artist"}}
			}
			calls := 0
			s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
				calls++
				return AutoMatchResult{Status: "exhausted", Searches: []AutoMatchSearch{search}}, nil
			}
			if err := s.autoMatchOne(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := s.autoMatchOne(t.Context()); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || autoQueueStatus(t, s, j.ID).Status != "exhausted" {
				t.Fatalf("attempt repeated: %d", calls)
			}
			_, entries, _, err := s.AutoMatchHistory(j.ID, 0)
			if err != nil || len(entries) != 1 {
				t.Fatalf("history: %v %v", len(entries), err)
			}
			result := entries[0].Result
			if !result.HistoryTruncated || result.OmittedSearches != 0 || len(result.Searches) != 1 || result.Searches[0].Omitted != 1 {
				t.Fatalf("incorrect omission state: %+v", result)
			}
			if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, entries[0].ID, 0); err != nil {
				t.Fatal(err)
			}
			j, err = s.Get(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if provider == "iTunes" {
				if j.Lookup == nil || j.Lookup.HistoryOmitted != 1 || len(j.Lookup.Candidates) != 1 || j.Lookup.Candidates[0].Title != "kept" {
					t.Fatalf("lookup: %+v", j.Lookup)
				}
			} else if j.RecordingSearch == nil || j.RecordingSearch.HistoryOmitted != 1 || len(j.RecordingSearch.Results) != 1 || j.RecordingSearch.Results[0].Title != "kept" {
				t.Fatalf("recordings: %+v", j.RecordingSearch)
			}
		})
	}
}

func TestAutoMatchHistoryBoundsPageBodies(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "large-pages.flac")
	insert := func(body string) {
		t.Helper()
		if _, err := s.db.Exec("INSERT INTO auto_match_history(lifetime,source_hash,revision,at,body) VALUES((SELECT id FROM job_lifetimes WHERE job=?),?,?,?,?)", j.ID, j.SourceHash, j.Revision, 1, body); err != nil {
			t.Fatal(err)
		}
	}
	insert(`{"Status":"exhausted","Summary":"old"}`)
	insert(`{"Status":"exhausted","Summary":"` + strings.Repeat("a", autoMatchHistoryBytes+1) + `"}`)
	body := `{"Status":"exhausted","Summary":"` + strings.Repeat("a", autoMatchHistoryBytes/2) + `"}`
	insert(body)
	insert(body)
	_, first, older, err := s.AutoMatchHistory(j.ID, 0)
	if err != nil || !older || len(first) != 1 || first[0].Oversized {
		t.Fatalf("first page: %d %v %v", len(first), older, err)
	}
	_, second, older, err := s.AutoMatchHistory(j.ID, first[0].ID)
	if err != nil || older || len(second) != 3 || !second[1].Oversized || second[2].Result.Summary != "old" {
		t.Fatalf("second page: %d %v %v", len(second), older, err)
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, second[1].ID, 0); err == nil {
		t.Fatal("oversized entry reused")
	}
}

func TestAutoMatchHistoryOmittedSearchDoesNotHideLaterResults(t *testing.T) {
	result := AutoMatchResult{Status: "retry", Searches: []AutoMatchSearch{
		{Provider: "iTunes", Query: strings.Repeat("x", autoMatchHistoryListBytes+1)},
		{Provider: "MusicBrainz", Recordings: []RecordingSearchResult{{ID: "11111111-1111-4111-8111-111111111111", Title: "kept"}}},
	}, Candidates: make([]string, 150)}
	for i := range result.Candidates {
		result.Candidates[i] = fmt.Sprintf("candidate-%d", i)
	}
	body, err := boundedAutoMatchHistory(result)
	if err != nil {
		t.Fatal(err)
	}
	var saved AutoMatchResult
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.HistoryTruncated || saved.OmittedSearches != 1 || len(saved.Searches) != 1 || saved.Searches[0].Omitted != 0 || len(saved.Searches[0].Recordings) != 1 || saved.Searches[0].Recordings[0].Title != "kept" || saved.Status != "retry" || !reflect.DeepEqual(saved.Candidates, result.Candidates) {
		t.Fatalf("saved history: %+v", saved)
	}
}
