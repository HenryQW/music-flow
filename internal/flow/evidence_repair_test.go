package flow

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func assertRetiredCredit(t *testing.T, j Job, evidence string) {
	t.Helper()
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), evidence) {
		t.Fatalf("independent imported credit evidence disappeared: %s", evidence)
	}
	if j.FirstChineseTitle != nil || j.FirstChinesePreview != nil || j.FirstChineseArtist != nil || j.FirstChineseArtistPreview != nil {
		t.Fatal("discarded conversion remains active")
	}
}

func TestEvidenceRepairFrozenArtist(t *testing.T) {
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
	for _, pair := range [][2]string{
		{`"ImportedCredit":{`, `"ImportedCredit":{"future":1,`},
		{`"Before":`, `"before":{"FirstChineseArtist":{"ImportedCredit":null}},"Before":`},
		{`"After":`, `"after":{"FirstChineseArtist":{"ImportedCredit":null}},"After":`},
	} {
		bad := strings.Replace(raw, pair[0], pair[1], 1)
		assertFrozenTitleRefused(t, s, j, raw, bad)
	}
}

func TestEvidenceRepairSourceTitleRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
	original := *j.FirstChineseTitle
	s.Close()
	s = reopen()
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseTitle, &original) || len(j.RetiredImportedTitles) != 0 {
		t.Fatal("unchanged source altered accepted evidence")
	}
	tags := metadata().Tags
	tags["TITLE"] = []string{"New source title"}
	if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	assertRetiredCredit(t, j, "Synthetic original title and credit evidence")
	if j.Proposed.Value("TITLE") != "New source title" {
		t.Fatal("new source title lost")
	}
	if len(j.RetiredImportedTitles) != 1 || !reflect.DeepEqual(j.RetiredImportedTitles[0], original) {
		t.Fatal("retired title evidence changed")
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.RetiredImportedTitles) != 1 || !reflect.DeepEqual(j.RetiredImportedTitles[0], original) {
		t.Fatal("unchanged source duplicated or lost history")
	}
}

func TestEvidenceRepairSkipAndDiscard(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		for _, action := range []string{"skip", "discard"} {
			t.Run(field+"/"+action, func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				var j Job
				var evidence string
				if field == "title" {
					j = saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
					evidence = "Synthetic original title and credit evidence"
				} else {
					j = savedImportedArtist(t, s)
					evidence = "Independent performance credit"
				}
				var err error
				if action == "skip" {
					err = s.Action(j.ID, j.Revision, "skip")
				} else if field == "title" {
					err = s.DiscardFirstChineseTitle(j.ID, j.Revision, true)
				} else {
					err = s.DiscardFirstChineseArtist(j.ID, j.Revision, true)
				}
				if err != nil {
					t.Fatal(err)
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				assertRetiredCredit(t, j, evidence)
			})
		}
	}
}

func retiredEvidenceJob(t *testing.T, s *Store, field string) Job {
	t.Helper()
	if field == "title" {
		j := saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
		if err := s.DiscardFirstChineseTitle(j.ID, j.Revision, true); err != nil {
			t.Fatal(err)
		}
		return jobAt(t, s, j.Source)
	}
	j := savedImportedArtist(t, s)
	if err := s.DiscardFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestEvidenceRepairHistoryLinkCancel(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := retiredEvidenceJob(t, s, field)
			titles, artists := j.RetiredImportedTitles, j.RetiredImportedArtists
			_, target := linkPair(t, s)
			if field == "title" {
				d := titles[0]
				credit := *d.Imported
				credit.Evidence = "target title credit"
				d.Imported = &credit
				target.RetiredImportedTitles = []FirstChineseTitle{d}
			} else {
				d := artists[0]
				credit := *d.ImportedCredit
				credit.Evidence = "target artist credit"
				d.ImportedCredit = &credit
				target.RetiredImportedArtists = []FirstChineseArtist{d}
			}
			if err := s.save(&target); err != nil {
				t.Fatal(err)
			}
			target = jobAt(t, s, target.Source)
			if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
			if len(linked.RetiredImportedTitles) != len(titles)+len(target.RetiredImportedTitles) || len(linked.RetiredImportedArtists) != len(artists)+len(target.RetiredImportedArtists) {
				t.Fatal("link lost retired evidence")
			}
			if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			restored := jobAt(t, s, j.Source)
			if !reflect.DeepEqual(restored.RetiredImportedTitles, titles) || !reflect.DeepEqual(restored.RetiredImportedArtists, artists) || restored.FirstChineseTitle != nil || restored.FirstChineseArtist != nil {
				t.Fatal("cancel lost history or revived conversion")
			}
			old = jobAt(t, s, target.Source)
			if !reflect.DeepEqual(old.RetiredImportedTitles, target.RetiredImportedTitles) || !reflect.DeepEqual(old.RetiredImportedArtists, target.RetiredImportedArtists) {
				t.Fatal("cancel changed target history")
			}
		})
	}
}

