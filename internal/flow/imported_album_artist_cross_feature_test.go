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

// Each conversion has its own imported evidence and consent. The source is a
// synthetic audio file, and the selected recording uses a local wire fixture.
func crossFeatureImportedReview(t *testing.T, s *Store) (Job, string) {
	t.Helper()
	j := identityApprovalReview(t, s, "cross-feature/converted.flac", mbReleaseID, 1)
	j.Proposed.Tags["TITLE"] = []string{"繁體中文"}
	j.Proposed.Tags["ARTIST"] = []string{"First exact", "繁體藝人", "Third exact"}
	j.Proposed.Tags["ALBUM"] = []string{"繁體標題"}
	j.Proposed.Tags["ALBUMARTIST"] = []string{"First unchanged", "繁體藝人", "Last unchanged"}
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
	if err := s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, "title language", true, "title credit", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewImportedFirstChineseArtist(t.Context(), j.ID, j.Revision, 1, "artist language", true, "artist credit", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = saveApprovalIdentity(t, s, jobAt(t, s, j.Source))
	j = savedImportedAlbum(t, s, j)
	j = previewImportedAlbumArtist(t, s, j)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, false); err == nil {
		t.Fatal("album artist conversion accepted without separate consent")
	}
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source), hash
}

func crossFeatureTags(t *testing.T, tags map[string][]string, date bool) {
	t.Helper()
	want := map[string][]string{
		"TITLE":       {"繁体中文"},
		"ARTIST":      {"First exact", "繁体艺人", "Third exact"},
		"ALBUM":       {"繁体标题"},
		"ALBUMARTIST": {"First unchanged", "繁体艺人", "Last unchanged"},
	}
	if date {
		want["DATE"] = []string{"2024-02-29"}
	}
	for key, values := range want {
		if !slices.Equal(tags[key], values) {
			t.Errorf("%s = %q, want %q", key, tags[key], values)
		}
	}
}

func TestImportedAlbumArtistCrossFeatureProviderDate(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("initial=%t", initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, sourceHash := crossFeatureImportedReview(t, s)
			if j.Approved != nil || j.FirstChineseTitle == nil || j.FirstChineseArtist == nil || j.FirstChineseAlbumTitle == nil || j.FirstChineseAlbumArtist == nil {
				t.Fatal("independent reviews lost or granted processing approval")
			}
			title, artist := *j.FirstChineseTitle, *j.FirstChineseArtist
			album, albumArtist := *j.FirstChineseAlbumTitle, *j.FirstChineseAlbumArtist
			if title.Imported == nil || title.Imported.Evidence != "title credit" || artist.ImportedCredit == nil || artist.ImportedCredit.Evidence != "artist credit" || album.Imported == nil || album.Imported.Note != importedTitleEvidence || albumArtist.Imported == nil || albumArtist.Imported.OriginalEvidence != "Synthetic sleeve shows all three credits in order" || albumArtist.Imported.NonMixedEvidence != "Synthetic release review finds one language" || albumArtist.Imported.ApplicabilityEvidence != "Synthetic genre and performers exclude classical mapping" {
				t.Fatal("independent original evidence missing")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, false, j.Profile); err == nil {
				t.Fatal("processing accepted without separate consent")
			}
			j = identityApprove(t, s, j, initial)
			if j.Approved == nil {
				t.Fatal("processing approval did not persist")
			}
			crossFeatureTags(t, j.Approved.Tags, false)
			if !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &album) || !reflect.DeepEqual(j.AcceptedChineseAlbumArtist, &albumArtist) || len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &title) || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artist) {
				t.Fatal("approval lost independent conversion evidence")
			}
			if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
				t.Fatal("initial publication", err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || len(j.Owned) == 0 {
				t.Fatal("initial publication state", j.State, j.Message)
			}
			output := filepath.Join(s.OutputPath, j.Owned[0].Path)
			before, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			tags, err := taglib.ReadTags(output)
			if err != nil {
				t.Fatal(err)
			}
			crossFeatureTags(t, tags, false)
			peer := identityApprovalReview(t, s, "cross-feature/peer.flac", mbReleaseID, 2)
			if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), true, "Exact synthetic edition"); err != nil {
				t.Fatal(err)
			}
			j, peer = jobAt(t, s, j.Source), jobAt(t, s, peer.Source)
			peerBefore := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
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
			if j.State != "queued" || j.FieldSources["DATE"] != "MusicBrainz" || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &album) || !reflect.DeepEqual(j.AcceptedChineseAlbumArtist, &albumArtist) || len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &title) || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artist) {
				t.Fatal("date application lost conversion evidence or queue state")
			}
			crossFeatureTags(t, j.Approved.Tags, true)
			if peerBefore != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) {
				t.Fatal("date application changed an unapproved release member")
			}
			if after, err := os.ReadFile(output); err != nil || !slices.Equal(before, after) {
				t.Fatal("queued replacement changed published output", err)
			}
			s.Close()
			s = reopen()
			if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
				t.Fatal("replacement after restart", err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || len(j.Owned) == 0 || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &album) || !reflect.DeepEqual(j.AcceptedChineseAlbumArtist, &albumArtist) || len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &title) || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artist) {
				t.Fatal("replacement lost conversion evidence", j.State)
			}
			tags, err = taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			crossFeatureTags(t, tags, true)
			application, err := s.ProviderDateApplication(release)
			if err != nil || len(application.Decisions) != 1 || len(application.Decisions[0].Members) != 2 || application.Decisions[0].Evidence.Response != wire || !application.Decisions[0].Members[0].Applied || application.Decisions[0].Members[1].Applied {
				t.Fatal("provider date evidence or member decisions lost", err)
			}
			if got, err := rootHash(s.input, j.Source); err != nil || got != sourceHash {
				t.Fatal("synthetic source changed", err)
			}
		})
	}
}

func TestImportedAlbumArtistCrossFeatureLinkAndJournal(t *testing.T) {
	for _, action := range []string{"link cancellation", "pending journal"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := crossFeatureImportedReview(t, s)
			albumArtist := j.FirstChineseAlbumArtist
			album := j.FirstChineseAlbumTitle
			title, artist := j.FirstChineseTitle, j.FirstChineseArtist
			if action == "pending journal" {
				j.Pending = &Journal{Directory: ".staging/synthetic"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				before := recoveryBody(t, s, j.ID)
				if err := s.Action(j.ID, j.Revision, "skip"); err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("skip changed pending journal or conversion evidence", err)
				}
				return
			}
			_, target := linkPair(t, s)
			if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Same synthetic recording"); err != nil {
				t.Fatal(err)
			}
			linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
			if linked.LinkPrior == nil || !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseTitle, title) || !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseArtist, artist) || !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseAlbumTitle, album) || !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseAlbumArtist, albumArtist) {
				t.Fatal("link lost independently saved conversion reviews")
			}
			if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
				t.Fatal(err)
			}
			j, old = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
			if j.LinkPrior != nil || j.Replaces != 0 || j.Approved != nil || j.State != "review" || old.State != "published" || old.ReplacedBy != 0 || !reflect.DeepEqual(old.Owned, target.Owned) || !hasImportedAlbumArtist(j, albumArtist) || !reflect.DeepEqual(j.FirstChineseTitle, title) || !reflect.DeepEqual(j.FirstChineseArtist, artist) {
				t.Fatal("link cancellation lost evidence or changed ownership/queue authority")
			}
		})
	}
}
