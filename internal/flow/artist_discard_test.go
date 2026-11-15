package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDiscardITunesArtistPreservesReview(t *testing.T) {
	for _, tc := range []struct {
		name, artist, manual, edit, want string
		different                        bool
	}{
		{"fallback retains saved proposal", "Provider", "", "", "Provider", false},
		{"equal fallback", "Imported artist", "", "", "Imported artist", false},
		{"equal manual provider", "Provider", "Provider", "", "Provider", false},
		{"equal manual imported", "Provider", "Imported artist", "", "Imported artist", false},
		{"edit to imported", "Provider", "", "Imported artist", "Imported artist", false},
		{"different identity", "Provider", "", "", "Imported artist", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := artistCandidate(t, s, tc.artist)
			if tc.different {
				m := metadata()
				j.Approved, j.ApprovedSourceHash, j.NewIdentity = &m, "earlier source", j.SourceHash
				j.ITunesArtist = &ITunesArtistChoice{Note: "Earlier approved artist evidence"}
				j.FieldSources = map[string]string{"ARTIST": "manual"}
			}
			j.Draft = map[string]string{"ALBUM": "Manual album"}
			if tc.manual != "" {
				j.Draft["ARTIST"] = tc.manual
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = reviewPriorityITunes(t, s, j)
			if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Private original artist evidence", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			draft := form(j)
			draft[NoteField] = "Edited identity evidence"
			if tc.edit != "" {
				draft["ARTIST"] = tc.edit
			}
			history, _ := s.History(j.ID)
			if err := s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, draft, true); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if got.Shown("ARTIST") != tc.want {
				t.Fatal("wrong artist after discard", got.Shown("ARTIST"))
			}
			// Compare every other decision, including approved evidence in a new identity review.
			j.Revision++
			j.Message, j.DraftNote, j.DraftITunesArtist = got.Message, draft[NoteField], nil
			if tc.edit != "" {
				j.Draft["ARTIST"] = tc.edit
			}
			if !reflect.DeepEqual(got, j) {
				t.Fatal("discard changed another decision or made fallback text manual")
			}
			after, _ := s.History(j.ID)
			if len(after) != len(history)+1 || !strings.Contains(after[len(after)-1].Message, "discarded") || strings.Contains(after[len(after)-1].Message, "Private") {
				t.Fatal("missing generic atomic History")
			}
			if hash, _ := fileHash(src); hash != j.SourceHash {
				t.Fatal("discard changed source bytes")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("discard queued work", err)
			}
		})
	}
}

func TestDiscardITunesArtistRefusalsAndRollback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, src := artistCandidate(t, s, "Provider")
	if err := s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "no unapproved") {
		t.Fatal("absent choice not refused", err)
	}
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Original artist", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	history, _ := s.History(j.ID)
	unchanged := func() {
		t.Helper()
		after, _ := s.History(j.ID)
		if got := mustJob(t, s); !reflect.DeepEqual(got, j) || !reflect.DeepEqual(history, after) {
			t.Fatal("refusal changed review or History")
		}
	}
	for _, tc := range []struct {
		rev     int
		hash    string
		consent bool
		draft   map[string]string
	}{
		{j.Revision, j.SourceHash, false, form(j)},
		{j.Revision - 1, j.SourceHash, true, form(j)},
		{j.Revision, "stale", true, form(j)},
		{j.Revision, j.SourceHash, true, map[string]string{"ARTIST": "Bad\x00text"}},
	} {
		if err := s.DiscardITunesArtist(j.ID, tc.rev, tc.hash, tc.draft, tc.consent); err == nil {
			t.Fatal("invalid discard accepted")
		}
		unchanged()
	}
	for _, table := range []string{"jobs", "history"} {
		op := map[string]string{"jobs": "UPDATE", "history": "INSERT"}[table]
		if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_discard BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic discard failure'); END", op, table)); err != nil {
			t.Fatal(err)
		}
		if err := s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, map[string]string{"ALBUM": "Unsaved edit"}, true); err == nil {
			t.Fatal("write failure accepted")
		}
		unchanged()
		if _, err := s.db.Exec("DROP TRIGGER refuse_discard"); err != nil {
			t.Fatal(err)
		}
	}
	j.DraftITunesArtist.Selection.SourceHash = "older source"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	history, _ = s.History(j.ID)
	if err := s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "another source") {
		t.Fatal("stale decision source accepted", err)
	}
	unchanged()
	if err := os.WriteFile(src, []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatal("unscanned change accepted", err)
	}
	unchanged()
}

func TestDiscardITunesArtistMappingConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	acceptMappingAuthority(t, s, j)
	e := j.DraftTitle.Evidence
	j.Selected = &Selection{Candidate: Candidate{Store: "JP", CollectionID: 20, TrackID: 30, Artist: principalCredits()[0].Name, Disc: e.Disc, Discs: e.Media, Track: e.Track, Tracks: e.Tracks, Millis: int64(j.Duration * 1000)}, SourceHash: j.SourceHash, At: j.DraftTitle.At, UniqueTrack: true}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Separate provider credit", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p, err := s.ClassicalMappingPreview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, p.Hash, principalCredits(), true, true); err == nil || !strings.Contains(err.Error(), "provider artist choice") {
		t.Fatal("missing provider conflict", err)
	}
	if err = s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j = saveMapping(t, s, j)
	if j.DraftClassical == nil || j.DraftTitle == nil || j.Selected == nil {
		t.Fatal("discard did not permit separate mapping or lost identity/selection")
	}
	// A separate manual decision remains a conflict, even with equal text.
	j.DraftITunesArtist = &ITunesArtistChoice{Selection: *j.Selected}
	j.Draft = map[string]string{"ARTIST": j.Shown("ARTIST")}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err = s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err = s.SaveClassicalMapping(j.ID, j.Revision, j.SourceHash, p.Hash, principalCredits(), true, true); err == nil || !strings.Contains(err.Error(), "manual draft") {
		t.Fatal("discard removed another conflict", err)
	}
}

func TestDiscardITunesArtistInitialAndLinkBoundaries(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := artistCandidate(t, s, "Provider")
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Original artist", true); err != nil {
		t.Fatal(err)
	}
	j = prepareInitial(t, s, mustJob(t, s), initialInput(mustJob(t, s)))
	preview, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	if mustJob(t, s).InitialReview != nil || s.ApplyInitial(preview, true) == nil {
		t.Fatal("old initial selection remained actionable")
	}
	page, err := s.Initial()
	if err != nil || page.Preview == nil || page.Preview.Number != preview || page.Problem == "" {
		t.Fatal("stale selection not retained with a refusal", err)
	}
	j, old := linkPair(t, s)
	if err = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(blocked, err)
	}
	if err = s.DiscardITunesArtist(linked.ID, linked.Revision, linked.SourceHash, nil, true); err == nil {
		t.Fatal("linked approved artist discarded")
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal("failed discard closed exact cancellation", err)
	}
	j = jobAt(t, s, j.Source)
	if j.DraftITunesArtist == nil {
		t.Fatal("exact cancellation lost prior artist review")
	}
	if err = s.DiscardITunesArtist(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(filepath.Join(s.OutputPath, "library/earlier.m4a")); err != nil || string(content) != "retained output" {
		t.Fatal("discard changed retained output", err)
	}
}
