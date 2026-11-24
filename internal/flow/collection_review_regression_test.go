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
	"time"
)

func TestCollectionTitleProjectedBound(t *testing.T) {
	for _, action := range []string{"review", "resolve"} {
		for _, size := range []int{140000, 120000} {
			for _, manual := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%d/manual=%t", action, size, manual), func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					j := collectionJob(t, s)
					if manual {
						j.Draft = map[string]string{"TITLE": "Manual winner"}
						if err := s.save(&j); err != nil {
							t.Fatal(err)
						}
					}
					link := "https://music.apple.com/" + strings.Repeat("x", size-len("https://music.apple.com/"))
					body := strings.Replace(collectionBody, `"trackName":`, `"trackViewUrl":"`+link+`","trackName":`, 1)
					collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
					if err := discover(t, s, j, false); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if j.Lookup.Candidates[0].TrackURL != link {
						t.Fatal("fixture did not retain exact supported provider link")
					}
					if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if action == "resolve" {
						// A bounded saved independent choice without a resolution is a valid review state.
						// Exercise real resolution copying, rather than calling the size helper.
						j.DraftITunesTitle = &ITunesTitleChoice{Selection: *j.Selected, Note: "Independent original title", At: time.Now().UTC()}
						if err := s.save(&j); err != nil {
							t.Fatal(err)
						}
					}
					raw, err := json.Marshal(j)
					if err != nil || len(raw) >= 524288 {
						t.Fatal("pre-action progression was not bounded", len(raw), err)
					}
					before := j
					history, _ := s.History(j.ID)
					srcPath := filepath.Join(s.InputPath, j.Source)
					src, _ := os.ReadFile(srcPath)
					output := filepath.Join(s.OutputPath, "untouched.txt")
					if err := os.WriteFile(output, []byte("synthetic unrelated bytes"), 0600); err != nil {
						t.Fatal(err)
					}
					order := strings.Join(s.Settings().Priority, "|")
					if action == "review" {
						err = s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title", true)
					} else {
						err = s.ResolveTitles(j.ID, j.Revision, nil, order)
					}
					got := mustJob(t, s)
					if size == 140000 {
						if err == nil {
							raw, _ := json.Marshal(got)
							t.Fatalf("oversize numeric-backed %s saved %d bytes", action, len(raw))
						}
						afterHistory, _ := s.History(j.ID)
						if !reflect.DeepEqual(before, got) || !reflect.DeepEqual(history, afterHistory) {
							t.Fatal("capacity refusal changed review or History")
						}
						if _, err := s.Initial(); err != nil {
							t.Fatal("refusal poisoned initial-library admission", err)
						}
					} else {
						if err != nil {
							t.Fatal("nearby below-bound action refused", err)
						}
						raw, _ := json.Marshal(got)
						if len(raw) >= 524288 || got.DraftITunesTitle == nil || got.DraftResolution == nil {
							t.Fatal("below-bound progression was not saved intact", len(raw))
						}
						if got.DraftITunesTitle.Selection.TrackURL != link {
							t.Fatal("provider evidence was truncated")
						}
					}
					after, _ := os.ReadFile(srcPath)
					bytes, _ := os.ReadFile(output)
					if string(src) != string(after) || string(bytes) != "synthetic unrelated bytes" || got.Approved != nil || got.State != "review" {
						t.Fatal("title action changed files or processing state")
					}
				})
			}
		}
	}
}

