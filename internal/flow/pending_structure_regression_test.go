package flow

import (
	"reflect"
	"testing"
)

func TestMissingJournalFieldsSurviveRetry(t *testing.T) {
	for _, path := range []string{
		"$.Pending.Old", "$.Pending.New", "$.Pending.Directory",
		"$.Pending.Old[0].Path", "$.Pending.Old[0].Hash",
		"$.Pending.New[0].Path", "$.Pending.New[0].Hash", "$.Pending.New[0].Stage",
	} {
		for _, route := range []string{"queue", "restart", "direct"} {
			name := path + "/" + route
			t.Run(name, func(t *testing.T) {
				s, reopen, j := retryFixture(t, true)
				defer func() { s.Close() }()
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body, ?) WHERE id=?`, path, j.ID); err != nil {
					t.Fatal(err)
				}
				if route != "queue" {
					state := "active"
					if route == "direct" {
						state = "failed"
					}
					if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.State', ?) WHERE id=?`, state, j.ID); err != nil {
						t.Fatal(err)
					}
				}
				raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
				if route == "restart" {
					s.Close()
					s = reopen()
				}
				if route == "direct" {
					if err := s.Action(j.ID, j.Revision, "retry"); err == nil {
						t.Error("direct retry accepted a missing journal field")
					}
				} else if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Errorf("queue processed a missing journal field: ran=%v err=%v", ran, err)
				}
				if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("retry changed the raw journal or staged files")
				}
				if s.checkOtherPublications(0) == nil {
					t.Fatal("journal stopped blocking publication")
				}
			})
		}
	}
}

func TestArrayJournalAllowsIndependentQueueWork(t *testing.T) {
	for _, state := range []string{"queued", "active"} {
		t.Run(state, func(t *testing.T) {
			s, reopen, j := retryFixture(t, true)
			defer func() { s.Close() }()
			other := Job{Source: "independent.m4a"}
			other.queue()
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Pending', json('[{"FutureEvidence":"keep"}]'), '$.State', ?) WHERE id=?`, state, j.ID); err != nil {
				t.Fatal(err)
			}
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			if state == "active" {
				s.Close()
				s = reopen()
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Errorf("independent job did not run: ran=%v err=%v", ran, err)
			}
			got, err := s.Get(other.ID)
			if err != nil || got.State != "review" {
				t.Errorf("independent job did not reach review: %s %v", got.State, err)
			}
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("array journal or staged files changed")
			}
			var hash string
			if err := s.db.QueryRow(`SELECT body_hash FROM edition_capacity_holds WHERE job=?`, j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(raw) {
				t.Errorf("missing exact-byte hold: %q %v", hash, err)
			}
			if s.checkOtherPublications(other.ID) == nil {
				t.Fatal("array journal stopped blocking publication")
			}
		})
	}
}

func TestArrayJournalDoesNotHideOtherErrors(t *testing.T) {
	for _, mutation := range []struct{ name, sql, suffix string }{
		{"identity", `json_set(body, '$.ID', 99999)`, ""},
		{"source", `json_set(body, '$.Source', 'wrong.m4a')`, ""},
		{"other-error", `json_set(body, '$.Attempt', 'bad')`, ""},
		{"profile", `json_set(body, '$.Profile', 99999)`, ""},
		{"pending-alias", `body`, `,"pending":null}`},
		{"unicode-source-alias", `body`, `,"ſource":"other.m4a"}`},
	} {
		for _, held := range []bool{false, true} {
			name := mutation.name
			if held {
				name += "/held"
			}
			t.Run(name, func(t *testing.T) {
				s, _, j := retryFixture(t, true)
				defer s.Close()
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(`+mutation.sql+`, '$.Pending', json('[]')) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
				raw := recoveryBody(t, s, j.ID)
				if mutation.suffix != "" {
					raw = raw[:len(raw)-1] + mutation.suffix
					if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
						t.Fatal(err)
					}
				}
				files := recoveryFiles(t, s)
				if held {
					if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(?, ?)`, j.ID, editionBodyDigest(raw)); err != nil {
						t.Fatal(err)
					}
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err == nil {
					t.Errorf("array journal concealed another error: ran=%v err=%v", ran, err)
				}
				if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) || s.checkOtherPublications(0) == nil {
					t.Fatal("diagnostic changed evidence or allowed publication")
				}
			})
		}
	}
}

func TestSupportedJournalNullSlicesAndAbsentExternal(t *testing.T) {
	for _, path := range []string{"$.Pending.Old", "$.Pending.New"} {
		t.Run(path, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(json_remove(body, '$.Pending.Old[0].External'), ?, NULL, '$.State', 'failed') WHERE id=?`, path, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
				t.Fatalf("supported journal could not retry: %v", err)
			}
			var kind string
			if err := s.db.QueryRow(`SELECT json_type(body, ?) FROM jobs WHERE id=?`, path, j.ID).Scan(&kind); err != nil || kind != "null" {
				t.Fatalf("null slice was not retained: %q %v", kind, err)
			}
		})
	}
}

func TestAmbiguousMissingJournalFieldFailsClosed(t *testing.T) {
	for _, held := range []bool{false, true} {
		name := "unheld"
		if held {
			name = "held"
		}
		t.Run(name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body, '$.Pending.New[0].Stage') WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			raw = raw[:len(raw)-1] + `,"pending":null}`
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			files := recoveryFiles(t, s)
			if held {
				if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(?, ?)`, j.ID, editionBodyDigest(raw)); err != nil {
					t.Fatal(err)
				}
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err == nil {
				t.Errorf("ambiguous journal did not fail closed: ran=%v err=%v", ran, err)
			}
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) || s.checkOtherPublications(0) == nil {
				t.Fatal("ambiguous journal changed or allowed publication")
			}
		})
	}
}
