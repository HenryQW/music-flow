package flow

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// The source is generated audio. Each review grants only its own authority.
func TestITunesDateImportedConversionsAndPublication(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("initial=%t", initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := eligibleEditionReviewWithSetup(t, s, "date", func(j Job) Job {
				tags := releaseTags("1/1", "1/1", "Imported")
				tags["TITLE"] = []string{"繁體中文"}
				tags["ARTIST"] = []string{"First exact", "繁體藝人", "Third exact"}
				tags["ALBUM"] = []string{"繁體標題"}
				tags["ALBUMARTIST"] = []string{"First unchanged", "繁體藝人", "Last unchanged"}
				tags["DATE"] = []string{"1999"}
				putSource(t, s, j.Source, tags)
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				return jobAt(t, s, j.Source)
			})
			sourceHash := j.SourceHash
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
			j = savedImportedAlbum(t, s, jobAt(t, s, j.Source))
			j = previewImportedAlbumArtist(t, s, j)
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			_, binding, err := s.ITunesEditionReview(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetITunesEditionDraft(j.ID, j.Revision, binding, "Independent edition inventory", "All positions match this digital edition.", true); err != nil {
				t.Fatal(err)
			}
			j = saveITunesDate(t, s, jobAt(t, s, j.Source))
			if j.Approved != nil || j.Pending != nil {
				t.Fatal("date review granted processing authority")
			}
			j = resolveITunesDate(t, s, j)
			date := *j.ITunesDateReview()
			title, artist := *j.FirstChineseTitle, *j.FirstChineseArtist
			album, albumArtist := *j.FirstChineseAlbumTitle, *j.FirstChineseAlbumArtist
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing review", false, false, false, false, j.Profile); err == nil {
				t.Fatal("processing accepted without consent")
			}
			j = identityApprove(t, s, j, initial)
			if j.Approved == nil || j.Approved.Value("DATE") != "2020-02-07" || j.FieldSources["DATE"] != "iTunes" || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &date) || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle, &album) || !reflect.DeepEqual(j.AcceptedChineseAlbumArtist, &albumArtist) || len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &title) || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].FirstApproval, &artist) {
				t.Fatal("approval lost date or independent conversion evidence")
			}
			crossFeatureTags(t, j.Approved.Tags, false)
			s.Close()
			s = reopen()
			if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
				t.Fatal("publication after restart", err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || len(j.Owned) == 0 || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &date) {
				t.Fatal("publication lost date evidence", j.State, j.Message)
			}
			tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			crossFeatureTags(t, tags, false)
			if !reflect.DeepEqual(tags["DATE"], []string{"2020-02-07"}) {
				t.Fatal("output date", tags["DATE"])
			}
			if hash, err := rootHash(s.input, j.Source); err != nil || hash != sourceHash {
				t.Fatal("synthetic source changed", err)
			}
		})
	}
}
