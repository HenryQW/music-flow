package flow

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestHeldPublicationRecognizesDuplicateJournal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "held.flac", State: "review", RecordingSearch: &RecordingSearch{}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if err := s.update(func(tx *sql.Tx) error { return holdEditionCapacity(tx, j, raw, nil) }); err != nil {
		t.Fatal(err)
	}
	if err := s.checkOtherPublications(0); err != nil {
		t.Fatalf("held job without journal blocked publication: %v", err)
	}
	changed := raw[:len(raw)-1] + `,"Pending":null}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.checkOtherPublications(0); err != nil {
		t.Fatalf("changed held job without journal or staging blocked publication: %v", err)
	}
	stage := filepath.Join(s.OutputPath, ".staging", fmt.Sprintf("job-%d-synthetic", j.ID))
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.checkOtherPublications(0); err == nil {
		t.Fatal("changed held job with staging was ignored")
	}
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	raw = raw[:len(raw)-1] + `,"Pending":{"Directory":".staging/other"},"Pending":null}`
	if err := s.update(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
			return err
		}
		return holdEditionCapacity(tx, j, raw, nil)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.checkOtherPublications(0); err == nil {
		t.Fatal("duplicate journal was hidden by later null")
	}
}
