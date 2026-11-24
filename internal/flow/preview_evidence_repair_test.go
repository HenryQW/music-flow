package flow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func previewRepairReview(t *testing.T, s *Store) Job {
	t.Helper()
	p := source(t, s, "flac")
	tags := metadata().Tags
	tags["TITLE"] = []string{"繁體中文"}
	tags["ARTIST"] = []string{"繁體藝人"}
	if err := taglib.WriteTags(p, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), order); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), order); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func previewRepair(t *testing.T, s *Store, j Job, field string, valid bool) error {
	t.Helper()
	if field == "title" {
		return s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, "language", true, "title credit", valid)
	}
	return s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 0, "language", true, "artist credit", valid)
}

func TestPreviewEvidenceCrossConversion(t *testing.T) {
	for _, first := range []string{"title", "artist"} {
		t.Run(first, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewRepairReview(t, s)
			if err := previewRepair(t, s, j, first, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			var titlePreview *FirstChineseTitle
			var artistPreview *FirstChineseArtist
			if first == "title" {
				copy := *j.FirstChinesePreview
				titlePreview = &copy
			} else {
				copy := *j.FirstChineseArtistPreview
				artistPreview = &copy
			}
			second := "artist"
			if first == "artist" {
				second = "title"
			}
			if err := previewRepair(t, s, j, second, true); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			b, _ := json.Marshal(j)
			if !strings.Contains(string(b), first+" credit") {
				t.Fatalf("%s preview credit lost after %s preview", first, second)
			}
			if first == "title" {
				if len(j.RetiredImportedTitles) != 1 || !reflect.DeepEqual(j.RetiredImportedTitles[0], *titlePreview) {
					t.Fatal("title history changed")
				}
				if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err == nil {
					t.Fatal("retired title preview authorized conversion")
				}
			} else {
				if len(j.RetiredImportedArtists) != 1 || !reflect.DeepEqual(j.RetiredImportedArtists[0], *artistPreview) {
					t.Fatal("artist history changed")
				}
				if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err == nil {
					t.Fatal("retired artist preview authorized conversion")
				}
			}
			if first == "title" && j.FirstChineseTitle != nil || first == "artist" && j.FirstChineseArtist != nil || j.Approved != nil {
				t.Fatal("preview granted authority")
			}
		})
	}
}

func TestPreviewEvidenceFailedReplacement(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewRepairReview(t, s)
			if err := previewRepair(t, s, j, field, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := previewRepair(t, s, j, field, false); err == nil {
				t.Fatal("replacement without consent accepted")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			b, _ := json.Marshal(j)
			if !strings.Contains(string(b), field+" credit") {
				t.Fatal("failed replacement lost prior credit")
			}
		})
	}
}

func TestPreviewEvidenceNullOutcome(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedArtist(t, s)
	raw := recoveryBody(t, s, j.ID)
	marker := `"Outcomes":[`
	// Replace an outcome in the imported artist decision, not its source resolution.
	start := strings.Index(raw, `"FirstChineseArtist":`)
	if start < 0 {
		t.Fatal("missing imported decision")
	}
	at := strings.Index(raw[start:], marker)
	if at < 0 {
		t.Fatal("missing outcomes")
	}
	at += start + len(marker)
	bad := raw[:at] + `null,` + raw[at:]
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	j2, err := s.get(j.ID)
	if err == nil {
		err = s.save(&j2)
	}
	if err == nil || recoveryBody(t, s, j.ID) != bad {
		t.Fatal("null outcome accepted or rewritten", err)
	}
}

func TestPreviewEvidenceJobForSavePure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewRepairReview(t, s)
	if err := previewRepair(t, s, j, "title", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	backing := make([]FirstChineseTitle, 2, 4)
	backing[1].Preview.LanguageEvidence = "untouched backing array"
	j.RetiredImportedTitles = backing[:1]
	before, _ := json.Marshal(j)
	transformed := jobForSave(j)
	if backing[1].Preview.LanguageEvidence != "untouched backing array" {
		t.Fatal("jobForSave mutated the input slice backing array")
	}
	after, _ := json.Marshal(j)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("jobForSave mutated input")
	}
	b, _ := json.Marshal(transformed)
	if !strings.Contains(string(b), "title credit") {
		t.Fatal("jobForSave lost credit")
	}
}

