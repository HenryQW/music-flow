package flow

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestNumericCollectionSelectionDoesNotClaimUnsealedLookupNumber(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, collectionBody) })
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	// Historical collection seals do not cover this mutable attempt number.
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
