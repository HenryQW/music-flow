package flow

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// Both reviews use synthetic audio and local provider responses.
func TestImportedGenreWithITunesDateApprovalAndPublication(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("initial=%t", initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := eligibleEditionReviewWithSetup(t, s, "date", func(j Job) Job {
				tags := releaseTags("1/1", "1/1", "Imported")
				tags["DATE"] = []string{"1999"}
				tags["GENRE"] = []string{"搖滾"}
				putSource(t, s, j.Source, tags)
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				return jobAt(t, s, j.Source)
			})
			sourceHash := j.SourceHash
			if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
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
			j = resolveITunesDate(t, s, saveITunesDate(t, s, jobAt(t, s, j.Source)))
			date := *j.ITunesDateReview()
			const originalNote = "Synthetic sleeve confirms the complete genre"
			const languageNote = "Independent Traditional Chinese language review"
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, languageNote, true, originalNote, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			genre := *j.FirstChineseGenre
			if j.Approved != nil || j.Pending != nil {
				t.Fatal("metadata reviews granted processing authority")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing review", false, false, false, false, j.Profile); err == nil {
				t.Fatal("processing accepted without separate consent")
			}
			j = identityApprove(t, s, j, initial)
			if j.Approved == nil || !reflect.DeepEqual(j.Approved.Tags["DATE"], []string{"2020-02-07"}) || !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{"摇滚"}) || j.FieldSources["DATE"] != "iTunes" || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &date) || len(j.ChineseGenreHistory) != 1 || !reflect.DeepEqual(j.ChineseGenreHistory[0].ImportedReview, genre.ImportedReview) || j.ChineseGenreHistory[0].Preview.LanguageEvidence != languageNote {
				t.Fatal("approval lost the date, genre, or independent review evidence")
			}
			s.Close()
			s = reopen()
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal("publication after restart", ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || len(j.Owned) == 0 || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &date) || len(j.ChineseGenreHistory) != 1 || !reflect.DeepEqual(j.ChineseGenreHistory[0].ImportedReview, genre.ImportedReview) {
				t.Fatal("publication lost review evidence", j.State, j.Message)
			}
			tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil || !reflect.DeepEqual(tags["DATE"], []string{"2020-02-07"}) || !reflect.DeepEqual(tags["GENRE"], []string{"摇滚"}) {
				t.Fatal("published tags", tags["DATE"], tags["GENRE"], err)
			}
			if hash, err := rootHash(s.input, j.Source); err != nil || hash != sourceHash {
				t.Fatal("synthetic source changed", err)
			}
		})
	}
}
