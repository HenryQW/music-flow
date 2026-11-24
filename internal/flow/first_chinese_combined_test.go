package flow

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Both conversions keep their independent evidence regardless of the order in
// which the administrator previews them.
func TestFirstChineseTitleAndArtistTogether(t *testing.T) {
	for _, artistFirst := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("artistFirst=%t/initial=%t", artistFirst, initial), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := firstArtistReview(t, s)
				j = priorityCandidate(t, s, j, "繁體中文")
				j = reviewPriorityITunes(t, s, j)
				if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				titleResolution := *j.DraftResolution
				artistResolution := *j.DraftArtistResolution
				title := func() {
					t.Helper()
					if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese title credit", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				}
				artist := func() {
					t.Helper()
					if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese artist credit", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				}
				if artistFirst {
					artist()
					title()
				} else {
					title()
					artist()
				}
				if j.Approved != nil || j.FirstChineseTitle == nil || j.FirstChineseArtist == nil {
					t.Fatal("conversion lost evidence or approved processing")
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
					j = jobAt(t, s, j.Source)
				} else {
					j = identityApprove(t, s, j, false)
				}
				if j.Approved.Value("TITLE") != "繁体中文" || j.Approved.Value("ARTIST") != "繁体艺人\nSecond exact" || !reflect.DeepEqual(j.TitleResolution, &titleResolution) || !reflect.DeepEqual(j.ArtistResolution, &artistResolution) || len(j.ChineseTitleHistory) != 1 || len(j.ChineseArtistHistory) != 1 {
					t.Fatal("approval lost a converted value or original evidence")
				}
			})
		}
	}
}
