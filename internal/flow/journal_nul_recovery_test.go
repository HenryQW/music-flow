package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestArchiveRejectsNULKeyThatAliasesJournalPath(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Pending":`, `"pending\u0000other":"keep","pending":`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err == nil {
		t.Fatal("archive accepted an ambiguous SQLite path")
	}
	if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("archive changed the journal or files")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE job=?", j.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("archive committed: %d %v", count, err)
	}
}
