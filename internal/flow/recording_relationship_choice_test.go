package flow

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

const conditionalCreditNote = "Independent original booklet <credits> for the explicitly selected fields.\nNot recording identity or title consent."

func conditionalRelationshipReview(t *testing.T, s *Store) Job {
	t.Helper()
	return observeRecordingRelationships(t, s, recordingRelationshipReview(t, s))
}

func selectConditionalRelationships(t *testing.T, s *Store, j Job, keys ...string) Job {
	t.Helper()
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return nil, fmt.Errorf("no provider request permitted")
	})
	if _, err := s.SelectRecordingRelationships(j.ID, j.Revision, j.RecordingRelationshipSelectionToken(), form(j), keys, conditionalCreditNote, true, nil); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("selection made a provider request")
	}
	return jobAt(t, s, j.Source)
}

func TestConditionalRelationshipApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, keys := range [][]string{{"COMPOSER"}, {"CONDUCTOR"}, {"WORK"}, {"COMPOSER", "CONDUCTOR", "WORK"}} {
			t.Run(fmt.Sprintf("%t/%s", initial, strings.Join(keys, "+")), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := conditionalRelationshipReview(t, s)
				j = saveConditionalTitle(t, s, j)
				before, files := j, recoveryFiles(t, s)
				j = selectConditionalRelationships(t, s, j, keys...)
				c, observation := j.RecordingRelationshipChoice(), j.RecordingRelationshipObservation()
				if c == nil || c.At.IsZero() || c.Note != conditionalCreditNote || c.Seal != c.reference() || j.Approved != nil || j.Roles != nil || j.Work != nil || !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.RecordingIdentityDraft(), before.RecordingIdentityDraft()) || !reflect.DeepEqual(j.RecordingTitleChoice(), before.RecordingTitleChoice()) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || len(s.queued) != 0 {
					t.Fatal("selection inferred consent, changed metadata or lost exact evidence")
				}
				if j.RelationshipDraftProblem() == "" || j.ClassificationDraftProblem() == "" {
					t.Fatal("field selection gained shared identity authority")
				}
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					p, err := s.initialPreview()
					if err != nil {
						t.Fatal(err)
					}
					a := p.Members[0].After.AcceptedRecordingRelationships
					if a == nil || !reflect.DeepEqual(a.Choice, *c) || !reflect.DeepEqual(a.Observation, *observation) || !strings.Contains(p.Members[0].Evidence(), "proposed accepted conditional relationships") {
						t.Fatal("frozen evidence/reference/consent changed")
					}
					if err := s.ApplyInitial(n, false); err == nil {
						t.Fatal("field consent supplied processing consent")
					}
					if err := s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				} else {
					j = identityApprove(t, s, j, false)
				}
				a := j.AcceptedRecordingRelationships
				if a == nil || a.Origin != recordingRelationshipOrigin || !reflect.DeepEqual(a.Choice, *c) || !reflect.DeepEqual(a.Observation, *observation) || j.AcceptedRecordingIdentity.Reference() != c.Identity || j.RecordingSearch != nil || !reflect.DeepEqual(j.Title, before.RecordingTitleChoice()) || j.Title.Authority != c.Identity || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("promotion lost original evidence or changed title/files")
				}
				if err := j.checkAcceptedRecordingRelationships(); err != nil {
					t.Fatal(err)
				}
				expected := map[string][]string{"COMPOSER": {"作曲 <credit>", "Second composer"}, "CONDUCTOR": {"指揮 <credit>"}, "WORK": {"Work <title>"}}
				for key, values := range expected {
					if slices.Contains(keys, key) {
						if !slices.Equal(j.Approved.Tags[key], values) {
							t.Fatal("wrong server-derived field", key, j.Approved.Tags[key])
						}
						var e RelationshipEvidence
						if key == "WORK" {
							e = j.Work.Evidence
							if j.Work.Note != c.Note || !j.Work.At.Equal(c.At) {
								t.Fatal("work consent rebound")
							}
						} else {
							role := j.Roles[key]
							e = role.Evidence
							if role.Note != c.Note || !role.At.Equal(c.At) {
								t.Fatal("role consent rebound")
							}
						}
						if e.Authority != "" || e.Conditional == nil || e.Conditional.Origin != recordingRelationshipOrigin || e.Conditional.Identity != c.Identity || e.Conditional.Observation != c.Observation {
							t.Fatal("conditional evidence reused published authority token")
						}
					} else if !slices.Equal(j.Approved.Tags[key], before.Proposed.Tags[key]) {
						t.Fatal("unselected field changed", key)
					}
				}
				for key, values := range before.Proposed.Tags {
					if !slices.Contains(keys, key) && key != "TITLE" && !slices.Equal(j.Approved.Tags[key], values) {
						t.Fatal("other metadata changed", key)
					}
				}
				for key := range j.Approved.Published() {
					if _, ok := identifierFamily(key); ok {
						t.Fatal("generated outgoing identifier", key)
					}
				}
				s.Close()
				s = reopen()
				got := jobAt(t, s, j.Source)
				if !reflect.DeepEqual(j, got) {
					t.Fatal("restart changed accepted provenance")
				}
				got.State = "published"
				got.AcceptedRecordingIdentity, got.Title, got.TitleResolution = nil, nil, nil
				if _, err := got.PublishedRelationshipIdentity(); err == nil {
					t.Fatal("field provenance supplied shared lookup authority")
				}
			})
		}
	}
}

