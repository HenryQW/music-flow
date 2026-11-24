package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeldSearchJournalDoesNotLoseDestination(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := mustJob(t, s)
	if err := s.Approve(b.ID, b.Revision, b.Proposed, "independent source", false, false, false, true, b.Profile); err != nil {
		t.Fatal(err)
	}
	b, _ = s.Get(b.ID)
	destination := filepath.Join("library", "Artist", "Album", "03 Track.m4a")
	a := Job{Source: "other.flac", State: "active", Pending: &Journal{Directory: ".staging/other", New: []NewFile{{Path: destination, Hash: "saved", Stage: ".staging/other/audio.m4a"}}}}
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, a.ID)
	raw = raw[:len(raw)-1] + `,"SearchAttempt":"future"}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, a.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	_, err := s.ProcessOne(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.output.Stat(destination); !os.IsNotExist(err) {
		t.Fatal(fmt.Sprintf("queued job published into held journal destination: %v", err))
	}
	if recoveryBody(t, s, a.ID) != raw {
		t.Fatal("held journal changed")
	}
	b, err = s.Get(b.ID)
	if err != nil || b.State != "held" || b.Pending != nil || !strings.Contains(b.Message, "cannot be checked for an interrupted publication") {
		t.Fatalf("queued job did not enter a hold without creating a journal: state=%s message=%q error=%v", b.State, b.Message, err)
	}
}

func TestOrdinaryHeldDuplicateJournalDoesNotLoseDestination(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	b := mustJob(t, s)
	if err := s.Approve(b.ID, b.Revision, b.Proposed, "independent source", false, false, false, true, b.Profile); err != nil {
		t.Fatal(err)
	}
	b, _ = s.Get(b.ID)
	destination := filepath.Join("library", "Artist", "Album", "03 Track.m4a")
	a := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other", New: []NewFile{{Path: destination, Hash: "saved", Stage: ".staging/other/audio.m4a"}}}}
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, a.ID)
	raw = raw[:len(raw)-1] + `,"Pending":null}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, a.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	_, err := s.ProcessOne(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.output.Stat(destination); !os.IsNotExist(err) {
		t.Fatal(fmt.Sprintf("queued job published into held journal destination: %v", err))
	}
	if recoveryBody(t, s, a.ID) != raw {
		t.Fatal("other journal changed")
	}
	b, err = s.Get(b.ID)
	if err != nil || b.State != "held" || b.Pending != nil || !strings.Contains(b.Message, "interrupted publication") {
		t.Fatalf("queued job did not enter a hold without creating a journal: state=%s message=%q error=%v", b.State, b.Message, err)
	}
}
