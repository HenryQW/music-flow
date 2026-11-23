package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func chineseITunesAlbumArtistFixture(t *testing.T, s *Store, withMusicBrainz bool) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "album-artist-itunes-chinese")
	if withMusicBrainz {
		j = chooseAlbumArtists(t, s, j)
	}
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The documented digital edition matches every track and position.", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, binding, artist, order, err := s.ITunesAlbumArtistPage(j.ID)
	if err != nil || artist != "繁體藝人" {
		t.Fatal(artist, err)
	}
	if err = s.ReviewITunesAlbumArtist(j.ID, j.Revision, binding, strings.Join(order, "|"), "The booklet confirms the original credit.", "The track inventory confirms the release is not mixed.", "The release notes confirm this credit is non-classical.", true, true, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	return j
}

func TestFirstChineseITunesAlbumArtistApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := chineseITunesAlbumArtistFixture(t, s, false)
			original := *j.ITunesAlbumArtistReview()
			if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "The original booklet identifies this name as Traditional Chinese.", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, false); err == nil {
				t.Fatal("missing conversion consent accepted")
			}
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Approved != nil || j.AcceptedITunesEdition != nil || j.Shown("ALBUMARTIST") != "繁体艺人" {
				t.Fatal("conversion granted authority or changed the credit")
			}
			j = identityApprove(t, s, j, initial)
			if !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"繁体艺人"}) || j.FieldSources["ALBUMARTIST"] != "manual" || j.AcceptedChineseAlbumArtist == nil || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumArtistReview, &original) {
				t.Fatal("approval lost output or evidence")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.AcceptedChineseAlbumArtist == nil || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumArtistReview, &original) {
				t.Fatal("restart lost evidence")
			}
		})
	}
}

func TestFirstChineseITunesAlbumArtistRefusals(t *testing.T) {
	for _, scenario := range []string{"language", "index", "source", "evidence"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := chineseITunesAlbumArtistFixture(t, s, false)
			switch scenario {
			case "language":
				if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "", true); err == nil {
					t.Fatal("missing language evidence accepted")
				}
			case "index":
				if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 1, "Chinese booklet", true); err == nil {
					t.Fatal("nonexistent artist accepted")
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic input"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Chinese booklet", true); err == nil {
					t.Fatal("changed source accepted")
				}
			case "evidence":
				if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Chinese booklet", true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				d := *j.FirstChineseAlbumArtist
				r := *d.ITunes
				r.Artist = "changed artist"
				d.ITunes = &r
				j.FirstChineseAlbumArtist = &d
				if err := j.checkFirstChineseAlbumArtist(shownMetadata(j)); err == nil {
					t.Fatal("changed original evidence accepted")
				}
			}
		})
	}
}

func TestFirstChineseITunesAlbumArtistOrderChangePreservesEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumArtistFixture(t, s, true)
	if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := recoveryBody(t, s, j.ID)
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.ResolveITunesAlbumArtist(j.ID, j.Revision, strings.Join(order, "|")); err == nil {
		t.Fatal("changed order reused the iTunes conversion for another credit")
	}
	if got := recoveryBody(t, s, j.ID); got != before {
		t.Fatal("order refusal changed saved evidence")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", true, true, false, false, j.Profile); err == nil {
		t.Fatal("stale source order granted approval")
	}
}

func TestFirstChineseITunesAlbumArtistLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumArtistFixture(t, s, false)
	if err := s.PreviewFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 0, "Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := *j.FirstChineseAlbumArtist
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	data := "synthetic output"
	if err := s.output.WriteFile("library/old.m4a", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText(data)}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseAlbumArtist, &before) {
		t.Fatal("link cancellation lost conversion")
	}
}
func TestFirstChineseITunesAlbumArtistRawEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumArtistFixture(t, s, false)
	if err := s.PreviewFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 0, "Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	raw := recoveryBody(t, s, j.ID)
	altered := strings.Replace(raw, `"ITunes":{"Source":`, `"ITunes":{"Source":"duplicate","Source":`, 1)
	if altered == raw {
		t.Fatal("conversion snapshot missing")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("ambiguous saved evidence accepted")
	}
	if recoveryBody(t, s, j.ID) != altered {
		t.Fatal("ambiguous evidence rewritten")
	}
}

func TestFirstChineseITunesAlbumArtistPublication(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := chineseITunesAlbumArtistFixture(t, s, false)
	before, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 0, "Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, mustJob(t, s), false)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || len(j.Owned) != 1 {
		t.Fatalf("publication failed: %s %s", j.State, j.Message)
	}
	got, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Tags["ALBUMARTIST"], []string{"繁体艺人"}) {
		t.Fatalf("unexpected output: %#v", got.Tags["ALBUMARTIST"])
	}
	after, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("source changed: %v", err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.AcceptedChineseAlbumArtist == nil || j.AcceptedITunesEdition == nil || j.AcceptedITunesEdition.AlbumArtistReview == nil {
		t.Fatal("published conversion evidence did not survive restart")
	}
}

func TestFirstChineseITunesAlbumArtistNullSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseITunesAlbumArtistFixture(t, s, false)
	if err := s.PreviewFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 0, "Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FirstChineseAlbumArtist.ITunes',json('null')) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("null original iTunes evidence was accepted")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("null original iTunes evidence was rewritten")
	}
}
