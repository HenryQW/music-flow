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

	"golang.org/x/sys/unix"
)

// Coordinate at the real cooperative checkpoint immediately before metadata
// acquisition. Ignore database/context internals rather than count their calls.
// No syscall replacement, goroutine timing or filesystem sleeps are involved.
type sourceMetadataContext struct {
	context.Context
	calls   int
	entered bool
	action  func()
}

func (c *sourceMetadataContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	if f := runtime.FuncForPC(pc); f != nil && strings.HasSuffix(f.Name(), ".(*Store).outputSourceCheck") {
		c.calls++
		if c.calls == 3 {
			c.entered = true
			c.action()
		}
	}
	return c.Context.Err()
}

func TestDiscoveryOutputAtomicSourceSymlinkSwap(t *testing.T) {
	for _, phase := range []string{"observation", "finalization"} {
		for _, component := range []string{"parent", "final"} {
			t.Run(phase+"/"+component, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := outputAuditPublication(t, s, false)
				output := outputBytes(t, s, j)
				savedSource, err := s.input.ReadFile(j.Source)
				if err != nil {
					t.Fatal(err)
				}
				checkSource := unreadableAuditSource(t, s, j)
				original, err := s.input.Lstat(j.Source)
				if err != nil {
					t.Fatal(err)
				}
				source, err := s.outputSourceCheck(t.Context(), j.Source)
				if source.state != outputSourceDenied || !errors.Is(err, fs.ErrPermission) {
					t.Fatal("need actual initial denial", source, err)
				}
				output[j.Owned[0].Path] = "external synthetic audio bytes"
				if err := s.output.WriteFile(j.Owned[0].Path, []byte(output[j.Owned[0].Path]), 0600); err != nil {
					t.Fatal(err)
				}
				before := snapshotOutputReview(t, s, j.ID)
				evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
				if err != nil || evidence == nil {
					t.Fatal("need independent output evidence", err)
				}
				path := j.Source
				if component == "parent" {
					path = filepath.Dir(j.Source)
				}
				ctx := &sourceMetadataContext{Context: t.Context(), action: func() {
					if err := s.input.Rename(path, path+".original"); err != nil {
						t.Fatal(err)
					}
					if err := s.input.Symlink(filepath.Base(path)+".original", path); err != nil {
						t.Fatal(err)
					}
					followed, err := s.input.Stat(j.Source)
					if err != nil || !os.SameFile(original, followed) || (component == "parent" && !sameSource(original, followed)) {
						t.Fatal("swap must preserve source inode and parent-swap witness", err)
					}
				}}
				if phase == "observation" {
					got, err := s.outputSourceCheck(ctx, j.Source)
					if got.state != outputSourceUnknown || err == nil {
						t.Error("unsafe alias authorized a denied-source witness", got.state, err)
					}
				} else {
					err := s.holdAbsentOutput(ctx, j, before.Raw, source, *evidence)
					if err == nil {
						t.Error("unsafe stable-inode alias authorized Held")
					}
				}
				if !ctx.entered {
					t.Fatal("metadata checkpoint did not coordinate real swap", ctx.calls)
				}
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Error("unsafe source changed exact raw job/History/queue")
				}
				assertAuditOutputBytes(t, s, j, output)
				if err := s.input.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := s.input.Rename(path+".original", path); err != nil {
					t.Fatal(err)
				}
				if component == "parent" {
					checkSource()
				} else {
					if err := os.Chmod(filepath.Join(s.InputPath, j.Source), 0600); err != nil {
						t.Fatal(err)
					}
					now, err := s.input.ReadFile(j.Source)
					if err != nil || string(now) != string(savedSource) {
						t.Fatal("source bytes changed", err)
					}
				}
			})
		}
	}
}

