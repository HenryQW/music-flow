package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func firstArtistReview(t *testing.T, s *Store) Job {
	t.Helper()
	j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
	j.TrackCreditObservation().Credit.Entries[0].Name = "繁體藝人"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j = reviewedTrackArtists(t, s, j)
	if err := j.firstChineseArtistEligible(s.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	return j
}

func savedFirstArtist(t *testing.T, s *Store) Job {
	t.Helper()
	j := firstArtistReview(t, s)
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic booklet identifies this artist name as Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, false); err == nil {
		t.Fatal("saved without conversion consent")
	}
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestFirstChineseArtistBothApprovals(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := savedFirstArtist(t, s)
			original := *j.DraftArtistResolution
			chosen := *j.TrackArtistChoice()
			preview := j.FirstChineseArtist.Preview
			if j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.State != "review" || j.Shown("ARTIST") != "繁体艺人\nSecond exact" {
				t.Fatal("conversion granted authority or lost ordered proposal", j.Shown("ARTIST"))
			}
			changed := shownMetadata(j)
			changed.Tags["ARTIST"] = []string{"Other", "Second exact"}
			if err := s.Approve(j.ID, j.Revision, changed, "Identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("changed conversion approved")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, false, j.Profile); err == nil {
				t.Fatal("import consent bypassed")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err == nil {
				t.Fatal("identity evidence bypassed")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				number, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				p, err := s.initialPreview()
				if err != nil || !strings.Contains(p.Members[0].Evidence(), "unapproved Chinese artist conversion") {
					t.Fatal("initial preview lost conversion evidence", err)
				}
				if err = s.ApplyInitial(number, false); err == nil {
					t.Fatal("initial processing consent bypassed")
				}
				if err = s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if j.FieldSources["ARTIST"] != "manual" || !reflect.DeepEqual(j.ArtistResolution, &original) || !slices.Equal(j.Approved.Tags["ARTIST"], []string{"繁体艺人", "Second exact"}) {
				t.Fatal("lost original resolution or ordered output", j.ArtistResolution, j.Approved.Tags["ARTIST"])
			}
			if len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].Preview, preview) || j.TrackCorrections["ARTIST"].ArtistConversion == nil || j.AcceptedRecordingIdentity == nil {
				t.Fatal("lost history or separately approved identity")
			}
			found := false
			for _, outcome := range j.ArtistResolution.Outcomes {
				if outcome.Source == "MusicBrainz" {
					found = reflect.DeepEqual(outcome.MusicBrainz, &chosen) && outcome.Observation != nil && outcome.Observation.Credit.Entries[0].Joinphrase == " feat. "
				}
			}
			if !found {
				t.Fatal("lost complete original credit")
			}
		})
	}
}

func TestFirstChineseArtistStaleSafety(t *testing.T) {
	for _, mutation := range []string{"identity", "choice", "priority", "alias", "classical", "source"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedFirstArtist(t, s)
			switch mutation {
			case "identity":
				j.RecordingIdentityDraft().RecordingAt = time.Time{}
			case "choice":
				j.TrackArtistChoice().RepresentationAt = time.Time{}
			case "priority":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "alias":
				j.Proposed.Tags["artist"] = []string{"alias"}
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
			case "source":
				j.SourceHash = "changed"
			}
			if mutation != "priority" {
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("stale conversion approved")
			}
		})
	}
}

func TestFirstChineseArtistEvidenceAndDiscard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstArtistReview(t, s)
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic evidence", false); err == nil {
		t.Fatal("language consent bypassed")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseArtistPreview != nil || j.Approved != nil {
		t.Fatal("failed request changed authority")
	}
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, strings.Repeat("x", 2001), true); err == nil {
		t.Fatal("oversized evidence accepted")
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision-1, true); err == nil {
		t.Fatal("stale preview saved")
	}
	if err := s.SaveFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DiscardFirstChineseArtist(j.ID, j.Revision, false); err == nil {
		t.Fatal("discard without consent")
	}
	if err := s.DiscardFirstChineseArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Shown("ARTIST") != "繁體藝人\nSecond exact" || len(j.ChineseArtistHistory) != 0 {
		t.Fatal("discard lost original")
	}
}

