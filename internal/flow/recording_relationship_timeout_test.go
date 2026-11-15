package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestRecordingRelationshipDeadlineAndBoundedRetry(t *testing.T) {
	for _, phase := range []string{"admission-timeout", "retry-release", "retry-recording"} {
		t.Run(phase, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := recordingRelationshipReview(t, s)
			synctest.Test(t, func(t *testing.T) {
				s.slots = make(chan struct{}, 2)
				s.MusicBrainz.next = time.Time{}
				calls := 0
				retried := false
				recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
					calls++
					if !retried && (phase == "retry-release" && calls == 1 || phase == "retry-recording" && calls == 2) {
						retried = true
						r := recordingSearchResponse("unavailable")
						r.StatusCode = 500
						return r, nil
					}
					if req.URL.Path == "/ws/2/release/"+mbReleaseID {
						return recordingSearchResponse(acceptedRelationshipWire()), nil
					}
					if req.URL.Path != "/ws/2/recording/"+mbRecording {
						return nil, fmt.Errorf("wrong recording")
					}
					return recordingSearchResponse(`{"id":"` + mbRecording + `","title":"Recording","relations":[]}`), nil
				})
				if phase == "admission-timeout" {
					s.slots <- struct{}{}
					s.slots <- struct{}{}
				}
				_, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), nil)
				got := jobAt(t, s, j.Source)
				if phase == "admission-timeout" {
					if !errors.Is(err, context.DeadlineExceeded) || calls != 0 || got.RecordingRelationshipObservation().Status != "failed" || got.RecordingRelationshipObservation().Recording != nil {
						t.Fatal("deadline became a response or sent", err, calls)
					}
					<-s.slots
					<-s.slots
				} else if err != nil || calls != 3 || got.RecordingRelationshipObservation().Status != "observed" {
					t.Fatal("existing one-retry transport changed", err, calls)
				}
				j = got
			})
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
				t.Fatal("restart changed completed or failed observation")
			}
		})
	}
}