func TestDiscoveryOutputAtomicSourceMetadataBoundaries(t *testing.T) {
	for _, change := range []string{"unchanged", "cancel", "readable", "absent", "unsafe-parent", "permission-parent", "fifo"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			savedSource, err := s.input.ReadFile(j.Source)
			if err != nil {
				t.Fatal(err)
			}
			checkSource := unreadableAuditSource(t, s, j)
			before := snapshotOutputReview(t, s, j.ID)
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			parent := filepath.Dir(j.Source)
			ctx := &sourceMetadataContext{Context: base, action: func() {
				switch change {
				case "cancel":
					cancel()
				case "readable":
					if err := os.Chmod(filepath.Join(s.InputPath, j.Source), 0600); err != nil {
						t.Fatal(err)
					}
				case "absent":
					if err := s.input.Rename(j.Source, j.Source+".original"); err != nil {
						t.Fatal(err)
					}
				case "unsafe-parent":
					if err := s.input.Rename(parent, parent+".original"); err != nil {
						t.Fatal(err)
					}
					if err := s.input.Symlink(filepath.Base(parent)+".original", parent); err != nil {
						t.Fatal(err)
					}
				case "permission-parent":
					if err := os.Chmod(filepath.Join(s.InputPath, parent), 0000); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(filepath.Join(s.InputPath, parent), 0700) })
				case "fifo":
					if err := s.input.Rename(j.Source, j.Source+".original"); err != nil {
						t.Fatal(err)
					}
					if err := unix.Mkfifo(filepath.Join(s.InputPath, j.Source), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			source, err := s.outputSourceCheck(ctx, j.Source)
			if !ctx.entered {
				t.Fatal("metadata checkpoint skipped")
			}
			switch change {
			case "unchanged", "readable":
				if source.state != outputSourceDenied || !errors.Is(err, fs.ErrPermission) {
					t.Error("lost real denial observation", source.state, err)
				}
			case "permission-parent":
				if source.state != outputSourceBlocked || source.witness == nil || !errors.Is(err, fs.ErrPermission) {
					t.Error("blocked ancestor observation lost", source.state, err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) || source.state != outputSourceUnknown {
					t.Error("cancelled observation supplied evidence", source.state, err)
				}
			default:
				if source.state != outputSourceUnknown || err == nil {
					t.Error("unsafe/vanished metadata supplied source evidence", source.state, err)
				}
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("metadata observation changed raw job/History/queue")
			}
			assertAuditOutputBytes(t, s, j, bytes)
			switch change {
			case "readable":
				now, err := s.input.ReadFile(j.Source)
				if err != nil || string(now) != string(savedSource) {
					t.Fatal("source bytes changed", err)
				}
				return // Explicit fixture mode change alters its change time.
			case "permission-parent":
				if err := os.Chmod(filepath.Join(s.InputPath, parent), 0700); err != nil {
					t.Fatal(err)
				}
			case "unsafe-parent":
				if err := s.input.Remove(parent); err != nil {
					t.Fatal(err)
				}
				if err := s.input.Rename(parent+".original", parent); err != nil {
					t.Fatal(err)
				}
			case "absent", "fifo":
				if change == "fifo" {
					if err := s.input.Remove(j.Source); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.input.Rename(j.Source+".original", j.Source); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(s.InputPath, j.Source), 0600); err != nil {
					t.Fatal(err)
				}
				now, err := s.input.ReadFile(j.Source)
				if err != nil || string(now) != string(savedSource) {
					t.Fatal("original source bytes changed", err)
				}
				return
			}
			checkSource()
		})
	}
}

func TestDiscoveryOutputAtomicSourceFinalizationChanges(t *testing.T) {
	for _, change := range []string{"readable", "permission-parent", "cancel"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			sourceBytes, err := s.input.ReadFile(j.Source)
			if err != nil {
				t.Fatal(err)
			}
			checkSource := unreadableAuditSource(t, s, j)
			source, err := s.outputSourceCheck(t.Context(), j.Source)
			if source.state != outputSourceDenied || !errors.Is(err, fs.ErrPermission) {
				t.Fatal("need original permission witness", err)
			}
			bytes[j.Owned[0].Path] = "independently edited synthetic audio"
			if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
				t.Fatal(err)
			}
			evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
			if err != nil || evidence == nil {
				t.Fatal("need real output discrepancy", err)
			}
			before := snapshotOutputReview(t, s, j.ID)
			parent := filepath.Join(s.InputPath, filepath.Dir(j.Source))
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &sourceMetadataContext{Context: base, action: func() {
				switch change {
				case "readable":
					if err := os.Chmod(filepath.Join(s.InputPath, j.Source), 0600); err != nil {
						t.Fatal(err)
					}
				case "permission-parent":
					if err := os.Chmod(parent, 0000); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
				case "cancel":
					cancel()
				}
			}}
			err = s.holdAbsentOutput(ctx, j, before.Raw, source, *evidence)
			if !ctx.entered || err == nil {
				t.Fatal("changed/cancelled final metadata admitted Held", ctx.entered, err)
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("finalization lost cancellation cause", err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("discard changed exact job/History/queue")
			}
			assertAuditOutputBytes(t, s, j, bytes)
			if change == "readable" {
				got, err := s.input.ReadFile(j.Source)
				if err != nil || string(got) != string(sourceBytes) {
					t.Fatal("source bytes changed", err)
				}
			} else {
				if change == "permission-parent" {
					if err := os.Chmod(parent, 0700); err != nil {
						t.Fatal(err)
					}
				}
				checkSource()
			}
		})
	}
}
