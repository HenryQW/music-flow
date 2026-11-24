package flow

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanRecoveryUsesSeparateConnection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := s.ScanRecovery(); done <- err }()
	select {
	case err := <-done:
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		conn.Close()
		<-done
		t.Fatal("recovery waited for the application connection")
	}
}

func TestScanRecoveryAcknowledgementReportsBusyWriter(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	result, err := s.db.Exec("INSERT INTO scan_intents(body) VALUES(?)", []byte("synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewScanIntent(id)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("DELETE FROM scan_intents WHERE 0"); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.AcknowledgeScanPreview(preview, true) }()
	select {
	case err = <-done:
		tx.Rollback()
		if err == nil {
			t.Fatal("acknowledged despite locked writer")
		}
	case <-time.After(4 * time.Second):
		tx.Rollback()
		<-done
		t.Fatal("acknowledgement waited indefinitely for writer")
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM scan_intents WHERE id=?", id).Scan(&count); err != nil || count != 1 {
		t.Fatalf("intent lost: %d %v", count, err)
	}
}

func TestScanIntentPreviewAuditsExactBytesAndRejectsChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	original := []byte(`{"bad":"<script>","extra":true}`)
	result, err := s.db.Exec("INSERT INTO scan_intents(body) VALUES(?)", original)
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(s.OutputPath, ".staging", "job-unknown")
	if err = os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	view, preview, err := s.PreviewScanIntent(id)
	if err != nil || view.Valid || view.Evidence != string(original) {
		t.Fatalf("preview: %+v %v", view, err)
	}
	changed := []byte(`{"bad":"changed"}`)
	if _, err = s.db.Exec("UPDATE scan_intents SET body=? WHERE id=?", changed, id); err != nil {
		t.Fatal(err)
	}
	if err = s.AcknowledgeScanPreview(preview, true); err == nil {
		t.Fatal("accepted changed evidence")
	}
	if _, err = s.db.Exec("UPDATE scan_intents SET body=? WHERE id=?", original, id); err != nil {
		t.Fatal(err)
	}
	if err = s.AcknowledgeScanPreview(preview, false); err == nil {
		t.Fatal("accepted without confirmation")
	}
	if err = s.AcknowledgeScanPreview(preview, true); err != nil {
		t.Fatal(err)
	}
	var audited []byte
	if err = s.db.QueryRow("SELECT body FROM scan_intent_acknowledgements WHERE intent=?", id).Scan(&audited); err != nil || !bytes.Equal(audited, original) {
		t.Fatalf("audit: %q %v", audited, err)
	}
	if _, err = os.Stat(stage); err != nil {
		t.Fatalf("unrelated staging changed: %v", err)
	}
	if err = s.AcknowledgeScanPreview(preview, true); err == nil {
		t.Fatal("accepted preview twice")
	}
}

func TestScanRecoveryOversizedEvidenceRemainsHeld(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	raw := bytes.Repeat([]byte("x"), scanIntentBodyLimit+1)
	res, err := s.db.Exec("INSERT INTO scan_intents(body) VALUES(?)", raw)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.ScanRecovery()
	if err != nil || len(page.Intents) != 1 || page.Intents[0].ID != id {
		t.Fatalf("oversized evidence is not visible: %+v %v", page, err)
	}
	_, preview, err := s.PreviewScanIntent(id)
	if err == nil || preview != nil {
		t.Fatalf("oversized evidence could be acknowledged: %v", err)
	}
	if err := s.AcknowledgeScanPreview(preview, true); err == nil {
		t.Fatal("oversized evidence was acknowledged")
	}
	var remaining int
	if err := s.db.QueryRow("SELECT count(*) FROM scan_intents WHERE id=?", id).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("evidence lost: %d %v", remaining, err)
	}
}

func TestScanRecoveryDoesNotWaitForStalledCleanup(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO scan_intents(body) VALUES(?)", []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	s.scanMu.Lock()
	s.mu.Lock()
	done := make(chan error, 1)
	go func() { _, err := s.ScanRecovery(); done <- err }()
	select {
	case err := <-done:
		s.mu.Unlock()
		s.scanMu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		s.mu.Unlock()
		s.scanMu.Unlock()
		<-done
		t.Fatal("recovery waited for stalled cleanup")
	}
}
