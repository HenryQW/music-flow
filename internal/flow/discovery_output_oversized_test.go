package flow

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func oversizedAuditSource(t *testing.T, s *Store, j Job) func(bool, int64) {
	t.Helper()
	path := filepath.Join(s.InputPath, j.Source)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, (512<<20)+1); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return func(strict bool, size int64) {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		after, err := f.Stat()
		if err != nil || !os.SameFile(before, after) || after.Size() != size || (strict && !sameSource(before, after)) {
			t.Fatal("source witness changed", err)
		}
		prefix := make([]byte, len(original))
		if _, err := io.ReadFull(f, prefix); err != nil || string(prefix) != string(original) {
			t.Fatal("source prefix changed", err)
		}
		var tail [1]byte
		if _, err := f.ReadAt(tail[:], (512 << 20)); err != nil || tail[0] != 0 {
			t.Fatal("sparse source tail changed", err)
		}
	}
}

func TestDiscoveryOutputOversizedSource(t *testing.T) {
	for _, change := range []string{"unchanged", "modified", "missing"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			checkSource := oversizedAuditSource(t, s, j)
			path := j.Owned[0].Path
			switch change {
			case "modified":
				bytes[path] = "external synthetic output"
				if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := s.output.Remove(path); err != nil {
					t.Fatal(err)
				}
				delete(bytes, path)
			}
			before := snapshotOutputReview(t, s, j.ID)
			n, err := s.Scan(t.Context())
			if n != 0 || err == nil || !strings.Contains(err.Error(), "file exceeds 512 MiB") {
				t.Fatalf("size diagnostic lost: %d %v", n, err)
			}
			if d := s.Discovery(); !strings.Contains(d.Outputs.Problem, "file exceeds 512 MiB") {
				t.Fatal("independent output diagnostic lost", d.Outputs)
			}
			if change == "unchanged" {
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("size alone changed saved evidence")
				}
			} else {
				assertAuditHold(t, s, j, before, path)
			}
			assertAuditOutputBytes(t, s, j, bytes)
			checkSource(true, (512<<20)+1)
		})
	}
}

type oversizedSaveCancelContext struct {
	context.Context
	cancel  context.CancelFunc
	entered bool
}

func (c *oversizedSaveCancelContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	if f := runtime.FuncForPC(pc); f != nil && strings.HasSuffix(f.Name(), ".(*Store).holdAbsentOutput") {
		c.entered = true
		c.cancel()
	}
	return c.Context.Err()
}

func TestDiscoveryOutputOversizedSaveCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	bytes := outputBytes(t, s, j)
	checkSource := oversizedAuditSource(t, s, j)
	path := j.Owned[0].Path
	bytes[path] = "external synthetic output"
	if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
		t.Fatal(err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	source, err := s.outputSourceCheck(t.Context(), j.Source)
	if err == nil || source.witness == nil {
		t.Fatal("need oversized witness", err)
	}
	evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
	if err != nil || evidence == nil {
		t.Fatal("need output evidence", err)
	}
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &oversizedSaveCancelContext{Context: base, cancel: cancel}
	err = s.holdAbsentOutput(ctx, j, before.Raw, source, *evidence)
	if !ctx.entered || !errors.Is(err, context.Canceled) {
		t.Fatal("save cancellation lost", err)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("cancelled save changed saved evidence")
	}
	assertAuditOutputBytes(t, s, j, bytes)
	checkSource(true, (512<<20)+1)
}

type oversizedFinalizationContext struct {
	context.Context
	once   sync.Once
	action func()
}

func (c *oversizedFinalizationContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	caller, _, _, _ := runtime.Caller(2)
	f, outer := runtime.FuncForPC(pc), runtime.FuncForPC(caller)
	if f != nil && outer != nil && strings.HasSuffix(f.Name(), ".(*Store).outputSourceCheck") && strings.HasSuffix(outer.Name(), ".(*Store).holdAbsentOutput") {
		c.once.Do(c.action)
	}
	return c.Context.Err()
}

func TestDiscoveryOutputOversizedFinalizationWitnesses(t *testing.T) {
	for _, change := range []string{"source", "output"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			checkSource := oversizedAuditSource(t, s, j)
			path := j.Owned[0].Path
			bytes[path] = "external synthetic output"
			if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
				t.Fatal(err)
			}
			before := snapshotOutputReview(t, s, j.ID)
			entered := false
			ctx := &oversizedFinalizationContext{Context: t.Context(), action: func() {
				entered = true
				if change == "source" {
					if err := os.Truncate(filepath.Join(s.InputPath, j.Source), (512<<20)+2); err != nil {
						t.Fatal(err)
					}
				} else {
					bytes[path] = "later external output"
					if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}}
			err := s.scanAbsentOutput(ctx, j, before.Raw)
			if !entered || err == nil || !strings.Contains(err.Error(), "discarded") {
				t.Fatal("finalization accepted stale evidence", entered, err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("stale save changed saved evidence")
			}
			assertAuditOutputBytes(t, s, j, bytes)
			size := int64((512 << 20) + 1)
			if change == "source" {
				size++
			}
			checkSource(change != "source", size)
		})
	}
}

