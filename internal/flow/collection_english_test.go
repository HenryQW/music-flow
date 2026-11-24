package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

func TestEnglishNumericCollectionFallback(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionJob(t, s)
	var stores []string
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		store := r.URL.Query().Get("country")
		stores = append(stores, store)
		if store == "US" {
			fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
			return
		}
		fmt.Fprint(w, collectionBody)
	})
	if err := s.DiscoverCollectionFallback(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), EnglishStores, "20", false); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	want := []CollectionPlanStep{{Store: "US", Status: "not listed"}, {Store: "GB", Status: "candidates"}}
	if !reflect.DeepEqual(stores, []string{"US", "GB"}) || !reflect.DeepEqual(got.Lookup.Collection.Plan, want) || got.Lookup.Collection.check(got.Lookup.CollectionIntegrity) != nil || got.Lookup.Store != "GB" || len(got.Lookup.Candidates) != 1 || got.Selected != nil || got.Approved != nil {
		t.Fatalf("unexpected collection outcome: %+v", got.Lookup)
	}
	s.Close()
	s = reopen()
	if !reflect.DeepEqual(got, mustJob(t, s)) {
		t.Fatal("restart changed collection evidence")
	}
}