func TestConditionalRelationshipSelectionRefusals(t *testing.T) {
	for _, why := range []string{"consent", "empty-note", "long-note", "invalid-note", "empty-keys", "duplicate", "unknown", "work-id", "token", "legacy", "manual", "manual-equal", "designation", "draft-classical", "accepted-classical", "qualified", "partial-work", "multiple-works", "bad-recording", "bad-inventory", "different", "pending", "state", "source", "output"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := conditionalRelationshipReview(t, s)
			keys, note, consent := []string{"COMPOSER"}, conditionalCreditNote, true
			designated := map[string]string(nil)
			switch why {
			case "consent":
				consent = false
			case "empty-note":
				note = ""
			case "long-note":
				note = strings.Repeat("x", 2001)
			case "invalid-note":
				note = "bad\x00note"
			case "empty-keys":
				keys = nil
			case "duplicate":
				keys = []string{"COMPOSER", "COMPOSER"}
			case "unknown":
				keys = []string{"ARTIST"}
			case "work-id":
				keys = []string{"MUSICBRAINZ_WORKID"}
			case "legacy":
				j.DraftRelationships = &RelationshipDraft{Keys: []string{"WORK"}}
			case "manual", "manual-equal":
				j.FieldSources = map[string]string{"COMPOSER": "manual"}
				j.Proposed.Tags["COMPOSER"] = []string{"作曲 <credit>", "Second composer"}
			case "designation":
				j.Proposed.Tags["COMPOSER"] = []string{"existing"}
				designated = map[string]string{"COMPOSER": "uncertain"}
			case "draft-classical":
				j.DraftClassical = &ClassicalMapping{}
			case "accepted-classical":
				j.Classical = &ClassicalMapping{}
			case "qualified":
				j.RecordingRelationshipObservation().Recording.Relations[0].Work.Relations[0].Attributes = []string{"additional"}
			case "partial-work":
				j.RecordingRelationshipObservation().Recording.Relations[0].Attributes = []string{"partial"}
			case "multiple-works":
				p := j.RecordingRelationshipObservation()
				p.Recording.Relations = append(p.Recording.Relations, p.Recording.Relations[0])
			case "bad-recording":
				j.RecordingRelationshipObservation().Recording.ID = mbOther
			case "bad-inventory":
				j.RecordingRelationshipObservation().Inventory.Layout.Positions[1].Recording = secondRecordingID
			case "different":
				j.Approved = &j.Proposed
				j.NewIdentity = j.SourceHash
			case "pending":
				j.Pending = &Journal{}
			case "state":
				j.State = "skipped"
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			}
			initialRawSave(t, s, j)
			token := j.RecordingRelationshipSelectionToken()
			if why == "token" {
				token = strings.Repeat("0", 64)
			}
			before := initialRawState(t, s)
			if _, err := s.SelectRecordingRelationships(j.ID, j.Revision, token, form(j), keys, note, consent, designated); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("unsafe selection accepted or changed state", err)
			}
		})
	}
	// Missing Composer does not suppress separately valid Work or Conductor.
	s, _ := testStore(t)
	defer s.Close()
	j := conditionalRelationshipReview(t, s)
	j.RecordingRelationshipObservation().Recording.Relations[0].Work.Relations = []MBRelation{}
	initialRawSave(t, s, j)
	j = selectConditionalRelationships(t, s, j, "WORK", "CONDUCTOR")
	j = identityApprove(t, s, j, false)
	if j.Work == nil || len(j.Roles) != 1 || j.Roles["CONDUCTOR"].Evidence.Conditional == nil {
		t.Fatal("work incorrectly depended on composer")
	}
}

