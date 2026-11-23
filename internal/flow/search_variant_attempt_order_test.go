package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestSearchReviewKeepsSeparateAttemptWithoutChangingOrdinaryResults(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionJob(t, s)
	fail := true
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, collectionBody)
			return
		}
		if fail {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, collectionBody)
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.SearchAttempt == nil || j.SearchAttempt.Status != "failed" {
		t.Fatal("expected separate failure")
	}
	beforeAttempt := *j.SearchAttempt
	if err := discover(t, s, j, true); err != nil {
		t.Fatal("later numeric lookup", err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(j.SearchAttempt, &beforeAttempt) {
		t.Fatal("numeric lookup changed the saved text-search record")
	}
	fail = false
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if len(j.Lookup.Candidates) == 0 || !reflect.DeepEqual(j.SearchAttempt, &beforeAttempt) {
		t.Fatalf("ordinary success changed the saved separate record: %+v", j.SearchAttempt)
	}
	if status, _ := j.itunesAttempt(); status != "succeeded" {
		t.Fatalf("status %q", status)
	}
	if err := discover(t, s, j, true); err != nil {
		t.Fatal("numeric lookup after ordinary success", err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(j.SearchAttempt, &beforeAttempt) {
		t.Fatal("later numeric lookup changed the earlier text-search record")
	}
	before := *j.Lookup
	fail = true
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: JapaneseStores, By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(j.Lookup.Candidates, before.Candidates) || j.SearchAttempt == nil || j.SearchAttempt.Status != "failed" {
		t.Fatal("failed retry changed retained results or lost its text-search record")
	}
	if status, failure := j.itunesAttempt(); status != "failed" || failure == "" {
		t.Fatalf("failure not shown: %q %q", status, failure)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if !reflect.DeepEqual(j.Lookup.Candidates, before.Candidates) || j.SearchAttempt == nil || j.SearchAttempt.Status != "failed" {
		t.Fatal("retained results or the saved attempt changed after restart")
	}
}
