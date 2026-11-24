package flow

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStartupInvalidStagingPreservesPreviewAndQueue(t *testing.T) {
	s, _ := testStore(t)
	base := filepath.Dir(s.OutputPath)
	job := Job{Source: "synthetic.flac", State: "queued"}
	if err := s.save(&job); err != nil {
		t.Fatal(err)
	}
	const preview = `{"Pending":true,"unknown":"keep"}`
	if _, err := s.db.Exec("INSERT INTO release_previews(release, body) VALUES(1, ?)", preview); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO job_changes(id) VALUES(9999)"); err != nil {
		t.Fatal(err)
	}
	var originalMarkers sql.NullString
	if err := s.db.QueryRow("SELECT group_concat(id, ',') FROM (SELECT id FROM job_changes ORDER BY id)").Scan(&originalMarkers); err != nil || !originalMarkers.Valid {
		t.Fatalf("read queue markers: %v", err)
	}
	s.Close()
	staging := filepath.Join(base, "output", ".staging")
	if err := os.Remove(staging); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staging, []byte("synthetic invalid staging"), 0600); err != nil {
		t.Fatal(err)
	}
	data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
	check := func(db *sql.DB) {
		t.Helper()
		var got string
		if err := db.QueryRow("SELECT body FROM release_previews WHERE release=1").Scan(&got); err != nil || got != preview {
			t.Errorf("preview changed: %q, %v", got, err)
		}
		var markers sql.NullString
		if err := db.QueryRow("SELECT group_concat(id, ',') FROM (SELECT id FROM job_changes ORDER BY id)").Scan(&markers); err != nil || markers != originalMarkers {
			t.Errorf("queue markers changed: %v, %v", markers, err)
		}
	}
	if failed, err := Open(data, input, output); err == nil {
		failed.Close()
		t.Fatal("synchronous startup accepted invalid staging")
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	check(db)
	db.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	s, err = openStore(data, input, output, true, func() error { close(entered); <-release; return nil })
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("validation did not start")
	}
	if s.StartupValidationError() == nil {
		t.Error("pending startup was admitted")
	}
	check(s.db)
	close(release)
	select {
	case <-s.startupDone:
	case <-time.After(5 * time.Second):
		t.Fatal("validation did not finish")
	}
	if s.StartupValidationError() == nil {
		t.Error("invalid staging was admitted")
	}
	check(s.db)
	s.Close()
	s = nil
	if err := os.Remove(staging); err != nil {
		t.Fatal(err)
	}
	s, err = Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM release_previews WHERE release=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil || string(fields["Pending"]) != "false" || string(fields["Interrupted"]) != "true" || string(fields["unknown"]) != `"keep"` {
		t.Fatalf("preview was not recovered: %s %v", raw, err)
	}
	if _, ok := s.queued[job.ID]; !ok {
		t.Error("queued job was not recovered")
	}
	var markers int
	if err := s.db.QueryRow("SELECT count(*) FROM job_changes").Scan(&markers); err != nil || markers != 0 {
		t.Errorf("queue marks were not cleared: %d %v", markers, err)
	}
}
