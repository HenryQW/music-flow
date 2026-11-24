package flow

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// Replace the directory at the cancellation checkpoint immediately before the
// denied lookup. No timing or syscall substitution is involved.
type blockedLookupContext struct {
	context.Context
	calls  int
	action func()
}

func (c *blockedLookupContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	if f := runtime.FuncForPC(pc); f != nil && strings.HasSuffix(f.Name(), ".blockedSourceDeniedLookup") {
		c.calls++
		if c.calls == 1 {
			c.action()
		}
	}
	return c.Context.Err()
}

func TestDiscoveryOutputBlockedWitnessReplacementAtDeniedLookup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	parent := filepath.Join(s.InputPath, filepath.Dir(j.Source))
	if err := os.Chmod(parent, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700); _ = os.Chmod(parent+".original", 0700) })
	source, err := s.outputSourceCheck(t.Context(), j.Source)
	if source.state != outputSourceBlocked || !errors.Is(err, fs.ErrPermission) {
		t.Fatal("need denied directory witness", err)
	}
	if err := s.output.Remove(j.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
	if err != nil || evidence == nil {
		t.Fatal("need missing output evidence", err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	entered := false
	ctx := &blockedLookupContext{Context: t.Context(), action: func() {
		entered = true
		if err := os.Rename(parent, parent+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(parent, 0000); err != nil {
			t.Fatal(err)
		}
	}}
	err = s.holdAbsentOutput(ctx, j, before.Raw, source, *evidence)
	if !entered || err == nil {
		t.Fatal("replacement admitted stale witness", entered, err)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("replacement changed job, history or queue")
	}
}

func TestDiscoveryOutputBlockedInputRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	bytes := outputBytes(t, s, j)
	sourceBytes, err := s.input.ReadFile(j.Source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.output.Remove(j.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	delete(bytes, j.Owned[0].Path)
	before := snapshotOutputReview(t, s, j.ID)
	if err := os.Chmod(s.InputPath, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.InputPath, 0700) })
	if _, err := os.Lstat(filepath.Join(s.InputPath, j.Source)); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("need actual root search denial", err)
	}
	state, err := s.outputSourceCheck(t.Context(), j.Source)
	if state.state != outputSourceBlocked || !errors.Is(err, fs.ErrPermission) {
		t.Fatal("root denial must remain blocked and unknown", state.state, err)
	}
	_, err = s.Scan(t.Context())
	if err == nil || !strings.Contains(err.Error(), "SOURCE") || !errors.Is(err, fs.ErrPermission) {
		t.Fatal("source denial must stay visible", err)
	}
	assertAuditHold(t, s, j, before, j.Owned[0].Path)
	assertAuditOutputBytes(t, s, j, bytes)
	if err := os.Chmod(s.InputPath, 0700); err != nil {
		t.Fatal(err)
	}
	got, err := s.input.ReadFile(j.Source)
	if err != nil || string(got) != string(sourceBytes) {
		t.Fatal("source bytes changed", err)
	}
	anchor := s.inputAnchor
	s.Close()
	if _, err := anchor.Stat(); !errors.Is(err, os.ErrClosed) {
		t.Fatal("input anchor remained open after store close", err)
	}
}

func TestDiscoveryOutputBlockedRootReplacementAtDeniedLookup(t *testing.T) {
	for _, replacement := range []string{"directory", "symlink"} {
		t.Run(replacement, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Fatal("non-root required")
			}
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			if err := s.output.Remove(j.Owned[0].Path); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(s.InputPath, 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(s.InputPath, 0700); _ = os.Chmod(s.InputPath+".original", 0700) })
			source, err := s.outputSourceCheck(t.Context(), j.Source)
			if source.state != outputSourceBlocked || !errors.Is(err, fs.ErrPermission) {
				t.Fatal("need denied root witness", err)
			}
			evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
			if err != nil || evidence == nil {
				t.Fatal("need missing output evidence", err)
			}
			before := snapshotOutputReview(t, s, j.ID)
			entered := false
			ctx := &blockedLookupContext{Context: t.Context(), action: func() {
				entered = true
				if err := os.Rename(s.InputPath, s.InputPath+".original"); err != nil {
					t.Fatal(err)
				}
				if replacement == "directory" {
					err = os.Mkdir(s.InputPath, 0000)
				} else {
					err = os.Symlink(filepath.Base(s.InputPath)+".original", s.InputPath)
				}
				if err != nil {
					t.Fatal(err)
				}
			}}
			err = s.holdAbsentOutput(ctx, j, before.Raw, source, *evidence)
			if !entered || err == nil {
				t.Fatal("root replacement admitted stale witness", entered, err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("root replacement changed job, history or queue")
			}
		})
	}
}
