package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func dateReview(t *testing.T, s *Store, path, date string, pos int) Job {
	t.Helper()
	j := identityApprovalReview(t, s, path, mbReleaseID, pos)
	o, err := captureReleaseDate([]byte(fmt.Sprintf(`{"date":%q}`, date)), j, j.RecordingObservation().Inspection.Preview)
	if err != nil {
		t.Fatal(err)
	}
	j.RecordingSearch.Selected.ReleaseDateObservation = o
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	return saveApprovalIdentity(t, s, jobAt(t, s, path))
}
func saveDate(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if _, err := s.ReviewRecordingDate(j.ID, j.Revision, j.RecordingDateToken(), form(j), "Independent edition release documentation", true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}
func TestReviewedReleaseDateApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, date := range []string{"2020", "2020-02", "2020-02-07"} {
			t.Run(fmt.Sprintf("%t/%s", initial, date), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := dateReview(t, s, "one.flac", date, 1)
				if _, err := s.ReviewRecordingDate(j.ID, j.Revision, j.RecordingDateToken(), form(j), "Independent edition release documentation", false); err == nil {
					t.Fatal("missing consent accepted")
				}
				j = saveDate(t, s, j)
				j = identityApprove(t, s, j, initial)
				if j.Approved.Value("DATE") != date || j.AcceptedReleaseDate == nil || j.AcceptedReleaseDate.Date != date {
					t.Fatal("date or evidence lost", j.Approved.Value("DATE"))
				}
			})
		}
	}
}
func TestReviewedReleaseDateRefusal(t *testing.T) {
	for _, reason := range []string{"tamper", "identity", "source", "imported", "invalid"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := dateReview(t, s, "one.flac", "2020-02", 1)
			if reason == "invalid" {
				j.RecordingSearch.Selected.ReleaseDateObservation.Status = "ambiguous"
				if j.RecordingDateToken() != "" {
					t.Fatal("ambiguous date offered")
				}
				return
			}
			j = saveDate(t, s, j)
			switch reason {
			case "tamper":
				j.RecordingDateChoice().Date = "2021"
			case "identity":
				j.RecordingIdentityDraft().InventoryNote = "altered"
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "imported":
				j.Proposed.Tags["DATE"] = []string{"1999"}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing approval", false, false, false, true, j.Profile); err == nil {
				t.Fatal("accepted", reason)
			}
		})
	}
}
func TestReviewedReleaseDateGroup(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := saveDate(t, s, dateReview(t, s, "one.flac", "2020", 1))
			b := saveDate(t, s, dateReview(t, s, "two.flac", "2021", 3))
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

func TestReviewedReleaseDateRejectsLaterConflictingImport(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := saveDate(t, s, dateReview(t, s, "one.flac", "2020", 1))
	identityApprove(t, s, a, false)
	b := dateReview(t, s, "two.flac", "2021", 3)
	b.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(b.ID, b.Revision, shownMetadata(b), "Separate approval", false, false, false, true, b.Profile); err == nil {
		t.Fatal("accepted an imported date that conflicts with an approved reviewed release date")
	}
}

func TestReviewedReleaseDateImportedAndRelease(t *testing.T) {
	t.Run("imported", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := dateReview(t, s, "one.flac", "2020", 1)
		j.Proposed.Tags["DATE"] = []string{"1999"}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if j.RecordingDateToken() == "" {
			t.Fatal("explicit provider review was not offered")
		}
		j = identityApprove(t, s, j, false)
		if j.Approved.Value("DATE") != "1999" {
			t.Fatal("imported date changed")
		}
	})
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("release/%t", initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := saveDate(t, s, dateReview(t, s, "one/a.flac", "2020", 1))
			b := saveDate(t, s, dateReview(t, s, "two/b.flac", "2021", 3))
			if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Independent edition association"); err != nil {
				t.Fatal(err)
			}
			a = jobAt(t, s, a.Source)
			b = jobAt(t, s, b.Source)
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

func TestReviewedReleaseDateJoinConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "one/a.flac", "2020", 1)), false)
	b := dateReview(t, s, "two/b.flac", "2021", 3)
	b.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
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

func TestReviewedReleaseDateDifferentIdentityConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "album/a.flac", "2020", 1)), false)
	b := dateReview(t, s, "album/b.flac", "2020", 3)
	b.Proposed.Tags["DATE"] = []string{"2020"}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	b = identityApprove(t, s, jobAt(t, s, b.Source), false)
	b.State = "review"
	b.SourceHash = digestText("changed synthetic source")
	b.Proposed.Tags["DATE"] = []string{"2021"}
	if err := os.WriteFile(filepath.Join(s.InputPath, b.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideIdentity(b.ID, b.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	b = jobAt(t, s, b.Source)
	before := initialRawState(t, s)
	if err := s.Approve(b.ID, b.Revision, b.Proposed, "Different recording", false, false, false, true, b.Profile); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("conflicting replacement accepted: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("refusal changed saved evidence")
	}
	if jobAt(t, s, a.Source).AcceptedReleaseDate == nil {
		t.Fatal("reviewed evidence lost")
	}
}

func TestReviewedReleaseDateLinkConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "old/a.flac", "2020", 1)), false)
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

func TestReviewedReleaseDateDuplicateProviderSourceBlocksApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := dateReview(t, s, "album/a.flac", "2020", 1)
	peer.Proposed.Tags["DATE"] = []string{"2020"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	peer = identityApprove(t, s, jobAt(t, s, peer.Source), false)
	peer.FieldSources = map[string]string{"DATE": "MusicBrainz"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	j := dateReview(t, s, "album/b.flac", "2021", 3)
	j.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw := editionReviewRaw(t, s, peer.ID)
	damaged := strings.Replace(raw, `"DATE":"MusicBrainz"`, `"DATE":"MusicBrainz","DATE":"imported"`, 1)
	if damaged == raw {
		t.Fatal("missing provider source fixture")
	}
	editionRawStore(t, s, peer, damaged)
	before, files := initialRawState(t, s), recoveryFiles(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate approval", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "duplicate field") {
		t.Fatalf("conflicting approval hid duplicate DATE provenance: %v", err)
	}
	if editionReviewRaw(t, s, peer.ID) != damaged || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("refusal changed raw evidence or files")
	}
}

func TestReviewedReleaseDateHiddenPeerEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "album/a.flac", "2020", 1)), false)
	j := dateReview(t, s, "album/b.flac", "2021", 3)
	j.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw := editionReviewRaw(t, s, peer.ID)
	raw = strings.TrimSuffix(raw, "}") + `,"FutureEvidence":{"keep":[1,2]},"AcceptedReleaseDate":null}`
	editionRawStore(t, s, peer, raw)
	before := initialRawState(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate approval", false, false, false, true, j.Profile); err == nil {
		t.Fatal("approval ignored duplicate reviewed date evidence")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) || editionReviewRaw(t, s, peer.ID) != raw {
		t.Fatal("refusal changed raw evidence")
	}
}

func TestReviewedReleaseDateHiddenPeerJoinAndLink(t *testing.T) {
	for _, action := range []string{"join", "link"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "dest/peer.flac", "2020", 3)), false)
			peer.State = "published"
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			old := dateReview(t, s, "old/a.flac", "2021", 1)
			old.Proposed.Tags["DATE"] = []string{"2021"}
			if err := s.save(&old); err != nil {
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
			var j Job
			if action == "link" {
				j = identityApprovalReview(t, s, "dest/a.flac", mbReleaseID, 1)
			}
			raw := strings.TrimSuffix(editionReviewRaw(t, s, peer.ID), "}") + `,"UnknownFuture":{"keep":true},"acceptedreleasedate":null}`
			editionRawStore(t, s, peer, raw)
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			var err error
			if action == "join" {
				plan, planErr := s.Associate([]int64{peer.ID, old.ID})
				if planErr != nil || plan.Blocked == nil || !strings.Contains(plan.Blocked.Error(), "duplicate field") {
					t.Fatalf("comparison ignored hidden evidence: %v %v", planErr, plan.Blocked)
				}
				err = s.Join([]int64{peer.ID, old.ID}, revisions(peer, old), false, "Same edition")
			} else {
				err = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same edition")
			}
			if err == nil || !strings.Contains(err.Error(), "duplicate field") {
				t.Fatalf("hidden evidence accepted: %v", err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || editionReviewRaw(t, s, peer.ID) != raw {
				t.Fatal("refusal changed evidence or files")
			}
		})
	}
}

