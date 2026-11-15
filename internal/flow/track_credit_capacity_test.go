package flow

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestTrackCreditResultCapacity(t *testing.T) {
	for _, boundary := range []string{"selected-observation", "job"} {
		t.Run(boundary, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			// Keep the old identity valid. Capacity padding is independent saved data.
			if boundary == "selected-observation" {
				j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{Number: 1, Status: "failed", Failure: "fixture"}
				raw, _ := json.Marshal(j.RecordingSearch.Selected)
				j.RecordingSearch.Selected.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(raw)-1500)
			} else {
				raw, _ := json.Marshal(j)
				j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(raw)-1500)
			}
			if err := checkTrackCreditSize(j); err != nil {
				t.Fatal("invalid current capacity fixture", err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := j
			// Fresh titles can change, but the complete positions and durations must agree.
			wire := trackCreditWire()
			for _, title := range []string{"First occurrence", "Other", "Selected <occurrence>"} {
				wire = strings.Replace(wire, `"title":"`+title+`"`, `"title":"`+strings.Repeat("x", 1024)+`"`, 1)
			}
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return recordingSearchResponse(wire), nil })
			if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil); err == nil || !strings.Contains(err.Error(), "encoded") {
				t.Fatal("oversized complete result was not refused", err)
			}
			got := jobAt(t, s, j.Source)
			p := got.TrackCreditObservation()
			if calls != 1 || p.Status != "failed" || p.Inventory != nil || p.Credit != nil || p.Failure == "" {
				t.Fatal("result was partially retained or truncated", p)
			}
			if err := checkTrackCreditSize(got); err != nil {
				t.Fatal("bounded failure did not fit", err)
			}
			if !reflect.DeepEqual(before.RecordingIdentityDraft(), got.RecordingIdentityDraft()) || !reflect.DeepEqual(before.RecordingRelationshipObservation(), got.RecordingRelationshipObservation()) || !reflect.DeepEqual(before.Proposed, got.Proposed) || got.Approved != nil || len(s.queued) != 0 {
				t.Fatal("capacity refusal destroyed independent evidence or granted authority")
			}
		})
	}
}

func TestTrackCreditIndependentSiblingEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := observeRecordingRelationships(t, s, recordingRelationshipReview(t, s))
	j = saveConditionalTitle(t, s, j)
	before := j
	j = observeTrackCredit(t, s, j)
	if !reflect.DeepEqual(before.RecordingRelationshipObservation(), j.RecordingRelationshipObservation()) || !reflect.DeepEqual(before.RecordingTitleChoice(), j.RecordingTitleChoice()) || !reflect.DeepEqual(before.DraftResolution, j.DraftResolution) {
		t.Fatal("track credit retired independent relationship/title evidence")
	}
	prior := j.TrackCreditObservation()
	j = observeRecordingRelationships(t, s, j)
	if !reflect.DeepEqual(prior, j.TrackCreditObservation()) {
		t.Fatal("relationship request replaced separate track credit evidence")
	}
}

func TestTrackCreditResponseByteLimit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingRelationshipReview(t, s)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(trackCreditWire() + strings.Repeat(" ", 4<<20)), nil
	})
	if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil); err == nil {
		t.Fatal("oversized response accepted")
	}
	p := jobAt(t, s, j.Source).TrackCreditObservation()
	if calls != 1 || p.Status != "failed" || p.Credit != nil || p.Inventory != nil {
		t.Fatal("oversized wire truncated or retried", p)
	}
}
