package flow

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestDiscoveryOutputSearchOnlyRootMissingSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	before := snapshotOutputReview(t, s, j.ID)
	bytes := outputBytes(t, s, j)
	if err := s.input.Remove(j.Source); err != nil {
		t.Fatal(err)
	}
	if err := s.output.Remove(j.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	delete(bytes, j.Owned[0].Path)
	if err := os.Chmod(s.InputPath, 0111); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.InputPath, 0700) })
	_, err := s.Scan(t.Context())
	if err == nil || !strings.Contains(err.Error(), "SOURCE") || !errors.Is(err, fs.ErrPermission) {
		t.Fatal("source access diagnostic must remain visible", err)
	}
	assertAuditHold(t, s, j, before, j.Owned[0].Path)
	assertAuditOutputBytes(t, s, j, bytes)
}