func TestReviewedReleaseDateJoinRejectsHiddenEvidenceWithEqualDates(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := dateReview(t, s, "dest/peer.flac", "2020", 3)
	peer.Proposed.Tags["DATE"] = []string{"2020"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	peer = identityApprove(t, s, jobAt(t, s, peer.Source), false)
	peer.State = "published"
	peer.FieldSources = map[string]string{"DATE": "MusicBrainz"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	other := dateReview(t, s, "old/a.flac", "2020", 1)
	other.Proposed.Tags["DATE"] = []string{"2020"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	other = identityApprove(t, s, jobAt(t, s, other.Source), false)
	other.State = "published"
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	raw := editionReviewRaw(t, s, peer.ID)
	raw = strings.Replace(raw, `"DATE":"MusicBrainz"`, `"DATE":"MusicBrainz","DATE":"imported"`, 1)
	if !strings.Contains(raw, `"DATE":"MusicBrainz","DATE":"imported"`) {
		t.Fatal("missing duplicate fixture")
	}
	editionRawStore(t, s, peer, raw)
	before, files := initialRawState(t, s), recoveryFiles(t, s)
	chosen := []int64{peer.ID, other.ID}
	plan, err := s.Associate(chosen)
	if err != nil || plan.Blocked == nil || !strings.Contains(plan.Blocked.Error(), "duplicate field") {
		t.Fatalf("comparison accepted ambiguous provenance: %v %v", err, plan.Blocked)
	}
	if err := s.Join(chosen, revisions(peer, other), false, "Same edition"); err == nil || !strings.Contains(err.Error(), "duplicate field") {
		t.Fatalf("join accepted ambiguous provenance: %v", err)
	}
	if editionReviewRaw(t, s, peer.ID) != raw || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("refusal changed evidence or files")
	}
}

func TestReviewedReleaseDateJoinRejectsNoncanonicalProvenance(t *testing.T) {
	for _, tc := range []struct {
		name, sources string
		allowed       bool
	}{
		{"provider-and-manual", `"DATE":"MusicBrainz","date":"manual"`, false},
		{"manual-only", `"date":"manual"`, false},
		{"duplicate-and-alias", `"DATE":"MusicBrainz","DATE":"imported","date":"manual"`, false},
		{"malformed-alias", `"DATE":"MusicBrainz","date":{"unknown":1}`, false},
		{"punctuated-null", `"DATE":"MusicBrainz","d_a-t.e":null`, false},
		{"unrelated-fields", `"DATE":"MusicBrainz","DATE_ADDED":"manual"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer := dateReview(t, s, "dest/peer.flac", "2020", 3)
			peer.Proposed.Tags["DATE"] = []string{"2020"}
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			peer = identityApprove(t, s, jobAt(t, s, peer.Source), false)
			peer.State = "published"
			peer.Approved.Tags["DATE_ADDED"] = []string{"2020-01-01"}
			peer.FieldSources = map[string]string{"DATE": "MusicBrainz"}
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			other := dateReview(t, s, "old/a.flac", "2020", 1)
			other.Proposed.Tags["DATE"] = []string{"2020"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			other = identityApprove(t, s, jobAt(t, s, other.Source), false)
			other.State = "published"
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := editionReviewRaw(t, s, peer.ID)
			damaged := strings.Replace(raw, `"DATE":"MusicBrainz"`, tc.sources, 1)
			if damaged == raw {
				t.Fatal("missing DATE provenance fixture")
			}
			editionRawStore(t, s, peer, damaged)
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			chosen := []int64{peer.ID, other.ID}
			plan, planErr := s.Associate(chosen)
			joinErr := s.Join(chosen, revisions(peer, other), false, "Same edition")
			if tc.allowed {
				if planErr != nil || plan.Blocked != nil || joinErr != nil {
					t.Fatalf("unrelated fields blocked: %v %v %v", planErr, plan.Blocked, joinErr)
				}
				got := jobAt(t, s, peer.Source)
				if got.FieldSources["DATE_ADDED"] != "manual" || !reflect.DeepEqual(got.Approved.Tags["DATE_ADDED"], []string{"2020-01-01"}) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("join changed unrelated fields or files")
				}
				return
			}
			if planErr == nil && plan.Blocked == nil {
				t.Error("association preview accepted ambiguous provenance")
			}
			if joinErr == nil {
				t.Error("join accepted ambiguous provenance")
			}
			if editionReviewRaw(t, s, peer.ID) != damaged || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Error("refusal changed evidence or files")
			}
		})
	}
}

func TestReviewedReleaseDateLegacyAndUnrelatedGroups(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := dateReview(t, s, "legacy/a.flac", "2020", 1)
	peer.Proposed.Tags["DATE"] = []string{"2020"}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	peer = identityApprove(t, s, jobAt(t, s, peer.Source), false)
	j := dateReview(t, s, "legacy/b.flac", "2021", 3)
	j.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw := strings.TrimSuffix(editionReviewRaw(t, s, peer.ID), "}") + `,"FutureEvidence":1,"FutureEvidence":2}`
	editionRawStore(t, s, peer, raw)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate approval", false, false, false, true, j.Profile); err != nil {
		t.Fatal("legacy group was blocked:", err)
	}
	if editionReviewRaw(t, s, peer.ID) != raw {
		t.Fatal("legacy raw evidence changed")
	}
	other := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "other/a.flac", "2022", 1)), false)
	rawOther := strings.TrimSuffix(editionReviewRaw(t, s, other.ID), "}") + `,"AcceptedReleaseDate":null,"UnknownFuture":42}`
	editionRawStore(t, s, other, rawOther)
	j2 := dateReview(t, s, "third/a.flac", "2023", 1)
	j2.Proposed.Tags["DATE"] = []string{"2023"}
	if err := s.save(&j2); err != nil {
		t.Fatal(err)
	}
	identityApprove(t, s, jobAt(t, s, j2.Source), false)
	if editionReviewRaw(t, s, other.ID) != rawOther {
		t.Fatal("unrelated group raw evidence changed")
	}
}

func TestReviewedReleaseDateDifferentIdentityLeavesRelease(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	b := dateReview(t, s, "album/b.flac", "2021", 3)
	b.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	b = identityApprove(t, s, jobAt(t, s, b.Source), false)
	c := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "other/c.flac", "2021", 1)), false)
	for _, j := range []*Job{&b, &c} {
		j.State = "published"
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Join([]int64{b.ID, c.ID}, revisions(b, c), false, "Same edition"); err != nil {
		t.Fatal(err)
	}
	identityApprove(t, s, saveDate(t, s, dateReview(t, s, "album/a.flac", "2020", 1)), false)
	b = jobAt(t, s, b.Source)
	b.State = "review"
	b.SourceHash = digestText("different synthetic source")
	if err := os.WriteFile(filepath.Join(s.InputPath, b.Source), []byte("different synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideIdentity(b.ID, b.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	b = jobAt(t, s, b.Source)
	before := initialRawState(t, s)
	if err := s.Approve(b.ID, b.Revision, b.Proposed, "Different recording", false, false, false, true, b.Profile); err == nil || !strings.Contains(err.Error(), "release date conflicts") {
		t.Fatalf("destination folder conflict accepted: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("refusal changed saved evidence")
	}
}

func TestReviewedReleaseDateHiddenPeerInitial(t *testing.T) {
	for _, apply := range []bool{false, true} {
		t.Run(fmt.Sprint(apply), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "album/a.flac", "2020", 1)), false)
			j := dateReview(t, s, "album/b.flac", "2020", 3)
			j.Proposed.Tags["DATE"] = []string{"2020"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = prepareInitial(t, s, jobAt(t, s, j.Source), initialInput(jobAt(t, s, j.Source)))
			var number int64
			var err error
			if apply {
				number, err = s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
			}
			raw := strings.TrimSuffix(editionReviewRaw(t, s, peer.ID), "}") + `,"AcceptedReleaseDate":null,"UnknownFuture":{"keep":true}}`
			editionRawStore(t, s, peer, raw)
			before := initialRawState(t, s)
			if apply {
				err = s.ApplyInitial(number, true)
			} else {
				_, err = s.PreviewInitial(revisions(j))
			}
			if err == nil {
				t.Fatal("initial approval ignored hidden evidence")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || editionReviewRaw(t, s, peer.ID) != raw {
				t.Fatal("refusal changed saved evidence")
			}
		})
	}
}

func TestReviewedReleaseDateCancelLinkConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "old/a.flac", "2020", 1)), false)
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
