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

func itunesAlbumArtistFixture(t *testing.T, s *Store, musicBrainz bool) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "artist-credit")
	if musicBrainz {
		j = chooseAlbumArtists(t, s, j)
	}
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The documented digital edition matches every track and position.", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func saveITunesAlbumArtist(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	_, token, artist, order, err := s.ITunesAlbumArtistPage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if artist != "Alpha, Beta & Co" {
		t.Fatalf("wrong collection wrapper artist %q", artist)
	}
	if err = s.ReviewITunesAlbumArtist(j.ID, j.Revision, token, strings.Join(order, "|"), "The edition booklet documents the original album artist credit.", "A complete release inventory confirms one language.", "The independent release notes identify this as a non-classical credit.", true, true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestITunesAlbumArtistPublication(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveITunesAlbumArtist(t, s, itunesAlbumArtistFixture(t, s, true))
	before, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, j, false)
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
	if !reflect.DeepEqual(got.Tags["ALBUMARTIST"], []string{"Alpha, Beta & Co"}) {
		t.Fatalf("published album artist was changed or split: %#v", got.Tags["ALBUMARTIST"])
	}
	after, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("source changed during publication: %v", err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.AcceptedITunesEdition == nil || j.AcceptedITunesEdition.AlbumArtistReview == nil {
		t.Fatal("published album-artist evidence did not survive restart")
	}
}

func TestITunesAlbumArtistApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, manual := range []bool{false, true} {
			t.Run(fmt.Sprintf("initial=%t/manual=%t", initial, manual), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := itunesAlbumArtistFixture(t, s, true)
				if manual {
					j.Draft = map[string]string{"ALBUMARTIST": "Alpha, Beta & Co"}
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
				}
				j = saveITunesAlbumArtist(t, s, j)
				choice, mb := *j.ITunesAlbumArtistReview(), *j.RecordingAlbumArtistChoice()
				if !reflect.DeepEqual(choice.Values, []string{"Alpha, Beta & Co"}) || choice.Provider != "iTunes" || j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.AcceptedITunesEdition != nil || len(s.queued) != 0 {
					t.Fatal("wrapper split or review granted approval", choice)
				}
				before := recoveryBody(t, s, j.ID)
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, false, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("album artist consent granted processing authority")
				}
				j = identityApprove(t, s, j, initial)
				provider := "iTunes"
				if manual {
					provider = "manual"
				}
				if !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"Alpha, Beta & Co"}) || j.FieldSources["ALBUMARTIST"] != provider || !reflect.DeepEqual(j.AcceptedAlbumArtist, &mb) || j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumArtistReview, &choice) {
					t.Fatalf("approval lost value, priority or evidence: %#v", j.FieldSources)
				}
				if !strings.Contains(string(j.AcceptedITunesEdition.Collection.Retained.Wire), `"artistName":"Alpha, Beta & Co"`) {
					t.Fatal("raw wrapper lost")
				}
				s.Close()
				s = reopen()
				j = mustJob(t, s)
				if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumArtistReview, &choice) || !reflect.DeepEqual(j.AcceptedAlbumArtist, &mb) {
					t.Fatal("restart lost independent evidence")
				}
			})
		}
	}
}

func TestITunesAlbumArtistConsentAndEdition(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := eligibleEditionReviewVariant(t, s, "artist-credit")
	if _, _, _, _, err := s.ITunesAlbumArtistPage(j.ID); err == nil {
		t.Fatal("edition review was not required")
	}
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Label inventory", "Complete digital inventory matches.", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, token, _, order, err := s.ITunesAlbumArtistPage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	for _, tc := range []struct {
		note, lang, app, token    string
		credit, mixed, applicable bool
	}{
		{"credit", "language", "classical", token, false, true, true},
		{"credit", "language", "classical", token, true, false, true},
		{"credit", "language", "classical", token, true, true, false},
		{"", "language", "classical", token, true, true, true},
		{"credit", "", "classical", token, true, true, true},
		{"credit", "language", "", token, true, true, true},
		{"same", "same", "classical", token, true, true, true},
		{"credit", "same", "same", token, true, true, true},
		{"credit", "language", "classical", "stale", true, true, true},
	} {
		if err = s.ReviewITunesAlbumArtist(j.ID, j.Revision, tc.token, strings.Join(order, "|"), tc.note, tc.lang, tc.app, tc.credit, tc.mixed, tc.applicable); err == nil {
			t.Fatal("invalid evidence accepted", tc)
		}
		if recoveryBody(t, s, j.ID) != before {
			t.Fatal("refusal rewrote evidence")
		}
	}
	j = saveITunesAlbumArtist(t, s, j)
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	before = recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("changed source approved")
	}
	if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err == nil {
		t.Fatal("initial review accepted changed source")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("refusal changed evidence")
	}
	if err := s.DiscardITunesAlbumArtist(j.ID, j.Revision, false); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("discard without consent changed evidence")
	}
	if err := s.DiscardITunesAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ITunesAlbumArtistReview() != nil || j.ITunesEditionDraft() == nil {
		t.Fatal("discard changed separate edition")
	}
}

