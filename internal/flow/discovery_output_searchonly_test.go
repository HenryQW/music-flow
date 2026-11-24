package flow

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiscoveryOutputSearchOnlyRoot(t *testing.T) {
	for _, readable := range []bool{false, true} {
		name := "unreadable-source"
		if readable {
			name = "readable-source"
		}
		t.Run(name, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Fatal("non-root required")
			}
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			before := snapshotOutputReview(t, s, j.ID)
			bytes := outputBytes(t, s, j)
			if err := s.output.Remove(j.Owned[0].Path); err != nil {
				t.Fatal(err)
			}
			delete(bytes, j.Owned[0].Path)
			source := filepath.Join(s.InputPath, j.Source)
			if !readable {
				if err := os.Chmod(source, 0000); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(s.InputPath, 0111); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(s.InputPath, 0700); _ = os.Chmod(source, 0600) })
			state, err := s.outputSourceCheck(t.Context(), j.Source)
			if state.state != outputSourceRootUnreadable || !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("need unreadable root and source witness: state=%v err=%v", state.state, err)
			}
			_, err = s.Scan(t.Context())
			if err == nil || !strings.Contains(err.Error(), "SOURCE") || !errors.Is(err, fs.ErrPermission) {
				t.Fatal("source denial must remain visible", err)
			}
			assertAuditHold(t, s, j, before, j.Owned[0].Path)
			assertAuditOutputBytes(t, s, j, bytes)
		})
	}
}
