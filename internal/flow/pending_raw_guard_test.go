package flow

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRetryPreservesUnsupportedJournalEvidence(t *testing.T) {
	for _, evidence := range []struct{ name, path string }{
		{"journal", "$.Pending.FutureEvidence"},
		{"old", "$.Pending.Old[0].FutureEvidence"},
		{"new", "$.Pending.New[0].FutureEvidence"},
	} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/restart=%v", evidence.name, restart), func(t *testing.T) {
				s, reopen, _ := retryFixture(t, true)
				defer func() { s.Close() }()
				inspect := inspectStaged
				defer func() { inspectStaged = inspect }()
				inspectStaged = func(string) (Metadata, error) { return Metadata{}, staleRead() }
				delayed := runJob(t, s)
				if delayed.Retry == nil || delayed.Pending == nil {
					t.Fatal("fixture did not schedule a journal retry")
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, ?, 'keep', '$.Retry.Due', ?) WHERE id=?`, evidence.path, time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), delayed.ID); err != nil {
					t.Fatal(err)
				}
				if restart {
					if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.State', 'active') WHERE id=?`, delayed.ID); err != nil {
						t.Fatal(err)
					}
				}
				raw, files := recoveryBody(t, s, delayed.ID), recoveryFiles(t, s)
				if restart {
					s.Close()
					s = reopen()
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatalf("unsupported journal was processed: ran=%v err=%v", ran, err)
				}
				if raw != recoveryBody(t, s, delayed.ID) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("retry or restart changed saved evidence or files")
				}
				var held bool
				if err := s.VisitJobs(func(j Job, _ string) {
					if j.ID == delayed.ID {
						held = j.CapacityHold
					}
				}); err != nil || !held {
					t.Fatalf("journal was not held: %v", err)
				}
				if err := s.checkOtherPublications(0); err == nil {
					t.Fatal("held journal did not block publication")
				}
				if err := s.Action(delayed.ID, delayed.Revision, "retry"); err == nil {
					t.Fatal("retry bypassed the journal hold")
				}
				if raw != recoveryBody(t, s, delayed.ID) {
					t.Fatal("manual retry changed saved evidence")
				}
			})
		}
	}
}

func TestUnsupportedJournalDoesNotHideOtherErrors(t *testing.T) {
	for _, mutation := range []struct{ name, sql string }{
		{"identity", `json_set(body, '$.ID', 99999)`},
		{"source", `json_set(body, '$.Source', 'wrong.m4a')`},
		{"unrelated", `json_set(body, '$.Attempt', 'bad')`},
		{"profile", `json_set(body, '$.Profile', 99999)`},
	} {
		t.Run(mutation.name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(`+mutation.sql+`, '$.Pending.FutureEvidence', 'keep') WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			// An old byte-bound hold must not hide a new diagnostic failure.
			if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(?, ?)`, j.ID, editionBodyDigest(raw)); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatalf("unsupported journal ran or stopped the queue: %v %v", ran, err)
			}
			requireRecordHeld(t, s, j.ID)
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("error changed journal evidence")
			}
		})
	}
}

func TestRetryPreservesDuplicateJournalFields(t *testing.T) {
	s, reopen, j := retryFixture(t, true)
	defer func() { s.Close() }()
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Directory":`, `"directory":"hidden","Directory":`, 1)
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("ambiguous journal ran: %v %v", ran, err)
	}
	if recoveryBody(t, s, j.ID) != raw || s.checkOtherPublications(0) == nil {
		t.Fatal("ambiguous journal changed or stopped blocking publication")
	}
}

func TestUnsupportedJournalRejectsAliasedIdentityAndHiddenPending(t *testing.T) {
	for _, mode := range []string{"source-alias", "id-alias", "hidden-pending"} {
		t.Run(mode, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Pending.FutureEvidence', 'keep') WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			switch mode {
			case "source-alias":
				raw = strings.Replace(raw, `"Source":`, `"ſource":"other.m4a","Source":`, 1)
			case "id-alias":
				raw = strings.Replace(raw, `"ID":`, `"id":99999,"ID":`, 1)
			case "hidden-pending":
				raw = raw[:len(raw)-1] + `,"pending":null}`
			}
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatalf("ambiguous evidence ran or stopped the queue: %v %v", ran, err)
			}
			requireRecordHeld(t, s, j.ID)
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("ambiguous evidence was rewritten")
			}
		})
	}
}
