package flow

import (
	"strings"
	"testing"
)

func TestMalformedLidarrReceiptRetainsHintsAndReadErrors(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/one.flac")
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=json_set(body,'$.State','error','$.Problem','Held for review')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE lidarr_receipt SET body='{' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var hintBefore string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints LIMIT 1").Scan(&hintBefore); err != nil {
		t.Fatal(err)
	}
	status, err := s.LidarrStatus()
	if err != nil || status.ReceiptProblem == "" || len(status.Hints) != 1 || status.Hints[0].Invalid || status.Hints[0].State != "error" || status.Hints[0].Problem != "Held for review" || status.Hints[0].ReportedPath != "/reported/one.flac" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	var receipt, hintAfter string
	if err := s.db.QueryRow("SELECT body FROM lidarr_receipt WHERE id=1").Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints LIMIT 1").Scan(&hintAfter); err != nil {
		t.Fatal(err)
	}
	if receipt != "{" || hintBefore != hintAfter {
		t.Fatal("saved evidence changed")
	}
	if _, err := s.db.Exec("ALTER TABLE lidarr_receipt RENAME TO test_missing_receipt"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LidarrStatus(); err == nil || !strings.Contains(err.Error(), "lidarr_receipt") {
		t.Fatalf("database error lost: %v", err)
	}
}
