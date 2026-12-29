package flow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func openImage(t *testing.T, image string) *Store {
	t.Helper()
	s, err := Open(filepath.Join(image, "data"), filepath.Join(image, "input"), filepath.Join(image, "output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// interruptedCopy returns the state that a hard stop leaves while the named
// kind of private copy is in use, and the source of that copy.
func interruptedCopy(t *testing.T, kind string) (image, source string) {
	t.Helper()
	if kind == "check" {
		s, _, j := retryFixture(t, false)
		defer s.Close()
		inspect := inspectStaged
		defer func() { inspectStaged = inspect }()
		inspectStaged = func(path string) (Metadata, error) {
			if image == "" {
				image = copyCrashImage(t, s)
			}
			return inspect(path)
		}
		if _, err := s.stagedUnverified(*j.Pending, *j.Approved); err != nil {
			t.Fatal(err)
		}
		return image, filepath.Join("output", j.Pending.New[0].Stage)
	}
	s, _ := testStore(t)
	defer s.Close()
	const rel = "A/Album/01 A.m4a"
	putSource(t, s, rel, releaseTags("1/1", "1/1", "A"))
	if kind == "scan" {
		entered, release := holdScanInspection(t)
		done := make(chan error, 1)
		go func() { _, err := s.Scan(t.Context()); done <- err }()
		waitFor(t, entered)
		image = copyCrashImage(t, s)
		release()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		return image, filepath.Join("input", rel)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.snapshot(context.Background(), mustJob(t, s), kind+"-", func(string, string) error {
		image = copyCrashImage(t, s)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return image, filepath.Join("input", rel)
}

func TestStartupPrivateCopiesAfterHardStop(t *testing.T) {
	write := func(t *testing.T, path, body string) {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"scan", "check", "lookup", "fingerprint"} {
		saved, sourceName := interruptedCopy(t, kind)
		for _, tc := range []struct {
			name    string
			change  func(t *testing.T, copied, source string)
			removed bool
		}{
			{"complete copy", func(*testing.T, string, string) {}, true},
			{"unfinished copy", func(t *testing.T, copied, _ string) {
				if err := os.Truncate(copied, 100); err != nil {
					t.Fatal(err)
				}
			}, true},
			{"no copy yet", func(t *testing.T, copied, _ string) {
				if err := os.Remove(copied); err != nil {
					t.Fatal(err)
				}
			}, true},
			{"stopped during its removal", func(t *testing.T, copied, _ string) {
				if err := os.Rename(copied, copied+".remove-0123"); err != nil {
					t.Fatal(err)
				}
			}, true},
			{"foreign file", func(t *testing.T, copied, _ string) { replaceName(t, copied) }, false},
			{"longer copy", func(t *testing.T, copied, _ string) {
				b, err := os.ReadFile(copied)
				if err != nil {
					t.Fatal(err)
				}
				write(t, copied, string(b)+"more")
			}, false},
			{"second entry", func(t *testing.T, copied, _ string) {
				write(t, filepath.Join(filepath.Dir(copied), "unrelated"), foreignBytes)
			}, false},
			{"earlier second entry", func(t *testing.T, copied, _ string) {
				b, err := os.ReadFile(copied)
				if err = errors.Join(err, os.Remove(copied)); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(filepath.Dir(copied), "unrelated"), foreignBytes)
				write(t, copied, string(b))
			}, false},
			{"other name", func(t *testing.T, copied, _ string) {
				if err := os.Rename(copied, filepath.Join(filepath.Dir(copied), "kept"+filepath.Ext(copied))); err != nil {
					t.Fatal(err)
				}
			}, false},
			{"changed source", func(t *testing.T, _, source string) { write(t, source, "another source") }, false},
			{"lost source", func(t *testing.T, _, source string) {
				if err := os.Remove(source); err != nil {
					t.Fatal(err)
				}
			}, false},
			{"link", func(t *testing.T, copied, source string) {
				if err := os.Remove(copied); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(source, copied); err != nil {
					t.Fatal(err)
				}
			}, false},
		} {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				image := t.TempDir()
				if err := os.CopyFS(image, os.DirFS(saved)); err != nil {
					t.Fatal(err)
				}
				source := filepath.Join(image, sourceName)
				copied := onlyPath(t, filepath.Join(image, "output", ".staging", kind+"-*", "*"))
				unrecorded := filepath.Join(image, "output", ".staging", kind+"-unrecorded")
				if err := os.Mkdir(unrecorded, 0700); err != nil {
					t.Fatal(err)
				}
				tc.change(t, copied, source)
				before, _ := os.ReadFile(source)
				entries := func() (names []string) {
					list, _ := os.ReadDir(filepath.Dir(copied))
					for _, entry := range list {
						names = append(names, entry.Name())
					}
					return names
				}
				saved := entries()
				s := openImage(t, image)
				if !tc.removed && !slices.Equal(entries(), saved) {
					t.Errorf("a kept folder lost a file: %v, before %v", entries(), saved)
				}
				_, err := os.Lstat(filepath.Dir(copied))
				if removed := os.IsNotExist(err); removed != tc.removed {
					t.Errorf("removed: %v, want %v (%v)", removed, tc.removed, err)
				}
				if _, err := os.Stat(unrecorded); err != nil {
					t.Errorf("a folder without a record was removed: %v", err)
				}
				if after, _ := os.ReadFile(source); string(after) != string(before) {
					t.Error("the source changed")
				}
				if held := s.scanHold() != nil; held != (kind == "scan" && !tc.removed) {
					t.Errorf("scan hold: %v", held)
				}
			})
		}
	}
}

// A removal that fails halfway keeps its record, so the next start finishes it.
func TestPrivateCopyRecordOutlivesFailedRemoval(t *testing.T) {
	image, _ := interruptedCopy(t, "check")
	copied := onlyPath(t, filepath.Join(image, "output", ".staging", "check-*", "*"))
	unrelated := filepath.Join(filepath.Dir(copied), "unrelated")
	if err := os.WriteFile(unrelated, []byte(foreignBytes), 0600); err != nil {
		t.Fatal(err)
	}
	openImage(t, image).Close()
	requireForeign(t, unrelated)
	if err := os.Remove(unrelated); err != nil {
		t.Fatal(err)
	}
	s := openImage(t, image)
	for _, name := range stagingNames(t, s) {
		if strings.HasPrefix(name, "check-") {
			t.Errorf("the next start kept %s", name)
		}
	}
}

// Without a record first, a hard stop leaves a folder that no start recognizes.
func TestPrivateCopyNeedsItsRecordFirst(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("DROP TABLE private_copies"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.createPrivateCopy("check-", "output", "library/a.m4a", "audio.m4a"); err == nil {
		t.Fatal("a private copy started without its record")
	}
	if names := stagingNames(t, s); len(names) != 0 {
		t.Fatalf("a folder without a record exists: %v", names)
	}
}