func TestITunesAlbumArtistResolution(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbumArtist(t, s, itunesAlbumArtistFixture(t, s, true))
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("stale order approved")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("stale order rewrote evidence")
	}
	if err := s.ResolveITunesAlbumArtist(j.ID, j.Revision, strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ITunesAlbumArtistReview().Provider != "MusicBrainz" || !reflect.DeepEqual(j.ITunesAlbumArtistReview().Values, []string{"First", "Second"}) {
		t.Fatal("MusicBrainz order not applied")
	}
	j = identityApprove(t, s, j, false)
	if j.FieldSources["ALBUMARTIST"] != "MusicBrainz" || j.AcceptedAlbumArtist == nil || j.AcceptedITunesEdition.AlbumArtistReview == nil {
		t.Fatal("resolution lost competing evidence")
	}
}

func TestITunesAlbumArtistPreservesLifecycle(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveITunesAlbumArtist(t, s, itunesAlbumArtistFixture(t, s, false))
	choice := *j.ITunesAlbumArtistReview()
	before := recoveryBody(t, s, j.ID)
	token := j.RecordingSearch.ResultToken() + ":" + j.RecordingObservation().Result.ID
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, token, form(j)); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("reselection lost review")
	}
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic output")}}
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
	if !reflect.DeepEqual(&choice, j.ITunesAlbumArtistReview()) {
		t.Fatal("link cancellation lost review")
	}
	if _, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.RecordingSearch.Selected.ITunesAlbumArtistReview.Unknown','retain') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before = recoveryBody(t, s, j.ID)
	if _, err = s.Get(j.ID); err == nil {
		t.Fatal("unsupported review accepted")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("restart rewrote unsupported review")
	}
}

func TestITunesAlbumArtistClassicalProtection(t *testing.T) {
	for _, mode := range []string{"mapping", "classification", "alias"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveITunesAlbumArtist(t, s, itunesAlbumArtistFixture(t, s, false))
			switch mode {
			case "mapping":
				j.DraftClassical = &ClassicalMapping{}
			case "classification":
				j.DraftClassification = &ClassificationDraft{}
			case "alias":
				j.Proposed.Tags["albumartist"] = []string{"unreviewed alias"}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			before := recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil {
				t.Fatal("protected review approved")
			}
			if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err == nil {
				t.Fatal("protected initial review accepted")
			}
			if recoveryBody(t, s, j.ID) != before {
				t.Fatal("refusal changed evidence")
			}
		})
	}
}

func TestITunesAlbumArtistConversion(t *testing.T) {
	for _, priority := range []string{"iTunes", "MusicBrainz"} {
		t.Run(priority, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := eligibleEditionReviewVariant(t, s, "artist-chinese")
			j = chooseAlbumArtists(t, s, j)
			if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Booklet identifies the Traditional Chinese name", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			conversion := *j.FirstChineseAlbumArtist
			if priority == "MusicBrainz" {
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			_, token, err := s.ITunesEditionReview(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The digital inventory matches each track.", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			_, token, _, order, err := s.ITunesAlbumArtistPage(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			before := recoveryBody(t, s, j.ID)
			err = s.ReviewITunesAlbumArtist(j.ID, j.Revision, token, strings.Join(order, "|"), "Original album credit in booklet", "Complete release language inventory", "Independent non-classical catalogue evidence", true, true, true)
			if priority == "iTunes" {
				if err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("iTunes discarded conflicting conversion")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.ITunesAlbumArtistReview().Provider != "manual" || !reflect.DeepEqual(j.FirstChineseAlbumArtist, &conversion) {
				t.Fatal("resolution lost conversion")
			}
			j = identityApprove(t, s, j, false)
			if !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"繁体艺人", "Second"}) || j.FieldSources["ALBUMARTIST"] != "manual" || j.AcceptedChineseAlbumArtist == nil || j.AcceptedAlbumArtist == nil || j.AcceptedITunesEdition.AlbumArtistReview == nil {
				t.Fatal("conversion approval lost independent evidence")
			}
		})
	}
}

