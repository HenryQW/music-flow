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

	"go.senan.xyz/taglib"
)

func TestConditionalRelationshipLifecycle(t *testing.T) {
	for _, event := range []string{"observation-start-failed", "identity-discard", "reinspection", "reselection", "search-results", "search-empty", "search-failed", "restart", "skip", "source-change", "discard"} {
		t.Run(event, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			var j Job
			var src string
			if event == "source-change" {
				j, src = identityMedia(t, s)
				j = observeRecordingRelationships(t, s, j)
			} else {
				j = conditionalRelationshipReview(t, s)
			}
			j = saveConditionalTitle(t, s, j)
			j = selectConditionalRelationships(t, s, j, "COMPOSER", "WORK")
			prior := j
			switch event {
			case "observation-start-failed":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					r := recordingSearchResponse("not found")
					r.StatusCode = 404
					return r, nil
				})
				if _, err := s.ObserveRecordingRelationships(t.Context(), j.ID, j.Revision, j.RecordingRelationshipToken(), nil); err == nil {
					t.Fatal("expected failed observation")
				}
			case "identity-discard":
				if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", nil, false, "", "", "", false, false, true); err != nil {
					t.Fatal(err)
				}
			case "reinspection":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					r := recordingSearchResponse("not found")
					r.StatusCode = 404
					return r, nil
				})
				if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
					t.Fatal("expected failed inspection")
				}
			case "reselection":
				j = pickObservation(t, s, j, mbRecording)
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
			case "restart":
				s.Close()
				s = reopen()
			case "skip":
				if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
			case "source-change":
				if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Synthetic changed source"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			case "discard":
				if _, err := s.DiscardRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipDiscardToken(), form(j), true); err != nil {
					t.Fatal(err)
				}
			}
			got := jobAt(t, s, prior.Source)
			keep := event == "restart" || event == "search-empty" || event == "search-failed"
			if keep && !reflect.DeepEqual(prior.RecordingSearch, got.RecordingSearch) {
				// The latest search-attempt fields can change; retained selection cannot.
				if !reflect.DeepEqual(prior.RecordingSearch.Selected, got.RecordingSearch.Selected) {
					t.Fatal("retained search rebound field consent", event)
				}
			}
			if !keep && got.RecordingRelationshipChoice() != nil {
				t.Fatal("dependent selection not retired", event)
			}
			if event == "observation-start-failed" || event == "discard" {
				if !reflect.DeepEqual(prior.RecordingIdentityDraft(), got.RecordingIdentityDraft()) || !reflect.DeepEqual(prior.RecordingTitleChoice(), got.RecordingTitleChoice()) {
					t.Fatal("relationship action retired identity/title")
				}
			}
			if keep && got.RecordingRelationshipChoice() == nil {
				t.Fatal("retained selection disappeared")
			}
		})
	}
}

func TestConditionalRelationshipLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 3))
	old = selectConditionalRelationships(t, s, observeRecordingRelationships(t, s, old), "CONDUCTOR")
	old = identityApprove(t, s, old, false)
	old.State, old.PublishedStem = "published", "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("synthetic owned output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic owned output")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j := selectConditionalRelationships(t, s, conditionalRelationshipReview(t, s), "COMPOSER", "WORK")
	j = saveConditionalTitle(t, s, j)
	prior, files := j, recoveryFiles(t, s)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact source link"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil || linked.RecordingRelationshipChoice() != nil || !reflect.DeepEqual(old.AcceptedRecordingRelationships, linked.AcceptedRecordingRelationships) || linked.RecordingRelationshipSelectionToken() != "" || !reflect.DeepEqual(prior.RecordingSearch, linked.LinkPrior.Review.RecordingSearch) {
		t.Fatal("link lost exact conditional consent or gave it new-source authority", err, blocked)
	}
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(prior.RecordingSearch, j.RecordingSearch) || j.AcceptedRecordingRelationships != nil || !reflect.DeepEqual(old.AcceptedRecordingRelationships, jobAt(t, s, old.Source).AcceptedRecordingRelationships) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("cancellation rebound choices or changed files")
	}
	j = identityApprove(t, s, j, false)
	if !reflect.DeepEqual(j.AcceptedRecordingRelationships.Choice, *prior.RecordingRelationshipChoice()) {
		t.Fatal("restored choice could not promote exactly")
	}
}

