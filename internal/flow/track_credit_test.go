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

// Literal native wire: the selected third occurrence repeats recording one,
// but its credit differs from occurrence one, the recording and the release.
func trackCreditWire() string {
	return `{"id":"` + mbReleaseID + `","title":"Edition","artist-credit":[{"name":"Release only","joinphrase":"","artist":{"id":"` + mbOther + `"}}],"media":[{"position":1,"track-count":3,"track-offset":0,"tracks":[` +
		`{"id":"00000001-0000-4000-8000-000000000000","position":1,"title":"First occurrence","length":1000,"artist-credit":[{"name":"First only","joinphrase":"","artist":{"id":"` + mbOther + `"}}],"recording":{"id":"` + mbRecording + `","title":"Recording","artist-credit":[{"name":"Recording only","joinphrase":"","artist":{"id":"` + mbOther + `"}}]}},` +
		`{"id":"00000002-0000-4000-8000-000000000000","position":2,"title":"Other","length":1000,"recording":{"id":"` + mbOther + `","title":"Other"}},` +
		`{"id":"00000003-0000-4000-8000-000000000000","position":3,"title":"Selected <occurrence>","length":1000,"artist-credit":[{"name":"Composer <credited>","joinphrase":" feat. ","artist":{"id":"` + mbOther + `","name":"Canonical name is not credit"}},{"name":"Second exact","joinphrase":"","artist":{"id":"` + mbRecording + `"}}],"recording":{"id":"` + mbRecording + `","title":"Recording"}}]}]}`
}

func observeTrackCredit(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(trackCreditWire()), nil })
	if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestTrackCreditExactOccurrenceAndNoPromotion(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := recordingRelationshipReview(t, s)
			before, files := j, recoveryFiles(t, s)
			calls := 0
			recordingSearchTransport(s, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Path != "/ws/2/release/"+mbReleaseID || req.URL.Query().Get("inc") != "recordings artist-credits" || req.URL.Query().Get("fmt") != "json" || len(req.URL.Query()) != 2 || req.Header.Get("User-Agent") != userAgent {
					t.Fatal("not one exact bounded release lookup", req.URL)
				}
				return recordingSearchResponse(trackCreditWire()), nil
			})
			if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), map[string]string{"ALBUM": "Core edit", NoteField: "Pending note"}); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			p := j.TrackCreditObservation()
			a, err := j.recordingRelationshipIdentity()
			if err != nil || calls != 1 || p == nil || p.Status != "observed" || p.Authority != a.Reference() || p.Revision != before.Revision+1 || p.Source != j.Source || p.SourceHash != j.SourceHash || p.At.IsZero() || p.Inventory == nil || len(p.Inventory.Layout.Positions) != 3 || len(p.Inventory.Millis) != 3 || p.Credit.Position.Track != 3 || p.Credit.Position.Recording != mbRecording || p.Credit.Position.ReleaseTrack != a.Binding.ReleaseTrack || len(p.Credit.Entries) != 2 || p.Credit.Entries[0].Name != "Composer <credited>" || p.Credit.Entries[0].Joinphrase != " feat. " || p.Credit.Entries[0].Artist.ID != mbOther || p.Credit.Entries[1].Name != "Second exact" || p.Credit.Entries[1].Joinphrase != "" {
				t.Fatal("lost exact structured credit/binding", p, err)
			}
			if !reflect.DeepEqual(before.Proposed, j.Proposed) || !reflect.DeepEqual(before.RecordingIdentityDraft(), j.RecordingIdentityDraft()) || j.Draft["ALBUM"] != "Core edit" || j.Approved != nil || j.Roles != nil || j.Work != nil || j.RelationshipPreview != nil || j.RecordingRelationshipChoice() != nil || j.RecordingRelationshipObservation() != nil || j.RecordingTitleChoice() != nil || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) || j.RelationshipDraftProblem() == "" || j.ClassificationDraftProblem() == "" {
				t.Fatal("observation gained metadata or shared authority")
			}
			prior := j
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(prior, j) {
				t.Fatal("restart changed saved observation")
			}
			j = identityApprove(t, s, j, initial)
			if j.RecordingSearch != nil || j.Roles != nil || j.Work != nil || j.Approved.Value("ARTIST") != before.Proposed.Value("ARTIST") || strings.Contains(j.AcceptedRecordingIdentity.EvidenceJSON(), "TrackCredit") || j.Title != nil {
				t.Fatal("observation promoted into approval")
			}
		})
	}
}

