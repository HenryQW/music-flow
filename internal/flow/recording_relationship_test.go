package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.senan.xyz/taglib"
)

func recordingRelationshipReview(t *testing.T, s *Store) Job {
	t.Helper()
	return saveApprovalIdentity(t, s, identityApprovalReview(t, s, "observation.flac", mbReleaseID, 3))
}

func observeRecordingRelationships(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	acceptedRelationshipTransport(t, s, acceptedRelationshipWire(), nil)
	if _, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), form(j)); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestRecordingRelationshipExplicitObservation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := recordingRelationshipReview(t, s)
	j = saveConditionalTitle(t, s, j)
	j = prepareInitial(t, s, j, initialInput(j))
	before, files := j, recoveryFiles(t, s)
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		t.Fatal(err)
	}
	found := syntheticRelationships(t)
	// Retain supported non-selected relationship evidence and all qualifiers,
	// not just the extracted Composer/Conductor/Work summary.
	other := found.Relations[1]
	other.Type, other.TypeID = "producer", mbOther
	other.Attributes = []string{"additional"}
	other.AttributeValues = map[string]string{"exact qualifier": "<unapproved>"}
	found.Relations = append(found.Relations, other)
	calls := []string{}
	recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Path)
		if req.URL.Path == "/ws/2/release/"+mbReleaseID {
			if req.URL.Query().Get("inc") != "recordings artist-credits" {
				t.Error("wrong release interface")
			}
			return recordingSearchResponse(acceptedRelationshipWire()), nil
		}
		if req.URL.Path != "/ws/2/recording/"+mbRecording || req.URL.Query().Get("inc") != "artist-rels work-rels work-level-rels" {
			t.Error("wrong exact recording request", req.URL)
		}
		body, _ := json.Marshal(found)
		return recordingSearchResponse(string(body)), nil
	})
	draft := form(j)
	draft["ALBUM"], draft[NoteField] = "Explicit core edit", "Ordinary pending review note"
	if _, err = s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), draft); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p := j.RecordingRelationshipObservation()
	if len(calls) != 2 || p == nil || p.Status != "observed" || p.At.IsZero() || p.Authority != a.Reference() || p.Revision != before.Revision+1 || p.Source != j.Source || p.SourceHash != j.SourceHash || !reflect.DeepEqual(*p.Recording, found) || len(p.Inventory.Layout.Positions) != 3 || p.Inventory.Millis[a.Binding.ReleaseTrack] != 1000 {
		t.Fatal("incomplete or incorrectly bound observation", calls, p)
	}
	for _, position := range a.Inspection.Preview.Layout.Positions {
		if p.Inventory.Millis[position.ReleaseTrack] != 1000 {
			t.Fatal("lost a nonselected/repeated occurrence duration")
		}
	}
	if !reflect.DeepEqual(j.Proposed, before.Proposed) || j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.Draft["ALBUM"] != draft["ALBUM"] || j.Draft["TITLE"] != "" || j.InitialReview != nil || !reflect.DeepEqual(j.RecordingIdentityDraft(), before.RecordingIdentityDraft()) || !reflect.DeepEqual(j.RecordingTitleChoice(), before.RecordingTitleChoice()) || !reflect.DeepEqual(j.DraftResolution, before.DraftResolution) || j.RelationshipPreview != nil || j.DraftRelationships != nil || j.Roles != nil || j.Work != nil || len(j.RelationshipDraftFields()) != 0 || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("observation changed protected evidence, metadata, resolution, queue or files")
	}
	if j.RelationshipDraftProblem() == "" || j.ClassificationDraftProblem() == "" {
		t.Fatal("new observation enabled shared identity/layout/classification/mapping")
	}
	prior := j
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j, prior) {
		t.Fatal("restart changed observation or original consents")
	}
	// Normal first approval is still possible, but no relationship observation
	// becomes accepted field provenance, title evidence or an identifier.
	j = identityApprove(t, s, j, false)
	if j.RecordingSearch != nil || j.Roles != nil || j.Work != nil || j.Approved.Value("COMPOSER") != before.Proposed.Value("COMPOSER") || j.Title.Authority != a.Reference() || strings.Contains(j.AcceptedRecordingIdentity.EvidenceJSON(), "RelationshipObservation") {
		t.Fatal("observation entered accepted decisions")
	}
}

