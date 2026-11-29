package flow

import (
	"maps"
	"strings"
	"testing"
)

func TestFieldPolicyFirstApprovalAndManualEdit(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _, _ := checkedTitle(t, s)
	flags := map[string]FieldPolicy{"TITLE": {Locked: true}, "ARTIST": {ExcludeMatch: true}, "LYRICS": {Locked: true}}
	if err := s.SetFieldPolicies(j.ID, j.Revision, flags, map[string]string{"TITLE": "My title"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFieldPolicies(j.ID, j.Revision, nil, nil); err == nil {
		t.Fatal("stale click removed the lock")
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if j.Shown("TITLE") != "My title" || j.MatchExcluded("TITLE") || !j.MatchExcluded("ARTIST") || j.FieldPolicies["ARTIST"].Locked {
		t.Fatal("independent state or edited title lost after restart")
	}
	if err := s.ReviewTitle(j.ID, j.Revision, nil, "Checked original booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Shown("TITLE") != "My title" {
		t.Fatal("provider draft replaced the locked title")
	}
	m := shownMetadata(j)
	m.Tags["TITLE"] = []string{"Final edit"}
	if err := s.Approve(j.ID, j.Revision, m, "Checked title against booklet", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved.Value("TITLE") != "Final edit" || !j.FieldPolicies["TITLE"].Locked {
		t.Fatal("manual approval did not keep the lock")
	}
	j.Approved.Lyrics += "external sidecar"
	if err := s.save(&j); err == nil || !strings.Contains(err.Error(), "LYRICS is locked") {
		t.Fatalf("lyric change got %v", err)
	}
}

func TestFieldPolicyPublishedRefreshAndUnlock(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, f := publishedTitle(t, s)
	original := j.Approved.Value("TITLE")
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": {Locked: true, ExcludeMatch: true}}, nil); err != nil {
		t.Fatal(err)
	}
	offerTitle(t, f, "Updated title")
	preview := func() Job {
		t.Helper()
		j = mustJob(t, s)
		if err := s.PreviewTitleRefresh(t.Context(), j.ID, j.Revision); err != nil {
			t.Fatal(err)
		}
		return mustJob(t, s)
	}
	j = preview()
	fields := j.RefreshFields()
	if len(fields) != 1 || fields[0].Offered || fields[0].Fetched != "Updated title" {
		t.Fatal(fields)
	}
	apply := func() error {
		return s.ApplyTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Checked booklet", true)
	}
	if err := apply(); err == nil || mustJob(t, s).Approved.Value("TITLE") != original {
		t.Fatal("refresh bypassed lock", err)
	}
	stale := j
	stale.FieldPolicies = nil
	stale.Approved.Tags = maps.Clone(j.Approved.Tags)
	stale.Approved.Tags["TITLE"] = []string{"stale writer"}
	if err := s.save(&stale); err == nil {
		t.Fatal("stale writer removed lock")
	}
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": {ExcludeMatch: true}}, nil); err != nil {
		t.Fatal(err)
	}
	j = preview()
	if !j.RefreshFields()[0].Offered || !j.MatchExcluded("TITLE") {
		t.Fatal("unlock changed exclusion or still blocked refresh")
	}
	if err := apply(); err != nil {
		t.Fatal(err)
	}
	if got := mustJob(t, s).Approved.Value("TITLE"); got != "Updated title" {
		t.Fatal(got)
	}
}

func TestFieldPolicyPreservesLockedSourceObservation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _, _ := checkedTitle(t, s)
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"LYRICS": {Locked: true}, "DURATION": {Locked: true}}, nil); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"LYRICS", "DURATION"} {
		j = mustJob(t, s)
		if key == "LYRICS" {
			j.Proposed.Lyrics += "changed imported lyrics"
		} else {
			j.Duration++
		}
		if err := s.save(&j); err == nil || !strings.Contains(err.Error(), key+" is locked") {
			t.Fatalf("%s replaced under lock: %v", key, err)
		}
	}
}

func TestFieldPolicyPublishedManualCorrection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": {Locked: true}}, nil); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"TITLE": {"My corrected title"}}, "Original booklet", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p := j.FieldPolicies["TITLE"]
	if !p.Locked || p.CoreValue != "My corrected title" || p.Digest != fieldDigest(*j.Approved, "TITLE") {
		t.Fatal("manual correction lost its lock")
	}
}
