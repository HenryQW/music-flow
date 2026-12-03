package flow

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProviderLyricPriorityApproval(t *testing.T) {
	for _, tc := range []struct {
		name, qqExt, lrExt              string
		qqFirst, initial, selectLRFirst bool
		want                            string
	}{
		{"timed LRCLIB beats plain QQ", ".txt", ".lrc", true, false, false, "LRCLIB"},
		{"timed QQ beats plain LRCLIB", ".lrc", ".txt", false, true, true, "QQ Music"},
		{"same type QQ first", ".lrc", ".lrc", true, false, true, "QQ Music"},
		{"same type LRCLIB first", ".txt", ".txt", false, true, false, "LRCLIB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			j.Duration = 15.4
			j.Proposed.Lyrics = ""
			delete(j.Proposed.Tags, "LYRICS")
			j.Proposed.Tags["TITLE"] = []string{"Lanterns on Still Water"}
			j.Proposed.Tags["ARTIST"] = []string{"Fixture Ensemble"}
			j.Proposed.Tags["ALBUM"] = []string{"Offline Samples"}
			j.LRCLIBSearch = &LRCLIBSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", Title: j.Proposed.Value("TITLE"), Artist: j.Proposed.Value("ARTIST"), Results: []LRCLIBResult{lanternResult}, ResultTitle: j.Proposed.Value("TITLE"), ResultArtist: j.Proposed.Value("ARTIST"), ResultAt: time.Now().UTC(), ResultRevision: j.Revision}
			j.QQMusicSearch = &QQMusicSearch{Source: j.Source, SourceHash: j.SourceHash, Status: "results", ResultAt: time.Now().UTC(), ResultRevision: j.Revision, Results: []QQMusicResult{{ID: 42, MID: "sample", Title: "Sample", Artist: "Fixture Ensemble"}}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			order := s.Settings().Priority
			if tc.qqFirst != (slices.Index(order, "QQ Music") < slices.Index(order, "LRCLIB")) {
				a, b := slices.Index(order, "QQ Music"), slices.Index(order, "LRCLIB")
				order[a], order[b] = order[b], order[a]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			j = mustJob(t, s)
			s.LRCLIB.client = lrclibFixtureClient(lrclibFixtures)
			s.LRCLIB.interval = 0
			if _, err := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, 4101, "Synthetic rights", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			chooseLR := func() {
				t.Helper()
				if err := s.ChooseLRCLIBLyrics(j.ID, j.Revision, j.SourceHash, tc.lrExt, "Same recording", true, true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			chooseQQ := func() {
				t.Helper()
				lyric := "QQ synthetic lyrics"
				if tc.qqExt == ".lrc" {
					lyric = "[00:01.00] QQ synthetic lyrics"
				}
				if _, err := s.SelectQQMusic(j.ID, j.Revision, j.SourceHash, form(j), 42, "Same recording", "", "", tc.qqExt, lyric, "Same performance", "Licensed for retention and embedding"); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			if tc.selectLRFirst {
				chooseLR()
				chooseQQ()
			} else {
				chooseQQ()
				chooseLR()
			}
			if tc.name == "same type QQ first" {
				wrong := shownMetadata(j)
				wrong.Tags["TITLE"] = []string{"Different recording"}
				if err := s.Approve(j.ID, j.Revision, wrong, "", false, false, false, true, j.Profile); err == nil {
					t.Fatal("accepted stale losing LRCLIB identity")
				}
				if err := s.ChooseLyrics(j.ID, j.Revision, "", nil, false, false); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if j.QQMusicSearch.Selected.Lyric != "" || j.LyricChoice() != nil {
					t.Fatal("discard did not restore imported lyrics")
				}
				chooseLR()
				chooseQQ()
			}
			if tc.name == "timed LRCLIB beats plain QQ" {
				other := slices.Clone(order)
				a, b := slices.Index(other, "QQ Music"), slices.Index(other, "LRCLIB")
				other[a], other[b] = other[b], other[a]
				if err := s.SetPriority(other); err != nil {
					t.Fatal(err)
				}
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err == nil {
					t.Fatal("accepted a stale lyric order")
				}
				chooseQQ()
				if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"LYRICS": {Locked: true}}, nil); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err == nil {
					t.Fatal("accepted locked lyrics")
				}
				if err := s.SetFieldPolicies(j.ID, j.Revision, nil, nil); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			if got := j.PriorityLyricChoice(order); got == nil || (tc.want == "QQ Music") != (got.Path == "QQ Music") {
				t.Fatalf("wrong proposed lyric: %+v", got)
			}
			if tc.initial {
				j = prepareInitial(t, s, j, initialInput(j))
				p, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(p, true); err != nil {
					t.Fatal(err)
				}
			} else if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Approved == nil || (tc.want == "QQ Music") != strings.Contains(j.Approved.Lyrics, "QQ synthetic") || (tc.want == "LRCLIB") != (j.Approved.LRCLIBLyrics != nil) {
				t.Fatalf("wrong approved lyric: %+v", j.Approved)
			}
			if j.Approved.Value("LYRICS") == "" {
				t.Fatal("missing embedded lyrics")
			}
		})
	}
}