func TestDiscoveryOutputOversizedWitnesses(t *testing.T) {
	for _, change := range []string{"source", "source-symlink", "output", "reappears", "cancel"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			checkSource := oversizedAuditSource(t, s, j)
			path := j.Owned[0].Path
			if change == "reappears" {
				if err := s.output.Remove(path); err != nil {
					t.Fatal(err)
				}
				delete(bytes, path)
			} else {
				bytes[path] = "external synthetic output"
				if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered := false
			ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() {
				entered = true
				switch change {
				case "source":
					if err := os.Truncate(filepath.Join(s.InputPath, j.Source), (512<<20)+2); err != nil {
						t.Error(err)
					}
				case "source-symlink":
					if err := s.input.Rename(j.Source, j.Source+".original"); err != nil {
						t.Fatal(err)
					}
					if err := s.input.Symlink(filepath.Base(j.Source)+".original", j.Source); err != nil {
						t.Fatal(err)
					}
				case "output", "reappears":
					bytes[path] = "later external output"
					if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
						t.Error(err)
					}
				case "cancel":
					cancel()
				}
			}}
			err := s.scanAbsentOutput(ctx, j, before.Raw)
			if !entered || err == nil {
				t.Fatalf("stale evidence was not refused: entered=%v err=%v", entered, err)
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost", err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("stale evidence changed saved job, history or queue")
			}
			assertAuditOutputBytes(t, s, j, bytes)
			if change == "source-symlink" {
				if err := s.input.Remove(j.Source); err != nil {
					t.Fatal(err)
				}
				if err := s.input.Rename(j.Source+".original", j.Source); err != nil {
					t.Fatal(err)
				}
			}
			size := int64((512 << 20) + 1)
			if change == "source" {
				size++
			}
			checkSource(change != "source" && change != "source-symlink", size)
		})
	}
}

func TestDiscoveryOutputOversizedDirectoryReplacements(t *testing.T) {
	for _, replacement := range []string{"input-parent-hardlink", "input-root", "output-root", "output-parent"} {
		t.Run(replacement, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			originalOutput := outputBytes(t, s, j)
			checkSource := oversizedAuditSource(t, s, j)
			if err := s.output.Remove(j.Owned[0].Path); err != nil {
				t.Fatal(err)
			}
			parent := filepath.Join(s.InputPath, filepath.Dir(j.Source))
			var original, fresh string
			switch replacement {
			case "input-parent-hardlink":
				original, fresh = parent, parent+".replacement"
				if err := os.Mkdir(fresh, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(filepath.Join(s.InputPath, j.Source), filepath.Join(fresh, filepath.Base(j.Source))); err != nil {
					t.Fatal(err)
				}
			case "input-root":
				original, fresh = s.InputPath, s.InputPath+".replacement"
				if err := os.Mkdir(fresh, 0700); err != nil {
					t.Fatal(err)
				}
			case "output-root", "output-parent":
				original = s.OutputPath
				if replacement == "output-parent" {
					original = filepath.Join(s.OutputPath, filepath.Dir(j.Owned[0].Path))
					if original == s.OutputPath {
						t.Fatal("fixture needs a nested output parent")
					}
				}
				fresh = original + ".replacement"
				if err := os.Mkdir(fresh, 0700); err != nil {
					t.Fatal(err)
				}
				for path, data := range originalOutput {
					rel, err := filepath.Rel(original, filepath.Join(s.OutputPath, path))
					if err != nil || !filepath.IsLocal(rel) {
						t.Fatal("owned output is outside the replacement parent", err)
					}
					p := filepath.Join(fresh, rel)
					if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			entered := false
			ctx := &outputPassContext{Context: t.Context(), target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() {
				entered = true
				if err := os.Rename(original, original+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(fresh, original); err != nil {
					t.Fatal(err)
				}
			}}
			err := s.scanAbsentOutput(ctx, j, before.Raw)
			if !entered || err == nil || !strings.Contains(err.Error(), "file exceeds 512 MiB") || (!strings.Contains(err.Error(), "OUTPUT") && !strings.Contains(err.Error(), "SAVE")) {
				t.Errorf("replacement must retain source and output diagnostics: entered=%v err=%v", entered, err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Error("replacement changed saved job, history or queue")
			}
			if replacement == "output-root" || replacement == "output-parent" {
				for path, want := range originalOutput {
					b, err := os.ReadFile(filepath.Join(s.OutputPath, path))
					if err != nil || string(b) != want {
						t.Error("replacement output changed", path, err)
					}
				}
			}
			if err := os.Rename(original, fresh); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(original+".original", original); err != nil {
				t.Fatal(err)
			}
			delete(originalOutput, j.Owned[0].Path)
			assertAuditOutputBytes(t, s, j, originalOutput)
			checkSource(false, (512<<20)+1)
		})
	}
}
