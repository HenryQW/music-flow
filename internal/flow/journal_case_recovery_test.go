package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestArchiveJournalPreservesCaseVariant(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Pending":`, `"pending":`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	var archived string
	if err := s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	if archived != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("archive changed saved evidence or files")
	}
	if err := s.checkOtherPublications(0); err != nil {
		t.Fatalf("archived journal still blocks publication: %v", err)
	}
}