func TestConditionalRelationshipAtomicWrites(t *testing.T) {
	for _, step := range []string{"selection", "discard", "approval", "initial"} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(step+"/"+table, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := conditionalRelationshipReview(t, s)
				if step != "selection" {
					j = selectConditionalRelationships(t, s, j, "COMPOSER", "CONDUCTOR", "WORK")
				}
				var number int64
				if step == "initial" {
					other := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other/second.flac", mbReleaseID, 1))
					other = selectConditionalRelationships(t, s, observeRecordingRelationships(t, s, other), "WORK")
					other = prepareInitial(t, s, other, initialInput(other))
					j = prepareInitial(t, s, j, initialInput(j))
					var err error
					number, err = s.PreviewInitial(revisions(j, other))
					if err != nil {
						t.Fatal(err)
					}
				}
				op, when := "UPDATE", ""
				if table == "history" {
					op = "INSERT"
				}
				if step == "initial" {
					column := "id"
					if table == "history" {
						column = "job"
					}
					when = fmt.Sprintf(" WHEN NEW.%s=%d", column, j.ID)
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_conditional BEFORE %s ON %s%s BEGIN SELECT RAISE(ABORT,'conditional relationship write failure'); END", op, table, when)); err != nil {
					t.Fatal(err)
				}
				before, files := initialRawState(t, s), recoveryFiles(t, s)
				var err error
				switch step {
				case "selection":
					_, err = s.SelectRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipSelectionToken(), map[string]string{"ALBUM": "Unsaved edit"}, []string{"WORK"}, conditionalCreditNote, true, nil)
				case "discard":
					_, err = s.DiscardRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipDiscardToken(), map[string]string{"ALBUM": "Unsaved edit"}, true)
				case "approval":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent processing", false, false, false, true, j.Profile)
				case "initial":
					err = s.ApplyInitial(number, true)
				}
				if err == nil || !strings.Contains(err.Error(), "conditional relationship write failure") || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("conditional transaction did not roll back exactly", err)
				}
			})
		}
	}
}

func TestConditionalRelationshipInitialFrozenStaleness(t *testing.T) {
	for _, changed := range []string{"choice", "fresh-inventory", "identity", "recording"} {
		t.Run(changed, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			first := selectConditionalRelationships(t, s, conditionalRelationshipReview(t, s), "WORK")
			second := identityApprovalReview(t, s, "other/second.flac", mbReleaseID, 1)
			second = saveApprovalIdentity(t, s, second)
			second = observeRecordingRelationships(t, s, second)
			second = selectConditionalRelationships(t, s, second, "COMPOSER")
			first, second = prepareInitial(t, s, first, initialInput(first)), prepareInitial(t, s, second, initialInput(second))
			n, err := s.PreviewInitial(revisions(first, second))
			if err != nil {
				t.Fatal(err)
			}
			switch changed {
			case "choice":
				second.RecordingRelationshipChoice().At = second.RecordingRelationshipChoice().At.Add(1)
			case "fresh-inventory":
				second.RecordingRelationshipObservation().Inventory.Layout.Positions[2].Title += " changed"
			case "identity":
				second.RecordingIdentityDraft().InventoryNote += " changed"
			case "recording":
				second.RecordingRelationshipObservation().Recording.Relations[0].TargetCredit = "different target"
			}
			initialRawSave(t, s, second)
			before := initialRawState(t, s)
			if err := s.ApplyInitial(n, true); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("one stale member did not refuse whole frozen selection", err)
			}
			got := jobAt(t, s, first.Source)
			if got.Approved != nil || got.AcceptedRecordingRelationships != nil {
				t.Fatal("unchanged member partially approved")
			}
		})
	}
}

