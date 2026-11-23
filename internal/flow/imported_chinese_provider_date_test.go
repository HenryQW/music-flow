package flow

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// Exercise imported title, artist and album decisions with both approval paths,
// a provider DATE application and replacement of generated audio.
func TestImportedChineseConversionsSurviveProviderDateApplication(t *testing.T) {
	for _, artistFirst := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("artistFirst=%t/initial=%t", artistFirst, initial), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := identityApprovalReview(t, s, "application/converted.flac", mbReleaseID, 1)
				j.Proposed.Tags["TITLE"] = []string{"繁體中文"}
				j.Proposed.Tags["ARTIST"] = []string{"First exact", "繁體藝人", "Third exact"}
				j.Proposed.Tags["ALBUM"] = []string{"繁體標題"}
				delete(j.Proposed.Tags, "DATE")
				putSource(t, s, j.Source, j.Proposed.Tags)
				hash, err := rootHash(s.input, j.Source)
				if err != nil {
					t.Fatal(err)
				}
				j.SourceHash = hash
				j.RecordingSearch.SourceHash = hash
				j.RecordingSearch.Selected.SourceHash = hash
				j.RecordingSearch.Selected.ListToken = j.RecordingSearch.ResultToken()
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				order := strings.Join(s.Settings().Priority, "|")
				if err := s.ResolveTitles(j.ID, j.Revision, form(j), order); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), order); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				title := func() {
					t.Helper()
					if err := s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, "title language", true, "title credit", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
						t.Fatal("title conversion consent bypassed")
					}
					if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				}
				artist := func() {
					t.Helper()
					if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, "artist language", true, "artist credit", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
						t.Fatal("artist conversion consent bypassed")
					}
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
				j = saveApprovalIdentity(t, s, j)
				j = previewImportedAlbum(t, s, j)
				if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, false); err == nil {
					t.Fatal("album conversion consent bypassed")
				}
				if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				titleDecision, artistDecision, albumDecision := *j.FirstChineseTitle, *j.FirstChineseArtist, *j.FirstChineseAlbumTitle
				if titleDecision.Imported == nil || titleDecision.Imported.Evidence != "title credit" || titleDecision.Preview.LanguageEvidence != "title language" || artistDecision.ImportedCredit == nil || artistDecision.ImportedCredit.Evidence != "artist credit" || artistDecision.Preview.LanguageEvidence != "artist language" || albumDecision.Imported == nil || albumDecision.Imported.Note != importedTitleEvidence || albumDecision.Imported.NonMixedNote != importedReleaseEvidence || albumDecision.Preview.LanguageEvidence != importedLanguageEvidence || j.Approved != nil {
					t.Fatal("conversion review lost independent evidence or approved processing")
				}
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					if err := s.ApplyInitial(n, false); err == nil {
						t.Fatal("initial processing consent bypassed")
					}
					if err := s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, false, j.Profile); err == nil {
						t.Fatal("processing consent bypassed")
					}
					if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
						t.Fatal(err)
					}
				}
				if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
					t.Fatal("initial publication", err)
				}
				j = jobAt(t, s, j.Source)
				if j.State != "published" || len(j.Owned) == 0 {
					t.Fatal("initial publication state", j.State, j.Message, j.Owned)
				}
				beforeOutput, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil {
					t.Fatal(err)
				}
				initialTags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil || !slices.Equal(initialTags["ALBUM"], []string{"繁体标题"}) || !slices.Equal(initialTags["TITLE"], []string{"繁体中文"}) || !slices.Equal(initialTags["ARTIST"], []string{"First exact", "繁体艺人", "Third exact"}) || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &albumDecision) {
					t.Fatal("initial publication lost conversion tags or evidence", initialTags, err)
				}
				peer := identityApprovalReview(t, s, "application/peer.flac", mbReleaseID, 2)
				if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), true, "Exact synthetic edition"); err != nil {
					t.Fatal(err)
				}
				j, peer = jobAt(t, s, j.Source), jobAt(t, s, peer.Source)
				beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
				release := j.Release.ID
				wire := dateWire(`"date":"2024-02-29",`)
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
				page := observationPage(t, s, release)
				if err := s.ObserveProviderDate(t.Context(), release, page.Token, true); err != nil {
					t.Fatal(err)
				}
				n, err := s.PreviewProviderDate(release, 1)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyProviderDate(release, n, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if j.State != "queued" || j.Approved.Value("DATE") != "2024-02-29" || j.FieldSources["DATE"] != "MusicBrainz" || j.Approved.Value("ALBUM") != "繁体标题" || j.FieldSources["ALBUM"] != "manual" || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &albumDecision) || j.Approved.Value("TITLE") != "繁体中文" || !slices.Equal(j.Approved.Tags["ARTIST"], []string{"First exact", "繁体艺人", "Third exact"}) || len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &titleDecision) || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artistDecision) {
					t.Fatal("DATE application changed conversion, provenance or queue", j.State, j.FieldSources)
				}
				if beforePeer != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) {
					t.Fatal("unapproved release member changed")
				}
				if after, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path)); err != nil || !slices.Equal(beforeOutput, after) {
					t.Fatal("output changed before replacement", err)
				}
				s.Close()
				s = reopen()
				if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
					t.Fatal("replacement after restart", err)
				}
				j = jobAt(t, s, j.Source)
				tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil || j.State != "published" || !slices.Equal(tags["TITLE"], []string{"繁体中文"}) || !slices.Equal(tags["ARTIST"], []string{"First exact", "繁体艺人", "Third exact"}) || !slices.Equal(tags["ALBUM"], []string{"繁体标题"}) || !slices.Equal(tags["DATE"], []string{"2024-02-29"}) || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &albumDecision) || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &titleDecision) || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artistDecision) {
					t.Fatal("replacement lost tags or conversion evidence", j.State, tags, err)
				}
				application, err := s.ProviderDateApplication(release)
				if err != nil || len(application.Decisions) != 1 || application.Decisions[0].Evidence.Response != wire || !application.Decisions[0].Members[0].Applied || application.Decisions[0].Members[1].Applied {
					t.Fatal("provider provenance lost", application.Decisions, err)
				}
				if got, err := rootHash(s.input, j.Source); err != nil || got != hash {
					t.Fatal("source changed", err)
				}
			})
		}
	}
}
