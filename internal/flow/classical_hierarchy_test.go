package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const hierarchyParent = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
const hierarchySibling = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"

func fixtureHierarchyPart(direction, id, title string, order int) MBRelation {
	return MBRelation{Type: "parts", TypeID: partsRelation, Direction: direction, TargetType: "work", Attributes: []string{"movement"}, AttributeIDs: map[string]string{"movement": movementAttribute}, OrderingKey: order, Work: &mbWork{ID: id, Title: title}}
}
func hierarchyFixture(t *testing.T) (mbRecordingRelations, []mbWork) {
	t.Helper()
	r := syntheticRelationships(t)
	parent := fixtureHierarchyPart("backward", hierarchyParent, "Parent work", 2)
	r.Relations[0].Work.Relations = append(r.Relations[0].Work.Relations, parent)
	works := []mbWork{
		{ID: workID, Title: "Work <title>", Relations: []MBRelation{parent}},
		{ID: hierarchyParent, Title: "Parent work", Relations: []MBRelation{fixtureHierarchyPart("forward", hierarchySibling, "First movement", 1), fixtureHierarchyPart("forward", workID, "Work <title>", 2)}},
	}
	return r, works
}
func TestClassicalHierarchyGraph(t *testing.T) {
	r, original := hierarchyFixture(t)
	direct := recordingRelationshipEvidence(r).Work
	for _, tc := range []struct {
		name   string
		mutate func([]mbWork) []mbWork
		valid  bool
	}{
		{"unique", func(w []mbWork) []mbWork { return w }, true},
		{"multiple levels", func(w []mbWork) []mbWork {
			parent := fixtureHierarchyPart("backward", secondRecordingID, "Root work", 1)
			parent.Attributes, parent.AttributeIDs = []string{}, nil
			child := fixtureHierarchyPart("forward", hierarchyParent, "Parent work", 1)
			child.Attributes, child.AttributeIDs = []string{}, nil
			w[1].Relations = append(w[1].Relations, parent)
			return append(w, mbWork{ID: secondRecordingID, Title: "Root work", Relations: []MBRelation{child}})
		}, true},
		{"multiple parents", func(w []mbWork) []mbWork { w[0].Relations = append(w[0].Relations, w[0].Relations[0]); return w }, false},
		{"cycle", func(w []mbWork) []mbWork {
			w[1].Relations = append(w[1].Relations, fixtureHierarchyPart("backward", workID, "Work <title>", 1))
			return w
		}, false},
		{"missing sibling", func(w []mbWork) []mbWork { w[1].Relations = w[1].Relations[1:]; return w }, false},
		{"duplicate order", func(w []mbWork) []mbWork { w[1].Relations[0].OrderingKey = 2; return w }, false},
		{"missing qualifier", func(w []mbWork) []mbWork { w[0].Relations[0].AttributeIDs = nil; return w }, false},
		{"missing relation list", func(w []mbWork) []mbWork { w[1].Relations = nil; return w }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(original)
			var w []mbWork
			json.Unmarshal(raw, &w)
			h := hierarchyValues(tc.mutate(w), direct)
			if (h.Status == "available") != tc.valid {
				t.Fatal(h)
			}
			if tc.valid && (h.Movement != "Work <title>" || h.Number != 2 || h.Count != 2 || h.Work != "Parent work") {
				t.Fatal(h)
			}
		})
	}
	if h := hierarchyValues(original, WorkEvidence{Status: "missing"}); h.Status == "available" {
		t.Fatal("unmatched recording accepted")
	}
	r.Relations[0].Work.Relations[len(r.Relations[0].Work.Relations)-1].OrderingKey = 1
	if h := checkedHierarchy(original, r); h.Status == "available" {
		t.Fatal("conflicting parent observations accepted")
	}
}
func TestClassicalHierarchyReviewApproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _ := identityMedia(t, s)
	r, works := hierarchyFixture(t)
	calls := []string{}
	recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Path)
		var v any
		switch req.URL.Path {
		case "/ws/2/release/" + mbReleaseID:
			return recordingSearchResponse(acceptedRelationshipWire()), nil
		case "/ws/2/recording/" + mbRecording:
			v = r
		case "/ws/2/work/" + workID:
			v = works[0]
		case "/ws/2/work/" + hierarchyParent:
			v = works[1]
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL.Path)
		}
		if strings.Contains(req.URL.Path, "/work/") && req.URL.Query().Get("inc") != "work-rels" {
			t.Error("wrong work interface")
		}
		b, _ := json.Marshal(v)
		return recordingSearchResponse(string(b)), nil
	})
	if _, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), form(j)); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(calls) != 4 || j.RecordingRelationshipObservation().Hierarchy.Status != "available" {
		t.Fatal(calls, j.RecordingRelationshipObservation())
	}
	for _, keys := range [][]string{{hierarchyField, "WORK"}, {hierarchyField, hierarchyField}} {
		if _, err := s.SelectRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipSelectionToken(), form(j), keys, conditionalCreditNote, true, nil); err == nil {
			t.Fatal("accepted conflicting fields", keys)
		}
	}
	p := j.RecordingRelationshipObservation()
	original := p.Hierarchy.Number
	p.Hierarchy.Number = 1
	if _, err := conditionalRelationshipEvidence(p, func() *AcceptedRecordingIdentity { a, _ := j.recordingRelationshipIdentity(); return a }()); err == nil {
		t.Fatal("accepted changed hierarchy")
	}
	p.Hierarchy.Number = original
	manual := j
	manual.FieldSources = map[string]string{"MOVEMENTNUMBER": "manual"}
	if f := manual.RecordingRelationshipFields(); f[len(f)-1].Offered {
		t.Fatal("manual movement overwritten")
	}
	j = selectConditionalRelationships(t, s, j, hierarchyField)
	j = identityApprove(t, s, j, false)
	want := map[string]string{"WORK": "Parent work", "MOVEMENTNAME": "Work <title>", "MOVEMENTNUMBER": "2", "MOVEMENTCOUNT": "2"}
	for k, v := range want {
		if j.Approved.Value(k) != v {
			t.Fatal(k, j.Approved.Value(k))
		}
	}
	if err := j.checkAcceptedRecordingRelationships(); err != nil {
		t.Fatal(err)
	}
	before := j
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(before, j) {
		t.Fatal("restart changed approved hierarchy")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range want {
		if out.Value(k) != v {
			t.Fatal(k, out.Value(k))
		}
	}
}