func TestRecordingRelationshipFirstOnlyAndStartRefusals(t *testing.T) {
	for _, why := range []string{"no-draft", "different", "published", "pending", "skipped", "revision", "token", "source", "output", "invalid-draft"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			token, rev := j.RecordingRelationshipToken(), j.Revision
			switch why {
			case "no-draft":
				j.RecordingSearch.Selected.IdentityDraft = nil
			case "different", "published":
				m := j.Proposed
				j.Approved, j.NewIdentity = &m, j.SourceHash
				if why == "published" {
					j.State = "published"
				}
			case "pending":
				j.Pending = &Journal{}
			case "skipped":
				j.State = "skipped"
			case "revision":
				rev--
			case "token":
				token = strings.Repeat("0", 64) + ":0"
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned synthetic change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			case "invalid-draft":
				j.RecordingIdentityDraft().EditionAt = time.Time{}
			}
			// Save a fixture without invalidating the submitted revision itself.
			body, _ := json.Marshal(j)
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return nil, fmt.Errorf("must not send") })
			if _, err := s.ObserveRecordingRelationships(t.Context(), j.ID, rev, token, form(j)); err == nil || calls != 0 || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("unsafe first-only start saved or sent", err, calls)
			}
		})
	}
}

func TestRecordingRelationshipFreshInventory(t *testing.T) {
	for _, why := range []string{"other-recording", "other-track", "other-total", "repeated-recording", "selected-zero", "selected-missing", "duration-over", "other-duration-over", "duplicate-field", "offset", "partial", "recording-id", "exact-boundary", "other-zero", "other-unknown"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			wire := acceptedRelationshipWire()
			var r map[string]any
			json.Unmarshal([]byte(wire), &r)
			medium := r["media"].([]any)[0].(map[string]any)
			tracks := medium["tracks"].([]any)
			other, selected, repeated := tracks[1].(map[string]any), tracks[2].(map[string]any), tracks[0].(map[string]any)
			valid := false
			switch why {
			case "other-recording":
				other["recording"].(map[string]any)["id"] = secondRecordingID
			case "other-track":
				other["id"] = secondRecordingID
			case "other-total":
				medium["track-count"] = 4
			case "repeated-recording":
				repeated["recording"].(map[string]any)["id"] = secondRecordingID
			case "selected-zero":
				selected["length"] = 0
			case "selected-missing":
				delete(selected, "length")
			case "duration-over":
				selected["length"] = 4001
			case "other-duration-over":
				other["length"] = 4001
			case "offset":
				medium["track-offset"] = 1
			case "partial":
				medium["tracks"] = tracks[:2]
			case "exact-boundary":
				selected["length"], other["length"], valid = 4000, 4000, true
			case "other-zero":
				other["length"], valid = 0, true
			case "other-unknown":
				delete(other, "length")
				valid = true
			}
			body, _ := json.Marshal(r)
			wire = string(body)
			if why == "duplicate-field" {
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":1,"track-offset":0`, 1)
			}
			calls := 0
			recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					return recordingSearchResponse(wire), nil
				}
				found := syntheticRelationships(t)
				if why == "recording-id" {
					found.ID = mbOther
				}
				body, _ := json.Marshal(found)
				return recordingSearchResponse(string(body)), nil
			})
			_, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), nil)
			got := jobAt(t, s, j.Source).RecordingRelationshipObservation()
			want := 1
			if valid || why == "recording-id" {
				want = 2
			}
			if calls != want || valid != (err == nil) || got == nil || valid != (got.Status == "observed") || !valid && (got.Recording != nil || got.Inventory != nil || got.Failure == "") {
				t.Fatal("inventory or exact recording check failed", calls, want, err, got)
			}
			if valid && (got.Inventory.SuppliedMillis(j.RecordingIdentityDraft().Binding.ReleaseTrack) == "Unknown" || len(got.Recording.Relations) != 2) {
				t.Fatal("fresh evidence incomplete")
			}
		})
	}
}