func TestITunesAlbumArtistGroupConflict(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := eligibleEditionReviewVariant(t, s, "artist-credit")
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "Album/peer.flac", mbReleaseID, 2))
			b.Proposed.Tags["ALBUM"] = []string{a.Shown("ALBUM")}
			b.Proposed.Tags["ALBUMARTIST"] = []string{"Different album artist"}
			if err := s.save(&b); err != nil {
				t.Fatal(err)
			}
			_, token, err := s.ITunesEditionReview(a.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.SetITunesEditionDraft(a.ID, a.Revision, token, "Independent label inventory", "The digital inventory matches each track.", true); err != nil {
				t.Fatal(err)
			}
			a = jobAt(t, s, a.Source)
			a = saveITunesAlbumArtist(t, s, a)
			if initial {
				a = prepareInitial(t, s, a, initialInput(a))
				b = prepareInitial(t, s, b, initialInput(b))
				if _, err := s.PreviewInitial(revisions(a, b)); err == nil || !strings.Contains(err.Error(), "ALBUMARTIST") {
					t.Fatal("conflicting initial album artists did not trigger the group guard", err)
				}
			} else {
				b = identityApprove(t, s, b, false)
				if err := s.Approve(a.ID, a.Revision, shownMetadata(a), "Separate identity review", false, false, false, true, a.Profile); err == nil || !strings.Contains(err.Error(), "ALBUMARTIST") {
					t.Fatal("conflicting album artists did not trigger the group guard", err)
				}
			}
		})
	}
}

func TestITunesAlbumArtistAcceptedHistoryLink(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, saveITunesAlbumArtist(t, s, itunesAlbumArtistFixture(t, s, false)), false)
	accepted := *old.AcceptedITunesEdition
	old.State, old.PublishedStem = "published", "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "replacement.flac", mbReleaseID, 1))
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if len(linked.HistoricalITunesEditions) != 1 || !reflect.DeepEqual(linked.HistoricalITunesEditions[0], accepted) || !reflect.DeepEqual(replaced.AcceptedITunesEdition, &accepted) {
		t.Fatal("link lost previously accepted evidence")
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if !reflect.DeepEqual(old.AcceptedITunesEdition, &accepted) {
		t.Fatal("cancellation changed previously accepted evidence")
	}
}

func TestITunesAlbumArtistManualApprovalProvenance(t *testing.T) {
	for _, source := range []string{"imported", "MusicBrainz"} {
		t.Run(source, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveITunesAlbumArtist(t, s, itunesAlbumArtistFixture(t, s, true))
			var value []string
			if source == "imported" {
				value = append([]string(nil), j.Proposed.Tags["ALBUMARTIST"]...)
			} else {
				value = append([]string(nil), j.RecordingAlbumArtistChoice().Values...)
			}
			if len(value) == 0 || reflect.DeepEqual(value, j.ITunesAlbumArtistReview().Values) {
				t.Fatal("fixture does not exercise a changed proposed credit", source, value)
			}
			if _, ok := j.Draft["ALBUMARTIST"]; ok {
				t.Fatal("fixture already saved a manual album artist draft")
			}
			m := shownMetadata(j)
			m.Tags["ALBUMARTIST"] = value
			if err := s.Approve(j.ID, j.Revision, m, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.FieldSources["ALBUMARTIST"] != "manual" || !reflect.DeepEqual(got.Approved.Tags["ALBUMARTIST"], value) {
				t.Fatalf("manual credit provenance = %q, tags = %#v", got.FieldSources["ALBUMARTIST"], got.Approved.Tags["ALBUMARTIST"])
			}
		})
	}
}
