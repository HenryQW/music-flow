package flow

import (
	"strings"
	"testing"
)

func TestArchiveRejectsNULDecoyInOtherJob(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	other := Job{Source: "other.flac", State: "held"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, other.ID)
	if !strings.Contains(raw, `"Pending":null`) {
		t.Fatal("fixture missing empty journal")
	}
	raw = strings.Replace(raw, `"Pending":null`, `"Pending\u0000decoy":{"Directory":".staging/decoy"},"Pending":null`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err == nil {
		t.Fatal("archived based on a NUL alias rather than another journal")
	}
	if recoveryBody(t, s, other.ID) != raw {
		t.Fatal("changed other saved job")
	}
}
