package flow

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const foreignBytes = "bytes of another process"

func replaceName(t *testing.T, path string) {
	t.Helper()
	incoming := filepath.Join(t.TempDir(), "incoming")
	if err := os.WriteFile(incoming, []byte(foreignBytes), 0600); err != nil {
		t.Error(err)
	}
	if err := os.Rename(incoming, path); err != nil {
		t.Error(err)
	}
}

func requireForeign(t *testing.T, path string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != foreignBytes {
		t.Errorf("cleanup did not keep the replacement %s: %q %v", filepath.Base(path), got, err)
	}
}

func onlyPath(t *testing.T, pattern string) string {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) != 1 {
		t.Fatalf("%s: %v %v", pattern, paths, err)
	}
	return paths[0]
}

func TestPrivateCopyCleanupKeepsReplacement(t *testing.T) {
	t.Run("scan", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		source(t, s, "flac")
		probe, err := exec.LookPath("ffprobe")
		if err != nil {
			t.Fatal(err)
		}
		bin := t.TempDir()
		script := fmt.Sprintf("#!/bin/sh\nfor arg do last=$arg; done\n%q \"$@\"\nresult=$?\nprintf '%s' > \"$last.incoming\"\nmv \"$last.incoming\" \"$last\"\nexit $result\n", probe, foreignBytes)
		if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		if _, err := s.Scan(t.Context()); err == nil {
			t.Error("the scan reported no problem")
		}
		requireForeign(t, onlyPath(t, filepath.Join(s.OutputPath, ".staging", "scan-*", "source.flac")))
		if recovery, err := s.ScanRecovery(); err != nil || len(recovery.Intents) != 1 {
			t.Errorf("Scan recovery does not list the kept copy: %+v %v", recovery, err)
		}
	})
	t.Run("lookup", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		source(t, s, "flac")
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.snapshot(t.Context(), mustJob(t, s), "lookup-", func(_, p string) error { replaceName(t, p); return nil }); err != nil {
			t.Fatal(err)
		}
		requireForeign(t, onlyPath(t, filepath.Join(s.OutputPath, ".staging", "lookup-*", "source.flac")))
	})
	t.Run("check", func(t *testing.T) {
		s, _, _ := retryFixture(t, false)
		defer s.Close()
		inspect := inspectStaged
		defer func() { inspectStaged = inspect }()
		inspectStaged = func(path string) (Metadata, error) {
			m, err := inspect(path)
			replaceName(t, path)
			return m, err
		}
		runJob(t, s)
		requireForeign(t, onlyPath(t, filepath.Join(s.OutputPath, ".staging", "check-*", "audio.m4a")))
	})
}

// Another process replaces a staged name after the last check of its bytes.
func TestPublicationCleanupKeepsReplacement(t *testing.T) {
	replaceBefore := func(t *testing.T, pattern string) {
		beforePrivateRemoval = func(name string) {
			if strings.HasPrefix(name, "source.") && !strings.Contains(name, ".remove-") {
				replaceName(t, filepath.Join(onlyPath(t, pattern), name))
			}
		}
		t.Cleanup(func() { beforePrivateRemoval = func(string) {} })
	}
	t.Run("completed", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		const rel = "A/Album/01 A.m4a"
		putSource(t, s, rel, releaseTags("1/1", "1/1", "A"))
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		stage := filepath.Join(s.OutputPath, ".staging", "job-*")
		replaceBefore(t, stage)
		approveAndPublish(t, s, rel)
		requireForeign(t, onlyPath(t, filepath.Join(stage, "*")))
	})
	t.Run("superseded", func(t *testing.T) {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		const rel = "A/Album/01 A.m4a"
		putSource(t, s, rel, releaseTags("1/1", "1/1", "A"))
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		j := approveAndPublish(t, s, rel)
		dir := filepath.Join(s.OutputPath, ".staging", fmt.Sprintf("job-%d-superseded", j.ID))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if _, err := copySource(s.input, rel, filepath.Join(dir, "source.m4a")); err != nil {
			t.Fatal(err)
		}
		s.Close()
		replaceBefore(t, dir)
		s = reopen()
		requireForeign(t, filepath.Join(dir, "source.m4a"))
	})
}

// Two processes write to one private name while a removal is under way: the
// first replacement cannot return over the second.
func TestPrivateRemovalKeepsBothReplacements(t *testing.T) {
	path := filepath.Join(t.TempDir(), "source.flac")
	created, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	const second = "bytes of a second process"
	beforePrivateRemoval = func(name string) {
		if name == filepath.Base(path) {
			replaceName(t, path)
		} else if err := os.WriteFile(path, []byte(second), 0600); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { beforePrivateRemoval = func(string) {} })
	if err := removeCreated(path, created); !errors.Is(err, errPrivateCopyReplaced) || !errors.Is(err, fs.ErrExist) {
		t.Errorf("the collision was not reported: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != second {
		t.Errorf("the second file was overwritten: %q %v", got, err)
	}
	requireForeign(t, onlyPath(t, path+".remove-*"))
}
