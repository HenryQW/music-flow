package flow

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestLookupFailureUsesSavedRevisionAfterUnsealedNumberChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, collectionBody)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	seal, collectionSeal := j.Lookup.Integrity, j.Lookup.CollectionIntegrity
	j.Lookup.Number = 999
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	var messages []string
	for range 2 {
		j = mustJob(t, s)
		if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if !strings.Contains(j.Message, fmt.Sprintf("review revision %d", j.Revision)) || strings.Contains(j.Message, "Lookup 100") || j.Lookup.Integrity != seal || j.Lookup.CollectionIntegrity != collectionSeal {
			t.Fatalf("unsealed number claimed or collection seal changed: %+v", j.Lookup)
		}
		messages = append(messages, j.Message)
	}
	events, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, event := range events {
		for _, message := range messages {
			if event.Message == message {
				found++
			}
		}
	}
	if messages[0] == messages[1] || found != 2 {
		t.Fatalf("repeated lookup failures not recorded separately: %q, %d events", messages, found)
	}
}
