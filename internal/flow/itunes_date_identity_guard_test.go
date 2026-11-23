package flow

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func saveManualWithITunesDate(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2021-03-04", "My separately reviewed edition date evidence.", true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestITunesDateIdentityKeepsManualEvidence(t *testing.T) {
	for _, action := range []string{"discard", "discard-resolved", "save"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveITunesDate(t, s, itunesDateFixture(t, s))
			if action == "save" {
				// This is reachable: identity can be discarded while the iTunes
				// review remains, then a separate manual date can be reviewed.
				if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			j = saveManualWithITunesDate(t, s, j)
			if action == "discard-resolved" {
				if err := s.ResolveITunesDates(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), false); err == nil {
					t.Fatal("priority resolved without separate consent")
				}
				j = resolveITunesDate(t, s, j)
			}
			before := recoveryBody(t, s, j.ID)
			manual, itunes := *j.DraftDate, *j.ITunesDateReview()
			var err error
			if action != "save" {
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, false)
				if err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("missing identity-discard consent changed evidence", err)
				}
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true)
			} else {
				track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, false, false)
				if err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("missing edition-identity consent changed evidence", err)
				}
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false)
			}
			if err == nil || !strings.Contains(err.Error(), "manual DATE") {
				t.Fatalf("identity %s silently discarded manual DATE; err=%v", action, err)
			}
			got := jobAt(t, s, j.Source)
			if recoveryBody(t, s, j.ID) != before || !reflect.DeepEqual(got.DraftDate, &manual) || !reflect.DeepEqual(got.ITunesDateReview(), &itunes) || got.Approved != nil || got.Pending != nil || len(s.queued) != 0 {
				t.Fatal("identity action changed separate decisions or processing state")
			}
			if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, false); err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("manual date discarded without separate consent")
			}
			if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if action == "save" {
				track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false)
			} else {
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true)
			}
			if err != nil {
				t.Fatalf("identity action refused after separate date discard: %v", err)
			}
			j = jobAt(t, s, j.Source)
			if j.DraftDate != nil || j.ITunesDateReview() == nil || j.Approved != nil || len(s.queued) != 0 {
				t.Fatal("identity action altered provider evidence or granted authority")
			}
		})
	}
}

func itunesDateMemberFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "date")
	if err := s.Join([]int64{j.ID}, revisions(j), true, "Independent release membership evidence"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent digital inventory", "All tracks identify this edition dated 2020-02-07.", true); err != nil {
		t.Fatal(err)
	}
	return saveITunesDate(t, s, jobAt(t, s, j.Source))
}

func TestITunesDateMembershipKeepsManualEvidence(t *testing.T) {
	for _, action := range []string{"join", "leave"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			if action == "join" {
				j = saveITunesDate(t, s, itunesDateFixture(t, s))
			} else {
				j = itunesDateMemberFixture(t, s)
			}
			j = saveManualWithITunesDate(t, s, j)
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			var err error
			if action == "join" {
				err = s.Join([]int64{j.ID}, revisions(j), true, "Independent release membership evidence")
			} else {
				err = s.Leave(j.ID, j.Revision)
			}
			if err == nil || !strings.Contains(err.Error(), "manual DATE") {
				t.Fatalf("%s silently discarded manual DATE: %v", action, err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("refusal changed saved jobs or files")
			}
		})
	}
}

