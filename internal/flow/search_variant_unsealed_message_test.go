package flow

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestTextSearchFailureDoesNotCiteUnsealedNumericLookupNumber(t *testing.T) {
	for _, guided := range []bool{false, true} {
		t.Run(fmt.Sprintf("guided=%t", guided), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/lookup" {
					fmt.Fprint(w, collectionBody)
				} else {
					w.WriteHeader(http.StatusForbidden)
				}
			})
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			j.Lookup.Number = 999
			if err := j.checkCollectionEvidence(); err != nil {
				t.Fatal("fixture changed sealed evidence", err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			q := Query{Store: "HK", By: "artist", Fresh: true}
			var err error
			if guided {
				j = syntheticSearchVariant(t, s, j, q, nil)
				err = s.LookupSearchVariant(t.Context(), j.ID, j.Revision, nil, q, true)
			} else {
				err = s.Lookup(t.Context(), j.ID, j.Revision, nil, q)
			}
			if err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.SearchAttempt == nil || j.SearchAttempt.Status != "failed" {
				t.Fatal("failure was not recorded")
			}
			for name, message := range map[string]string{"message": j.Message, "lookup": j.Lookup.Failure, "attempt": j.SearchAttempt.Failure} {
				if strings.Contains(message, "1000") || !strings.Contains(message, "failed") {
					t.Fatalf("%s cites an unsealed number or hides the failure: %q", name, message)
				}
			}
		})
	}
}
