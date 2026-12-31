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

// Each pair stands for both directions: the file can have either title, and the
// recording the other one. "warns" is what a person must see at the title.
func TestMatchTitleParts(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		warns bool
	}{
		// Another part or number, or one that only one title names.
		{"Song Part 2", "Song", true},
		{"Song (Part 2)", "Song", true},
		{"Song [Part 2]", "Song", true},
		{"Song (Pt. II)", "Song", true},
		{"Song (No. 2)", "Song", true},
		{"Song (II)", "Song", true},
		{"Song (I)", "Song", true},
		{"Song (2)", "Song", true},
		{"Song (Side B)", "Song", true},
		{"Song - Part 2", "Song", true},
		{"Song: II", "Song", true},
		{"Song (Part 2: The Return)", "Song", true},
		{"Song (Part 2 - The Return)", "Song", true},
		{"Song (Parts 1 & 2)", "Song", true},
		{"Song (Part 2) (Live)", "Song (Live)", true},
		{"Song (Part 2) [2009 Remaster]", "Song", true},
		{"Song (Part 2) feat. Alpha", "Song", true},
		{"Song (Part 2)", "Song (Part 3)", true},
		{"Song (Part 2)", "Song Part III", true},
		{"Song, Part 2", "Song, Vol. 2", true},
		{"Song, Part II", "Song, Vol. 2", true},
		{"Song, Part Two", "Song, Volume II", true},
		{"Song (Side B)", "Song (Part 2)", true},
		{"Study Op. 9", "Study No. 9", true},
		{"Song, Part 2 (Live)", "Song, Part II (Remix)", true},
		{"Song, Part 2 - Live", "Song, Part II - Remix", true},
		{"99 Songs - Live", "99 Songs - Reprise - Live", true},
		{"Song 2 - Live", "Song 2 - Finale - Live", true},
		{"Song (Part 2)", "Song - Finale - Live", true},
		{"Song 2 (Live 2001)", "Song 2 (Live 2002)", true},
		{"合成曲（下）", "合成曲", true},
		{"合成曲（上）", "合成曲（下）", true},
		{"合成曲（二）", "合成曲", true},
		{"合成曲（其二）", "合成曲", true},
		{"合成曲（下集）", "合成曲", true},
		{"合成曲（下）", "合成曲（现场版）", true},
		{"合成曲（第二部）", "合成曲", true},
		{"合成曲二", "合成曲三", true},
		{"Song, Pts. 1-5", "Song", true},
		{"Song (Pts. 1 & 2)", "Song", true},
		{"Study (No. 2 in C)", "Study", true},
		{"Study (Op. 9 No. 2)", "Study", true},
		{"合成曲（第二部分）", "合成曲", true},
		{"合成曲（第二乐章）", "合成曲", true},
		{"合成曲（下半部）", "合成曲（上半部）", true},
		{"合成曲 第二部", "合成曲 第二集", true},
		{"Part 2", "Part 3", true},
		{"1999 (2)", "1999", true},
		{"Only I", "Only One", true}, // the word is part of the name
		// The same part, in another spelling.
		{"Song, Pts. 1-5", "Song (Parts I-V)", false},
		{"Song (Parts I, II)", "Song (Parts 1 & 2)", false},
		{"Part II", "Part 2", false},
		{"Chapter 1", "Chapter One", false},
		{"第一章", "第1章", false},
		{"合成曲（第二部分）", "合成曲 第2部分", false},
		{"Song, Part II", "Song, Part 2", false},
		{"Song, Part Two", "Song (Pt. 2)", false},
		{"Song (Part 2)", "Song Part 2", false},
		{"Song (Part 2)", "Song II", false},
		{"Song: Part 2", "Song - Pt. II", false},
		{"Song Vol. 1", "Song Volume 1", false},
		{"Song, Volume One", "Song Vol. I", false},
		{"Study No. 2 in C", "Study Nr 2 in C", true}, // an unknown word stays a difference
		{"Study, No. 2", "Study Number 2", false},
		{"Study Op. 9 No. 2", "Study, Opus 9, No. 2", false},
		{"Song (Part 2)", "Song - Part 2 - Remastered 2011", false},
		{"Song - Part 2 - Live", "Song, Part II (Live 2001)", false},
		{"Song, Part II (Live)", "Song, Part 2", false},
		{"Song, Part II (Live)", "Song, Part 2 - Live", false},
		{"Song, Part II (伴奏)", "Song, Part 2 (Instrumental)", false},
		{"Song Ⅱ", "Song 2", false},
		{"Song 2", "Song Two", false},
		{"Song 2 (Live)", "Song Two - Live", false},
		{"Song Two", "Song Three", true},
		{"Song Two", "Song II", true}, // too many, but "Only One" is not "Only I"
		{"合成曲一九九二", "合成曲1992", false},
		{"合成曲 二〇〇三年", "合成曲 2003年", false},
		{"合成曲一九九二", "合成曲1993", true},
		{"七年", "7年", false},
		{"合成曲（下）", "合成曲 下集", false},
		{"合成曲（二）", "合成曲2", false},
		{"合成曲 第二號", "合成曲 第2号", false},
		{"合成曲二", "合成曲 2", false},
		// A bracket that names a version, a singer, a year or a source.
		{"Song (Live)", "Song", false},
		{"Song (Live 2001)", "Song (Live)", false},
		{"Song (2009 Remaster)", "Song", false},
		{"Song (DJ Mix 2)", "Song", false},
		{"Song (1999)", "Song", false},
		{"Song (1998-1999)", "Song", false},
		{"Song [1970/71]", "Song", false},
		{"Song (1999.12.31)", "Song", false},
		{"Study (Op. 66)", "Study", false},
		{"Song (Number One Remix)", "Song", false},
		{"Song (Episode 5 Soundtrack)", "Song", false},
		{"Song (Side B Version)", "Song", false},
		{"Song (feat. Crew 7)", "Song", false},
		{"Song (From \"Film Part 2\")", "Song", false},
		{"Song (Version 1)", "Song (Version 2)", true},
		{"合成曲（現場版）", "合成曲", false},
		{"合成曲（電影主題曲）", "合成曲", false},
		{"天下", "天", true},
	} {
		for _, pair := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			m, err := newMatchText(t.Context(), pair[:]...)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.title(pair[0], pair[1]); got == matchFieldUnknown || (got == matchFieldDiffers) != tc.warns {
				t.Errorf("file %q, match %q: %s, want a warning: %v", pair[0], pair[1], got, tc.warns)
			}
		}
	}
}
