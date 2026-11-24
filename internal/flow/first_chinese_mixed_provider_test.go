package flow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFirstChineseMixedProviderTitleAndArtist(t *testing.T) {
	for _, artistFirst := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("artistFirst=%t/initial=%t", artistFirst, initial), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := firstITunesArtistReview(t, s)

				// The title observation identifies the exact third release-track;
				// the independently reviewed iTunes artist remains the winner.
				wire := strings.Replace(trackCreditWire(), "Selected <occurrence>", "繁體中文", 1)
				var release mbRelease
				if err := json.Unmarshal([]byte(wire), &release); err != nil {
					t.Fatal(err)
				}
				j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbReleaseID}
				j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"00000003-0000-4000-8000-000000000000"}
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
				observed := evidence(release, j.Proposed.Identifiers())
				observed.At, observed.SourceHash = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), j.SourceHash
				j.MusicBrainz = &observed
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if err := s.ReviewTitle(j.ID, j.Revision, nil, "Synthetic exact edition and release-track title", true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if j.DraftTitle == nil || j.DraftResolution == nil || j.DraftResolution.Provider != "MusicBrainz" || j.DraftTitle.Evidence.TrackTitle != "繁體中文" || j.DraftITunesArtist == nil || j.DraftArtistResolution == nil || j.DraftArtistResolution.Provider != "iTunes" || !slices.Equal(j.DraftArtistResolution.Values, []string{"繁體藝人"}) {
					t.Fatal("independent reviews did not select the intended providers and values")
				}
				originalTitle, titleResolution := *j.DraftTitle, *j.DraftResolution
				originalArtist, artistResolution := *j.DraftITunesArtist, *j.DraftArtistResolution
				noProcessing := func() {
					t.Helper()
					got := jobAt(t, s, j.Source)
					if got.Approved != nil || got.Pending != nil || got.State != "review" || len(s.queued) != 0 {
						t.Fatal("review or refused consent granted processing authority")
					}
				}
				title := func() {
					t.Helper()
					if err := s.PreviewFirstChineseTitle(t.Context(), j.ID, j.Revision, "Synthetic Chinese title evidence", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
						t.Fatal("title conversion saved without separate consent")
					}
					noProcessing()
					if got := jobAt(t, s, j.Source); got.FirstChineseTitle != nil {
						t.Fatal("refused title conversion was saved")
					}
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					noProcessing()
				}
				artist := func() {
					t.Helper()
					if err := s.PreviewFirstChineseArtist(t.Context(), j.ID, j.Revision, 0, "Synthetic Chinese artist evidence", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
						t.Fatal("artist conversion saved without separate consent")
					}
					noProcessing()
					if got := jobAt(t, s, j.Source); got.FirstChineseArtist != nil {
						t.Fatal("refused artist conversion was saved")
					}
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					noProcessing()
				}
				if artistFirst {
					artist()
					title()
				} else {
					title()
					artist()
				}
				if j.FirstChineseTitle == nil || j.FirstChineseArtist == nil {
					t.Fatal("missing independent conversion decisions")
				}
				titleDecision, artistDecision := *j.FirstChineseTitle, *j.FirstChineseArtist
				if titleDecision.AcceptedAt.IsZero() || artistDecision.AcceptedAt.IsZero() || titleDecision.Preview.Original != "繁體中文" || titleDecision.Preview.Converted != "繁体中文" || titleDecision.Preview.LanguageEvidence != "Synthetic Chinese title evidence" || artistDecision.Preview.Original != "繁體藝人" || artistDecision.Preview.Converted != "繁体艺人" || artistDecision.Preview.LanguageEvidence != "Synthetic Chinese artist evidence" || !slices.Equal(artistDecision.Preview.Originals, []string{"繁體藝人"}) || !reflect.DeepEqual(titleDecision.MusicBrainz, &originalTitle) || !reflect.DeepEqual(titleDecision.Resolution, titleResolution) || !reflect.DeepEqual(artistDecision.Resolution, artistResolution) || j.Shown("TITLE") != "繁体中文" || j.Shown("ARTIST") != "繁体艺人" {
					t.Fatal("conversion decisions lost original values, converted values, or provider evidence")
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				if !reflect.DeepEqual(j.FirstChineseTitle, &titleDecision) || !reflect.DeepEqual(j.FirstChineseArtist, &artistDecision) {
					t.Fatal("restart lost independent conversion decisions")
				}
				noProcessing()
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					if err := s.ApplyInitial(n, false); err == nil {
						t.Fatal("initial processing approved without consent")
					}
					noProcessing()
					if err := s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, false, j.Profile); err == nil {
						t.Fatal("ordinary processing approved without consent")
					}
					noProcessing()
					j = identityApprove(t, s, j, false)
				}
				j = jobAt(t, s, j.Source)
				if j.Approved == nil || j.Approved.Value("TITLE") != "繁体中文" || !slices.Equal(j.Approved.Tags["ARTIST"], []string{"繁体艺人"}) || !reflect.DeepEqual(j.Title, &originalTitle) || !reflect.DeepEqual(j.TitleResolution, &titleResolution) || !reflect.DeepEqual(j.ITunesArtist, &originalArtist) || !reflect.DeepEqual(j.ArtistResolution, &artistResolution) {
					t.Fatal("approval lost converted values or exact distinct provider decisions")
				}
				if len(j.ChineseTitleHistory) != 1 || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].Preview, titleDecision.Preview) || !reflect.DeepEqual(j.ChineseArtistHistory[0].Preview, artistDecision.Preview) || j.TrackCorrections["TITLE"].Conversion == nil || j.TrackCorrections["ARTIST"].ArtistConversion == nil {
					t.Fatal("approval lost conversion evidence or protected corrections")
				}
			})
		}
	}
}
