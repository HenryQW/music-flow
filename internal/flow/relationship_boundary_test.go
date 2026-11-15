package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestRecordingRelationshipBoundary(t *testing.T) {
	raw, err := json.Marshal(syntheticRelationships(t))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, tc := range []struct{ name, old, replacement string }{
		{"recording identity", `"ID":"` + mbRecording + `"`, `"id":"wrong","ID":"` + mbRecording + `"`},
		{"recording title", `"Title":"Accepted performance"`, `"title":"hidden","TITLE":"Accepted performance"`},
		{"relationship collection", `"Relations":[`, `"relations":[],"RELATIONS":[`},
		{"type", `"Type":"performance"`, `"type":"other","TYPE":"performance"`},
		{"type identity", `"type-id":"` + performanceRelation + `"`, `"TYPE-ID":"wrong","type-id":"` + performanceRelation + `"`},
		{"direction", `"Direction":"forward"`, `"direction":"backward","DIRECTION":"forward"`},
		{"target type", `"target-type":"work"`, `"target-type":"artist","TARGET-TYPE":"work"`},
		{"source credit", `"source-credit":""`, `"source-credit":"hidden","SOURCE-CREDIT":""`},
		{"target credit", `"target-credit":""`, `"target-credit":"hidden","TARGET-CREDIT":""`},
		{"hidden attributes", `"Attributes":[]`, `"attributes":["partial"],"attribute\u017f":[]`},
		{"hidden attribute ids", `"attribute-ids":null`, `"attribute-ids":{"partial":"x"},"ATTRIBUTE-IDS":{}`},
		{"hidden attribute values", `"attribute-values":null`, `"attribute-values":{"partial":"x"},"ATTRIBUTE-VALUES":{}`},
		{"hidden attribute credits", `"attribute-credits":null`, `"attribute-credits":{"partial":"x"},"ATTRIBUTE-CREDITS":{}`},
		{"begin", `"Begin":""`, `"begin":"hidden","BEGIN":""`},
		{"end", `"End":""`, `"end":"hidden","END":""`},
		{"ended", `"Ended":false`, `"ended":true,"ENDED":false`},
		{"order", `"ordering-key":0`, `"ordering-key":1,"ORDERING-KEY":0`},
		{"merged work", `"Work":{"ID":`, `"work":{"title":"hidden"},"WORK":{"ID":`},
		{"work identity", `"ID":"` + workID + `"`, `"id":"wrong","ID":"` + workID + `"`},
		{"work title", `"Title":"Work \u003ctitle\u003e"`, `"title":"hidden","TITLE":"Work \u003ctitle\u003e"`},
		{"merged artist", `"Artist":{"ID":`, `"artist":{"name":"hidden"},"ARTIST":{"ID":`},
		{"artist identity", `"ID":"` + composerID + `"`, `"id":"wrong","ID":"` + composerID + `"`},
		{"artist name", `"Name":"Canonical composer"`, `"name":"hidden","NAME":"Canonical composer"`},
		{"artist relationships", `"Name":"Canonical composer"`, `"Name":"Canonical composer","RELATIONS":[]`},
		{"unknown target relationships", `"Title":"Accepted performance"`, `"Title":"Accepted performance","unknown":{"relations":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := strings.Replace(body, tc.old, tc.replacement, 1)
			if changed == body {
				t.Fatal("test did not change wire body", tc.old)
			}
			if err := checkRecordingRelationships([]byte(changed)); err == nil {
				t.Fatal("hidden or merged evidence accepted")
			}
		})
	}
	if err := checkRecordingRelationships(raw); err != nil {
		t.Fatal("valid response refused", err)
	}
	for _, n := range []int{255, 256, 257} {
		// One direct work plus n-1 work relations exercises the aggregate limit.
		body := `{"relations":[{"work":{"relations":[` + strings.TrimSuffix(strings.Repeat(`{},`, n-1), ",") + `]}}]}`
		if err := checkRecordingRelationships([]byte(body)); (err != nil) != (n > 256) {
			t.Fatalf("aggregate count %d: %v", n, err)
		}
		body = `{"relations":[` + strings.TrimSuffix(strings.Repeat(`{},`, n), ",") + `]}`
		if err := checkRecordingRelationships([]byte(body)); (err != nil) != (n > 256) {
			t.Fatalf("direct count %d: %v", n, err)
		}
	}
	for _, nested := range []string{
		`{"relations":[{"work":{"relations":[{"work":{"relations":[]}}]}}]}`,
		`{"relations":[{"work":{"relations":[{"artist":{"relations":[]}}]}}]}`,
		`{"relations":[],"unknown":` + strings.Repeat(`[`, 17) + `0` + strings.Repeat(`]`, 17) + `}`,
		`{"relations":[]} {}`,
	} {
		if err := checkRecordingRelationships([]byte(nested)); err == nil {
			t.Fatal("unsupported nesting/trailing data accepted")
		}
	}
}

func TestRecordingRelationshipsRejectInvalidEvidenceBeforeExtraction(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		fmt.Fprint(w, `{"id":"`+mbRecording+`","title":"Recording","relations":[{"attributes":["partial"],"ATTRIBUTES":[]}]}`)
		return true
	})
	if _, err := s.MusicBrainz.recordingRelations(t.Context(), mbRecording); err == nil {
		t.Fatal("unchecked evidence accepted")
	}
	raw, err := json.Marshal(syntheticRelationships(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"attribute-ids", "attribute-values", "attribute-credits"} {
		for _, tc := range []struct {
			name, entries string
			duplicate     bool
		}{
			{"identical", `"partial":"first","partial":"second"`, true},
			{"escaped identical", `"partial":"first","part\u0069al":"second"`, true},
			{"distinct case", `"partial":"first","Partial":"second"`, false},
		} {
			t.Run(field+"/"+tc.name, func(t *testing.T) {
				body := strings.Replace(string(raw), `"`+field+`":null`, `"`+field+`":{`+tc.entries+`}`, 1)
				f.respond(func(w http.ResponseWriter, _ *http.Request) bool { fmt.Fprint(w, body); return true })
				r, err := s.MusicBrainz.recordingRelations(t.Context(), mbRecording)
				if tc.duplicate {
					if err == nil || !strings.Contains(err.Error(), "repeated qualifier map key") || r.ID != "" {
						t.Fatal("repeated qualifier key reached typed decoding", err)
					}
					return
				}
				if err != nil {
					t.Fatal("distinct-case keys refused", err)
				}
				relation := r.Relations[0]
				qualifiers := map[string]map[string]string{"attribute-ids": relation.AttributeIDs, "attribute-values": relation.AttributeValues, "attribute-credits": relation.AttributeCredits}[field]
				if len(qualifiers) != 2 || qualifiers["partial"] != "first" || qualifiers["Partial"] != "second" || recordingRelationshipEvidence(r).Work.Status != "unsupported" {
					t.Fatal("qualified observation lost distinct evidence", qualifiers)
				}
			})
		}
	}
}