func TestFirstChineseArtistLinkCancelRestoresDecision(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedFirstArtist(t, s)
	_, target := linkPair(t, s)
	before := j.FirstChineseArtist
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.FirstChineseArtist != nil {
		t.Fatal("unapproved conversion applied to linked output")
	}
	if err := s.PreviewFirstChineseArtist(context.Background(), linked.ID, linked.Revision, 0, "Synthetic language", true); err == nil {
		t.Fatal("linked track accepted first conversion")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(restored.FirstChineseArtist, before) || restored.Shown("ARTIST") != "繁体艺人\nSecond exact" {
		t.Fatal("link cancellation lost conversion", restored.FirstChineseArtist)
	}
	_ = identityApprove(t, s, restored, false)
}

func TestFirstChineseArtistOverlappingRequests(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstArtistReview(t, s)
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() {
		result <- s.PreviewFirstChineseArtist(ctx, j.ID, j.Revision, 0, "First Chinese evidence", true)
	}()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("first request did not reserve")
	}
	reserved := jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "", false); err == nil {
		t.Fatal("invalid newer request succeeded")
	}
	if err := s.saveFirstChineseArtistPreview(reserved, reserved.Revision, ChineseArtistPreview{}, nil); err == nil {
		t.Fatal("late result saved")
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded request succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first request did not finish")
	}
	got := jobAt(t, s, j.Source)
	if got.FirstChineseArtistPreview != nil || got.FirstChineseArtistRequest != nil || !reflect.DeepEqual(got.DraftArtistResolution, j.DraftArtistResolution) {
		t.Fatal("late result changed artist decision")
	}
}

func TestFirstChineseArtistCapacityAndConflicts(t *testing.T) {
	for _, test := range []string{"credit size", "history", "duplicate conversion", "classical mapping"} {
		t.Run(test, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			if test == "duplicate conversion" {
				j = observeTrackCredit(t, s, recordingRelationshipReview(t, s))
				j.TrackCreditObservation().Credit.Entries[0].Name = "繁體藝人"
				j.TrackCreditObservation().Credit.Entries[1].Name = "繁体艺人"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = reviewedTrackArtists(t, s, jobAt(t, s, j.Source))
			} else {
				j = firstArtistReview(t, s)
			}
			switch test {
			case "credit size":
				j.Warning = strings.Repeat("x", MaxInitialRecordBytes)
			case "history":
				j.ChineseArtistHistory = make([]ChineseArtistDecision, maxChineseTitleHistory)
			case "classical mapping":
				j.DraftClassical = &ClassicalMapping{}
			}
			if test != "duplicate conversion" {
				if test == "credit size" {
					saveLegacyOversizedRecording(t, s, &j)
				} else if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.PreviewFirstChineseArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese booklet", true); err == nil {
				t.Fatal("conflicting or oversized request succeeded")
			}
			got := jobAt(t, s, j.Source)
			if got.FirstChineseArtistPreview != nil || got.FirstChineseArtist != nil {
				t.Fatal("failed request left conversion")
			}
		})
	}
}

func TestFirstChineseArtistLaterCorrectionKeepsHistory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedFirstArtist(t, s)
	j = identityApprove(t, s, j, false)
	_, target := linkPair(t, s)
	j.State = "published"
	j.Owned = target.Owned
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	history := slices.Clone(j.ChineseArtistHistory)
	resolution := *j.ArtistResolution
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"ARTIST": {"Later independent artist"}}, "Original credit checked later", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.ChineseArtistHistory, history) || !reflect.DeepEqual(j.ArtistResolution, &resolution) {
		t.Fatal("later correction erased conversion or original resolution")
	}
}

func TestFirstChineseArtistSourceBytesChanged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedFirstArtist(t, s)
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("changed source bytes approved")
	}
	got := jobAt(t, s, j.Source)
	if got.Approved != nil || got.State != "review" {
		t.Fatal("changed source granted approval")
	}
}

func TestFirstChineseArtistAcceptedClassicalMappingBlocksApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	classical := composerFixture(t, s)
	acceptMappingAuthority(t, s, classical)
	j := savedFirstArtist(t, s)
	j.Release = classical.Release
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("accepted Classical mapping did not block conversion")
	}
	got := jobAt(t, s, j.Source)
	if got.Approved != nil || got.FirstChineseArtist == nil {
		t.Fatal("conflict changed the saved conversion")
	}
}