func TestConditionalRelationshipApprovalStalenessAndDiscard(t *testing.T) {
	for _, why := range []string{"identity-note", "identity-consent", "original-other", "fresh-other", "fresh-duration", "recording", "qualifier", "selection-key", "selection-note", "selection-consent", "selection-reference", "selection-seal", "manual", "designated", "draft-classical", "accepted-classical", "legacy", "different", "import", "profile", "source", "output"} {
		t.Run(why, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := selectConditionalRelationships(t, s, conditionalRelationshipReview(t, s), "COMPOSER", "WORK")
			c, p := j.RecordingRelationshipChoice(), j.RecordingRelationshipObservation()
			m, complete, profile := shownMetadata(j), true, j.Profile
			switch why {
			case "identity-note":
				j.RecordingIdentityDraft().InventoryNote += " changed"
			case "identity-consent":
				j.RecordingIdentityDraft().EditionAt = j.RecordingIdentityDraft().EditionAt.Add(time.Second)
			case "original-other":
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[1].Title = "Unversioned original other title"
			case "fresh-other":
				p.Inventory.Layout.Positions[1].Title = "Unversioned fresh other title"
			case "fresh-duration":
				p.Inventory.Millis[p.Inventory.Layout.Positions[1].ReleaseTrack]++
			case "recording":
				p.Recording.Title += " changed"
			case "qualifier":
				p.Recording.Relations[0].Attributes = []string{"partial"}
			case "selection-key":
				c.Keys = []string{"CONDUCTOR"}
			case "selection-note":
				c.Note += " changed"
			case "selection-consent":
				c.At = c.At.Add(time.Second)
			case "selection-reference":
				c.Observation = strings.Repeat("0", 64)
			case "selection-seal":
				c.Seal = ""
			case "manual":
				j.FieldSources = map[string]string{"COMPOSER": "manual"}
			case "designated":
				j.Proposed.Tags["COMPOSER"] = []string{"manual raw"}
				m.Designated = map[string]string{"COMPOSER": "uncertain"}
			case "draft-classical":
				j.DraftClassical = &ClassicalMapping{}
			case "accepted-classical":
				j.Classical = &ClassicalMapping{}
			case "legacy":
				j.DraftRelationships = &RelationshipDraft{Keys: []string{"CONDUCTOR"}}
			case "different":
				j.Approved = &j.Proposed
				j.NewIdentity = j.SourceHash
			case "import":
				complete = false
			case "profile":
				profile = len(Profiles)
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned synthetic change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			}
			initialRawSave(t, s, j)
			before := initialRawState(t, s)
			if err := s.Approve(j.ID, j.Revision, m, "Independent processing", false, false, false, complete, profile); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("stale choice or independent gate bypassed", err)
			}
			in := initialInput(j)
			in.Metadata, in.ImportComplete, in.Profile = m, complete, profile
			if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, in, true); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("initial preparation bypassed stale choice", err)
			}
			if why == "identity-note" || why == "fresh-other" || why == "selection-key" || why == "legacy" {
				identity, title, observation := j.RecordingIdentityDraft(), j.RecordingTitleChoice(), j.RecordingRelationshipObservation()
				token := j.RecordingRelationshipDiscardToken()
				if _, err := s.DiscardRecordingRelationships(j.ID, j.Revision, token, form(j), false); err == nil {
					t.Fatal("discard borrowed selection consent")
				}
				if _, err := s.DiscardRecordingRelationships(j.ID, j.Revision, token, form(j), true); err != nil {
					t.Fatal("stale choice could not be explicitly discarded", err)
				}
				got := jobAt(t, s, j.Source)
				if got.RecordingRelationshipChoice() != nil || !reflect.DeepEqual(identity, got.RecordingIdentityDraft()) || !reflect.DeepEqual(title, got.RecordingTitleChoice()) || !reflect.DeepEqual(observation, got.RecordingRelationshipObservation()) {
					t.Fatal("discard cleared other decisions")
				}
			}
		})
	}
}

