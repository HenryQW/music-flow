package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWrongMatchSameSourceReplacement(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, src := identityMedia(t, s)
	j = identityApprove(t, s, j, false)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	old, oldIdentity, hash := j.Owned, j.AcceptedRecordingIdentity, j.SourceHash
	if j.State != "published" || oldIdentity == nil {
		t.Fatal(j.State, j.Message)
	}
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": {Locked: true, ExcludeMatch: true}}, nil); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	locked := j.FieldPolicies["TITLE"]
	for _, unsupported := range []Job{func() Job { x := j; x.Classical = &ClassicalMapping{}; return x }(), func() Job { x := j; x.Release = &Membership{}; return x }()} {
		if unsupported.CanReopenWrongMatch() == nil {
			t.Fatal("accepted unsupported identity state")
		}
	}
	originalSource, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(src, []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.ReopenWrongMatch(j.ID, j.Revision); err == nil {
		t.Fatal("accepted changed source")
	}
	if err = os.WriteFile(src, originalSource, 0600); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(s.OutputPath, old[0].Path)
	originalOutput, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(outputPath, []byte("changed output"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.ReopenWrongMatch(j.ID, j.Revision); err == nil {
		t.Fatal("accepted changed owned output")
	}
	if err = os.WriteFile(outputPath, originalOutput, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ReopenWrongMatch(j.ID, j.Revision-1); err == nil {
		t.Fatal("accepted stale revision")
	}
	if err := s.ReopenWrongMatch(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !j.WrongMatch || !j.SourceChanged() || j.Fresh() || j.RecordingSearch != nil || !reflect.DeepEqual(old, j.Owned) || j.FieldPolicies["TITLE"] != locked {
		t.Fatal("bad reopened state", j)
	}
	if autoMatchEligible(j) {
		t.Fatal("reopened wrong match became eligible for automatic matching")
	}
	unapproved := j
	if err := unapproved.requireSourceApproval(); err == nil {
		t.Fatal("reopened wrong match retained processing approval")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, false, nil, ""); err == nil {
		t.Fatal("accepted the known wrong identity")
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "same identity", true, false, false, true, j.Profile); err == nil {
		t.Fatal("approved the known wrong identity")
	}
	if err := checkOwned(s.output, old); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !j.WrongMatch {
		t.Fatal("reopen marker did not persist")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "The published edition was misidentified"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !j.Fresh() || j.Selection() != nil || autoMatchEligible(j) {
		t.Fatal("old selection survived")
	}
	fixture := identityApprovalReview(t, s, "new-fixture/observation.flac", mbOther, 1)
	j.RecordingSearch = fixture.RecordingSearch
	p := j.RecordingSearch
	p.Source, p.SourceHash = j.Source, j.SourceHash
	p.Selected.Source, p.Selected.SourceHash = j.Source, j.SourceHash
	p.Selected.ListToken = p.ResultToken()
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = saveApprovalIdentity(t, s, j)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Reviewed the correct edition", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.WrongMatch || j.AcceptedRecordingIdentity == nil || j.AcceptedRecordingIdentity.Binding.Release != mbOther || j.FieldPolicies["TITLE"] != locked {
		t.Fatal("wrong identity survived approval")
	}
	if err := checkOwned(s.output, old); err != nil {
		t.Fatal("output changed before replacement", err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.AcceptedRecordingIdentity.Binding.Release != mbOther {
		t.Fatal(j.State, j.Message)
	}
	if got, err := fileHash(src); err != nil || got != hash {
		t.Fatal("source changed", err)
	}
}

func TestWrongMatchRejectsVerifiedOldIdentity(t *testing.T) {
	tags := map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}
	verified := map[string]Verification{}
	for key, values := range tags {
		verified[key] = Verification{Values: values}
	}
	m := Metadata{Tags: tags, Verified: verified}
	j := Job{Approved: &m, AcceptedRecordingIdentity: &AcceptedRecordingIdentity{RecordingIdentityDraft: RecordingIdentityDraft{Binding: RecordingIdentityBinding{Release: mbReleaseID, ReleaseTrack: mbTrack, Recording: mbRecording}}}}
	if err := j.rejectWrongMatchIdentity(nil, m); err == nil {
		t.Fatal("verified rejected identifiers bypassed the new recording draft")
	}
	j.AcceptedRecordingIdentity = nil
	if err := j.rejectWrongMatchIdentity(nil, m); err == nil {
		t.Fatal("verified rejected identifiers bypassed the saved approval")
	}
	unverified := m
	unverified.Verified = nil
	j.Approved = &unverified
	if err := j.rejectWrongMatchIdentity(nil, m); err != nil {
		t.Fatal("unverified imported identifiers were treated as a rejected identity", err)
	}
}
