package flow

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestMalformedLidarrReportHeldAndVisibleAfterRestart(t *testing.T) {
	s, reopen := testStore(t)
	recordReport(t, s, "/reported/synthetic.flac")
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", `{broken`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	defer s.Close()
	status, err := s.LidarrStatus()
	if err != nil || len(status.Hints) != 1 || !strings.Contains(status.Hints[0].Problem, "invalid") {
		t.Fatalf("malformed report not visible: %+v %v", status, err)
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
		t.Fatalf("malformed report did not hold scans: %v", err)
	}
	if err := s.LidarrAction(status.Hints[0].ID, status.Hints[0].Revision, "dismiss"); err == nil {
		t.Fatal("malformed report dismissed")
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&raw); err != nil || raw != `{broken` {
		t.Fatalf("evidence changed: %q %v", raw, err)
	}
}

// The cleanup evidence of a report that was malformed at the time of the
// failure stays in the scan intent through repair, restart and redelivery.
func TestRepairedReportKeepsPendingCleanupEvidence(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	var original string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&original); err != nil {
		t.Fatal(err)
	}
	entered, release := holdScanInspection(t)
	done := make(chan error, 1)
	go func() { done <- s.drainLidarrHints(t.Context()) }()
	waitFor(t, entered)
	staging := filepath.Join(s.OutputPath, ".staging")
	_, malformed := s.db.Exec("UPDATE lidarr_hints SET body=?", `{broken`)
	denied := os.Chmod(staging, 0500)
	defer os.Chmod(staging, 0700)
	release()
	if err := <-done; malformed != nil || denied != nil || !errors.Is(err, errScanHeld) {
		t.Fatalf("cleanup failure did not hold scans: %v %v %v", err, malformed, denied)
	}
	if err := os.Chmod(staging, 0700); err != nil {
		t.Fatal(err)
	}
	copies := stagingNames(t, s)
	// Startup removes its own unchanged copy, so another process changes this one.
	if err := os.WriteFile(filepath.Join(staging, copies[0], "source.flac"), []byte("other bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", original); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
	report := hintStatus(t, s).Hints[0]
	if err := s.LidarrAction(report.ID, report.Revision, "dismiss"); err == nil {
		t.Error("the repaired report was dismissed before its private copy was reviewed")
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
		t.Errorf("the repaired report released the scan hold: %v", err)
	}
	if after := stagingNames(t, s); len(copies) != 1 || !slices.Equal(copies, after) {
		t.Errorf("private copies changed: before %v, after %v", copies, after)
	}
	recovery, err := s.ScanRecovery()
	if err != nil || len(recovery.Intents) != 1 {
		t.Fatalf("recovery lost the evidence: %+v %v", recovery, err)
	}
	if view, _, err := s.PreviewScanIntent(recovery.Intents[0].ID); err != nil || view.Report != report.ID || view.Staging != copies[0] {
		t.Fatalf("evidence does not name the report and its copy: %+v %v", view, err)
	}
}

// Another writer repairs the report while the administrator reads the proof.
func TestReportRepairDuringPreviewKeepsShownProof(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	var repaired string
	var id int64
	if err := s.db.QueryRow("SELECT id, body FROM lidarr_hints").Scan(&id, &repaired); err != nil {
		t.Fatal(err)
	}
	const broken = `{broken`
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", broken); err != nil {
		t.Fatal(err)
	}
	view, preview, err := s.PreviewInvalidLidarrReport(id)
	if err != nil || view.Evidence != strconv.QuoteToASCII(string(preview.body)) || string(preview.body) != broken {
		t.Fatalf("shown proof and saved snapshot differ: %+v %v", view, err)
	}
	if _, err = s.db.Exec("UPDATE lidarr_hints SET body=?", repaired); err != nil {
		t.Fatal(err)
	}
	if err = s.AcknowledgeInvalidLidarrReport(preview, true); err == nil {
		t.Fatal("the acknowledgement accepted a report that changed after the preview")
	}
	var body string
	var audited int
	if err = s.db.QueryRow("SELECT body, (SELECT count(*) FROM lidarr_report_acknowledgements) FROM lidarr_hints WHERE id=?", id).Scan(&body, &audited); err != nil || body != repaired || audited != 0 {
		t.Fatalf("a refused acknowledgement changed evidence: %q %d %v", body, audited, err)
	}
}