func TestTrackCreditWireValidation(t *testing.T) {
	selected := `"artist-credit":[{"name":"Composer <credited>","joinphrase":" feat. ","artist":{"id":"` + mbOther + `","name":"Canonical name is not credit"}},{"name":"Second exact","joinphrase":"","artist":{"id":"` + mbRecording + `"}}]`
	entry := `{"name":"x","joinphrase":"","artist":{"id":"` + mbOther + `"}}`
	tests := []struct{ name, replacement, status string }{
		{"missing", "", "missing"}, {"null", `"artist-credit":null`, "null"}, {"empty", `"artist-credit":[]`, "empty"},
		{"wrong-kind", `"artist-credit":{}`, ""}, {"null-entry", `"artist-credit":[null]`, ""}, {"missing-name", `"artist-credit":[{"joinphrase":"","artist":{"id":"` + mbOther + `"}}]`, ""},
		{"blank-name", `"artist-credit":[{"name":" ","joinphrase":"","artist":{"id":"` + mbOther + `"}}]`, ""},
		{"nested-only", `"artist-credit":[{"artist":{"id":"` + mbOther + `","name":"Must not substitute"},"joinphrase":""}]`, ""},
		{"missing-join", `"artist-credit":[{"name":"x","artist":{"id":"` + mbOther + `"}}]`, ""},
		{"null-join", `"artist-credit":[{"name":"x","joinphrase":null,"artist":{"id":"` + mbOther + `"}}]`, ""},
		{"wrong-join", `"artist-credit":[{"name":"x","joinphrase":1,"artist":{"id":"` + mbOther + `"}}]`, ""},
		{"control-join", `"artist-credit":[` + strings.Replace(entry, `"joinphrase":""`, `"joinphrase":"\n"`, 1) + `]`, ""},
		{"missing-artist", `"artist-credit":[{"name":"x","joinphrase":""}]`, ""},
		{"null-artist", `"artist-credit":[{"name":"x","joinphrase":"","artist":null}]`, ""},
		{"invalid-id", `"artist-credit":[` + strings.Replace(entry, mbOther, "invalid", 1) + `]`, ""},
		{"repeated-credit", selected + `,"ARTIST-CREDIT":[]`, ""},
		{"repeated-name", `"artist-credit":[` + strings.Replace(entry, `"name":"x"`, `"name":"x","NAME":"y"`, 1) + `]`, ""},
		{"repeated-join", `"artist-credit":[` + strings.Replace(entry, `"joinphrase":""`, `"joinphrase":"","JOINPHRASE":"and"`, 1) + `]`, ""},
		{"repeated-artist", `"artist-credit":[` + strings.Replace(entry, `"artist":`, `"ARTIST":null,"artist":`, 1) + `]`, ""},
		{"repeated-id", `"artist-credit":[` + strings.Replace(entry, `"id":`, `"ID":"`+mbRecording+`","id":`, 1) + `]`, ""},
		{"oversized-name", `"artist-credit":[` + strings.Replace(entry, `"name":"x"`, `"name":"`+strings.Repeat("x", 1025)+`"`, 1) + `]`, ""},
		{"oversized-join", `"artist-credit":[` + strings.Replace(entry, `"joinphrase":""`, `"joinphrase":"`+strings.Repeat("x", 1025)+`"`, 1) + `]`, ""},
		{"65-entries", `"artist-credit":[` + strings.TrimSuffix(strings.Repeat(entry+",", 65), ",") + `]`, ""},
		{"64-entries", `"artist-credit":[` + strings.TrimSuffix(strings.Repeat(entry+",", 64), ",") + `]`, "supplied"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wire := strings.Replace(trackCreditWire(), selected, tt.replacement, 1)
			if tt.replacement == "" {
				wire = strings.Replace(wire, `,,"recording"`, `,"recording"`, 1)
			}
			_, _, credit, err := parseTrackCreditRelease([]byte(wire), mbReleaseID, "00000003-0000-4000-8000-000000000000")
			if (err == nil) != (tt.status != "") {
				t.Fatal("unexpected validation", err)
			}
			if err == nil && (credit.Status != tt.status || tt.status != "supplied" && len(credit.Entries) != 0) {
				t.Fatal("absence collapsed or substituted", credit)
			}
		})
	}
	// Reject bad modeled collections even on nonselected, release and recording credits.
	for _, old := range []string{"Release only", "First only", "Recording only"} {
		t.Run(old, func(t *testing.T) {
			wire := strings.Replace(trackCreditWire(), `"name":"`+old+`"`, `"name":"`+old+`","NAME":"hidden"`, 1)
			if _, _, _, err := parseTrackCreditRelease([]byte(wire), mbReleaseID, mbTrack); err == nil {
				t.Fatal("malformed sibling credit accepted")
			}
		})
	}
}

