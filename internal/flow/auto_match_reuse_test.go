package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAutoMatchSearchRetainsOrderedProviderLists(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.MusicBrainz.interval = 0
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"Other","artistName":"Different","collectionName":"Album"},{"wrapperType":"track","kind":"song","trackId":3,"collectionId":4,"trackName":"Song","artistName":"Artist","collectionName":"Album"}]}`), nil
	})
	s.MusicBrainz.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"count":2,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"Other","artist-credit":[{"name":"Different"}]},{"id":"22222222-2222-4222-8222-222222222222","title":"Song","artist-credit":[{"name":"Artist"}]}]}`), nil
	})
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}}}}
	result, err := s.searchAutoMatch(context.Background(), j)
	if err != nil || len(result.Searches) != 2 {
		t.Fatalf("searches: %+v %v", result.Searches, err)
	}
	a, b := result.Searches[0], result.Searches[1]
	if a.Provider != "iTunes" || a.Store == "" || a.Query != "Song Artist" || len(a.ITunes) != 2 || a.ITunes[0].Title != "Other" || a.ITunes[1].Title != "Song" || b.Provider != "MusicBrainz" || b.Title != "Song" || b.Artist != "Artist" || len(b.Recordings) != 2 || b.Recordings[0].Title != "Other" || b.Recordings[1].Title != "Song" {
		t.Fatalf("ordered results lost: %+v", result.Searches)
	}
	if len(result.Candidates) != 2 {
		t.Fatalf("plausibility changed: %+v", result.Candidates)
	}
}

func TestAutoMatchHistoryReuseOffline(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := autoQueueJob(t, s, "search-history.flac")
	j.Draft = map[string]string{"TITLE": "manual correction"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	originalDraft := map[string]string{"TITLE": "manual correction"}
	var calls int
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		calls++
		song := fmt.Sprintf("Attempt %d", calls)
		status := "retry"
		if calls == 2 {
			status = "exhausted"
		}
		return AutoMatchResult{Status: status, Searches: []AutoMatchSearch{
			{Provider: "iTunes", Store: "us", Title: "Song", Artist: "Artist", Query: "Song Artist", ITunes: []Candidate{{TrackID: int64(calls), CollectionID: 5, Store: "us", Title: song, Artist: "Artist", Album: "Album"}}},
			{Provider: "MusicBrainz", Title: "Song", Artist: "Artist", Query: `recording:"Song" AND artist:"Artist"`, Recordings: []RecordingSearchResult{{ID: "11111111-1111-4111-8111-111111111111", Title: song, Artist: "Artist"}}},
		}}, nil
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE auto_match_results SET due=0 WHERE job=?", j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	_, history, _, err := s.AutoMatchHistory(j.ID, 0)
	if err != nil || len(history) != 2 || history[0].Result.Searches[1].Recordings[0].Title != "Attempt 2" || history[1].Result.Searches[1].Recordings[0].Title != "Attempt 1" || history[0].Revision != j.Revision {
		t.Fatalf("history: %+v %v", history, err)
	}
	if _, err := s.db.Exec("INSERT INTO auto_match_history(lifetime,source_hash,revision,at,body) VALUES((SELECT id FROM job_lifetimes WHERE job=?),?,?,?,?)", j.ID, j.SourceHash, j.Revision, 1, `{"Status":"exhausted","Searches":[{"Provider":"MusicBrainz","Recordings":[{"ID":"11111111-1111-4111-8111-111111111111","Title":"Old"}]}]}`); err != nil {
		t.Fatal(err)
	}
	var legacy int64
	if err := s.db.QueryRow("SELECT max(id) FROM auto_match_history").Scan(&legacy); err != nil {
		t.Fatal(err)
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, legacy, 0); err == nil {
		t.Fatal("legacy entry without matching inputs accepted")
	}
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	s.MusicBrainz.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision+1, history[1].ID, 1); err == nil {
		t.Fatal("stale revision accepted")
	}
	originalDuration := j.Duration
	j.Duration++
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, history[1].ID, 1); err == nil {
		t.Fatal("changed matching inputs accepted")
	}
	j.Duration = originalDuration
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, history[1].ID, 1); err != nil {
		t.Fatal(err)
	}
	j, err = s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(j.Draft, originalDraft) || j.RecordingSearch.Results[0].Title != "Attempt 1" {
		t.Fatalf("restored wrong result or edit: %+v", j)
	}
	pick := j.RecordingSearch.ResultToken() + ":" + j.RecordingSearch.Results[0].ID
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, pick, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.RecordingObservation() == nil || j.RecordingObservation().Result.Title != "Attempt 1" || !reflect.DeepEqual(j.Draft, originalDraft) {
		t.Fatal("offline selection lost result or draft")
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, history[0].ID, 1); err == nil {
		t.Fatal("existing observation replaced")
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, history[0].ID, 0); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.Lookup.Candidates[0].Title != "Attempt 2" || !reflect.DeepEqual(j.Draft, originalDraft) {
		t.Fatal("iTunes list or manual edit lost")
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, history[1].ID, 0); err == nil {
		t.Fatal("changed source accepted")
	}
}

func TestAutoMatchProviderReturnsMoreThanRequested(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "extra-results.flac")
	j.Proposed.Tags["TITLE"] = []string{"Song"}
	j.Proposed.Tags["ARTIST"] = []string{"Artist"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	var rows []string
	for i := 1; i <= 26; i++ {
		rows = append(rows, fmt.Sprintf(`{"wrapperType":"track","kind":"song","trackId":%d,"collectionId":2,"trackName":"Song","artistName":"Artist","collectionName":"Album"}`, i))
	}
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"results":[` + strings.Join(rows, ",") + `]}`), nil
	})
	s.MusicBrainz.interval = 0
	s.MusicBrainz.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	s.autoMatchSearch = s.searchAutoMatch
	if err := s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "exhausted" || !strings.Contains(got.Summary, "incomplete") {
		t.Fatalf("status: %+v", got)
	}
	_, history, _, err := s.AutoMatchHistory(j.ID, 0)
	if err != nil || len(history) != 1 || len(history[0].Result.Searches) < 1 || len(history[0].Result.Searches[0].ITunes) != 26 || history[0].Result.Searches[0].Failure != "" {
		t.Fatalf("provider results were lost: %+v %v", history, err)
	}
	if err := s.ReuseAutoMatchSearch(j.ID, j.Revision, history[0].ID, 0); err != nil {
		t.Fatal(err)
	}
	j, err = s.Get(j.ID)
	if err != nil || j.Lookup == nil || len(j.Lookup.Candidates) != 26 {
		t.Fatalf("restored list: %+v %v", j.Lookup, err)
	}
}
