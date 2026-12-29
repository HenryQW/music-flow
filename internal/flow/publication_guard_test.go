package flow

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

const legacyPublicationGuardSQL = `SELECT j.id, j.source, json_valid(j.body),
		CASE WHEN json_valid(j.body) THEN json_type(j.body) END,
		h.body_hash,
		CASE WHEN h.body_hash IS NOT NULL AND octet_length(j.body) <= ? THEN j.body END,
		CASE WHEN length(k.key) <= 256 THEN k.key END, k.type
		FROM jobs j LEFT JOIN edition_capacity_holds h ON h.job=j.id
		LEFT JOIN json_each(CASE WHEN json_valid(j.body) THEN j.body ELSE '{}' END) k ON true
		WHERE j.id<>? ORDER BY j.id`

func TestPublicationGuardQueryUsesIndex(t *testing.T) {
	s, _ := testStore(t)
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+publicationGuardSQL, MaxInitialRecordBytes, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if joined := strings.Join(plan, "\n"); strings.Contains(joined, "SCAN j") {
		t.Fatalf("publication guard scans every job:\n%s", joined)
	}
}

func execAll(t *testing.T, s *Store, statements ...string) {
	t.Helper()
	for _, q := range statements {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func requireGuardAgrees(t *testing.T, s *Store, currentID int64, conflict bool) {
	t.Helper()
	staged := func(int64) bool { return true }
	legacy := checkPublicationRows(s.db, legacyPublicationGuardSQL, currentID, staged)
	guard := checkPublicationRows(s.db, publicationGuardSQL, currentID, staged)
	if fmt.Sprint(legacy) != fmt.Sprint(guard) {
		t.Fatalf("legacy guard %v, indexed guard %v", legacy, guard)
	}
	var c publicationGuardConflict
	if (guard != nil) != conflict || (guard != nil && !errors.As(guard, &c)) {
		t.Fatalf("conflict expected %t, got %v", conflict, guard)
	}
}

func TestPublicationGuardSeesEveryBlock(t *testing.T) {
	s, _ := testStore(t)
	held := `{"ID":1,"Source":"a"}`
	cases := []struct {
		name       string
		statements []string
		currentID  int64
		conflict   bool
	}{
		{"clean", []string{`INSERT INTO jobs VALUES(1,'a','{"ID":1}'),(2,'b','{"ID":2,"Pending":null,"x":{"Pending":{}}}')`}, 0, false},
		{"invalid JSON", []string{`INSERT INTO jobs VALUES(1,'a','{"ID":1'),(2,'b','{"ID":2}')`}, 0, true},
		{"array", []string{`INSERT INTO jobs VALUES(1,'a','[1]')`}, 0, true},
		{"NUL key", []string{`INSERT INTO jobs VALUES(1,'a','{"a\u0000b":1}')`}, 0, true},
		{"Pending", []string{`INSERT INTO jobs VALUES(1,'a','{"Pending":{}}')`}, 0, true},
		{"pending", []string{`INSERT INTO jobs VALUES(1,'a','{"ID":1}'),(2,'b','{"pending":{}}')`}, 0, true},
		{"PENDING", []string{`INSERT INTO jobs VALUES(1,'a','{"PENDING":1}')`}, 0, true},
		{"held body changed", []string{
			`INSERT INTO jobs VALUES(1,'a','` + held + `')`,
			`INSERT INTO edition_capacity_holds(job, body_hash) VALUES(1,'` + editionBodyDigest(held) + `')`,
			`UPDATE jobs SET body='{"ID":1,"Source":"a","x":1}' WHERE id=1`,
		}, 0, true},
		{"update removes Pending", []string{`INSERT INTO jobs VALUES(1,'a','{"Pending":{}}')`, `UPDATE jobs SET body='{"ID":1}'`}, 0, false},
		{"update adds Pending", []string{`INSERT INTO jobs VALUES(1,'a','{"ID":1}')`, `UPDATE jobs SET body='{"Pending":{}}'`}, 0, true},
		{"delete", []string{`INSERT INTO jobs VALUES(1,'a','{"Pending":{}}')`, `DELETE FROM jobs WHERE id=1`}, 0, false},
		{"replace flagged with clean", []string{`INSERT INTO jobs VALUES(1,'a','{"Pending":{}}')`, `INSERT OR REPLACE INTO jobs VALUES(1,'a','{"ID":1}')`}, 0, false},
		{"replace clean with flagged", []string{`INSERT INTO jobs VALUES(1,'a','{"ID":1}')`, `INSERT OR REPLACE INTO jobs VALUES(1,'a','{"Pending":{}}')`}, 0, true},
		{"current job", []string{`INSERT INTO jobs VALUES(1,'a','{"Pending":{}}'),(2,'b','{"ID":2}')`}, 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			execAll(t, s, `DELETE FROM edition_capacity_holds`, `DELETE FROM jobs`)
			execAll(t, s, c.statements...)
			requireGuardAgrees(t, s, c.currentID, c.conflict)
		})
	}
}

func TestPublicationGuardTriggersFollowJobRows(t *testing.T) {
	s, _ := testStore(t)
	execAll(t, s, `INSERT INTO jobs VALUES(1,'a','{"Pending":{}}'),(2,'b','{"ID":2,"Pending":null}')`)
	if guardRows(t, s, `WHERE job=2`) != 0 {
		t.Fatal("a null Pending field added a guard row")
	}
	requireGuardAgrees(t, s, 0, true)
	// The update trigger's OLD.id branch cannot run: renumbering aborts first.
	if _, err := s.db.Exec(`UPDATE jobs SET id=3 WHERE id=1`); err == nil || guardRows(t, s, `WHERE job=1`) != 1 {
		t.Fatalf("a renumbered job moved its guard row: %v", err)
	}
	execAll(t, s, `DELETE FROM jobs WHERE id=1`)
	if guardRows(t, s, ``) != 0 {
		t.Fatal("a deleted job kept its guard row")
	}
	requireGuardAgrees(t, s, 0, false)
}

func TestPublicationGuardBackfillsOnceAfterUpgrade(t *testing.T) {
	s, reopen, j := retryFixture(t, true)
	defer func() { s.Close() }()
	execAll(t, s, `DROP TRIGGER publication_guard_insert`, `DROP TRIGGER publication_guard_update`, `DROP TRIGGER publication_guard_delete`, `DROP TABLE publication_guard`)
	raw := strings.Replace(recoveryBody(t, s, j.ID), `"Directory":`, `"directory":"hidden","Directory":`, 1)
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	requireGuardAgrees(t, s, 0, true)
	if guardRows(t, s, `WHERE job=?`, j.ID) != 1 {
		t.Fatal("the first start did not backfill the journal job")
	}
	execAll(t, s, `DELETE FROM publication_guard`)
	if err := createPublicationGuard(s.db); err != nil {
		t.Fatal(err)
	}
	if guardRows(t, s, ``) != 0 {
		t.Fatal("a later start backfilled again")
	}
}

func guardRows(t *testing.T, s *Store, where string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM publication_guard `+where, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
