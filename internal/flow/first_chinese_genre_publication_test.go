package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"go.senan.xyz/taglib"
)

func TestFirstChineseGenrePublication(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
		t.Run(provider, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := chineseGenreFixture(t, s, provider)
			before, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil {
				t.Fatal(err)
			}
			if err = s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Independent Chinese language evidence", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err = s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), false)
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" || len(j.Owned) != 1 {
				t.Fatalf("publication failed: %s %s", j.State, j.Message)
			}
			got, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil || !reflect.DeepEqual(got.Tags["GENRE"], []string{"摇滚"}) {
				t.Fatalf("published genre = %#v, err = %v", got.Tags["GENRE"], err)
			}
			after, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatalf("source changed: %v", err)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.State != "published" || len(j.ChineseGenreHistory) != 1 || j.ChineseGenreHistory[0].Original != "搖滾" || j.ChineseGenreHistory[0].Winner != provider {
				t.Fatal("restart lost the reviewed original genre or its provider")
			}
		})
	}
}

func TestFirstChineseGenreSourceRescan(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
		t.Run(provider, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := chineseGenreFixture(t, s, provider)
			if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Independent written Chinese evidence", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			prior := *j.FirstChineseGenre
			src := filepath.Join(s.InputPath, j.Source)
			if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed synthetic source"}}, 0); err != nil {
				t.Fatal(err)
			}
			// The separate edition decision must be discarded before reinspection.
			if err := s.DiscardITunesEditionDraft(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.SourceHash == prior.SourceHash || !reflect.DeepEqual(j.FirstChineseGenre, &prior) || j.Approved != nil {
				t.Fatal("source scan lost evidence or failed to detect the change")
			}
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err == nil {
				t.Fatal("stale conversion was accepted")
			}
			if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.FirstChineseGenre != nil || j.Approved != nil {
				t.Fatal("discard did not clear conversion without approval")
			}
			if provider == "MusicBrainz" {
				if j.DraftRecordingGenre == nil {
					t.Fatal("source scan lost the independently reviewed genre")
				}
				if err := s.DiscardRecordingGenre(j.ID, j.Revision, true); err != nil {
					t.Fatalf("cannot separately discard stale recording genre: %v", err)
				}
				j = jobAt(t, s, j.Source)
				if j.DraftRecordingGenre != nil || j.DraftGenreResolution != nil || j.Approved != nil {
					t.Fatal("recording genre discard did not clear its stale decision without approval")
				}
			}
		})
	}
}