func TestCollectionAttemptApprovedProvenance(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, laterSearch := range []bool{false, true} {
			for _, outcome := range []string{"first failure", "retry failure", "empty", "incomplete", "success"} {
				// Later search exercises retained evidence and success; the other
				// outcomes are already covered without the extra search.
				if laterSearch && outcome != "retry failure" && outcome != "success" {
					continue
				}
				t.Run(fmt.Sprintf("initial=%t/search=%t/%s", initial, laterSearch, outcome), func(t *testing.T) {
					s, reopen := testStore(t)
					defer func() { s.Close() }()
					j := collectionJob(t, s)
					status, body := 200, collectionBody
					collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status); fmt.Fprint(w, body) })
					order := strings.Join(s.Settings().Priority, "|")
					if outcome == "retry failure" || outcome == "empty" {
						if err := discover(t, s, j, false); err != nil {
							t.Fatal(err)
						}
						j = mustJob(t, s)
						if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
							t.Fatal(err)
						}
						j = mustJob(t, s)
						if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title", true); err != nil {
							t.Fatal(err)
						}
						j = mustJob(t, s)
						if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent original artist", true); err != nil {
							t.Fatal(err)
						}
						j = mustJob(t, s)
					}
					oldSelection, title, artist := j.Selected, j.DraftITunesTitle, j.DraftITunesArtist
					wantAttempt := "succeeded"
					switch outcome {
					case "first failure", "retry failure":
						status, wantAttempt = 403, "failed"
					case "empty":
						body, wantAttempt = `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Empty","artistName":"Credit","trackCount":0}]}`, "empty"
					case "incomplete":
						body, wantAttempt = strings.Replace(collectionBody, `"trackCount":1`, `"trackCount":2`, 1), "incomplete"
					}
					err := discover(t, s, j, true)
					if (err != nil) != strings.Contains(outcome, "failure") {
						t.Fatal("wrong synthetic outcome", err)
					}
					j = mustJob(t, s)
					savedAttempt := *j.Lookup.Collection
					if !reflect.DeepEqual(oldSelection, j.Selected) || !reflect.DeepEqual(title, j.DraftITunesTitle) || !reflect.DeepEqual(artist, j.DraftITunesArtist) {
						t.Fatal("attempt changed independent selected/field evidence")
					}
					if laterSearch {
						status, body = 200, collectionBody
						if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "JP", By: "artist", Fresh: true}); err != nil {
							t.Fatal(err)
						}
						j = mustJob(t, s)
						wantAttempt = "succeeded"
					}
					if err := s.ResolveTitles(j.ID, j.Revision, nil, order); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if _, err := s.ResolveArtists(j.ID, j.Revision, nil, order); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if initial {
						j = prepareInitial(t, s, j, initialInput(j))
						preview, err := s.PreviewInitial(revisions(j))
						if err != nil {
							t.Fatal(err)
						}
						s.Close()
						s = reopen()
						if err := s.ApplyInitial(preview, true); err != nil {
							t.Fatal(err)
						}
					} else {
						if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity and edition material", false, false, false, true, j.Profile); err != nil {
							t.Fatal(err)
						}
					}
					got := mustJob(t, s)
					var retained struct{ Collection *CollectionAttempt }
					raw, _ := json.Marshal(got.TitleResolution)
					if err := json.Unmarshal(raw, &retained); err != nil {
						t.Fatal(err)
					}
					if retained.Collection == nil || !reflect.DeepEqual(savedAttempt, *retained.Collection) {
						t.Fatal("approval lost or changed latest numeric attempt", outcome)
					}
					for _, o := range got.TitleResolution.Outcomes {
						if o.Source == "iTunes" {
							if o.Attempt != wantAttempt {
								t.Fatalf("title latest request %q, want %q", o.Attempt, wantAttempt)
							}
							if !reflect.DeepEqual(title, o.ITunes) || (title != nil && o.Eligibility != "eligible") {
								t.Fatal("latest attempt replaced earlier independent title eligibility")
							}
						}
					}
					for _, o := range got.ArtistResolution.Outcomes {
						if o.Source == "iTunes" {
							if o.Attempt != wantAttempt {
								t.Fatalf("artist latest request %q, want %q", o.Attempt, wantAttempt)
							}
							if !reflect.DeepEqual(artist, o.ITunes) || (artist != nil && o.Eligibility != "eligible") {
								t.Fatal("latest attempt replaced earlier independent artist eligibility")
							}
						}
					}
					if !reflect.DeepEqual(oldSelection, got.Selected) || !reflect.DeepEqual(artist, got.ITunesArtist) {
						t.Fatal("approval rewrote earlier selected/artist evidence")
					}
					history, _ := s.History(j.ID)
					for _, event := range history {
						if strings.Contains(event.Message, "Candidate <title>") || strings.Contains(event.Message, "Independent original") || strings.Contains(event.Message, "HTTP 403") {
							t.Fatal("numeric attempt text leaked into History")
						}
					}
					s.Close()
					s = reopen()
					if !reflect.DeepEqual(got, mustJob(t, s)) {
						t.Fatal("restart changed approved outcome")
					}
				})
			}
		}
	}
}

