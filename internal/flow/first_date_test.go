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
)

func TestFirstDateApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			before := []string{"1999", "2000-01"}
			j.Proposed.Tags["DATE"] = before
			j.Proposed.Tags["CUSTOM"] = []string{"exact", "values"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			source, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil {
				t.Fatal(err)
			}
			if err = s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020-02-29", "Independent edition evidence", true, false); err == nil {
				t.Fatal("missing consent accepted")
			}
			if err = s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020-02-29", "Independent edition evidence", true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Approved != nil || j.DraftDate == nil || !reflect.DeepEqual(j.DraftDate.Correction.Before, before) {
				t.Fatal("unapproved evidence lost")
			}
			if !reflect.DeepEqual(j.Proposed.Tags["DATE"], before) {
				t.Fatal("imported date changed")
			}
			j = identityApprove(t, s, j, initial)
			if !reflect.DeepEqual(j.Proposed.Tags["DATE"], before) || !reflect.DeepEqual(j.Approved.Tags["CUSTOM"], []string{"exact", "values"}) {
				t.Fatal("imported or unrelated tags changed")
			}
			if !reflect.DeepEqual(j.Approved.Tags["DATE"], []string{"2020-02-29"}) || !reflect.DeepEqual(j.TrackCorrections["DATE"].Before, before) || j.FieldSources["DATE"] != "manual" {
				t.Fatal("approved date or evidence lost")
			}
			after, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil || !reflect.DeepEqual(source, after) {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestFirstDateSavedEvidenceAndLink(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020-02-29", "Independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior := j.DraftDate
	rawPrior, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Explicit identity evidence"); err != nil {
		t.Fatal(err)
	}
	// Recreate the saved state of a link made before the manual-date gate.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.LinkPrior.Review.DraftDate',json(?)) WHERE id=?`, string(rawPrior), j.ID); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.DraftDate, prior) {
		t.Fatal("link cancellation lost the unapproved decision")
	}
	raw := recoveryBody(t, s, j.ID)
	other := Job{Source: "unrelated.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.DraftDate.Present", "$.DraftDate.Correction.Note", "$.DraftDate.Correction.Values", "$.DraftDate.Correction.Values[0]"} {
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, ?, NULL) WHERE id=?`, raw, path, j.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(j.ID); err == nil {
			t.Fatalf("null date evidence accepted: %s", path)
		}
	}
	if err := s.db.QueryRow(`SELECT json_patch(json_object('DraftDate',json_extract(body,'$.DraftDate')),json_remove(body,'$.DraftDate')) FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	raw = recoveryBody(t, s, j.ID)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart rewrote evidence")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("unrelated work blocked")
	}
}

