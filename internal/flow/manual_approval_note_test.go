package flow

import (
	"fmt"
	"testing"
)

func TestInitialReviewStillRequiresIdentityEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	input := initialInput(j)
	input.Note = "  "
	if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true); err == nil {
		t.Fatal("initial review accepted without identity evidence")
	}
	got := jobAt(t, s, j.Source)
	if got.InitialReview != nil || got.Approved != nil {
		t.Fatal("refused initial review changed approval")
	}
}

func TestApprovalWithoutNoteKeepsEachCorrection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := identityMedia(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.ApprovalNote != "" {
		t.Fatalf("state %s, note %q: %s", j.State, j.ApprovalNote, j.Message)
	}
	noted := j
	noted.ApprovalNote = "Written evidence"
	for name, gate := range map[string]func(Job) error{
		"title and artists": Job.CanCorrectTrack,
		"genre":             Job.CanCorrectGenre,
		"wrong match":       Job.CanReopenWrongMatch,
		"artist refresh":    Job.CanPriorityArtistRefresh,
		"title refresh":     Job.CanPriorityTitleRefresh,
		"relationships":     func(j Job) error { _, err := j.RelationshipIdentity(); return err },
		"identity":          func(j Job) error { _, err := j.PublishedRelationshipIdentity(); return err },
		"provider date":     func(j Job) error { _, err := providerDateIdentity(j); return err },
	} {
		if with, without := fmt.Sprint(gate(noted)), fmt.Sprint(gate(j)); with != without {
			t.Errorf("%s: with a note: %s; without a note: %s", name, with, without)
		}
	}
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"ARTIST": {"正确歌手"}}, "Original credit on the booklet", true, true); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.Approved.Value("ARTIST") != "正确歌手" {
		t.Fatalf("state %s, artist %s: %s", j.State, j.Approved.Value("ARTIST"), j.Message)
	}
	if err := s.ReopenWrongMatch(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
}
