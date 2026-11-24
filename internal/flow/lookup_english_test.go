package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestEnglishLookupFallbackAndLiteralQuery(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint("failure=", fail), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionNullReview(t, s)
			var stores []string
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				stores = append(stores, q.Get("country"))
				if q.Get("term") != "漢字 café <x> Artist" {
					t.Errorf("search text changed: %q", q.Get("term"))
				}
				if q.Get("country") == "US" {
					if fail {
						http.Error(w, "unavailable", http.StatusForbidden)
					} else {
						fmt.Fprint(w, `{"results":[]}`)
					}
					return
				}
				fmt.Fprint(w, collectionBody)
			})
			draft := map[string]string{"TITLE": " 漢字 café <x> ", "ARTIST": " Artist "}
			if err := s.Lookup(t.Context(), j.ID, j.Revision, draft, Query{Store: EnglishStores, By: "artist", Fresh: true}); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			want := []LookupAttempt{{"US", "empty"}, {"GB", "candidates returned"}}
			wantStores := []string{"US", "GB"}
			if fail {
				want = []LookupAttempt{{"US", "failed"}, {"GB", "not attempted"}}
				wantStores = []string{"US"}
			}
			if !reflect.DeepEqual(stores, wantStores) || !reflect.DeepEqual(got.Lookup.Attempts, want) {
				t.Fatalf("stores %v; lookup %+v", stores, got.Lookup)
			}
			if got.Selected != nil || got.Approved != nil || got.State != "review" || got.Draft["TITLE"] != draft["TITLE"] || !reflect.DeepEqual(got.Proposed, j.Proposed) {
				t.Fatal("lookup changed review authority or source text")
			}
			if !fail && (got.Lookup.Store != "GB" || len(got.Lookup.Candidates) != 1) {
				t.Fatal("GB candidates missing")
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(got, mustJob(t, s)) {
				t.Fatal("restart changed lookup evidence")
			}
		})
	}
}