func TestFirstDateSourceAndAliasRefusals(t *testing.T) {
	for _, reason := range []string{"alias", "source"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			if reason == "alias" {
				j.Proposed.Tags["date"] = []string{"Imported"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020-02-29", "Independent edition evidence", true, true)
			if reason == "alias" {
				if err == nil {
					t.Fatal("ambiguous imported alias accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing approval", false, false, false, true, j.Profile); err == nil {
				t.Fatal("changed source approved")
			}
			got := jobAt(t, s, j.Source)
			if got.Approved != nil || got.DraftDate == nil {
				t.Fatal("refusal changed saved decision")
			}
		})
	}
}

func TestFirstDatePrecision(t *testing.T) {
	for _, value := range []string{"2020", "2020-02", "2020-02-29"} {
		if err := validateFirstDate(value, "Release label evidence"); err != nil {
			t.Fatalf("%q: %v", value, err)
		}
	}
	for _, value := range []string{"0000", "2021-02-29", "2020-13", "2020-2", "2020/02", "2020-02-29T00:00:00Z", "2020 ", "2020-00-01"} {
		if err := validateFirstDate(value, "Release label evidence"); err == nil {
			t.Fatalf("accepted %q", value)
		}
	}
}

func TestFirstDateGroupApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := dateReview(t, s, "one.flac", "2020", 1)
			b := dateReview(t, s, "two.flac", "2021", 3)
			for _, j := range []Job{a, b} {
				value := "2020"
				if j.ID == b.ID {
					value = "2021"
				}
				if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, value, "Release label evidence", true, true); err != nil {
					t.Fatal(err)
				}
			}
			a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			if initial {
				a = prepareInitial(t, s, a, initialInput(a))
				b = prepareInitial(t, s, b, initialInput(b))
				_, err := s.PreviewInitial(revisions(a, b))
				if err == nil || !strings.Contains(err.Error(), "release date conflicts") {
					t.Fatal(err)
				}
			} else {
				identityApprove(t, s, a, false)
				err := s.Approve(b.ID, b.Revision, shownMetadata(b), "Separate approval", false, false, false, true, b.Profile)
				if err == nil || !strings.Contains(err.Error(), "release date conflicts") {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestFirstDateRevisionAndProviderChoice(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := dateReview(t, s, "one.flac", "2020", 1)
	if err := s.SetFirstDate(j.ID, j.Revision-1, j.SourceHash, "2020", "Release label evidence", true, true); err == nil {
		t.Fatal("stale revision accepted")
	}
	j = saveDate(t, s, j)
	if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2021", "Release label evidence", true, true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, jobAt(t, s, j.Source), false)
	if j.Approved.Value("DATE") != "2021" || j.FieldSources["DATE"] != "manual" || j.AcceptedReleaseDate == nil {
		t.Fatal("manual date did not win or provider evidence was lost")
	}
}

func TestFirstDateGroupRejectsHiddenRawEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := dateReview(t, s, "album/a.flac", "2020", 1)
	if err := s.SetFirstDate(peer.ID, peer.Revision, peer.SourceHash, "2020", "Release label evidence", true, true); err != nil {
		t.Fatal(err)
	}
	peer = identityApprove(t, s, jobAt(t, s, peer.Source), false)
	j := dateReview(t, s, "album/b.flac", "2020", 3)
	j.Proposed.Tags["DATE"] = []string{"2020"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw := strings.TrimSuffix(editionReviewRaw(t, s, peer.ID), "}") + `,"TrackCorrections":{}}`
	editionRawStore(t, s, peer, raw)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate approval", false, false, false, true, j.Profile); err == nil {
		t.Fatal("duplicate raw correction evidence accepted")
	}
	if editionReviewRaw(t, s, peer.ID) != raw {
		t.Fatal("raw evidence changed")
	}
}

func TestFirstDateJoinConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := dateReview(t, s, "one/a.flac", "2020", 1)
	b := dateReview(t, s, "two/b.flac", "2021", 3)
	for _, item := range []struct {
		job  Job
		date string
	}{{a, "2020"}, {b, "2021"}} {
		if err := s.SetFirstDate(item.job.ID, item.job.Revision, item.job.SourceHash, item.date, "Independent edition evidence", true, true); err != nil {
			t.Fatal(err)
		}
	}
	a = identityApprove(t, s, jobAt(t, s, a.Source), false)
	b = identityApprove(t, s, jobAt(t, s, b.Source), false)
	for _, j := range []*Job{&a, &b} {
		j.State = "published"
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	before := initialRawState(t, s)
	if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Same edition"); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("conflicting association accepted: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("refusal changed saved evidence")
	}
}

func TestFirstDateLinkConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := dateReview(t, s, "old/a.flac", "2020", 1)
	if err := s.SetFirstDate(old.ID, old.Revision, old.SourceHash, "2020", "Independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	old = identityApprove(t, s, jobAt(t, s, old.Source), false)
	old.State, old.PublishedStem = "published", "library/a"
	if err := s.output.WriteFile("library/a.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/a.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	peer := dateReview(t, s, "new/b.flac", "2021", 3)
	peer.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	identityApprove(t, s, jobAt(t, s, peer.Source), false)
	j := identityApprovalReview(t, s, "new/a.flac", mbReleaseID, 1)
	before, files := initialRawState(t, s), recoveryFiles(t, s)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same exact edition"); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("conflicting link accepted: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("refusal changed evidence or files")
	}
}

func TestFirstDateCancelLinkConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := dateReview(t, s, "old/a.flac", "2020", 1)
	if err := s.SetFirstDate(old.ID, old.Revision, old.SourceHash, "2020", "Independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	old = identityApprove(t, s, jobAt(t, s, old.Source), false)
	old.State, old.PublishedStem = "published", "library/a"
	if err := s.output.WriteFile("library/a.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/a.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j := identityApprovalReview(t, s, "new/a.flac", mbReleaseID, 1)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same edition"); err != nil {
		t.Fatal(err)
	}
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	peer := dateReview(t, s, "old/b.flac", "2021", 3)
	peer.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	identityApprove(t, s, jobAt(t, s, peer.Source), false)
	before, files := initialRawState(t, s), recoveryFiles(t, s)
	if err := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("conflicting restoration accepted: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("refusal changed saved evidence or files")
	}
}

func TestFirstDateIdentityChangesRequireDiscard(t *testing.T) {
	for _, action := range []string{"discard", "inspection", "reselect", "search", "save"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := dateReview(t, s, "one.flac", "2020", 1)
			if action == "save" {
				if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020", "Exact edition release evidence", true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			before := recoveryBody(t, s, j.ID)
			requests := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				requests++
				return recordingSearchResponse(recordingInspectionSearchBody()), nil
			})
			var err error
			switch action {
			case "save":
				track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false)
			case "discard":
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true)
			case "inspection":
				_, err = s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j))
			case "reselect":
				_, err = s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+j.RecordingObservation().Result.ID, form(j))
			case "search":
				_, err = s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, form(j))
			}
			if err == nil || !strings.Contains(err.Error(), "manual DATE") || requests != 0 || recoveryBody(t, s, j.ID) != before {
				t.Fatalf("%s did not preserve manual evidence before any request: %v", action, err)
			}
		})
	}
}

