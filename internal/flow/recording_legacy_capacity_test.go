package flow

import (
	"encoding/json"
	"testing"
)

// Install a synthetic legacy record that predates the recording size guard.
// First verify that a new oversized save preserves the existing record.
func saveLegacyOversizedRecording(t *testing.T, s *Store, j *Job) {
	t.Helper()
	var before, after string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	attempted := *j
	if err := s.save(&attempted); err == nil {
		t.Fatal("new oversized recording evidence was saved")
	}
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || before != after {
		t.Fatalf("refused save changed existing evidence: %v", err)
	}
	*j = jobForSave(*j)
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= MaxInitialRecordBytes {
		t.Fatal("legacy fixture is not oversized")
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
}
