package flow

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func importedArtistReview(t *testing.T, s *Store) Job {
	t.Helper()
	p := source(t, s, "flac")
	tags := metadata().Tags
	tags["ARTIST"] = []string{"First exact", "繁體藝人", "Third exact"}
	if err := taglib.WriteTags(p, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.DraftArtistResolution.Provider != "imported" {
		t.Fatal(j.DraftArtistResolution)
	}
	return j
}

func TestImportedFirstArtistApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedArtistReview(t, s)
			originals := slices.Clone(j.Proposed.Tags["ARTIST"])
			credit, language := "  Original booklet lists the performance credit.  ", "  Booklet identifies the name as Traditional Chinese.  "
			if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 1, language, true); err == nil {
				t.Fatal("provider pathway accepted imported credit")
			}
			j = mustJob(t, s)
			for _, tc := range []struct {
				credit                 string
				creditConsent, chinese bool
				index                  int
			}{{"", true, true, 1}, {credit, false, true, 1}, {credit, true, false, 1}, {credit, true, true, -1}} {
				if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, tc.index, language, tc.chinese, tc.credit, tc.creditConsent); err == nil {
					t.Fatal("missing consent or evidence accepted", tc)
				}
				j = mustJob(t, s)
			}
			if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, language, true, credit, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			preview := *j.FirstChineseArtistPreview
			if preview.ImportedCredit.Evidence != credit || preview.Preview.LanguageEvidence != language || !slices.Equal(preview.Preview.Originals, originals) {
				t.Fatal("evidence changed", preview)
			}
			if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
				t.Fatal("conversion consent bypassed")
			}
			if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			decision := *j.FirstChineseArtist
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.FirstChineseArtist, &decision) {
				t.Fatal("restart changed decision")
			}
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				n, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				frozen, err := s.initialPreview()
				if err != nil || !reflect.DeepEqual(frozen.Members[0].Before.FirstChineseArtist, &decision) {
					t.Fatal("frozen evidence lost", err)
				}
				if err = s.ApplyInitial(n, true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			} else {
				j = identityApprove(t, s, j, false)
			}
			want := slices.Clone(originals)
			want[1] = "繁体艺人"
			if !slices.Equal(j.Approved.Tags["ARTIST"], want) || j.FieldSources["ARTIST"] != "manual" || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &decision) {
				t.Fatal("lost approved ordered values or full history", j.ChineseArtistHistory)
			}
		})
	}
}

func TestImportedFirstArtistRejectsAmbiguousRawAndStale(t *testing.T) {
	for _, kind := range []string{"duplicate", "null", "unknown", "source", "order"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := importedArtistReview(t, s)
			if kind == "duplicate" || kind == "null" || kind == "unknown" {
				var raw string
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				switch kind {
				case "duplicate":
					raw = strings.Replace(raw, `"ARTIST":[`, `"ARTIST":null,"ARTIST":[`, 1)
				case "null":
					raw = strings.Replace(raw, `"First exact"`, `null`, 1)
				case "unknown":
					raw = strings.Replace(raw, `"DraftArtistResolution":{`, `"DraftArtistResolution":{"UnknownEvidence":1,`, 1)
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
			} else if kind == "source" {
				j.SourceHash = "changed"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			} else {
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, "language", true, "credit", true); err == nil {
				t.Fatal("unsafe imported conversion accepted")
			}
		})
	}
}

func savedImportedArtist(t *testing.T, s *Store) Job {
	t.Helper()
	j := importedArtistReview(t, s)
	if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, "Chinese language evidence", true, "Independent performance credit", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestImportedArtistSourceChangeRetainsEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := savedImportedArtist(t, s)
	before := *j.FirstChineseArtist
	tags := metadata().Tags
	tags["ARTIST"] = []string{"New source artist"}
	if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if j.FirstChineseArtist != nil || len(j.RetiredImportedArtists) != 1 || !reflect.DeepEqual(j.RetiredImportedArtists[0], before) || !slices.Equal(j.Proposed.Tags["ARTIST"], []string{"New source artist"}) {
		t.Fatal("source change lost evidence or retained authority", j.RetiredImportedArtists)
	}
}

func TestImportedArtistLinkAndCancellationRetainEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := savedImportedArtist(t, s)
	before := *j.FirstChineseArtist
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.FirstChineseArtist != nil || len(linked.RetiredImportedArtists) != 1 || !reflect.DeepEqual(linked.RetiredImportedArtists[0], before) {
		t.Fatal("link lost imported evidence", linked.RetiredImportedArtists)
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(restored.FirstChineseArtist, &before) || len(restored.RetiredImportedArtists) != 0 {
		t.Fatal("cancellation did not restore exact imported decision")
	}
}

func TestImportedArtistProtectedSavedEvidence(t *testing.T) {
	for _, change := range []struct{ name, old, new string }{
		{"null credit", `"ImportedCredit":{`, `"ImportedCredit":null,"ImportedCredit":{`},
		{"null language", `"LanguageEvidence":"Chinese language evidence"`, `"LanguageEvidence":null`},
		{"null original", `"Originals":["First exact"`, `"Originals":[null`},
		{"unknown credit", `"ImportedCredit":{`, `"ImportedCredit":{"future":1,`},
	} {
		t.Run(change.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedArtist(t, s)
			var raw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(raw, change.old) {
				t.Fatal("test fixture did not find evidence field")
			}
			raw = strings.Replace(raw, change.old, change.new, 1)
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(j.ID); err == nil {
				t.Fatal("corrupt evidence loaded")
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != raw {
				t.Fatal("unsafe evidence rewritten", err)
			}
		})
	}
}
