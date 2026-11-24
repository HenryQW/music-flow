package flow

import (
	"errors"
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
