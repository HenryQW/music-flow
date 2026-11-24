package flow

import (
	"strings"
	"testing"
)

func TestArchiveRejectsHiddenOwnershipEvidence(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	if err := s.output.WriteFile(".staging/held/obsolete-0", []byte("retired evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if !strings.Contains(raw, `"Owned":null`) {
		t.Fatal("missing owned fixture")
	}
	raw = strings.Replace(raw, `"Owned":null`, `"Owned":[{"Path":"library/old.m4a","Hash":"synthetic"}],"Owned":null`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err == nil {
		t.Fatal("archived while duplicate Owned hid prior output")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("changed saved evidence")
	}
	if b, err := s.output.ReadFile(".staging/held/obsolete-0"); err != nil || string(b) != "retired evidence" {
		t.Fatalf("changed staging evidence: %s %v", b, err)
	}
}
