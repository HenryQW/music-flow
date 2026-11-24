package flow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGenreHardeningPriorityNullAndLegacy(t *testing.T) {
	for _, variant := range []string{"null", "absent"} {
		t.Run(variant, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := importedGenreFixture(t, s)
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Independent language assessment", true, "Independent original review", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			marker := `"PriorityEpoch":`
			if !strings.Contains(raw, marker) {
				t.Fatal("missing priority epoch")
			}
			bad := titleWireSet(t, s.db, raw, "$.FirstChineseGenre.PriorityEpoch", "null")
			if variant == "absent" {
				if err := s.db.QueryRow("SELECT json_remove(?, '$.FirstChineseGenre.PriorityEpoch')", raw).Scan(&bad); err != nil {
					t.Fatal(err)
				}
			}
			editionRawStore(t, s, j, bad)
			err := s.Action(j.ID, j.Revision, "skip")
			if variant == "null" {
				if err == nil || recoveryBody(t, s, j.ID) != bad {
					t.Fatal("null epoch was accepted or rewritten", err)
				}
			} else {
				if err != nil {
					t.Fatal("legacy absent epoch refused", err)
				}
				if strings.Contains(recoveryBody(t, s, j.ID), marker) {
					t.Fatal("absent epoch was added")
				}
			}
		})
	}
}

func TestGenreHardeningPriorNULEvidenceRetainedOnDiscard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Independent language assessment", true, "Independent original review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	b := j.FirstChineseGenre
	b.ImportedReview.Note = "Existing\x00original review"
	b.ImportedReview.Seal = b.ImportedReview.reference()
	b.LanguageInput = "Existing\x00language evidence"
	b.Preview.LanguageEvidence = b.LanguageInput
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	editionRawStore(t, s, j, string(raw))
	saved := jobAt(t, s, j.Source)
	if saved.FirstChineseGenre == nil {
		t.Fatal("existing evidence could not be read")
	}
	if err := s.PreviewImportedChineseGenre(t.Context(), saved.ID, saved.Revision, b.LanguageInput, true, b.ImportedReview.Note, true); err == nil {
		t.Fatal("null retry unexpectedly accepted")
	}
	if err := s.DiscardFirstChineseGenre(saved.ID, saved.Revision, true); err != nil {
		t.Fatal(err)
	}
	saved = jobAt(t, s, j.Source)
	if len(saved.ChineseGenreHistory) != 1 || saved.ChineseGenreHistory[0].ImportedReview.Note != b.ImportedReview.Note || saved.ChineseGenreHistory[0].LanguageInput != b.LanguageInput {
		t.Fatal("existing evidence was lost")
	}
}