func TestCollectionAttemptCorruptionRefusesCallsAndApprovals(t *testing.T) {
	for _, field := range []string{"Status", "Failure", "Store", "ID", "Number", "At", "Listed", "removed"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			calls := 0
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(403) })
			if err := discover(t, s, j, false); err == nil {
				t.Fatal("synthetic refusal accepted")
			}
			j = mustJob(t, s)
			value := any("changed")
			switch field {
			case "ID", "Number", "Listed":
				value = 99
			case "At":
				value = "2025-01-01T00:00:00Z"
			}
			if field == "removed" {
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body,'$.Lookup.Collection') WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,?,?) WHERE id=?`, "$.Lookup.Collection."+field, value, j.ID); err != nil {
				t.Fatal(err)
			}
			before := mustJob(t, s)
			history, _ := s.History(j.ID)
			for _, action := range []func() error{
				func() error { return discover(t, s, before, true) },
				func() error {
					return s.Approve(j.ID, before.Revision, shownMetadata(before), "Independent identity", false, false, false, true, before.Profile)
				},
				func() error {
					return s.PrepareInitial(j.ID, before.Revision, before.SourceHash, s.Settings().Priority, initialInput(before), true)
				},
			} {
				if err := action(); err == nil {
					t.Error("corrupted numeric attempt accepted", field)
				}
			}
			afterHistory, _ := s.History(j.ID)
			if calls != 1 || !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, afterHistory) {
				t.Fatal("corrupt evidence dispatched or changed state")
			}
		})
	}
}

func TestCollectionAttemptInterruptedApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionJob(t, s)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				if _, err := s.db.Exec(`CREATE TRIGGER refuse_collection_result BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT,'synthetic result save failure'); END`); err != nil {
					t.Error(err)
				}
				fmt.Fprint(w, collectionBody)
			})
			if err := discover(t, s, j, false); err == nil {
				t.Fatal("result failure did not occur")
			}
			if _, err := s.db.Exec(`DROP TRIGGER refuse_collection_result`); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			attempt := *j.Lookup.Collection
			if attempt.Status != "incomplete: request started; no result saved" {
				t.Fatal("interruption hidden")
			}
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				preview, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(preview, true); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent identity", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
			}
			got := mustJob(t, s)
			if got.TitleResolution.Collection == nil || !reflect.DeepEqual(attempt, *got.TitleResolution.Collection) {
				t.Fatal("approval lost incomplete attempt")
			}
			for _, outcome := range got.TitleResolution.Outcomes {
				if outcome.Source == "iTunes" && outcome.Attempt != "incomplete" {
					t.Fatal("interrupted request became unqueried or successful")
				}
			}
			s.Close()
			s = reopen()
			if !reflect.DeepEqual(got, mustJob(t, s)) {
				t.Fatal("restart lost incomplete approved outcome")
			}
		})
	}
}

func TestCollectionAttemptFrozenCorruption(t *testing.T) {
	for _, where := range []string{"job", "preview"} {
		t.Run(where, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
			if err := discover(t, s, j, false); err == nil {
				t.Fatal("missing refusal")
			}
			j = mustJob(t, s)
			j = prepareInitial(t, s, j, initialInput(j))
			preview, err := s.PreviewInitial(revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			if where == "job" {
				_, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Lookup.Collection.ID',21) WHERE id=?`, j.ID)
			} else {
				_, err = s.db.Exec(`UPDATE initial_previews SET body=json_set(body,'$.Members[0].After.TitleResolution.Collection.Failure','Changed cause') WHERE id=?`, preview)
			}
			if err != nil {
				t.Fatal(err)
			}
			before := mustJob(t, s)
			history, _ := s.History(j.ID)
			var raw string
			if err = s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if err = s.ApplyInitial(preview, true); err == nil {
				t.Fatal("changed frozen numeric provenance accepted")
			}
			afterHistory, _ := s.History(j.ID)
			var afterRaw string
			if err = s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&afterRaw); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, afterHistory) || raw != afterRaw {
				t.Fatal("failed apply changed job, History or preview")
			}
		})
	}
}

func TestCollectionTitleGuardLeavesOrdinaryTitleReviewUnchanged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	link := "https://music.apple.com/" + strings.Repeat("x", 140000)
	body := strings.Replace(collectionBody, `"trackName":`, `"trackViewUrl":"`+link+`","trackName":`, 1)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected.Origin != "" || j.Lookup.Collection != nil {
		t.Fatal("fixture was not an ordinary legacy search")
	}
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title", true); err != nil {
		t.Fatal("numeric-only guard changed ordinary title behavior", err)
	}
	j = mustJob(t, s)
	if err := s.ResolveTitles(j.ID, j.Revision, nil, order); err != nil {
		t.Fatal("numeric-only guard changed ordinary resolution", err)
	}
}

func TestCollectionAttemptApprovedRemovalRefusesReapproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionJob(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	if err := discover(t, s, j, false); err == nil {
		t.Fatal("missing refusal")
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Action(j.ID, j.Revision, "review"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body,'$.TitleResolution.Collection') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	before := mustJob(t, s)
	history, _ := s.History(j.ID)
	if err := s.Approve(j.ID, before.Revision, *before.Approved, "Same independently reviewed identity", true, false, false, true, before.Profile); err == nil {
		t.Fatal("removed approved numeric provenance accepted")
	}
	afterHistory, _ := s.History(j.ID)
	if !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, afterHistory) {
		t.Fatal("refused reapproval changed metadata or History")
	}
}