func TestRecordingRelationshipFreshness(t *testing.T) {
	for _, when := range []string{"admission", "dispatch", "pacing", "retry", "recording-retry", "release-response", "recording-response"} {
		for _, change := range []string{"source", "output", "notes", "consent", "nonselected", "generation", "scope"} {
			t.Run(when+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingRelationshipReview(t, s)
				if change == "output" {
					if err := s.output.WriteFile("library/observed.m4a", []byte("synthetic owned bytes"), 0600); err != nil {
						t.Fatal(err)
					}
					j.Owned = []OwnedFile{{Path: "library/observed.m4a", Hash: digestText("synthetic owned bytes")}}
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
				synctest.Test(t, func(t *testing.T) {
					s.slots = make(chan struct{}, 2)
					s.MusicBrainz.dispatch = make(chan struct{}, 1)
					s.MusicBrainz.next = time.Time{}
					calls := 0
					mutate := func() {
						var err error
						if change == "source" {
							err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned source change"), 0600)
						} else if change == "output" {
							err = s.output.WriteFile("library/observed.m4a", []byte("external synthetic edit"), 0600)
						} else {
							path := ""
							var value any = "changed independent note"
							switch change {
							case "notes":
								path = "$.RecordingSearch.Selected.IdentityDraft.InventoryNote"
							case "consent":
								path, value = "$.RecordingSearch.Selected.IdentityDraft.EditionAt", time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
							case "nonselected":
								path, value = "$.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[1].Title", "Different other occurrence"
							case "generation":
								path, value = "$.RecordingSearch.Selected.RelationshipObservation.Number", 2
							case "scope":
								path, value = "$.State", "skipped"
							}
							_, err = s.db.Exec("UPDATE jobs SET body=json_set(body,?,?) WHERE id=?", path, value, j.ID)
						}
						if err != nil {
							t.Error(err)
						}
					}
					recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
						calls++
						body := acceptedRelationshipWire()
						if strings.Contains(req.URL.Path, "/recording/") {
							b, _ := json.Marshal(syntheticRelationships(t))
							body = string(b)
						}
						r := recordingSearchResponse(body)
						if when == "retry" && calls == 1 || when == "recording-retry" && calls == 2 {
							mutate()
							r.StatusCode = 500
						}
						if when == "release-response" && calls == 1 || when == "recording-response" && calls == 2 {
							r.Body = relationshipResponseBody{strings.NewReader(body), mutate}
						}
						return r, nil
					})
					if when == "admission" {
						s.slots <- struct{}{}
						s.slots <- struct{}{}
					}
					if when == "dispatch" {
						s.MusicBrainz.dispatch <- struct{}{}
					}
					if when == "pacing" {
						s.MusicBrainz.next = time.Now().Add(time.Second)
					}
					done := make(chan error, 1)
					go func() {
						_, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), nil)
						done <- err
					}()
					want := 1
					if when == "admission" || when == "dispatch" || when == "pacing" {
						synctest.Wait()
						if calls != 0 {
							t.Fatal("request overtook its wait")
						}
						mutate()
						want = 0
						if when == "admission" {
							<-s.slots
							<-s.slots
						}
						if when == "dispatch" {
							<-s.MusicBrainz.dispatch
						}
					}
					if when == "recording-response" || when == "recording-retry" {
						want = 2
					}
					if err := <-done; err == nil || calls != want {
						t.Fatal("late result or stale send", err, calls, want)
					}
					got := jobAt(t, s, j.Source)
					p := got.RecordingRelationshipObservation()
					if p == nil || p.Status != "incomplete" || p.Inventory != nil || p.Recording != nil || len(s.slots) != 0 || len(s.queued) != 0 || !reflect.DeepEqual(got.Proposed, j.Proposed) {
						t.Fatal("stale failure/result attached or capacity leaked")
					}
				})
			})
		}
	}
}

