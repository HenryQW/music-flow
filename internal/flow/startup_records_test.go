package flow

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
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
	// A hard stop leaves the last changes in the -wal file.
	image := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(base, "data", name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	path := filepath.Join(base, "data", "music-flow.sqlite")
	db, err := sql.Open("sqlite", sqliteDSN(path, 1000, false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO releases(id) VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	main, wal := image("music-flow.sqlite"), image("music-flow.sqlite-wal")
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"music-flow.sqlite": main, "music-flow.sqlite-wal": wal} {
		if err = os.WriteFile(filepath.Join(base, "data", name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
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
	if len(wal) == 0 || !bytes.Equal(image("music-flow.sqlite"), main) || !bytes.Equal(image("music-flow.sqlite-wal"), wal) {
		t.Error("the refused database changed")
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

// requireRecordHeld also checks that no new publication can start.
func requireRecordHeld(t *testing.T, s *Store, id int64) {
	t.Helper()
	var digest string
	if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", id).Scan(&digest); err != nil || digest != editionBodyDigest(recoveryBody(t, s, id)) {
		t.Fatalf("the unusable record is not held: %v", err)
	}
	if s.checkOtherPublications(id+1) == nil {
		t.Fatal("a new publication could start beside an unusable record")
	}
}

// One unusable record is held with its bytes. Other work continues, but no new
// publication starts, because the record can hide an interrupted one.
func TestUnusableRecordHoldsOnlyItself(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":        `{`,
		"wrong type":      `{"ID":1,"State":"published","Attempt":"invalid"}`,
		"wrong time":      `{"ID":1,"State":"review","Retry":{"Due":"invalid"}}`,
		"other identity":  `{"ID":7,"State":"review"}`,
		"other source":    `{"ID":1,"Source":"another","State":"queued"}`,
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
				requireRecordHeld(t, s, bad.ID)
				// The page must not offer a release that these bytes always refuse.
				var refusal CapacityHoldRefusal
				if _, err := s.CapacityHoldReview(bad.ID); !errors.As(err, &refusal) || !refusal.Final {
					t.Fatalf("the review offers a release: %v", err)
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
			// The scan can report the unusable record, but it still finds new sources.
			source(t, s, "flac")
			if n, err := s.Scan(t.Context()); n != 1 {
				t.Fatalf("discovery stopped: %d %v", n, err)
			}
			if j, err := s.sourceJob("Artist/Album/03 Track.flac"); err != nil || j.State != "review" {
				t.Fatalf("the new source is %q: %v", j.State, err)
			}
		})
	}
}

// The hold and the review of the hold use the same checks. Each release of
// these records fails, so the review must say so.
func TestReviewOffersNoReleaseOfUnusableRecord(t *testing.T) {
	for name, fields := range map[string]string{
		"wrong profile": `"Profile":99`,
		"two journals":  `"Pending":null,"Pending":null`,
		"two decisions": `"Classical":null,"Classical":null`,
		"unsafe key":    `"a\u0000b":1`,
	} {
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := Job{Source: "bad", State: "held"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			body := `{"ID":1,"Source":"bad","State":"held",` + fields + `}`
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", body, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			var held bool
			if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM edition_capacity_holds)").Scan(&held); err != nil {
				t.Fatal(err)
			}
			if !held { // The queue accepts this record; an earlier hold can still name it.
				if err := s.holdCurrentEditionCapacity(j, body, errors.New("synthetic hold")); err != nil {
					t.Fatal(err)
				}
			}
			review, err := s.CapacityHoldReview(j.ID)
			var refusal CapacityHoldRefusal
			if review.Token == "" || !errors.As(err, &refusal) || !refusal.Final {
				t.Fatalf("held by the queue: %v; the review offers a release: %v", held, err)
			}
			if _, err = s.ReleaseCapacityHold(j.ID, review.Token, "Synthetic note.", true); err == nil {
				t.Fatal("the release worked")
			}
			if recoveryBody(t, s, j.ID) != body {
				t.Fatal("the record changed")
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

func TestFailedDatabaseReadIsNoUnusableRecord(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "good", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, unusable, err := readQueueRecord(tx, j.ID, j.Source, raw); unusable != nil || err == nil {
		t.Fatalf("a failed read marks a good record as unusable: %v %v", unusable, err)
	}
}

// The record of song 2 is a copy of song 1, with its ID. Work that starts at the row
// of song 2 must not save over song 1.
func TestRecordOfAnotherSongIsNeverSavedOverIt(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	path := source(t, s, "flac")
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	audio, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(path), "04 Other.flac"), audio, 0600); err != nil {
		t.Fatal(err)
	}
	// Another saved hash makes the scan see a changed file. An active job makes the start recover it.
	if _, err = s.db.Exec("INSERT INTO jobs(id,source,body) SELECT 2,'Artist/Album/04 Other.flac',json_set(body,'$.SourceHash',?,'$.State','active') FROM jobs WHERE id=1", strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	one, two := recoveryBody(t, s, 1), recoveryBody(t, s, 2)
	unchanged := func(t *testing.T, work string) {
		t.Helper()
		if recoveryBody(t, s, 1) != one || recoveryBody(t, s, 2) != two {
			t.Fatalf("%s saved a record: song 1 %t, song 2 %t", work, recoveryBody(t, s, 1) != one, recoveryBody(t, s, 2) != two)
		}
	}
	t.Run("scan", func(t *testing.T) {
		if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.State','review') WHERE id=2"); err != nil {
			t.Fatal(err)
		}
		was := two
		two = recoveryBody(t, s, 2)
		s.Scan(t.Context()) // It can report the record.
		unchanged(t, "the scan")
		two = was
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=2", two); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("start", func(t *testing.T) {
		s.Close()
		s = reopen()
		unchanged(t, "the start")
		requireRecordHeld(t, s, 2)
	})
}
