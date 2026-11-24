package flow

import (
	"reflect"
	"testing"
)

func TestUnsupportedJournalRejectsInvalidStateAndIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
		id   int64
	}{
		{"unknown-state", `UPDATE jobs SET body=json_set(body, '$.Pending.FutureEvidence', 1, '$.State', 'invented') WHERE id=?`, -1},
		{"null-state", `UPDATE jobs SET body=json_set(body, '$.Pending.FutureEvidence', 1, '$.State', NULL) WHERE id=?`, -1},
		{"missing-state", `UPDATE jobs SET body=json_remove(json_set(body, '$.Pending.FutureEvidence', 1), '$.State') WHERE id=?`, -1},
		{"case-variant-state", `UPDATE jobs SET body=json_set(json_remove(json_set(body, '$.Pending.FutureEvidence', 1), '$.State'), '$.state', 'active') WHERE id=?`, -1},
		{"empty-source", `UPDATE jobs SET source='', body=json_set(body, '$.Pending.FutureEvidence', 1, '$.Source', '') WHERE id=?`, -1},
		{"zero-id", `SELECT json_set(body, '$.Pending.FutureEvidence', 1, '$.ID', 0) FROM jobs WHERE id=?`, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if tc.id == 0 {
				var body string
				if err := s.db.QueryRow(tc.sql, j.ID).Scan(&body); err != nil {
					t.Fatal(err)
				}
				replaceSyntheticJob(t, s.db, j.ID, 0, j.Source, body)
			} else if _, err := s.db.Exec(tc.sql, j.ID); err != nil {
				t.Fatal(err)
			}
			id := j.ID
			if tc.id == 0 {
				id = 0
			}
			raw := recoveryBody(t, s, id)
			files := recoveryFiles(t, s)
			if ran, err := s.ProcessOne(t.Context()); ran || err == nil {
				t.Errorf("invalid row did not stop processing: ran=%v err=%v", ran, err)
			}
			var holds int
			if err := s.db.QueryRow(`SELECT count(*) FROM edition_capacity_holds WHERE job=?`, id).Scan(&holds); err != nil {
				t.Fatal(err)
			}
			if holds != 0 || recoveryBody(t, s, id) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("invalid row was held or saved evidence changed")
			}
		})
	}
}
