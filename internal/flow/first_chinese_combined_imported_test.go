package flow

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestImportedFirstChineseTitleAndArtistTogether(t *testing.T) {
	for _, artistFirst := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("artistFirst=%t/initial=%t", artistFirst, initial), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				p := source(t, s, "flac")
				tags := metadata().Tags
				tags["TITLE"] = []string{"繁體中文"}
				tags["ARTIST"] = []string{"First exact", "繁體藝人", "Third exact"}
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
				j = mustJob(t, s)
				titleResolution, artistResolution := *j.DraftResolution, *j.DraftArtistResolution
				const titleLanguage, titleCredit = "  Synthetic title language  ", "  Synthetic title credit  "
				const artistLanguage, artistCredit = "  Synthetic artist language  ", "  Synthetic artist credit  "
				title := func() {
					t.Helper()
					if err := s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, titleLanguage, true, titleCredit, false); err == nil {
						t.Fatal("title credit accepted without separate consent")
					}
					j = mustJob(t, s)
					if err := s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, titleLanguage, true, titleCredit, true); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
						t.Fatal("title conversion accepted without separate consent")
					}
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
				}
				artist := func() {
					t.Helper()
					if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, artistLanguage, true, artistCredit, false); err == nil {
						t.Fatal("artist credit accepted without separate consent")
					}
					j = mustJob(t, s)
					if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, artistLanguage, true, artistCredit, true); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
						t.Fatal("artist conversion accepted without separate consent")
					}
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
				}
				if artistFirst {
					artist()
					title()
				} else {
					title()
					artist()
				}
				if j.Approved != nil || j.FirstChineseTitle == nil || j.FirstChineseArtist == nil {
					t.Fatal("consent lost a decision or approved processing")
				}
				titleDecision, artistDecision := *j.FirstChineseTitle, *j.FirstChineseArtist
				if titleDecision.Preview.LanguageEvidence != titleLanguage || titleDecision.Imported.Evidence != titleCredit || artistDecision.Preview.LanguageEvidence != artistLanguage || artistDecision.ImportedCredit.Evidence != artistCredit || !slices.Equal(artistDecision.Preview.Originals, tags["ARTIST"]) {
					t.Fatal("original evidence changed")
				}
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					if err := s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
				} else {
					j = identityApprove(t, s, j, false)
				}
				if j.Approved.Value("TITLE") != "繁体中文" || !slices.Equal(j.Approved.Tags["ARTIST"], []string{"First exact", "繁体艺人", "Third exact"}) || !reflect.DeepEqual(j.TitleResolution, &titleResolution) || !reflect.DeepEqual(j.ArtistResolution, &artistResolution) || len(j.ChineseTitleHistory) != 1 || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &titleDecision) || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artistDecision) {
					t.Fatal("approval lost converted values, order, or original evidence")
				}
			})
		}
	}
}