func TestTrackCreditUnicodeIntegrity(t *testing.T) {
	for _, tt := range []struct {
		name, field, token, want string
		valid                    bool
	}{
		{"unpaired-high", "name", `"A\ud800"`, "", false},
		{"unpaired-low", "name", `"A\udfff"`, "", false},
		{"high-before-other", "name", `"A\ud800\u0061"`, "", false},
		{"unpaired-join", "joinphrase", `"\ud800"`, "", false},
		{"paired-surrogates", "name", `"A\ud834\udd1e"`, "A𝄞", true},
		{"literal-replacement", "name", `"A�"`, "A�", true},
		{"escaped-replacement", "name", `"A\ufffd"`, "A�", true},
		{"literal-backslash", "name", `"A\\ud800"`, `A\ud800`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			old := `"name":"Composer <credited>"`
			if tt.field == "joinphrase" {
				old = `"joinphrase":" feat. "`
			}
			wire := strings.Replace(trackCreditWire(), old, `"`+tt.field+`":`+tt.token, 1)
			_, _, credit, err := parseTrackCreditRelease([]byte(wire), mbReleaseID, "00000003-0000-4000-8000-000000000000")
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v, error=%v", tt.valid, err)
			}
			if tt.valid && (credit == nil || credit.Entries[0].Name != tt.want) {
				t.Fatalf("exact credited name not preserved: %#v", credit)
			}
		})
	}
}

