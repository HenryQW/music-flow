package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestSearchReviewNumericPlainFailureRetainsAttribution(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, collectionBody)
		} else {
			w.WriteHeader(403)
		}
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := *j.Lookup
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: JapaneseStores, By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Lookup.Number != before.Number || !reflect.DeepEqual(j.Lookup.Attempts, before.Attempts) || j.Lookup.Integrity != before.Integrity || j.checkCollectionEvidence() != nil {
		t.Fatalf("numeric attribution changed: before=%d/%v after=%d/%v", before.Number, before.Attempts, j.Lookup.Number, j.Lookup.Attempts)
	}
	if status, failure := j.itunesAttempt(); status != "failed" || failure == "" || j.SearchAttempt == nil || !reflect.DeepEqual(j.SearchAttempt.Attempts, []LookupAttempt{{"JP", "failed"}, {"US", "not attempted"}, {"GB", "not attempted"}}) {
		t.Fatal("failure was not reported")
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if j.Lookup.Number != before.Number || j.Lookup.Integrity != before.Integrity || !reflect.DeepEqual(j.Lookup.Attempts, before.Attempts) || j.checkCollectionEvidence() != nil {
		t.Fatal("numeric attribution or historical seal changed after reopening")
	}
}

func TestSearchReviewLegacySealDoesNotAuthenticateAttribution(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.Lookup.Number += 7
	j.Lookup.Attempts = []LookupAttempt{{Store: "JP", Status: "empty"}}
	if j.checkCollectionEvidence() != nil {
		t.Fatal("legacy seal unexpectedly authenticates attribution")
	}
}

func TestSearchReviewCancellationRetainsCompletedStores(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	q := Query{Store: JapaneseStores, By: "artist", Fresh: true}
	j = syntheticSearchVariant(t, s, j, q, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("country") == "JP" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		cancel()
	})
	if err := s.LookupSearchVariant(ctx, j.ID, j.Revision, nil, q, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	got := mustJob(t, s)
	want := []LookupAttempt{{"JP", "empty"}, {"US", "not attempted"}, {"GB", "not attempted"}}
	if got.SearchAttempt == nil || got.SearchAttempt.Status != "incomplete" || !reflect.DeepEqual(got.SearchAttempt.Attempts, want) {
		t.Fatalf("completed storefront lost: %+v", got.SearchAttempt)
	}
}

func TestSearchReviewCompletionCapacityRecordsRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	q := Query{Store: "HK", By: "artist", Fresh: true}
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-2200)
	j = syntheticSearchVariant(t, s, j, q, nil)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		title := strings.Repeat("a", 1000)
		fmt.Fprintf(w, `{"results":[{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":%q,"artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000}]}`, title)
	})
	err := s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true)
	if err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatalf("expected capacity refusal, got %v", err)
	}
	got := mustJob(t, s)
	if got.SearchAttempt == nil || got.SearchAttempt.Status != "failed" || !strings.Contains(got.SearchAttempt.Failure, "limit") || (got.Lookup != nil && len(got.Lookup.Candidates) != 0) {
		t.Fatalf("capacity refusal not recorded safely: %+v", got.SearchAttempt)
	}
}

func TestSearchReviewOrdinaryCancellationKeepsExistingBehavior(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	q := Query{Store: JapaneseStores, By: "artist", Fresh: true}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("country") == "JP" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		cancel()
	})
	if err := s.Lookup(ctx, j.ID, j.Revision, nil, q); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	got := mustJob(t, s)
	if got.SearchAttempt != nil {
		t.Fatalf("ordinary cancellation added a search variant attempt: %+v", got.SearchAttempt)
	}
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"results":[]}`) })
	if err := s.Lookup(t.Context(), got.ID, got.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	got = mustJob(t, s)
	if status, _ := got.itunesAttempt(); status != "succeeded" {
		t.Fatal("later ordinary result hidden by interrupted attempt", status)
	}
}

func TestSearchReviewCancellationDoesNotOverwriteNewerRevision(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	q := Query{Store: JapaneseStores, By: "artist", Fresh: true}
	j = syntheticSearchVariant(t, s, j, q, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	changed := make(chan error, 1)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("country") == "JP" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		latest, err := s.Get(j.ID)
		if err == nil {
			_, err = s.beginReview(j.ID, latest.Revision, map[string]string{"TITLE": "newer edit"}, func(*Job) error { return nil })
		}
		changed <- err
		cancel()
	})
	if err := s.LookupSearchVariant(ctx, j.ID, j.Revision, nil, q, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if got.Draft["TITLE"] != "newer edit" || len(got.SearchAttempt.Attempts) != 0 {
		t.Fatal("cancellation overwrote newer revision")
	}
}

func TestSearchReviewOrdinaryCancellationAtCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-40)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("country") == "JP" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		cancel()
	})
	err := s.Lookup(ctx, j.ID, j.Revision, nil, Query{Store: JapaneseStores, By: "artist", Fresh: true})
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "524288") {
		t.Fatalf("expected cancellation without a new saved-attempt limit: %v", err)
	}
	got := mustJob(t, s)
	if got.SearchAttempt != nil || got.Query == nil {
		t.Fatal("capacity refusal changed saved attempt or discarded query")
	}
}

func TestSearchReviewNumericFailureKeepsOrdinaryCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, collectionBody)
		} else {
			w.WriteHeader(403)
		}
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	query := Query{Store: JapaneseStores, By: "artist", Fresh: true}
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, query); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.SearchAttempt == nil || j.Lookup.Failure == "" {
		t.Fatal("expected a saved separate failure before filling the record")
	}
	// Pad the ordinary failure itself so changes in provider wording do not
	// move the fixture across the optional observation's capacity boundary.
	j.SearchAttempt = nil
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-64)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, query); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if got.Lookup.Failure == "" || !got.Lookup.FailedAt.After(j.Lookup.FailedAt) || got.SearchAttempt != nil || got.Lookup.Number != j.Lookup.Number || got.checkCollectionEvidence() != nil {
		t.Fatal("capacity fallback failed to retain numeric attribution and failure")
	}
}

func TestSearchReviewNumericSelectionDoesNotAssertUnsealedNumber(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, collectionBody) })
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.Lookup.Number = 999
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if strings.Contains(j.Message, "lookup 999") || !strings.Contains(j.Message, "numeric collection") {
		t.Fatalf("selection claimed an unsealed lookup number: %s", j.Message)
	}
}