func TestEvidenceRepairHistoryProtectsStaleSave(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := retiredEvidenceJob(t, s, field)
			raw := recoveryBody(t, s, j.ID)
			j.RetiredImportedTitles = nil
			j.RetiredImportedArtists = nil
			if err := s.save(&j); err == nil {
				t.Fatal("stale save dropped imported credit history")
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("failed save changed evidence")
			}
		})
	}
}

func TestEvidenceRepairHistoryCapacity(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			if field == "title" {
				j = saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
				for i := 0; i < maxChineseTitleHistory; i++ {
					d := *j.FirstChineseTitle
					credit := *d.Imported
					credit.Evidence = fmt.Sprint(i)
					d.Imported = &credit
					j.RetiredImportedTitles = append(j.RetiredImportedTitles, d)
				}
			} else {
				j = savedImportedArtist(t, s)
				for i := 0; i < maxChineseTitleHistory; i++ {
					d := *j.FirstChineseArtist
					d.Preview.LanguageEvidence = fmt.Sprint(i)
					j.RetiredImportedArtists = append(j.RetiredImportedArtists, d)
				}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			var err error
			if field == "title" {
				err = s.DiscardFirstChineseTitle(j.ID, j.Revision, true)
			} else {
				err = s.DiscardFirstChineseArtist(j.ID, j.Revision, true)
			}
			if err == nil || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("full history discarded evidence", err)
			}
		})
	}
}

func TestEvidenceRepairHistoryRawQueueAndJournal(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		for _, mode := range []string{"unknown", "duplicate", "null", "oversize"} {
			t.Run(field+"/"+mode, func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := retiredEvidenceJob(t, s, field)
				j.State = "active"
				j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: "synthetic", Stage: ".staging/synthetic/file"}}}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				raw := recoveryBody(t, s, j.ID)
				marker := `"RetiredImportedTitles":[`
				if field == "artist" {
					marker = `"RetiredImportedArtists":[`
				}
				if !strings.Contains(raw, marker) {
					t.Fatal("missing history marker")
				}
				switch mode {
				case "unknown":
					raw = strings.Replace(raw, marker+"{", marker+`{"future":true,`, 1)
				case "duplicate":
					raw = strings.Replace(raw, marker, strings.TrimSuffix(marker, "[")+`null,`+marker, 1)
				case "null":
					raw = strings.Replace(raw, marker, marker+"null,", 1)
				case "oversize":
					raw = strings.TrimSuffix(raw, "}") + `,"padding":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"}`
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
				s.Close()
				s = reopen()
				assertCapacityHold(t, s, j.ID, true)
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("recovery changed unsupported history")
				}
				if err := s.checkOtherPublications(0); err == nil {
					t.Fatal("corrupt journal did not block publication")
				}
				if _, err := s.ProcessOne(t.Context()); err != nil {
					t.Fatal(err)
				}
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("queue changed unsupported history")
				}
			})
		}
	}
}

func TestEvidenceRepairFrozenHistory(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := retiredEvidenceJob(t, s, field)
			j = prepareInitial(t, s, j, initialInput(j))
			if _, err := s.PreviewInitial(revisions(j)); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			marker := `"RetiredImportedTitles":[`
			if field == "artist" {
				marker = `"RetiredImportedArtists":[`
			}
			if !strings.Contains(raw, marker) {
				t.Fatal("missing frozen history")
			}
			bad := strings.Replace(raw, marker+"{", marker+`{"future":true,`, 1)
			assertFrozenTitleRefused(t, s, j, raw, bad)
		})
	}
}
