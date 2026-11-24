package flow

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoveryOutputSearchOnlyRootMissingParentReturns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	source := filepath.Join(s.InputPath, j.Source)
	album := filepath.Dir(source)
	backup := filepath.Join(filepath.Dir(album), "source-backup")
	if err := os.Link(source, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(album); err != nil {
		t.Fatal(err)
	}
	if err := s.output.Remove(j.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.InputPath, 0111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.InputPath, 0700) })
	state, err := s.outputSourceCheck(t.Context(), j.Source)
	if state.state != outputSourceRootUnreadableAbsent {
		t.Fatalf("unexpected source state=%v err=%v", state.state, err)
	}
	evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
	if err != nil || evidence == nil {
		t.Fatal(err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	if err := os.Mkdir(album, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(backup, source); err != nil {
		t.Fatal(err)
	}
	if err := s.holdAbsentOutput(t.Context(), j, before.Raw, state, *evidence); err == nil {
		t.Fatal("reappearing source was accepted")
	}
	if got := snapshotOutputReview(t, s, j.ID); got.Raw != before.Raw {
		t.Fatal("stale source observation changed the job")
	}
}
