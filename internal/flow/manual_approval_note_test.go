package flow

import "testing"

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
