package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFirstChineseMusicBrainzTitleAndArtistTogether(t *testing.T) {
	for _, artistFirst := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("artistFirst=%t/initial=%t", artistFirst, initial), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()

				// Use the same synthetic release for the title and the independently
				// observed credit of its third, repeated-recording occurrence.
				wire := strings.Replace(trackCreditWire(), "Selected <occurrence>", "繁體中文", 1)
				wire = strings.Replace(wire, "Composer <credited>", "繁體藝人", 1)
				j := identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 3)
				j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbReleaseID}
				j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"00000003-0000-4000-8000-000000000000"}
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
				var release mbRelease
				if err := json.Unmarshal([]byte(wire), &release); err != nil {
					t.Fatal(err)
				}
				observed := evidence(release, j.Proposed.Identifiers())
				observed.At, observed.SourceHash = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), j.SourceHash
				j.MusicBrainz = &observed
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = saveApprovalIdentity(t, s, jobAt(t, s, j.Source))
				if err := s.ReviewTitle(j.ID, j.Revision, nil, "Synthetic exact edition and release-track title", true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					return recordingSearchResponse(wire), nil
				})
				if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), nil); err != nil {
					t.Fatal(err)
				}
				j = reviewedTrackArtists(t, s, jobAt(t, s, j.Source))
				if j.DraftResolution == nil || j.DraftResolution.Provider != "MusicBrainz" || j.DraftTitle == nil || j.DraftTitle.Evidence.TrackTitle != "繁體中文" || j.DraftArtistResolution == nil || j.DraftArtistResolution.Provider != "MusicBrainz" || !slices.Equal(j.TrackArtistChoice().Values, []string{"繁體藝人", "Second exact"}) {
					t.Fatal("independent MusicBrainz reviews did not select the original title and ordered artists")
				}
				originalTitle, titleResolution := *j.DraftTitle, *j.DraftResolution
				artistChoice, artistResolution := *j.TrackArtistChoice(), *j.DraftArtistResolution
				title := func() {
					t.Helper()
					if err := s.PreviewFirstChineseTitle(t.Context(), j.ID, j.Revision, "Synthetic Chinese title evidence", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
						t.Fatal("title conversion saved without its consent")
					}
					if got := jobAt(t, s, j.Source); got.Approved != nil || got.Pending != nil || got.FirstChineseTitle != nil {
						t.Fatal("refused title consent changed authority")
					}
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if j.Approved != nil || j.Pending != nil {
						t.Fatal("title conversion approved processing")
					}
				}
				artist := func() {
					t.Helper()
					if err := s.PreviewFirstChineseArtist(t.Context(), j.ID, j.Revision, 0, "Synthetic Chinese artist evidence", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
						t.Fatal("artist conversion saved without its consent")
					}
					if got := jobAt(t, s, j.Source); got.Approved != nil || got.Pending != nil || got.FirstChineseArtist != nil {
						t.Fatal("refused artist consent changed authority")
					}
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if j.Approved != nil || j.Pending != nil {
						t.Fatal("artist conversion approved processing")
					}
				}
				if artistFirst {
					artist()
					title()
				} else {
					title()
					artist()
				}
				if j.FirstChineseTitle == nil || j.FirstChineseArtist == nil || j.Shown("TITLE") != "繁体中文" || j.Shown("ARTIST") != "繁体艺人\nSecond exact" {
					t.Fatal("saved conversions lost evidence or converted values")
				}
				titlePreview, artistPreview := j.FirstChineseTitle.Preview, j.FirstChineseArtist.Preview
				if j.FirstChineseTitle.AcceptedAt.IsZero() || j.FirstChineseArtist.AcceptedAt.IsZero() || titlePreview.Original != "繁體中文" || !slices.Equal(artistPreview.Originals, []string{"繁體藝人", "Second exact"}) {
					t.Fatal("conversion consent or exact original values were lost")
				}
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					if err := s.ApplyInitial(n, false); err == nil {
						t.Fatal("initial processing approved without consent")
					}
					if got := jobAt(t, s, j.Source); got.Approved != nil || got.Pending != nil {
						t.Fatal("refused initial processing consent changed authority")
					}
					if err := s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, false, j.Profile); err == nil {
						t.Fatal("ordinary processing approved without consent")
					}
					if got := jobAt(t, s, j.Source); got.Approved != nil || got.Pending != nil {
						t.Fatal("refused ordinary processing consent changed authority")
					}
					j = identityApprove(t, s, j, false)
				}
				j = jobAt(t, s, j.Source)
				if j.Approved == nil || j.Approved.Value("TITLE") != "繁体中文" || !slices.Equal(j.Approved.Tags["ARTIST"], []string{"繁体艺人", "Second exact"}) || !reflect.DeepEqual(j.Title, &originalTitle) || !reflect.DeepEqual(j.TitleResolution, &titleResolution) || !reflect.DeepEqual(j.ArtistResolution, &artistResolution) || len(j.ChineseTitleHistory) != 1 || len(j.ChineseArtistHistory) != 1 {
					t.Fatal("approval lost converted values or original evidence")
				}
				if !reflect.DeepEqual(j.ChineseTitleHistory[0].Preview, titlePreview) || !reflect.DeepEqual(j.ChineseArtistHistory[0].Preview, artistPreview) {
					t.Fatal("approval lost exact conversion evidence")
				}
				found := false
				for _, outcome := range j.ArtistResolution.Outcomes {
					if outcome.Source == "MusicBrainz" {
						found = reflect.DeepEqual(outcome.MusicBrainz, &artistChoice) && outcome.Observation != nil && outcome.Observation.Credit.Entries[0].Joinphrase == " feat. "
					}
				}
				if !found {
					t.Fatal("approval lost the exact ordered artist credit")
				}
			})
		}
	}
}