func TestConditionalRelationshipCompetingPaths(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := selectConditionalRelationships(t, s, conditionalRelationshipReview(t, s), "WORK")
	before := initialRawState(t, s)
	if err := s.SelectRelationshipDraft(j.ID, j.Revision, 0, j.SourceHash, form(j), []string{"COMPOSER"}, "Independent legacy credit", true); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("legacy selection bypassed competing path")
	}
	if err := j.mappingConflicts(map[string][]string{"COMPOSER": {"other"}}, j.Proposed); err != nil {
		t.Fatal("non-Composer conditional choice blocked mapping", err)
	}
	j.RecordingSearch.Selected.RelationshipChoice = nil
	initialRawSave(t, s, j)
	j = selectConditionalRelationships(t, s, j, "COMPOSER")
	if err := j.mappingConflicts(map[string][]string{"COMPOSER": {"作曲 <credit>", "Second composer"}}, j.Proposed); err == nil {
		t.Fatal("equal Composer mapping bypassed explicit selection")
	}
}

func TestConditionalRelationshipPublicationAndRebuild(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, src := identityMedia(t, s)
			j = observeRecordingRelationships(t, s, j)
			j = selectConditionalRelationships(t, s, j, "COMPOSER", "CONDUCTOR", "WORK")
			original := j.SourceHash
			j = identityApprove(t, s, j, initial)
			accepted := j.AcceptedRecordingRelationships
			s.Close()
			s = reopen()
			for pass := 0; pass < 2; pass++ {
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal(ran, err)
				}
				j = jobAt(t, s, j.Source)
				if j.State != "published" || !reflect.DeepEqual(accepted, j.AcceptedRecordingRelationships) {
					t.Fatal("publication lost accepted conditional evidence", j.State, j.Message)
				}
				out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"TITLE", "ARTIST", "ALBUM", "ALBUMARTIST", "COMPOSER", "CONDUCTOR", "WORK"} {
					if !slices.Equal(out.Tags[key], j.Approved.Tags[key]) {
						t.Fatal("published wrong field", key)
					}
				}
				for key := range out.Tags {
					if _, ok := identifierFamily(key); ok {
						t.Fatal("publication generated identifier", key)
					}
				}
				if hash, err := fileHash(src); err != nil || hash != original {
					t.Fatal("source changed", err)
				}
				if pass == 0 {
					if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
						t.Fatal(err)
					}
				}
			}
			// A later scanned source retires only unapproved dependencies; the
			// earlier full accepted evidence retains its original source version.
			if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Synthetic upgrade"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			j = identityApproveSame(t, s, j)
			if !reflect.DeepEqual(accepted, j.AcceptedRecordingRelationships) {
				t.Fatal("same-identity reapproval rebound accepted consent")
			}
		})
	}
}

func identityApproveSame(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent same identity source approval", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}