func TestConditionalRelationshipEncodedBounds(t *testing.T) {
	for _, boundary := range []string{"selected-observation", "projected-selection", "projected-approval", "initial-aggregate"} {
		t.Run(boundary, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := conditionalRelationshipReview(t, s)
			if boundary == "selected-observation" {
				p := j.RecordingRelationshipObservation()
				padding := p.Recording.Relations[1]
				padding.Type, padding.TypeID, padding.SourceCredit = "producer", mbOther, ""
				padding.AttributeValues = map[string]string{}
				p.Recording.Relations = append(p.Recording.Relations, padding)
				for n := 0; ; n++ {
					body, _ := json.Marshal(j.RecordingSearch.Selected)
					gap := maxRecordingObservationBytes - len(body)
					if gap < 1100 {
						break
					}
					padding.AttributeValues[fmt.Sprintf("padding-%d", n)] = strings.Repeat("x", min(1000, gap-500))
				}
				body, _ := json.Marshal(j.RecordingSearch.Selected)
				padding.AttributeValues["last"] = strings.Repeat("y", maxRecordingObservationBytes-len(body)-110)
				initialRawSave(t, s, j)
				if err := checkRecordingObservationSize(j); err != nil {
					t.Fatal("fixture already oversized", err)
				}
			} else if boundary == "projected-selection" {
				body, _ := json.Marshal(jobForSave(j))
				j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(body)-200)
				initialRawSave(t, s, j)
			} else {
				j = selectConditionalRelationships(t, s, j, "COMPOSER", "CONDUCTOR", "WORK")
				if boundary == "projected-approval" {
					j.Proposed.Tags["COMMENT"] = make([]string, 9)
					body, _ := json.Marshal(jobForSave(j))
					left := MaxInitialRecordBytes - len(body) - 1000
					for i := range j.Proposed.Tags["COMMENT"] {
						n := min(left, 60000)
						j.Proposed.Tags["COMMENT"][i] = strings.Repeat("x", n)
						left -= n
					}
					initialRawSave(t, s, j)
				} else {
					j = prepareInitial(t, s, j, initialInput(j))
					initialFillRaw(t, s, MaxInitialJobBytes)
				}
			}
			if (boundary == "selected-observation" || boundary == "projected-selection") && j.RecordingRelationshipSelectionToken() == "" {
				t.Fatal("capacity fixture has no valid selectable observation")
			}
			before := initialRawState(t, s)
			var err error
			if boundary == "selected-observation" || boundary == "projected-selection" {
				_, err = s.SelectRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipSelectionToken(), form(j), []string{"CONDUCTOR"}, conditionalCreditNote, true, nil)
			} else if boundary == "projected-approval" {
				err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent processing", false, false, false, true, j.Profile)
			} else {
				_, err = s.PreviewInitial(revisions(j))
			}
			if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("encoded capacity was bypassed or evidence truncated", err)
			}
			if boundary == "selected-observation" && !strings.Contains(err.Error(), "131072") || (boundary == "projected-selection" || boundary == "projected-approval") && !strings.Contains(err.Error(), "524288") {
				t.Fatal("fixture did not reach the actual encoded limit", err)
			}
		})
	}
}

func TestConditionalRelationshipDiscardBinding(t *testing.T) {
	for _, why := range []string{"old-token", "revision", "source", "output"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := selectConditionalRelationships(t, s, conditionalRelationshipReview(t, s), "WORK")
			token, revision := j.RecordingRelationshipDiscardToken(), j.Revision
			switch why {
			case "old-token":
				j.RecordingRelationshipChoice().Note += " unversioned change"
			case "revision":
				revision--
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			}
			initialRawSave(t, s, j)
			before := initialRawState(t, s)
			if _, err := s.DiscardRecordingRelationships(j.ID, revision, token, form(j), true); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("discard bypassed stored decision/revision/source/output binding", err)
			}
			if why == "old-token" {
				if _, err := s.DiscardRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipDiscardToken(), form(j), true); err != nil {
					t.Fatal("new explicit stale-decision discard refused", err)
				}
			}
		})
	}
}

func TestConditionalRelationshipAliasProtection(t *testing.T) {
	for _, key := range []string{"COMPOSER", "CONDUCTOR", "WORK"} {
		for _, phase := range []string{"selection", "approval"} {
			t.Run(key+"/"+phase, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := conditionalRelationshipReview(t, s)
				if phase == "approval" {
					j = selectConditionalRelationships(t, s, j, key)
				}
				alias := strings.ToLower(key)
				j.Proposed.Tags[alias] = []string{"Protected existing text"}
				j.FieldSources = map[string]string{alias: "manual"}
				initialRawSave(t, s, j)
				before := initialRawState(t, s)
				var err error
				if phase == "selection" {
					_, err = s.SelectRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipSelectionToken(), form(j), []string{key}, conditionalCreditNote, true, nil)
				} else {
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent processing identity", false, false, false, true, j.Profile)
				}
				if err == nil || !strings.Contains(err.Error(), "not an offered") || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("protected exact raw alias was bypassed", err)
				}
			})
		}
	}
}
