package flow

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestVariantRetainedListAttributionAndRetryTerms(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	q := Query{Store: JapaneseStores, By: "artist", Fresh: true}
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/search" && r.URL.Query().Get("country") == "JP" {
			fmt.Fprint(w, `{"results":[]}`)
			return true
		}
		return false
	}
	f.mu.Unlock()
	j = syntheticSearchVariant(t, s, j, q, nil)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	list := *j.Lookup
	if len(list.Candidates) == 0 || len(list.Attempts) != 3 {
		t.Fatal("missing guided list")
	}
	for i, mode := range []string{"failed", "empty"} {
		f.mu.Lock()
		f.reply = func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/search" {
				return false
			}
			if mode == "failed" {
				w.WriteHeader(403)
			} else {
				fmt.Fprint(w, `{"results":[]}`)
			}
			return true
		}
		f.mu.Unlock()
		draft := map[string]string{"TITLE": "  New  title  ", "ALBUM": "  New  album "}
		by, other := "album", "New album"
		if i == 0 {
			by, other = "artist", "New artist"
			draft["ARTIST"] = "  New  artist "
		}
		if err := s.Lookup(t.Context(), j.ID, j.Revision, draft, Query{Store: JapaneseStores, By: by, Fresh: true}); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if j.Lookup.Number != list.Number || !reflect.DeepEqual(j.Lookup.Attempts, list.Attempts) || !reflect.DeepEqual(j.Lookup.Candidates, list.Candidates) || !reflect.DeepEqual(j.Lookup.Variant, list.Variant) {
			t.Fatal("retry changed retained list attribution")
		}
		if j.SearchAttempt.Number != list.Number+i+1 || j.SearchAttempt.Title != "New title" || j.SearchAttempt.Other != other || j.SearchAttempt.By != by || j.SearchAttempt.Status != mode || f.last().Get("term") != "New title "+other {
			t.Fatalf("wrong retry provenance: %+v", j.SearchAttempt)
		}
		if status, _ := j.itunesAttempt(); status != mode {
			t.Fatalf("latest status = %q", status)
		}
	}
	lastAttempt := *j.SearchAttempt
	if _, err := s.beginReview(j.ID, j.Revision, map[string]string{"TITLE": "Later draft", "ALBUM": "Later album"}, func(*Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(*j.SearchAttempt, lastAttempt) {
		t.Fatal("later draft changed submitted attempt terms")
	}
	s.Close()
	s = reopen()
	s.Catalogue.Base = f.URL
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, list.Candidates[0].TrackID); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !strings.Contains(j.Message, "Candidate chosen from the saved search:") || strings.Contains(j.Message, fmt.Sprintf("lookup %d:", j.SearchAttempt.Number)) {
		t.Fatal("selection cited a later attempt", j.Message)
	}
}

func TestVariantAttemptNumericChronologyAndCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	failSearch, failCollection := false, false
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			if failCollection {
				w.WriteHeader(403)
			} else {
				fmt.Fprint(w, collectionBody)
			}
		} else if failSearch {
			w.WriteHeader(403)
		} else {
			fmt.Fprint(w, `{"results":[]}`)
		}
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	original := *j.Lookup
	q := Query{Store: "HK", By: "artist", Fresh: true}
	j = syntheticSearchVariant(t, s, j, q, nil)
	if err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if status, _ := j.itunesAttempt(); status != "empty" {
		t.Fatal("numeric success hid latest empty attempt", status)
	}
	if j.Lookup.Number != original.Number || !reflect.DeepEqual(j.Lookup.Attempts, original.Attempts) || j.checkCollectionEvidence() != nil {
		t.Fatal("numeric list attribution or seal changed")
	}
	failSearch = true
	if err := s.Lookup(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": " Plain  title ", "ARTIST": " Plain  artist "}, q); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if status, failure := j.itunesAttempt(); status != "failed" || failure == "" || j.SearchAttempt.Title != "Plain title" || j.SearchAttempt.Other != "Plain artist" || j.Lookup.Number != original.Number || j.checkCollectionEvidence() != nil {
		t.Fatal("plain retry after variant lost failure, terms or numeric evidence", status, failure)
	}
	failSearch = false
	lastAttempt := j.SearchAttempt.At
	if err := discover(t, s, j, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if status, _ := j.itunesAttempt(); status != "succeeded" || j.Lookup.Collection == nil || !j.Lookup.Collection.At.After(lastAttempt) {
		t.Fatal("later numeric success lost chronology", status)
	}
	failCollection = true
	if err := discover(t, s, j, true); err == nil {
		t.Fatal("failed numeric request reported success")
	}
	j = mustJob(t, s)
	if status, failure := j.itunesAttempt(); status != "failed" || failure == "" {
		t.Fatal("later numeric failure hidden", status, failure)
	}
	j = syntheticSearchVariant(t, s, j, q, nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.LookupSearchVariant(ctx, j.ID, j.Revision, nil, q, true); err == nil {
		t.Fatal("cancelled request succeeded")
	}
	j = mustJob(t, s)
	if status, _ := j.itunesAttempt(); status != "incomplete" || j.checkCollectionEvidence() != nil {
		t.Fatal("cancelled variant status hidden", status)
	}
}

func TestVariantPreviewReservationSizeLimit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-10)
	before := mustJob(t, s)
	err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, nil, SearchVariantRequest{Store: "HK", By: "artist", Direction: "t2s", Fields: map[string]SearchVariantField{"TITLE": {Chinese: true, Evidence: "Chinese"}}})
	if err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatal("oversized reservation accepted", err)
	}
	if after := mustJob(t, s); !reflect.DeepEqual(before, after) {
		t.Fatal("oversized reservation changed saved review")
	}
}

func TestPlainRetryIgnoresLegacyPlainAttempt(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"results":[]}`) })
	j.Query = &Query{Store: "HK", By: "artist"}
	j.SearchAttempt = &TextSearchAttempt{Store: "HK", By: "artist", Status: "incomplete"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	old := *j.SearchAttempt
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(*j.SearchAttempt, old) {
		t.Fatal("plain retry rewrote a legacy plain attempt")
	}
	if status, _ := j.itunesAttempt(); status != "succeeded" {
		t.Fatal("legacy attempt hid the newer ordinary result", status)
	}
}

func TestVariantSavedStateLimitIncludesRetainedEvidence(t *testing.T) {
	for _, location := range []string{"preview", "lookup", "attempt", "link snapshot"} {
		t.Run(location, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-1000)
			before := mustJob(t, s)
			p := &SearchVariantPreview{Revision: j.Revision + 1, Title: SearchVariantTerm{Original: strings.Repeat("x", 1500)}}
			switch location {
			case "preview":
				j.SearchVariantPreview = p
			case "lookup":
				j.Lookup = &Lookup{Variant: p}
			case "attempt":
				j.Query = &Query{Store: "HK", By: "artist"}
				j.SearchAttempt = &TextSearchAttempt{Variant: p}
			case "link snapshot":
				j.LinkPrior = &LinkPrior{Review: LinkReview{Lookup: &Lookup{Variant: p}}}
			}
			if err := s.save(&j); err == nil || !strings.Contains(err.Error(), "524288") {
				t.Fatal("oversized search evidence accepted", err)
			}
			if after := mustJob(t, s); !reflect.DeepEqual(before, after) {
				t.Fatal("refused save changed the saved job")
			}
		})
	}
}
