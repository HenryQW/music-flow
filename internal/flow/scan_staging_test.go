package flow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestScanStagingNamesAndLimits(t *testing.T) {
	output := t.TempDir()
	stage := filepath.Join(output, ".staging")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(output)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := &Store{output: root}
	outside := filepath.Join(t.TempDir(), "sentinel")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(stage, "scan-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(stage, "scan-dir"), 0000); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"check-leftover", "lookup-leftover", "fingerprint-leftover", "job-1-possible"} {
		if err := os.Mkdir(filepath.Join(stage, prefix), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.ScanStaging(); got.Matches != 5 || got.Publication != 1 || got.Incomplete {
		t.Fatalf("names: %+v", got)
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "keep" {
		t.Fatalf("sentinel changed: %q %v", b, err)
	}
	for i := 0; i < scanStagingEntryLimit; i++ {
		if err := os.WriteFile(filepath.Join(stage, fmt.Sprintf("other-%04d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.ScanStaging(); !got.Incomplete {
		t.Fatalf("limit not reported: %+v", got)
	}
	// Replace the directory itself with a link: the check must not follow it.
	if err := os.Rename(stage, stage+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), stage); err != nil {
		t.Fatal(err)
	}
	if got := s.ScanStaging(); !got.Incomplete || got.Matches != 0 || got.Publication != 0 {
		t.Fatalf("staging symlink: %+v", got)
	}
}

func TestCheckStagingCleanupFailureIsLogged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	output := t.TempDir()
	stage := filepath.Join(output, ".staging")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(stage, "synthetic.flac")
	if err := os.WriteFile(staged, []byte("synthetic bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(staged)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(output)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	store := &Store{output: root, OutputPath: output}
	var copyDir string
	previous := inspectStaged
	inspectStaged = func(path string) (Metadata, error) {
		copyDir = filepath.Dir(path)
		if err := os.Chmod(copyDir, 0500); err != nil {
			return Metadata{}, err
		}
		return Metadata{}, nil
	}
	t.Cleanup(func() {
		inspectStaged = previous
		if copyDir != "" {
			_ = os.Chmod(copyDir, 0700)
		}
	})
	var messages bytes.Buffer
	old := log.Writer()
	log.SetOutput(&messages)
	defer log.SetOutput(old)
	journal := Journal{New: []NewFile{{Path: "library/synthetic.flac", Stage: ".staging/synthetic.flac", Hash: hash}}}
	if _, err := store.stagedMetadata(journal, Metadata{}, nil); err != nil {
		t.Fatal(err)
	}
	if copyDir == "" || !strings.Contains(messages.String(), filepath.Base(copyDir)) || !strings.Contains(messages.String(), "permission denied") || strings.Contains(messages.String(), output) {
		t.Fatalf("cleanup failure not safely logged: %q", messages.String())
	}
	if got, err := os.ReadFile(staged); err != nil || string(got) != "synthetic bytes" {
		t.Fatalf("staged source changed: %q %v", got, err)
	}
}

// Cancel once the private snapshot has received bytes, not before copying starts.
type cancelAfterSnapshotWrite struct {
	context.Context
	cancel context.CancelFunc
	stage  string
	bytes  int64
}

func (c *cancelAfterSnapshotWrite) Err() error {
	if c.bytes == 0 {
		paths, _ := filepath.Glob(filepath.Join(c.stage, "fingerprint-*", "source.flac"))
		if len(paths) == 1 {
			if info, err := os.Stat(paths[0]); err == nil && info.Size() > 0 {
				c.bytes = info.Size()
				c.cancel()
			}
		}
	}
	return c.Context.Err()
}

func TestMetadataSnapshotStopsOnCancellation(t *testing.T) {
	input, output := t.TempDir(), t.TempDir()
	source := filepath.Join(input, "synthetic.flac")
	data := bytes.Repeat([]byte("synthetic source"), 1<<16)
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(source)
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(output, ".staging")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(input)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	store := &Store{input: root, OutputPath: output}
	for _, duringCopy := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		var afterWrite *cancelAfterSnapshotWrite
		if duringCopy {
			afterWrite = &cancelAfterSnapshotWrite{Context: ctx, cancel: cancel, stage: stage}
			ctx = afterWrite
		} else {
			cancel()
		}
		used := false
		err = store.snapshot(ctx, Job{Source: "synthetic.flac", SourceHash: hash}, "fingerprint-", func(_, _ string) error {
			used = true
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || used || duringCopy && (afterWrite.bytes == 0 || afterWrite.bytes >= int64(len(data))) {
			t.Fatalf("canceled snapshot (during copy %t): err=%v, used=%t, copied=%v", duringCopy, err, used, afterWrite)
		}
		entries, err := os.ReadDir(stage)
		if err != nil || len(entries) != 0 {
			t.Fatalf("staging after cancellation: %v, %v", entries, err)
		}
	}
	if current, err := fileHash(source); err != nil || current != hash {
		t.Fatalf("source changed after cancellation: %s, %v", current, err)
	}
}

func TestMetadataSnapshotCleanupFailureIsLogged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	for _, prefix := range []string{"lookup-", "fingerprint-"} {
		t.Run(prefix, func(t *testing.T) {
			input := t.TempDir()
			output := t.TempDir()
			if err := os.Mkdir(filepath.Join(output, ".staging"), 0700); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(input, "synthetic.flac")
			if err := os.WriteFile(source, []byte("synthetic bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			hash, err := fileHash(source)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(input)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			store := &Store{input: root, OutputPath: output}
			var copyDir string
			t.Cleanup(func() {
				if copyDir != "" {
					_ = os.Chmod(copyDir, 0700)
				}
			})
			var messages bytes.Buffer
			old := log.Writer()
			log.SetOutput(&messages)
			defer log.SetOutput(old)
			err = store.snapshot(context.Background(), Job{Source: "synthetic.flac", SourceHash: hash}, prefix, func(dir, _ string) error {
				copyDir = dir
				return os.Chmod(dir, 0500)
			})
			if err != nil {
				t.Fatal(err)
			}
			if copyDir == "" || !strings.Contains(messages.String(), filepath.Base(copyDir)) || !strings.Contains(messages.String(), "permission denied") || strings.Contains(messages.String(), output) || strings.Contains(messages.String(), input) {
				t.Fatalf("cleanup failure not safely logged: %q", messages.String())
			}
			if got, err := os.ReadFile(source); err != nil || string(got) != "synthetic bytes" {
				t.Fatalf("source changed: %q %v", got, err)
			}
		})
	}
}

func TestScanStagingStartupEarlyFailure(t *testing.T) {
	base := t.TempDir()
	var messages bytes.Buffer
	old := log.Writer()
	log.SetOutput(&messages)
	defer log.SetOutput(old)
	store, err := Open(base, base, filepath.Join(base, "output"))
	if store != nil {
		store.Close()
		t.Fatal("nested roots accepted")
	}
	if err == nil || !strings.Contains(messages.String(), "private staging has not yet been checked") {
		t.Fatalf("startup: error=%v log=%q", err, messages.String())
	}
}

func TestScanStagingStartupDatabaseFailure(t *testing.T) {
	base := t.TempDir()
	data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
	for _, dir := range []string{data, input, filepath.Join(output, ".staging")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(output, ".staging", "scan-old"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(output, ".staging", "job-1-old"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "music-flow.sqlite"), []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	var messages bytes.Buffer
	old := log.Writer()
	log.SetOutput(&messages)
	defer log.SetOutput(old)
	store, err := Open(data, input, output)
	if store != nil {
		store.Close()
		t.Fatal("corrupt database accepted")
	}
	logged := messages.String()
	if err == nil || !strings.Contains(logged, "private staging has not yet been checked") || !strings.Contains(logged, "1 scan-*, check-*, lookup-* or fingerprint-* names found; 1 job-* names found; incomplete: false") || !strings.Contains(logged, "Do not remove publication staging") {
		t.Fatalf("startup: error=%v log=%q", err, logged)
	}
	for _, name := range []string{"scan-old", "job-1-old"} {
		if _, err := os.Stat(filepath.Join(output, ".staging", name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestScanStagingStartupIncompleteBeforeDatabaseFailure(t *testing.T) {
	for _, kind := range []string{"missing", "unreadable", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			if kind == "unreadable" && os.Geteuid() == 0 {
				t.Skip("permission check requires a non-root user")
			}
			base := t.TempDir()
			data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
			for _, dir := range []string{data, input, output} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			stage := filepath.Join(output, ".staging")
			if kind == "unreadable" {
				if err := os.Mkdir(stage, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(stage, 0700) })
			} else if kind == "symlink" {
				if err := os.Symlink(input, stage); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(data, "music-flow.sqlite"), []byte("not a database"), 0600); err != nil {
				t.Fatal(err)
			}
			var messages bytes.Buffer
			old := log.Writer()
			log.SetOutput(&messages)
			defer log.SetOutput(old)
			store, err := Open(data, input, output)
			if store != nil {
				store.Close()
				t.Fatal("corrupt database accepted")
			}
			if err == nil || !strings.Contains(messages.String(), "0 job-* names found; incomplete: true") {
				t.Fatalf("startup: error=%v log=%q", err, messages.String())
			}
			info, statErr := os.Lstat(stage)
			if kind == "missing" && !os.IsNotExist(statErr) || kind == "unreadable" && (statErr != nil || !info.IsDir() || info.Mode().Perm() != 0) || kind == "symlink" && (statErr != nil || info.Mode()&os.ModeSymlink == 0) {
				t.Fatalf("inventory changed staging: %v %v", info, statErr)
			}
		})
	}
}

func TestScanStagingStartupStallRetainsOwnership(t *testing.T) {
	base := t.TempDir()
	data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
	for _, dir := range []string{data, input, output} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	entered, release := make(chan struct{}), make(chan struct{})
	old := scanStartupStaging
	scanStartupStaging = func(s *Store) ScanStagingStatus {
		close(entered)
		<-release
		return s.ScanStaging()
	}
	defer func() { scanStartupStaging = old }()
	finished := make(chan error, 1)
	go func() {
		s, err := OpenWhenReady(data, input, output, func() error { return nil })
		if s != nil {
			s.Close()
		}
		finished <- err
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
			<-finished
		}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("inventory did not start")
	}
	if _, err := os.Stat(filepath.Join(data, "music-flow.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("database opened before inventory: %v", err)
	}
	if s, err := OpenWhenReady(data, input, output, func() error { return nil }); err == nil {
		s.Close()
		t.Fatal("startup released its ownership during inventory")
	}
	close(release)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not resume")
	}
}

func TestCheckStagingCleanupPreservesUnexpectedEntry(t *testing.T) {
	output := t.TempDir()
	stage := filepath.Join(output, ".staging")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(stage, "synthetic.flac")
	if err := os.WriteFile(staged, []byte("synthetic bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(staged)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(output)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	store := &Store{output: root, OutputPath: output}
	var unexpected string
	previous := inspectStaged
	inspectStaged = func(path string) (Metadata, error) {
		unexpected = filepath.Join(filepath.Dir(path), "unrelated")
		if err := os.WriteFile(unexpected, []byte("preserve"), 0600); err != nil {
			return Metadata{}, err
		}
		return Metadata{}, nil
	}
	t.Cleanup(func() { inspectStaged = previous })
	journal := Journal{New: []NewFile{{Path: "library/synthetic.flac", Stage: ".staging/synthetic.flac", Hash: hash}}}
	if _, err := store.stagedMetadata(journal, Metadata{}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(unexpected); err != nil || string(got) != "preserve" {
		t.Fatalf("unexpected entry lost: %q %v", got, err)
	}
}

func TestCheckStagingDoesNotRemoveExistingSnapshot(t *testing.T) {
	output := t.TempDir()
	stage := filepath.Join(output, ".staging")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first.flac", "second.mp3"} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte("synthetic bytes"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash, err := fileHash(filepath.Join(stage, "first.flac"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(output)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	store := &Store{output: root, OutputPath: output}
	var unexpected string
	previous := inspectStaged
	inspectStaged = func(path string) (Metadata, error) {
		unexpected = filepath.Join(filepath.Dir(path), "audio.mp3")
		return Metadata{}, os.WriteFile(unexpected, []byte("preserve"), 0600)
	}
	t.Cleanup(func() { inspectStaged = previous })
	j := Journal{New: []NewFile{{Path: "library/first.flac", Stage: ".staging/first.flac", Hash: hash}, {Path: "library/second.mp3", Stage: ".staging/second.mp3", Hash: hash}}}
	if _, err := store.stagedMetadata(j, Metadata{}, nil); err == nil {
		t.Fatal("existing snapshot did not stop inspection")
	}
	if got, err := os.ReadFile(unexpected); err != nil || string(got) != "preserve" {
		t.Fatalf("existing entry lost: %q %v", got, err)
	}
}

func TestMetadataSnapshotCleanupPreservesUnexpectedEntry(t *testing.T) {
	input, output := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(output, ".staging"), 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(input, "synthetic.flac")
	if err := os.WriteFile(source, []byte("synthetic bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(source)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(input)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	store := &Store{input: root, OutputPath: output}
	var unexpected string
	err = store.snapshot(context.Background(), Job{Source: "synthetic.flac", SourceHash: hash}, "lookup-", func(dir, _ string) error {
		unexpected = filepath.Join(dir, "unrelated")
		return os.WriteFile(unexpected, []byte("preserve"), 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(unexpected); err != nil || string(got) != "preserve" {
		t.Fatalf("unexpected entry lost: %q %v", got, err)
	}
}

func TestScanCleanupPreservesUnexpectedEntry(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	sourcePath := source(t, s, "flac")
	before, err := fileHash(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nfor arg do last=$arg; done\nprintf preserve > \"${last%%/*}/unrelated\"\nexec %q \"$@\"\n", probe)
	if err := os.WriteFile(filepath.Join(bin, "ffprobe"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := s.Scan(context.Background()); err == nil || !strings.Contains(err.Error(), "remove private scan directory") {
		t.Fatalf("scan did not report retained private directory: %v", err)
	}
	paths, err := filepath.Glob(filepath.Join(s.OutputPath, ".staging", "scan-*", "unrelated"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("unexpected entry lost: %v", paths)
	}
	if got, err := os.ReadFile(paths[0]); err != nil || string(got) != "preserve" {
		t.Fatalf("unexpected entry changed: %q %v", got, err)
	}
	if after, err := fileHash(sourcePath); err != nil || after != before {
		t.Fatalf("source changed: %s %v", after, err)
	}
}