func TestTrackCreditMissingVersusFailureAndRetry(t *testing.T) {
	for _, mode := range []string{"missing", "null", "empty", "provider", "malformed", "retry", "deadline", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			calls := 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				wire := trackCreditWire()
				if mode == "missing" || mode == "null" || mode == "empty" {
					var body map[string]any
					json.Unmarshal([]byte(wire), &body)
					tracks := body["media"].([]any)[0].(map[string]any)["tracks"].([]any)
					tr := tracks[2].(map[string]any)
					delete(tr, "artist-credit")
					if mode == "null" {
						tr["artist-credit"] = nil
					}
					if mode == "empty" {
						tr["artist-credit"] = []any{}
					}
					b, _ := json.Marshal(body)
					wire = string(b)
				}
				if mode == "malformed" {
					wire = `{}`
				}
				r := recordingSearchResponse(wire)
				if mode == "provider" {
					r.StatusCode = 404
				}
				if mode == "retry" && calls == 1 {
					r.StatusCode = 500
				}
				if mode == "cancel" {
					r.Body = relationshipResponseBody{strings.NewReader(wire), cancel}
				}
				return r, nil
			})
			if mode == "deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer stop()
			}
			_, err := s.ObserveTrackCredit(ctx, j.ID, j.Revision, j.TrackCreditToken(), nil)
			p := jobAt(t, s, j.Source).TrackCreditObservation()
			success := mode == "missing" || mode == "null" || mode == "empty" || mode == "retry"
			if success != (err == nil) || p == nil || success != (p.Status == "observed") || !success && (p.Inventory != nil || p.Credit != nil || p.Failure == "") {
				t.Fatal("failed observation became absence or partial evidence", p, err)
			}
			if success && mode != "retry" && p.Credit.Status != mode {
				t.Fatal("absence collapsed", p.Credit)
			}
			want := 1
			if mode == "retry" {
				want = 2
			}
			if mode == "deadline" {
				want = 0
			}
			if calls != want {
				t.Fatal("retry or deadline bypass", calls, want)
			}
			if mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestTrackCreditFreshInventory(t *testing.T) {
	for _, why := range []string{"other-recording", "other-track", "other-total", "repeated-recording", "selected-zero", "selected-missing", "duration-over", "other-duration-over", "duplicate-field", "offset", "partial", "exact-boundary", "other-zero", "other-unknown"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			var r map[string]any
			json.Unmarshal([]byte(trackCreditWire()), &r)
			m := r["media"].([]any)[0].(map[string]any)
			ts := m["tracks"].([]any)
			other, selected, repeated := ts[1].(map[string]any), ts[2].(map[string]any), ts[0].(map[string]any)
			valid := false
			switch why {
			case "other-recording":
				other["recording"].(map[string]any)["id"] = mbRecording
			case "other-track":
				other["id"] = mbRecording
			case "other-total":
				m["track-count"] = 4
			case "repeated-recording":
				repeated["recording"].(map[string]any)["id"] = mbOther
			case "selected-zero":
				selected["length"] = 0
			case "selected-missing":
				delete(selected, "length")
			case "duration-over":
				selected["length"] = 4001
			case "other-duration-over":
				other["length"] = 4001
			case "offset":
				m["track-offset"] = 1
			case "partial":
				m["tracks"] = ts[:2]
			case "exact-boundary":
				selected["length"], other["length"], valid = 4000, 4000, true
			case "other-zero":
				other["length"], valid = 0, true
			case "other-unknown":
				delete(other, "length")
				valid = true
			}
			b, _ := json.Marshal(r)
			wire := string(b)
			if why == "duplicate-field" {
				wire = strings.Replace(wire, `"track-offset":0`, `"track-offset":1,"track-offset":0`, 1)
			}
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return recordingSearchResponse(wire), nil })
			_, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil)
			p := jobAt(t, s, j.Source).TrackCreditObservation()
			if calls != 1 || valid != (err == nil) || valid != (p.Status == "observed") || !valid && (p.Credit != nil || p.Inventory != nil) {
				t.Fatal("incomplete fresh inventory accepted", p, err)
			}
		})
	}
}

func TestTrackCreditFirstOnlyAndStartRefusal(t *testing.T) {
	for _, why := range []string{"no-draft", "different", "published", "pending", "skipped", "revision", "token", "source", "output", "invalid-draft", "current-observation", "current-job", "start-projection"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			token, rev := j.TrackCreditToken(), j.Revision
			switch why {
			case "no-draft":
				j.RecordingSearch.Selected.IdentityDraft = nil
			case "different", "published":
				j.Approved, j.NewIdentity = &j.Proposed, j.SourceHash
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
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			case "invalid-draft":
				j.RecordingIdentityDraft().EditionAt = time.Time{}
			case "current-observation":
				j.RecordingSearch.Selected.TrackCreditObservation = &TrackCreditObservation{Number: 1, Failure: strings.Repeat("x", maxRecordingObservationBytes)}
			case "current-job":
				j.Message = strings.Repeat("x", MaxInitialRecordBytes)
			case "start-projection":
				b, _ := json.Marshal(j)
				j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(b)-100)
			}
			b, _ := json.Marshal(j)
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return nil, fmt.Errorf("must not send") })
			if _, err := s.ObserveTrackCredit(t.Context(), j.ID, rev, token, form(j)); err == nil || calls != 0 || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("unsafe start saved or sent", err, calls)
			}
		})
	}
}

func TestTrackCreditFreshness(t *testing.T) {
	for _, when := range []string{"admission", "dispatch", "pacing", "retry", "release-response"} {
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
								path, value = "$.RecordingSearch.Selected.TrackCreditObservation.Number", 2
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
						body := trackCreditWire()
						r := recordingSearchResponse(body)
						if when == "retry" && calls == 1 {
							mutate()
							r.StatusCode = 500
						}
						if when == "release-response" && calls == 1 {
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
						_, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil)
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
					if err := <-done; err == nil || calls != want {
						t.Fatal("late result or stale send", err, calls, want)
					}
					got := jobAt(t, s, j.Source)
					p := got.TrackCreditObservation()
					if p == nil || p.Status != "incomplete" || p.Inventory != nil || p.Credit != nil || len(s.slots) != 0 || len(s.queued) != 0 || !reflect.DeepEqual(got.Proposed, j.Proposed) {
						t.Fatal("stale failure/result attached or capacity leaked")
					}
				})
			})
		}
	}
}

