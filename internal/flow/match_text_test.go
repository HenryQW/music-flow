package flow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"
)

// Text that the page shows as the same stays another text for the matcher: no
// more candidate, no more match.
func TestDisplayComparisonMakesNoMatch(t *testing.T) {
	for _, tc := range []struct{ name, title, artist, answerTitle, answerArtist string }{
		{"apostrophe", "Don't Stop", "Alpha", "Don’t Stop", "Alpha"},
		{"wide letters", "Ｓｏｎｇ", "Alpha", "Song", "Alpha"},
		{"accent", "Café", "Alpha", "Cafe", "Alpha"},
		{"guest", "Song feat. Beta", "Alpha", "Song", "Alpha & Beta"},
		{"list of singers", "Song", "甲一和乙二", "Song", "甲一、乙二"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			serveSongs(s, syntheticSong{tc.answerTitle, tc.answerArtist, 100000})
			j := Job{Duration: 100, Proposed: Metadata{Tags: map[string][]string{"TITLE": {tc.title}, "ARTIST": {tc.artist}, "ALBUM": {"合成专辑"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"3"}}}}
			got, err := s.searchAutoMatch(t.Context(), j)
			if err != nil || got.Status != "exhausted" || len(got.Candidates) != 0 || got.Song != nil {
				t.Fatalf("%+v %v", got, err)
			}
			raw, _ := json.Marshal([]map[string]string{{"name": tc.answerArtist}})
			song, err := compareSong(t.Context(), j, mbRecording, songAnswer(t, fmt.Sprintf(`{"title":%q,"artist-credit":%s}`, tc.answerTitle, raw)), nil)
			if err != nil || len(song.Warnings()) != 0 {
				t.Fatalf("the page warns: %+v %v", song, err)
			}
		})
	}
}

// The rules of the automatic approval read no result of the comparison.
func TestDisplayComparisonApprovesNothing(t *testing.T) {
	var results []map[string]string
	for _, state := range []string{"", matchFieldSame, matchFieldDiffers} {
		f := newDryRunFixture(t)
		j := mustJob(t, f.s)
		if state != "" {
			body, _ := json.Marshal(AutoMatchResult{Status: "matched", Song: &AutoMatchSong{ID: mbRecording, Rules: songRules, Fields: []AutoMatchField{{Name: "Title", State: state}, {Name: "Artist", State: state}}}})
			witness, err := f.s.automationFileWitness(j.Source)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.s.db.Exec("INSERT INTO auto_match_results VALUES(?,?,'matched',?,1,0,0,?)", j.ID, autoMatchToken(j), body, witness); err != nil {
				t.Fatal(err)
			}
		}
		startDryRun(t, f.s)
		results = append(results, failedRules(evaluate(t, f.s, 1).Runs[0]))
		// The quiet period is over: the outcome is the same with each comparison.
		if _, err := f.s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
			t.Fatal(err)
		}
		run := evaluate(t, f.s, 1).Runs[0]
		results = append(results, map[string]string{"outcome": run.Outcome})
	}
	for i := 2; i < len(results); i++ {
		if !reflect.DeepEqual(results[i], results[i%2]) {
			t.Fatalf("the comparison changes the approval: %v", results)
		}
	}
}

// Candidates with the same title need their difference in words.
func TestAutoMatchChoicesNameTheKindAndTheSingers(t *testing.T) {
	song := func(n int, title, artist, remark string) RecordingSearchResult {
		r := choiceRecording(n, title, remark, int64(200+n))
		r.Artist = artist
		return r
	}
	s, j := choiceStore(t, map[string][]string{"TITLE": {"合成曲"}, "ARTIST": {"甲一", "乙二"}}, AutoMatchSearch{Provider: "MusicBrainz", Recordings: []RecordingSearchResult{
		song(1, "合成曲", "甲一、乙二", ""), song(2, "合成曲 (伴奏)", "甲一和乙二", ""), song(3, "合成曲", "甲一", ""), song(4, "合成曲", "乙二 甲一", "live, 2001"), song(5, "合成曲 feat. 丙三", "甲一 & 乙二", "")}})
	var got []string
	for _, c := range choices(t, s, j) {
		got = append(got, c.Kind+"|"+c.Singers)
	}
	want := []string{"|", "The file does not say: instrumental|", "|Only in the file: 乙二", "The file does not say: live|", "|Not in the file: 丙三"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
