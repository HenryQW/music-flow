package flow

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyCrashImage copies a paused store as a power loss would leave it: the
// database and its write-ahead log, input and output, without the lock files
// or the shared-memory index that SQLite rebuilds.
func copyCrashImage(t *testing.T, s *Store) string {
	t.Helper()
	src, dst := filepath.Dir(s.OutputPath), t.TempDir()
	for _, root := range []string{"data", "input", "output"} {
		err := filepath.WalkDir(filepath.Join(src, root), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(src, p)
			if err != nil {
				return err
			}
			if d.Name() == ".music-flow.lock" || strings.HasSuffix(d.Name(), "-shm") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if d.IsDir() {
				return os.MkdirAll(filepath.Join(dst, rel), info.Mode().Perm())
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dst, rel), b, info.Mode().Perm())
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func stagingNames(t *testing.T, s *Store) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.OutputPath, ".staging"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// A crash during inspection leaves a private scan copy. A changed copy must
// still hold scans and its report after restart, and nothing may delete it.
func TestScanCrashDuringInspectionKeepsHoldAfterRestart(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	image := copyCrashImage(t, s)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if names := stagingNames(t, s); len(names) != 0 {
		t.Fatalf("normal cleanup left staging entries: %v", names)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatalf("completed cleanup still holds scans: %v", err)
	}

	replaceName(t, onlyPath(t, filepath.Join(image, "output", ".staging", "scan-*", "source.flac")))
	c, err := Open(filepath.Join(image, "data"), filepath.Join(image, "input"), filepath.Join(image, "output"))
	if err != nil {
		t.Fatalf("restart after crash failed: %v", err)
	}
	defer c.Close()
	before := stagingNames(t, c)
	if len(before) != 1 || !strings.HasPrefix(before[0], "scan-") {
		t.Fatalf("crash image has no private scan copy: %v", before)
	}
	report := hintStatus(t, c).Hints[0]
	if err := c.LidarrAction(report.ID, report.Revision, "dismiss"); err == nil {
		t.Fatal("report was dismissed while its interrupted scan copy is unresolved")
	}
	if _, err := c.Scan(t.Context()); err == nil {
		t.Fatal("scan was admitted after a crash left an unresolved scan copy")
	}
	if after := stagingNames(t, c); len(after) != 1 || after[0] != before[0] {
		t.Fatalf("held scan changed staging: before %v, after %v", before, after)
	}
	requireForeign(t, filepath.Join(c.OutputPath, ".staging", before[0], "source.flac"))
}

// A cleanup failure whose report update also fails must still hold scans and
// the report after restart, when another file is in the folder.
func TestScanUnrecordedCleanupFailureHoldsAfterRestart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	staging := filepath.Join(s.OutputPath, ".staging")
	if err := os.Chmod(staging, 0500); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	defer os.Chmod(staging, 0700)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_lidarr_cleanup BEFORE UPDATE ON lidarr_hints WHEN json_extract(NEW.body,'$.InspectionFailure') IS NOT NULL BEGIN SELECT RAISE(ABORT,'synthetic cleanup persistence failure'); END`); err != nil {
		release()
		<-done
		t.Fatal(err)
	}
	release()
	if err := <-done; err == nil {
		t.Fatal("cleanup failure was hidden")
	}
	if err := os.Chmod(staging, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_lidarr_cleanup`); err != nil {
		t.Fatal(err)
	}
	replaceName(t, filepath.Join(onlyPath(t, filepath.Join(staging, "scan-*")), "unrelated"))
	s.Close()
	s = reopen()
	report := hintStatus(t, s).Hints[0]
	if err := s.LidarrAction(report.ID, report.Revision, "dismiss"); err == nil {
		t.Fatal("report was dismissed after restart while its scan copy cleanup is unresolved")
	}
	if _, err := s.Scan(t.Context()); err == nil {
		t.Fatal("scan was admitted after restart with unresolved scan copy cleanup")
	}
	if names := stagingNames(t, s); len(names) != 1 || !strings.HasPrefix(names[0], "scan-") {
		t.Fatalf("scan copy evidence changed: %v", names)
	}
}

func TestScanIntentBlocksUninspectedFileWithoutAdvancing(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := os.WriteFile(filepath.Join(s.InputPath, "synthetic.flac"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO scan_intents(body) VALUES(?)", []byte("unidentified")); err != nil {
		t.Fatal(err)
	}
	count, err := s.scanDirectory(t.Context())
	if count != 0 || !errors.Is(err, errScanNotInspected) {
		t.Fatalf("uninspected file: count=%d error=%v", count, err)
	}
	if d := s.Discovery(); d.Visited != 0 || d.Cursor == "synthetic.flac" {
		t.Fatalf("uninspected file advanced: %+v", d)
	}
}

// The removal was complete, so the next start only retires the record.
func TestScanIntentRetirementFailureEndsAtRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.db.Exec(`CREATE TRIGGER reject_intent_retirement BEFORE DELETE ON scan_intents BEGIN SELECT RAISE(ABORT,'synthetic retirement failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
		t.Fatalf("retirement failure was not held: %v", err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_intent_retirement`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if err := s.scanHold(); err != nil {
		t.Fatalf("a finished removal still holds scans: %v", err)
	}
}
