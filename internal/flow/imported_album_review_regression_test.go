package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestImportedAlbumReviewAdmissionFullHistory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedAlbumReview(t, s)
	for i := 0; i < maxChineseTitleHistory; i++ {
		j.HistoricalAlbumTitles = append(j.HistoricalAlbumTitles, HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: fmt.Sprint(i)}})
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := recoveryBody(t, s, j.ID)
	err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, true, true, importedLanguageEvidence, true)
	if err == nil {
		t.Fatal("full history accepted an imported preview")
	}
	if got := recoveryBody(t, s, j.ID); got != before {
		t.Fatal("refused preview changed saved evidence")
	}
}

func TestImportedAlbumReviewProviderReplacementFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
	prior := j.FirstChineseAlbumTitlePreview
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedLanguageEvidence, true); err == nil {
		t.Fatal("expected provider eligibility failure")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumTitlePreview != nil {
		t.Error("failed replacement left imported preview saveable")
	}
	if len(j.HistoricalAlbumTitles) != 1 || j.HistoricalAlbumTitles[0].Conversion == nil || j.HistoricalAlbumTitles[0].Conversion.Imported.Note != prior.Imported.Note {
		t.Error("failed replacement lost imported review")
	}
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err == nil {
		t.Error("old preview gained conversion consent")
	}
}

func TestImportedAlbumReviewInitialDuplicateEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
	evidence, err := json.Marshal(j.FirstChineseAlbumTitlePreview)
	if err != nil {
		t.Fatal(err)
	}
	valid := `{"Members":[{"Before":{"ID":1,"FirstChineseAlbumTitlePreview":` + string(evidence) + `},"After":{"ID":1}}]}`
	if _, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(?)", valid); err != nil {
		t.Fatal(err)
	}
	if _, err := s.initialPreview(); err != nil {
		t.Fatalf("valid frozen evidence was refused: %v", err)
	}
	for _, tc := range []struct{ name, member string }{
		{"before preview", `"Before":{"ID":1,"FirstChineseAlbumTitlePreview":` + string(evidence) + `,"FirstChineseAlbumTitlePreview":null},"After":{"ID":1}`},
		{"after saved", `"Before":{"ID":1},"After":{"ID":1,"FirstChineseAlbumTitle":` + string(evidence) + `,"firstChineseAlbumTitle":null}`},
		{"duplicate parent", `"Before":{"ID":1,"FirstChineseAlbumTitlePreview":` + string(evidence) + `},"before":{"ID":1},"After":{"ID":1}`},
		{"linked history", `"Before":{"ID":1,"LinkPrior":{"Review":{"HistoricalAlbumTitles":[{"Conversion":` + string(evidence) + `,"ReviewOnly":true}],"historicalAlbumTitles":[]}}},"After":{"ID":1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"Members":[{` + tc.member + `}]}`
			if _, err := s.db.Exec("DELETE FROM initial_previews"); err != nil {
				t.Fatal(err)
			}
			res, err := s.db.Exec("INSERT INTO initial_previews(body) VALUES(?)", raw)
			if err != nil {
				t.Fatal(err)
			}
			id, _ := res.LastInsertId()
			before := recoveryBody(t, s, j.ID)
			if _, err := s.initialPreview(); err == nil {
				t.Error("duplicate evidence accepted")
			}
			if err := s.ApplyInitial(id, true); err == nil {
				t.Error("corrupt initial preview applied")
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", id).Scan(&after); err != nil || after != raw || recoveryBody(t, s, j.ID) != before {
				t.Error("refusal changed raw evidence or job", err)
			}
			if strings.TrimSpace(raw) == "" {
				t.Fatal("empty fixture")
			}
		})
	}
}

func TestImportedAlbumReviewRetirementSlotBoundary(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedAlbumReview(t, s)
	for i := 0; i < maxChineseTitleHistory-1; i++ {
		j.HistoricalAlbumTitles = append(j.HistoricalAlbumTitles, HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: fmt.Sprint(i)}})
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = previewImportedAlbum(t, s, jobAt(t, s, j.Source))
	before := recoveryBody(t, s, j.ID)
	if err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, true, true, importedLanguageEvidence, true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("replacement used the reserved slot or changed evidence", err)
	}
	if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.HistoricalAlbumTitles) != maxChineseTitleHistory || j.FirstChineseAlbumTitlePreview != nil {
		t.Fatal("last slot did not retain the review")
	}
}

func TestImportedAlbumReviewReplacementPendingJournal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',json('{"Directory":".staging/synthetic"}')) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedLanguageEvidence, true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("replacement changed pending journal or evidence", err)
	}
}