func TestRecordingRelationshipFailureCancellationAndRollback(t *testing.T) {
	for _, phase := range []string{"cancel-admission", "cancel-release", "cancel-recording", "failure", "start-jobs", "start-history", "result-jobs", "result-history"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := observeRecordingRelationships(t, s, recordingRelationshipReview(t, s))
			j = saveConditionalTitle(t, s, j)
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			failWrite := func() {
				table, op := "jobs", "UPDATE"
				if strings.HasSuffix(phase, "history") {
					table, op = "history", "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_observation BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'observation write failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(phase, "start-") {
				failWrite()
			}
			if phase == "cancel-admission" {
				cancel()
			}
			recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
				calls++
				body := acceptedRelationshipWire()
				if calls == 2 {
					b, _ := json.Marshal(syntheticRelationships(t))
					body = string(b)
				}
				r := recordingSearchResponse(body)
				if phase == "failure" {
					r.StatusCode = 404
				}
				if phase == "cancel-release" && calls == 1 || phase == "cancel-recording" && calls == 2 {
					r.Body = relationshipResponseBody{strings.NewReader(body), cancel}
				}
				if strings.HasPrefix(phase, "result-") && calls == 2 {
					failWrite()
				}
				return r, nil
			})
			_, err := s.ObserveRecordingRelationships(ctx, j.ID, j.Revision, j.RecordingRelationshipToken(), map[string]string{"ALBUM": "new core edit"})
			if err == nil {
				t.Fatal("failure accepted")
			}
			got := jobAt(t, s, j.Source)
			p := got.RecordingRelationshipObservation()
			if strings.HasPrefix(phase, "start-") {
				if calls != 0 || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("start did not roll back")
				}
			} else {
				status := "failed"
				if strings.HasPrefix(phase, "result-") {
					status = "incomplete"
				}
				if p.Number != 2 || p.Status != status || p.Inventory != nil || p.Recording != nil || got.Draft["ALBUM"] != "new core edit" || len(s.slots) != 0 {
					t.Fatal("old result revived or failed result partially saved", p)
				}
				if strings.HasPrefix(phase, "cancel-") && !errors.Is(err, context.Canceled) {
					t.Fatal("cancel became provider response", err)
				}
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) || !reflect.DeepEqual(j.RecordingIdentityDraft(), got.RecordingIdentityDraft()) || !reflect.DeepEqual(j.RecordingTitleChoice(), got.RecordingTitleChoice()) || !reflect.DeepEqual(j.DraftResolution, got.DraftResolution) || got.Approved != nil {
				t.Fatal("failure changed protected state or files")
			}
		})
	}
}

func TestRecordingRelationshipRetirement(t *testing.T) {
	for _, event := range []string{"discard", "reselect", "reinspect-failed", "search-results", "search-empty", "search-failed", "skip", "scan"} {
		t.Run(event, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			var src string
			if event == "scan" {
				j, src = identityMedia(t, s)
			} else {
				j = recordingRelationshipReview(t, s)
			}
			j = observeRecordingRelationships(t, s, j)
			prior := j.RecordingRelationshipObservation()
			switch event {
			case "discard":
				if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", nil, false, "", "", "", false, false, true); err != nil {
					t.Fatal(err)
				}
			case "reselect":
				j = pickObservation(t, s, j, mbRecording)
			case "reinspect-failed":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					r := recordingSearchResponse(`{}`)
					r.StatusCode = 404
					return r, nil
				})
				if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
					t.Fatal("expected inspection failure")
				}
			case "search-results", "search-empty", "search-failed":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					body := recordingInspectionSearchBody()
					if event == "search-empty" {
						body = `{"count":0,"offset":0,"recordings":[]}`
					}
					r := recordingSearchResponse(body)
					if event == "search-failed" {
						r.StatusCode = 404
					}
					return r, nil
				})
				if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
					t.Fatal(err)
				}
			case "skip":
				if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
			case "scan":
				if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"synthetic source change"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			got := jobAt(t, s, j.Source)
			keep := event == "search-empty" || event == "search-failed"
			if keep && (!reflect.DeepEqual(prior, got.RecordingRelationshipObservation()) || !reflect.DeepEqual(j.RecordingIdentityDraft(), got.RecordingIdentityDraft())) || !keep && got.RecordingRelationshipObservation() != nil {
				t.Fatal("incorrect dependent observation lifecycle", event)
			}
		})
	}
}
