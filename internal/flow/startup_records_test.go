package flow

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenRefusesDatabaseOfOtherVersion(t *testing.T) {
	s, _ := testStore(t)
	base := filepath.Dir(s.InputPath)
	if _, err := s.db.Exec("PRAGMA user_version = 0"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	open := func(data string) (*Store, error) {
		return Open(filepath.Join(base, data), s.InputPath, s.OutputPath)
	}
	old, err := open("data")
	if err == nil {
		old.Close()
		t.Fatal("a database of another version was opened")
	}
	for _, words := range []string{"another version", "does not convert", "backup", "empty data folder"} {
		if !strings.Contains(err.Error(), words) {
			t.Errorf("the message does not say %q: %v", words, err)
		}
	}
	fresh, err := open("new-data")
	if err != nil {
		t.Fatal(err)
	}
	fresh.Close()
	if fresh, err = open("new-data"); err != nil {
		t.Fatalf("the new database did not open again: %v", err)
	}
	fresh.Close()
}

// One unusable record is held with its bytes. Other work continues, but no new
// publication starts, because the record can hide an interrupted one.
func TestUnusableRecordHoldsOnlyItself(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":        `{`,
		"wrong type":      `{"ID":1,"State":"published","Attempt":"invalid"}`,
		"wrong time":      `{"ID":1,"State":"review","Retry":{"Due":"invalid"}}`,
		"other identity":  `{"ID":7,"State":"review"}`,
		"unknown journal": `{"ID":1,"State":"queued","Pending":{"Directory":".staging/job-1-a","Unknown":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			bad, other := Job{Source: "bad", State: "review"}, Job{Source: "other", State: "queued"}
			if err := s.save(&bad, &other); err != nil {
				t.Fatal(err)
			}
			if bad.ID != 1 {
				t.Fatalf("unexpected job identifier %d", bad.ID)
			}
			requireHeld := func() {
				t.Helper()
				if recoveryBody(t, s, bad.ID) != body {
					t.Fatal("the record changed")
				}
				var held bool
				if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM edition_capacity_holds WHERE job=? AND body_hash=?)", bad.ID, editionBodyDigest(body)).Scan(&held); err != nil || !held {
					t.Fatalf("the record is not held: %v", err)
				}
				if s.checkOtherPublications(other.ID) == nil {
					t.Fatal("a new publication could start")
				}
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", body, bad.ID); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
				t.Fatalf("other work stopped: %v %v", ran, err)
			}
			requireHeld()
			if _, err := s.db.Exec("DELETE FROM edition_capacity_holds"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				s.Close()
				s = reopen()
				requireHeld()
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatalf("discovery stopped: %v", err)
			}
		})
	}
}

// A hold that no longer matches its record keeps both unchanged after a restart.
func TestStartupRecoveryKeepsChangedHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "changed", State: "review"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.holdCurrentEditionCapacity(j, recoveryBody(t, s, j.ID), nil); err != nil {
		t.Fatal(err)
	}
	digest := editionBodyDigest(recoveryBody(t, s, j.ID))
	for _, state := range []string{"active", "published", "skipped"} {
		changed := j
		changed.State, changed.SourceHash = state, strings.Repeat("a", 64)
		changed.Owned = []OwnedFile{{Path: "library/missing.m4a", Hash: strings.Repeat("b", 64)}}
		body := string(mustJSON(t, changed))
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", body, j.ID); err != nil {
			t.Fatal(err)
		}
		s.Close()
		s = reopen()
		assertHeldEvidence(t, s, j.ID, body, digest, "")
	}
}
