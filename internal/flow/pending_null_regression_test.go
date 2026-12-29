package flow

import (
	"fmt"
	"reflect"
	"testing"
)

func TestJournalNullEvidenceBeforeRetryAndRestart(t *testing.T) {
	paths := []string{
		"$.Pending.Old[0]", "$.Pending.New[0]", "$.Pending.Directory",
		"$.Pending.Old[0].Path", "$.Pending.Old[0].Hash", "$.Pending.Old[0].External",
		"$.Pending.New[0].Path", "$.Pending.New[0].Hash", "$.Pending.New[0].Stage",
	}
	for _, path := range paths {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/restart=%v", path, restart), func(t *testing.T) {
				s, reopen, j := retryFixture(t, true)
				defer func() { s.Close() }()
				state := "queued"
				if restart {
					state = "active"
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, ?, NULL, '$.State', ?) WHERE id=?`, path, state, j.ID); err != nil {
					t.Fatal(err)
				}
				raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
				if restart {
					s.Close()
					s = reopen()
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatalf("null evidence was processed: ran=%v err=%v", ran, err)
				}
				if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("retry or restart changed evidence or files")
				}
				var hash string
				if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
					t.Fatalf("missing exact-byte hold: %q %v", hash, err)
				}
				if err := s.checkOtherPublications(0); err == nil {
					t.Fatal("held journal did not block publication")
				}
			})
		}
	}
}

func TestMalformedJournalAllowsIndependentQueueWork(t *testing.T) {
	for _, state := range []string{"queued", "active", "failed"} {
		t.Run(state, func(t *testing.T) {
			s, reopen, j := retryFixture(t, true)
			defer func() { s.Close() }()
			other := Job{Source: "independent.m4a"}
			other.queue()
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Pending.Old', 'invalid', '$.State', ?) WHERE id=?`, state, j.ID); err != nil {
				t.Fatal(err)
			}
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			history, err := s.History(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if state != "queued" {
				s.Close()
				s = reopen()
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("independent job did not run: ran=%v err=%v", ran, err)
			}
			got, err := s.Get(other.ID)
			if err != nil || got.State != "review" {
				t.Fatalf("independent job did not reach review: %s %v", got.State, err)
			}
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("malformed journal or files changed")
			}
			var hash string
			if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
				t.Fatalf("missing exact-byte hold: %q %v", hash, err)
			}
			after, err := s.History(j.ID)
			if err != nil || !reflect.DeepEqual(history, after) {
				t.Fatalf("diagnostic projection was recorded: %v", err)
			}
			if err := s.checkOtherPublications(other.ID); err == nil {
				t.Fatal("malformed held journal did not block publication")
			}
		})
	}
}

func TestDirectRetryRefusesUnsupportedJournalBeforeHold(t *testing.T) {
	for _, mutation := range []struct{ name, sql string }{
		{"valid", ""},
		{"null", `json_set(body, '$.Pending.Directory', NULL)`},
		{"unknown", `json_set(body, '$.Pending.FutureEvidence', 'keep')`},
		{"wrong-type", `json_set(body, '$.Pending.Old', 'invalid')`},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.State', 'failed') WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			if mutation.sql != "" {
				if _, err := s.db.Exec(`UPDATE jobs SET body=`+mutation.sql+` WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			var holds int
			if err := s.db.QueryRow(`SELECT count(*) FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&holds); err != nil || holds != 0 {
				t.Fatalf("fixture has a hold: %d %v", holds, err)
			}
			err := s.Action(j.ID, j.Revision, "retry")
			if mutation.sql != "" {
				if err == nil || recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatalf("direct retry rewrote unsupported journal: %v", err)
				}
			} else if err != nil {
				t.Fatalf("valid failed journal did not accept retry: %v", err)
			}
		})
	}
}

func TestMalformedJournalDoesNotHideOtherErrors(t *testing.T) {
	for _, mutation := range []struct{ name, sql string }{
		{"identity", `json_set(body, '$.ID', 99999)`},
		{"source", `json_set(body, '$.Source', 'wrong.m4a')`},
		{"unrelated", `json_set(body, '$.Attempt', 'bad')`},
		{"profile", `json_set(body, '$.Profile', 99999)`},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(`+mutation.sql+`, '$.Pending.Old', 'invalid') WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(?, ?)`, j.ID, editionBodyDigest(raw)); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatalf("malformed journal ran or stopped the queue: %v %v", ran, err)
			}
			requireRecordHeld(t, s, j.ID)
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("diagnostic changed evidence or files")
			}
		})
	}
}

func TestAmbiguousPendingWithMalformedOrNullEvidenceIsHeld(t *testing.T) {
	for _, mutation := range []struct{ name, sql string }{
		{"wrong-type", `json_set(body, '$.Pending.Old', 'invalid')`},
		{"null", `json_set(body, '$.Pending.Old[0]', NULL)`},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=`+mutation.sql+` WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			raw = raw[:len(raw)-1] + `,"pending":null}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatalf("ambiguous pending journal ran or stopped the queue: %v %v", ran, err)
			}
			requireRecordHeld(t, s, j.ID)
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("ambiguous evidence changed")
			}
		})
	}
}
