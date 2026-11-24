package flow

import (
	"strings"
	"testing"
)

func TestArchiveRejectsAmbiguousJournalDirectory(t *testing.T) {
	for _, target := range []string{"current", "other"} {
		t.Run(target, func(t *testing.T) {
			s, _, j := recoveryFixture(t, false)
			defer s.Close()
			other := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other"}}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			id := j.ID
			if target == "other" {
				id = other.ID
			}
			raw := recoveryBody(t, s, id)
			marker := `"Directory":".staging/held"`
			replacement := `"Directory":".staging/held","Directory":".staging/held"`
			if target == "other" {
				marker = `"Directory":".staging/other"`
				replacement = `"Directory":".staging/held","Directory":".staging/other"`
			}
			if !strings.Contains(raw, marker) {
				t.Fatal("fixture missing directory")
			}
			raw = strings.Replace(raw, marker, replacement, 1)
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, id); err != nil {
				t.Fatal(err)
			}
			if err := s.ArchiveJournal(j.ID, j.Revision, true); err == nil {
				t.Fatal("archived despite ambiguous journal directory")
			}
			if recoveryBody(t, s, id) != raw {
				t.Fatal("changed ambiguous evidence")
			}
		})
	}
}
