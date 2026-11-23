package flow

import (
	"strings"
	"testing"
)

func TestArchiveRejectsHiddenOldJournalEntries(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	data := audio(t, metadata().Tags)
	if err := s.output.WriteFile(j.Pending.New[0].Stage, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := rootHash(s.output, j.Pending.New[0].Stage)
	if err != nil {
		t.Fatal(err)
	}
	j.Pending.New[0].Hash = hash
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.output.WriteFile(".staging/held/obsolete-0", []byte("evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other"}}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if !strings.Contains(raw, `"Old":null`) {
		t.Fatal("missing Old fixture")
	}
	raw = strings.Replace(raw, `"Old":null`, `"Old":[{"Path":"library/retired.m4a","Hash":"abc"}],"Old":null`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err == nil {
		t.Fatal("archived while duplicate Old hid a retired output")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("changed ambiguous journal")
	}
	if b, err := s.output.ReadFile(".staging/held/obsolete-0"); err != nil || string(b) != "evidence" {
		t.Fatalf("changed staged evidence: %s %v", b, err)
	}
}
