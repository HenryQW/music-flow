package flow

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoveryOutputSearchOnlyRootParentReplacement(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	album := filepath.Join(s.InputPath, filepath.Dir(j.Source))
	alternate := album + ".alternate"
	if err := os.Mkdir(alternate, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(s.InputPath, j.Source), filepath.Join(alternate, filepath.Base(j.Source))); err != nil {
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
	if state.state != outputSourceRootUnreadable {
		t.Fatalf("unexpected source state=%v err=%v", state.state, err)
	}
	evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
	if err != nil || evidence == nil {
		t.Fatal(err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	if err := os.Rename(album, album+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(alternate, album); err != nil {
		t.Fatal(err)
	}
	if err := s.holdAbsentOutput(t.Context(), j, before.Raw, state, *evidence); err == nil {
		t.Fatal("replaced source directory was accepted")
	}
}
