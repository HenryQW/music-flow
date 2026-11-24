package flow

import (
	"strings"
	"testing"
)

func TestUnsafeJournalAliasBlocksOtherPublication(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "synthetic.flac", State: "held"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Pending":null`, `"Pending\u0000alias":{"Directory":".staging/unknown"},"Pending":null`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.checkOtherPublications(0); err == nil {
		t.Fatal("unsafe journal alias did not block another publication")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("changed held evidence")
	}
}