func TestITunesDateLinkRestoresLegacyDecisions(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveManualWithITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
	j = resolveITunesDate(t, s, j)
	manual, itunes := *j.DraftDate, *j.ITunesDateReview()
	var original struct {
		DraftDate       json.RawMessage
		RecordingSearch struct {
			Selected struct{ ITunesDateReview json.RawMessage }
		}
	}
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &original); err != nil {
		t.Fatal(err)
	}
	old := markPublishedForDateLink(t, s, identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other/old.flac", mbReleaseID, 1)), false))
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	// A link saved by an older version may contain the prior manual decision.
	// Recreate that stored shape directly without weakening the new link gate.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.LinkPrior.Review.DraftDate',json(?)) WHERE id=?`, string(original.DraftDate), j.ID); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if linked.LinkPrior == nil || !reflect.DeepEqual(linked.LinkPrior.Review.DraftDate, &manual) || !reflect.DeepEqual(linked.LinkPrior.Review.RecordingSearch.Selected.ITunesDateReview, &itunes) {
		t.Fatal("link lost independent manual or iTunes decision")
	}
	var wire struct {
		LinkPrior struct {
			Review struct {
				DraftDate       json.RawMessage
				RecordingSearch struct {
					Selected struct{ ITunesDateReview json.RawMessage }
				}
			}
		}
	}
	raw := recoveryBody(t, s, j.ID)
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original.DraftDate, wire.LinkPrior.Review.DraftDate) || !reflect.DeepEqual(original.RecordingSearch.Selected.ITunesDateReview, wire.LinkPrior.Review.RecordingSearch.Selected.ITunesDateReview) {
		t.Fatal("link changed stored decision bytes")
	}
	tampered := linked
	prior := *linked.LinkPrior
	date := *prior.Review.DraftDate
	date.Correction.Note = "tampered"
	prior.Review.DraftDate = &date
	tampered.LinkPrior = &prior
	if err := s.save(&tampered); err == nil || recoveryBody(t, s, j.ID) != raw {
		t.Fatal("linked manual evidence was rewritten")
	}
	s.Close()
	s = reopen()
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.DraftDate, &manual) || !reflect.DeepEqual(j.ITunesDateReview(), &itunes) || j.Approved != nil || j.Pending != nil {
		t.Fatal("link cancellation failed to restore both independent reviews")
	}
	var restored struct {
		DraftDate       json.RawMessage
		RecordingSearch struct {
			Selected struct{ ITunesDateReview json.RawMessage }
		}
	}
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, restored) {
		t.Fatal("cancellation changed stored decision bytes")
	}
}

func TestITunesDateSourceChangeRequiresIndependentDiscards(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveManualWithITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
	if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), map[string][]string{"COMMENT": {"Changed synthetic source"}}, 0); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if _, err := s.Scan(t.Context()); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatalf("changed source silently removed decisions: %v", err)
	}
	if err := s.DiscardITunesDate(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before = recoveryBody(t, s, j.ID)
	if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "manual DATE") || recoveryBody(t, s, j.ID) != before {
		t.Fatalf("changed source silently removed manual decision: %v", err)
	}
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, false); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("source change bypassed manual discard consent")
	}
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, true); err != nil {
		t.Fatalf("cannot explicitly discard stale manual decision: %v", err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DiscardITunesEditionDraft(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatalf("scan remained blocked after separate discards: %v", err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftDate != nil || j.ITunesDateReview() != nil || j.Approved != nil || j.Pending != nil || len(s.queued) != 0 {
		t.Fatal("source update revived discarded decisions or granted authority")
	}
}

func TestITunesDateManualApprovalStillNeedsConsent(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "initial"}[initial], func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveManualWithITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
			before := recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Explicit approval", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("approval bypassed separate date priority consent")
			}
			if err := s.ResolveITunesDates(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), false); err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("priority resolved without consent")
			}
			j = resolveITunesDate(t, s, j)
			before = recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Explicit approval", false, false, false, false, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("date review granted import completion or processing")
			}
			manual, itunes := *j.DraftDate, *j.ITunesDateReview()
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				number, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				before = recoveryBody(t, s, j.ID)
				if err := s.ApplyInitial(number, false); err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("initial approval bypassed processing consent")
				}
				if err := s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if j.FieldSources["DATE"] != "manual" || j.Approved.Value("DATE") != "2021-03-04" || !reflect.DeepEqual(j.TrackCorrections["DATE"], manual.Correction) || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &itunes) {
				t.Fatal("approval lost manual precedence or independent iTunes evidence")
			}
		})
	}
}