func TestFirstDateMembershipChangesRequireDiscard(t *testing.T) {
	for _, action := range []string{"join", "leave"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := dateReview(t, s, "one.flac", "2020", 1)
			if action == "leave" {
				if err := s.Join([]int64{j.ID}, revisions(j), true, "Synthetic edition evidence"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020", "Exact edition release evidence", true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			before := recoveryBody(t, s, j.ID)
			change := func(j Job) error {
				if action == "join" {
					return s.Join([]int64{j.ID}, revisions(j), true, "Synthetic edition evidence")
				}
				return s.Leave(j.ID, j.Revision)
			}
			if err := change(j); err == nil || !strings.Contains(err.Error(), "manual DATE") || recoveryBody(t, s, j.ID) != before {
				t.Fatalf("%s erased a separate decision: %v", action, err)
			}
			if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "", "", false, true); err != nil {
				t.Fatal(err)
			}
			if err := change(jobAt(t, s, j.Source)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFirstDateLeaveRejectsFolderConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := dateReview(t, s, "same/a.flac", "2020", 1)
	if err := s.SetFirstDate(a.ID, a.Revision, a.SourceHash, "2020", "Independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	a = identityApprove(t, s, jobAt(t, s, a.Source), false)
	a.State = "published"
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	a = jobAt(t, s, a.Source)
	if err := s.Join([]int64{a.ID}, revisions(a), false, "Same edition"); err != nil {
		t.Fatal(err)
	}
	a = jobAt(t, s, a.Source)
	b := dateReview(t, s, "same/b.flac", "2021", 3)
	if err := s.SetFirstDate(b.ID, b.Revision, b.SourceHash, "2021", "Independent edition evidence", true, true); err != nil {
		t.Fatal(err)
	}
	identityApprove(t, s, jobAt(t, s, b.Source), false)
	before := initialRawState(t, s)
	if err := s.Leave(a.ID, a.Revision); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("conflicting destination folder accepted: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("refusal changed saved evidence")
	}
	// A prospective new identity does not replace the approval on removal.
	a.NewIdentity = a.SourceHash
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	a = jobAt(t, s, a.Source)
	before = initialRawState(t, s)
	if err := s.Leave(a.ID, a.Revision); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("new identity bypassed the saved approval: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("refusal changed saved evidence with new identity")
	}
}
