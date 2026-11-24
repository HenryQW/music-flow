package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestArchiveUnusedJournalWhenAnotherBlocksPublication(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	data := audio(t, metadata().Tags)
	if err := s.output.WriteFile(j.Pending.New[0].Stage, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := rootHash(s.output, j.Pending.New[0].Stage)
	if err != nil {
		t.Fatal(err)
	}
	j.Pending.New[0].Hash = h
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other"}}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	original, otherRaw := recoveryBody(t, s, j.ID), recoveryBody(t, s, other.ID)
	otherRaw = strings.TrimSuffix(otherRaw, "}") + `,"Pending":null}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", otherRaw, other.ID); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	_, tags, blocked, err := s.JournalRecovery(j.ID)
	if err != nil || blocked != nil || len(tags) != 0 {
		t.Fatalf("preview: tags=%v blocked=%v err=%v", tags, blocked, err)
	}
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	var archived string
	if err := s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); err != nil {
		t.Fatal(err)
	}
	if archived != original || recoveryBody(t, s, other.ID) != otherRaw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("archive changed other evidence or files")
	}
	if err := s.checkOtherPublications(other.ID); err != nil {
		t.Fatalf("archived journal still blocks other recovery: %v", err)
	}
}
