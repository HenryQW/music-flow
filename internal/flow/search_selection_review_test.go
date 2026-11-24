package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestGuidedSelectionKeepsSubmittedDraftWhenCancelled(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	q := Query{Store: "HK", By: "artist"}
	j = syntheticSearchVariant(t, s, j, q, map[string]string{"TITLE": "繁體"})
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": "繁體"}, q, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Select(ctx, j.ID, j.Revision, map[string]string{"TITLE": "Unfinished review edit", NoteField: "Independent identity note"}, 101); err == nil {
		t.Fatal("cancelled selection unexpectedly completed")
	}
	got := jobAt(t, s, j.Source)
	if got.Shown("TITLE") != "Unfinished review edit" || got.DraftNote != "Independent identity note" || got.Selected != nil || got.Approved != nil {
		t.Fatalf("cancelled selection lost draft or changed authority: title=%q note=%q selected=%v approved=%v", got.Shown("TITLE"), got.DraftNote, got.Selected != nil, got.Approved != nil)
	}
}

func TestGuidedSelectionRetainsExactOriginalSearchRow(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		title := "Search row title"
		song := fmt.Sprintf(`{"wrapperType":"track","kind":"song","trackId":101,"collectionId":100,"trackName":%q,"artistName":"Synthetic artist","collectionName":"Synthetic album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000}`, title)
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionType":"Album","collectionId":100,"artistName":"Synthetic artist","collectionName":"Synthetic album","trackCount":1},`+song+`]}`)
		} else {
			fmt.Fprint(w, `{"results":[`+song+`]}`)
		}
		return true
	}
	f.mu.Unlock()
	j, _ := lookupSource(t, s, f)
	q := Query{Store: "HK", By: "artist"}
	draft := map[string]string{"TITLE": "繁體"}
	j = syntheticSearchVariant(t, s, j, q, draft)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, draft, q, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.Lookup.Candidates) != 1 {
		t.Fatal("synthetic search result missing")
	}
	searched := j.Lookup.Candidates[0]
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, searched.TrackID); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Selected == nil || j.Selected.Title != "Search row title" || j.Selected.SearchVariant == nil {
		t.Fatal("confirmed selection missing")
	}
	body, err := json.Marshal(j.Selected)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct{ SearchResult *Candidate }
	if err := json.Unmarshal(body, &saved); err != nil || saved.SearchResult == nil || !reflect.DeepEqual(*saved.SearchResult, searched) {
		t.Fatalf("selected provenance lost exact search row: %s", body)
	}
	changed := searched
	changed.Title = "Later different search row"
	legacy := j
	legacySelection := *j.Selected
	legacySelection.SearchResult = nil
	legacy.Selected = &legacySelection
	if legacy.CandidateChosen(changed) {
		t.Fatal("guided selection without a saved search row marked a changed candidate as chosen")
	}
	if !j.CandidateChosen(searched) || j.CandidateChosen(changed) {
		t.Fatal("candidate chosen indicator does not match exact original search row")
	}
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		fmt.Fprint(w, `{"results":[{"wrapperType":"track","kind":"song","trackId":101,"collectionId":100,"trackName":"Later different search row","artistName":"Synthetic artist","collectionName":"Synthetic album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000}]}`)
		return true
	}
	f.mu.Unlock()
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.Lookup.Candidates) != 1 || j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("later changed result was incorrectly marked as chosen")
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	body, err = json.Marshal(j.Selected)
	if err != nil || json.Unmarshal(body, &saved) != nil || saved.SearchResult == nil || !reflect.DeepEqual(*saved.SearchResult, searched) {
		t.Fatal("restart lost original search row")
	}
}

func TestGuidedSelectionRejectsDifferentReleaseSong(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		title := "Search row title"
		if r.URL.Path == "/lookup" {
			title = "Different release song"
		}
		song := fmt.Sprintf(`{"wrapperType":"track","kind":"song","trackId":101,"collectionId":100,"trackName":%q,"artistName":"Synthetic artist","collectionName":"Synthetic album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000}`, title)
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionType":"Album","collectionId":100,"artistName":"Synthetic artist","collectionName":"Synthetic album","trackCount":1},`+song+`]}`)
		} else {
			fmt.Fprint(w, `{"results":[`+song+`]}`)
		}
		return true
	}
	f.mu.Unlock()
	j, _ := lookupSource(t, s, f)
	q := Query{Store: "HK", By: "artist"}
	j = syntheticSearchVariant(t, s, j, q, nil)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 101); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected != nil || j.Approved != nil || !strings.Contains(j.Lookup.Failure, "release details differ from the displayed result") {
		t.Fatal("guided selection accepted a different release song")
	}
}
