package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestRecordingRelationshipCapacity(t *testing.T) {
	for _, boundary := range []string{"current-observation", "current-job", "start-projection", "result-observation", "result-job"} {
		t.Run(boundary, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			switch boundary {
			case "current-observation":
				j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{Number: 1, Failure: strings.Repeat("x", maxRecordingObservationBytes)}
			case "current-job":
				j.Message = strings.Repeat("x", MaxInitialRecordBytes)
			case "start-projection", "result-job":
				body, _ := json.Marshal(j)
				gap := 100
				if boundary == "result-job" {
					gap = 1500
				}
				j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(body)-gap)
			}
			if boundary == "current-job" {
				saveLegacyOversizedRecording(t, s, &j)
			} else if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			calls := 0
			recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return recordingSearchResponse(acceptedRelationshipWire()), nil
				}
				found := syntheticRelationships(t)
				if boundary == "result-observation" {
					for len(found.Relations) < 200 {
						r := found.Relations[1]
						r.TargetCredit = strings.Repeat("x", 1000)
						found.Relations = append(found.Relations, r)
					}
				}
				body, _ := json.Marshal(found)
				return recordingSearchResponse(string(body)), nil
			})
			_, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), nil)
			if err == nil || !strings.Contains(err.Error(), "encoded") {
				t.Fatal("capacity not refused", err, calls)
			}
			got := jobAt(t, s, j.Source)
			if strings.HasPrefix(boundary, "current-") || boundary == "start-projection" {
				if calls != 0 || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("oversized start altered state or sent")
				}
			} else {
				p := got.RecordingRelationshipObservation()
				if calls != 2 || p.Status != "failed" || p.Inventory != nil || p.Recording != nil || p.Failure == "" {
					t.Fatal("oversized result was truncated or partially saved", p)
				}
				if err := checkRecordingRelationshipSize(got); err != nil {
					t.Fatal("bounded failure exceeded unchanged limits", err)
				}
			}
			if !reflect.DeepEqual(j.RecordingIdentityDraft(), got.RecordingIdentityDraft()) || !reflect.DeepEqual(j.Proposed, got.Proposed) || got.Approved != nil || len(s.queued) != 0 {
				t.Fatal("capacity refusal destroyed protected evidence")
			}
		})
	}
}

func TestRecordingRelationshipFinalSaveRecheck(t *testing.T) {
	for _, why := range []string{"source", "path", "note", "consent", "selection-revision", "nonselected-position", "generation", "revision", "scope", "output"} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", why, failed), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingRelationshipReview(t, s)
				before, err := s.beginRecordingRelationship(j.ID, j.Revision, j.RecordingRelationshipToken(), nil)
				if err != nil {
					t.Fatal(err)
				}
				current := jobAt(t, s, j.Source)
				switch why {
				case "source":
					if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned final source change"), 0600); err != nil {
						t.Fatal(err)
					}
				case "path":
					current.Source = "another.flac"
				case "note":
					current.RecordingIdentityDraft().RecordingNote += " changed"
				case "consent":
					current.RecordingIdentityDraft().RecordingAt = current.RecordingIdentityDraft().RecordingAt.Add(time.Second)
				case "selection-revision":
					current.RecordingSearch.Selected.Revision++
				case "nonselected-position":
					current.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[1].Title = "Different unselected row"
				case "generation":
					current.RecordingRelationshipObservation().Number++
				case "revision":
					current.Revision++
				case "scope":
					current.Approved = &current.Proposed
					current.NewIdentity = current.SourceHash
				case "output":
					current.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
				}
				body, _ := json.Marshal(current)
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), current.ID); err != nil {
					t.Fatal(err)
				}
				state := initialRawState(t, s)
				found := syntheticRelationships(t)
				var resultErr error
				if failed {
					resultErr = fmt.Errorf("provider failure")
				}
				if _, err := s.finishRecordingRelationship(t.Context(), before, &RecordingReleaseObservation{}, &found, nil, resultErr); err == nil || !reflect.DeepEqual(state, initialRawState(t, s)) {
					t.Fatal("late result/failure saved across final authority change", err)
				}
			})
		}
	}
}

func recordingRelationshipLinkTarget(t *testing.T, s *Store) Job {
	t.Helper()
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 3)), false)
	old.State, old.PublishedStem = "published", "library/old"
	bytes := "synthetic owned output"
	if err := s.output.WriteFile("library/old.m4a", []byte(bytes), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText(bytes)}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	return old
}

func TestRecordingRelationshipLinkCancellation(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		t.Run(fmt.Sprint(inFlight), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			old := recordingRelationshipLinkTarget(t, s)
			j := observeRecordingRelationships(t, s, recordingRelationshipReview(t, s))
			j = saveConditionalTitle(t, s, j)
			files := recoveryFiles(t, s)
			synctest.Test(t, func(t *testing.T) {
				s.slots = make(chan struct{}, 2)
				done := make(chan error, 1)
				calls := 0
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					calls++
					return nil, fmt.Errorf("must not send restored request")
				})
				if inFlight {
					s.slots <- struct{}{}
					s.slots <- struct{}{}
					go func() {
						_, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), nil)
						done <- err
					}()
					synctest.Wait()
					j = jobAt(t, s, j.Source)
				}
				prior, attempt := j.RecordingSearch, j.RecordingRelationshipObservation()
				if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity link"); err != nil {
					t.Fatal(err)
				}
				linked, replaced, blocked, err := s.LinkCancellation(j.ID)
				if err != nil || blocked != nil || linked.RecordingRelationshipObservation() != nil || !reflect.DeepEqual(prior, linked.LinkPrior.Review.RecordingSearch) {
					t.Fatal("link changed prior observation", err, blocked)
				}
				if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
					t.Fatal(err)
				}
				got := jobAt(t, s, j.Source)
				if !reflect.DeepEqual(prior, got.RecordingSearch) || !reflect.DeepEqual(attempt, got.RecordingRelationshipObservation()) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("cancellation rebound prior identity, consent, attempt revision or files")
				}
				if inFlight {
					<-s.slots
					<-s.slots
					if err := <-done; err == nil || calls != 0 {
						t.Fatal("restored incomplete attempt sent or accepted", err, calls)
					}
					if !reflect.DeepEqual(got, jobAt(t, s, j.Source)) {
						t.Fatal("late request changed exact restored state")
					}
				}
			})
		})
	}
}