func TestPreviewEvidenceCapacity(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewRepairReview(t, s)
			if err := previewRepair(t, s, j, field, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if field == "title" {
				j.FirstChinesePreview.Preview.Revision = j.Revision + 1
				for i := 0; i < maxChineseTitleHistory; i++ {
					d := *j.FirstChinesePreview
					c := *d.Imported
					c.Evidence = fmt.Sprint(i)
					d.Imported = &c
					j.RetiredImportedTitles = append(j.RetiredImportedTitles, d)
				}
			} else {
				j.FirstChineseArtistPreview.Preview.Revision = j.Revision + 1
				for i := 0; i < maxChineseTitleHistory; i++ {
					d := *j.FirstChineseArtistPreview
					c := *d.ImportedCredit
					c.Evidence = fmt.Sprint(i)
					d.ImportedCredit = &c
					j.RetiredImportedArtists = append(j.RetiredImportedArtists, d)
				}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			raw := recoveryBody(t, s, j.ID)
			if err := checkInitialReplacement(s.db, &j); err == nil {
				t.Fatal("initial admission accepted full history")
			}
			if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("ordinary save lost full history", err)
			}
			if err := previewRepair(t, s, j, field, false); err == nil || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("replacement lost full history", err)
			}
		})
	}
}

func TestPreviewEvidenceHistoryLinkCancel(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewRepairReview(t, s)
			if err := previewRepair(t, s, j, field, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			titles, artists := j.RetiredImportedTitles, j.RetiredImportedArtists
			_, target := linkPair(t, s)
			if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			target = jobAt(t, s, target.Source)
			if err := s.CancelLink(j.ID, j.Revision, target.ID, target.Revision, true); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(j.RetiredImportedTitles, titles) || !reflect.DeepEqual(j.RetiredImportedArtists, artists) || j.FirstChinesePreview != nil || j.FirstChineseArtistPreview != nil || j.Approved != nil {
				t.Fatal("cancel lost history or revived preview")
			}
		})
	}
}

func TestPreviewEvidenceFrozenNullOutcome(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedArtist(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	if _, err := s.PreviewInitial(revisions(j)); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct{ container, decision string }{{`"Before":`, `"FirstChineseArtist":`}, {`"After":`, `"FirstApproval":`}} {
		start := strings.Index(raw, entry.container)
		if start < 0 {
			t.Fatal("missing snapshot", entry.container)
		}
		index := strings.Index(raw[start:], entry.decision)
		if index < 0 {
			t.Fatal("missing decision", entry.container)
		}
		start += index
		at := strings.Index(raw[start:], `"Outcomes":[`)
		if at < 0 {
			t.Fatal("missing outcome")
		}
		at += start + len(`"Outcomes":[`)
		bad := raw[:at] + `null,` + raw[at:]
		assertFrozenTitleRefused(t, s, j, raw, bad)
	}
}

func TestPreviewEvidenceNestedNullOutcome(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewRepairReview(t, s)
	if err := previewRepair(t, s, j, "artist", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	start := strings.Index(raw, `"LinkPrior":`)
	if start < 0 {
		t.Fatal("missing prior")
	}
	pos := strings.Index(raw[start:], `"RetiredImportedArtists":[`)
	if pos < 0 {
		t.Fatal("missing prior history")
	}
	start += pos
	pos = strings.Index(raw[start:], `"Outcomes":[`)
	if pos < 0 {
		t.Fatal("missing outcome")
	}
	pos += start + len(`"Outcomes":[`)
	bad := raw[:pos] + `null,` + raw[pos:]
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	linked, err := s.get(j.ID)
	if err == nil {
		err = s.save(&linked)
	}
	if err == nil || recoveryBody(t, s, j.ID) != bad {
		t.Fatal("nested null evidence rewritten", err)
	}
}
