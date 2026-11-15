package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestCollectionCorruptEvidenceBlocksTextSearch(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, collectionBody)
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Lookup.Candidates[0].Artist','Corrupted') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err == nil {
		t.Error("text search accepted changed numeric collection evidence")
	}
	after, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, after) {
		t.Fatal("text search dispatched or overwrote changed collection evidence")
	}
}
