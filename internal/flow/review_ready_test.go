package flow

import (
	"testing"
	"time"
)

// Approve and open next stays in the group of the song that it approved.
func TestNextSongOfTheSameGroup(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	plain := &AutoMatchSong{ID: "plain", Rules: songRules, Fields: []AutoMatchField{{Name: "Title", File: "合成曲", Match: "合成曲", State: matchFieldSame}}}
	for _, name := range []string{"value-1", "ready-2", "value-3", "ready-4", "none-5", "value-6"} {
		j := autoQueueJob(t, s, name+".flac")
		if name[:5] == "value" {
			j.Proposed.Tags["DISCNUMBER"] = nil
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
		}
		if name[:4] == "none" {
			saveMatch(t, s, j, "exhausted", false, AutoMatchResult{})
		} else {
			saveMatch(t, s, j, "matched", false, AutoMatchResult{SourceHash: j.SourceHash, Song: plain})
		}
	}
	for id, want := range map[int64]string{1: ReasonValue, 2: ReasonReady, 5: ReasonManual, 99: ""} {
		if reason, err := s.ReviewReason(id); err != nil || reason != want {
			t.Errorf("song %d is in the group %q, %v", id, reason, err)
		}
	}
	for _, c := range []struct {
		id     int64
		reason string
		skip   bool
		want   int64
		group  string
	}{
		{6, ReasonValue, false, 3, ReasonValue}, {3, ReasonValue, false, 1, ReasonValue},
		{1, ReasonValue, false, 6, ReasonValue},  // the group starts again
		{5, ReasonManual, false, 6, ReasonValue}, // the group is empty: the newest song
		{5, "", false, 6, ReasonValue}, {5, "other", false, 6, ReasonValue},
		{4, ReasonReady, true, 2, ReasonReady},
		{2, ReasonReady, true, 6, ReasonValue}, // the next group
		{1, ReasonValue, true, 5, ReasonManual}, {5, ReasonManual, true, 4, ReasonReady},
	} {
		if next, group, err := s.NextInGroup(t.Context(), c.id, c.reason, c.skip); err != nil || next != c.want || group != c.group {
			t.Errorf("after song %d in %q, skip %t: song %d in %q, %v, want %d in %q", c.id, c.reason, c.skip, next, group, err, c.want, c.group)
		}
	}
}

// A song is ready only when its page has no open point.
func TestOpenPointsOfASavedReview(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	for name, edit := range map[string]func(*Job){
		"cleared step":         func(j *Job) { j.ReviewSteps.ChooseITunes = true },
		"two identifiers":      func(j *Job) { j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{"a", "b"} },
		"future date":          func(j *Job) { j.Proposed.Tags["DATE"] = []string{"2999-01-01"} },
		"instrumental draft":   func(j *Job) { j.DraftInstrumental = &InstrumentalDecision{} },
		"edition reuse":        func(j *Job) { j.DraftEditionReuse = []byte("{}") },
		"genre without source": func(j *Job) { j.DraftRecordingGenre = &RecordingGenreDecision{} },
		"unfinished cover":     func(j *Job) { j.DraftCoverArt = &SelectedCoverArt{Source: j.Source, SourceHash: j.SourceHash} },
		"another recording":    func(j *Job) { m := metadata(); j.Approved, j.NewIdentity = &m, j.SourceHash },
	} {
		j := Job{Source: "a.flac", SourceHash: "h", State: "review", Proposed: metadata()}
		if j.NeedsCheck(now) || len(j.MissingValues()) > 0 {
			t.Fatal("the plain song has an open point")
		}
		edit(&j)
		if !j.NeedsCheck(now) {
			t.Errorf("%s: no open point", name)
		}
	}
	j := Job{Source: "Song.flac", SourceHash: "h", State: "review", Proposed: metadata()}
	j.Proposed.Tags["TITLE"] = nil
	if missing := j.MissingValues(); len(missing) > 0 {
		t.Error("Review takes the title from the file name, but these values are missing:", missing)
	}
	if j.Draft = map[string]string{"TITLE": " "}; len(j.MissingValues()) != 1 {
		t.Error("a cleared title is not missing")
	}
}