func TestTrackCreditFinalSaveRecheck(t *testing.T) {
	for _, why := range []string{"source", "path", "note", "consent", "selection-revision", "nonselected-position", "generation", "revision", "scope", "output"} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", why, failed), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingRelationshipReview(t, s)
				before, err := s.beginTrackCredit(j.ID, j.Revision, j.TrackCreditToken(), nil)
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
					current.TrackCreditObservation().Number++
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
				var resultErr error
				if failed {
					resultErr = fmt.Errorf("provider failure")
				}
				if _, err := s.finishTrackCredit(t.Context(), before, &RecordingReleaseObservation{}, &TrackCreditEvidence{}, resultErr); err == nil || !reflect.DeepEqual(state, initialRawState(t, s)) {
					t.Fatal("late result/failure saved across final authority change", err)
				}
			})
		}
	}
}

func TestTrackCreditRetirement(t *testing.T) {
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
			j = observeTrackCredit(t, s, j)
			prior := j.TrackCreditObservation()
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
			if keep && (!reflect.DeepEqual(prior, got.TrackCreditObservation()) || !reflect.DeepEqual(j.RecordingIdentityDraft(), got.RecordingIdentityDraft())) || !keep && got.TrackCreditObservation() != nil {
				t.Fatal("incorrect dependent observation lifecycle", event)
			}
		})
	}
}

func TestTrackCreditLinkCancellation(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		t.Run(fmt.Sprint(inFlight), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			old := recordingRelationshipLinkTarget(t, s)
			j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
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
						_, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil)
						done <- err
					}()
					synctest.Wait()
					j = jobAt(t, s, j.Source)
				}
				prior, attempt := j.RecordingSearch, j.TrackCreditObservation()
				if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity link"); err != nil {
					t.Fatal(err)
				}
				linked, replaced, blocked, err := s.LinkCancellation(j.ID)
				if err != nil || blocked != nil || linked.TrackCreditObservation() != nil || !reflect.DeepEqual(prior, linked.LinkPrior.Review.RecordingSearch) {
					t.Fatal("link changed prior observation", err, blocked)
				}
				if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
					t.Fatal(err)
				}
				got := jobAt(t, s, j.Source)
				if !reflect.DeepEqual(prior, got.RecordingSearch) || !reflect.DeepEqual(attempt, got.TrackCreditObservation()) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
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

func TestTrackCreditFailureCancellationAndRollback(t *testing.T) {
	for _, phase := range []string{"cancel-admission", "cancel-release", "failure", "start-jobs", "start-history", "result-jobs", "result-history"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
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
				body := trackCreditWire()
				r := recordingSearchResponse(body)
				if phase == "failure" {
					r.StatusCode = 404
				}
				if phase == "cancel-release" && calls == 1 {
					r.Body = relationshipResponseBody{strings.NewReader(body), cancel}
				}
				if strings.HasPrefix(phase, "result-") && calls == 1 {
					failWrite()
				}
				return r, nil
			})
			_, err := s.ObserveTrackCredit(ctx, j.ID, j.Revision, j.TrackCreditToken(), map[string]string{"ALBUM": "new core edit"})
			if err == nil {
				t.Fatal("failure accepted")
			}
			got := jobAt(t, s, j.Source)
			p := got.TrackCreditObservation()
			if strings.HasPrefix(phase, "start-") {
				if calls != 0 || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("start did not roll back")
				}
			} else {
				status := "failed"
				if strings.HasPrefix(phase, "result-") {
					status = "incomplete"
				}
				if p.Number != 2 || p.Status != status || p.Inventory != nil || p.Credit != nil || got.Draft["ALBUM"] != "new core edit" || len(s.slots) != 0 {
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
