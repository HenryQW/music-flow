package flow

import (
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestTimedLyricsWithExtraHeaders(t *testing.T) {
	timed := map[string]string{
		"version":           "[ver:v1.0]\n[ar:甲]\n[ti:合成曲]\n[00:00.000]合成曲 (Live)\n[00:01.500]第一行",
		"other headers":     "[id:$00000000]\n[tool:Synthetic editor 1.2]\n[total:183000]\n[00:00.000]合成曲 (Live)\n[00:01.500]第一行",
		"text without key":  "[#:made by a tool]\n[kana:1:2]\n[00:00.000]合成曲 (Live)\n[00:01.500]第一行",
		"Chinese keys":      "[歌名:合成曲]\n[歌手：甲]\n[编曲_2:乙]\n[00:00.000]合成曲 (Live)\n[00:01.500]第一行",
		"spaces and marker": "\ufeff[ver:v1.0] \n \n[00:00.000]合成曲 (Live)\n  \n[00:01.500]第一行\n",
		"late header":       "[00:00.000]合成曲 (Live)\n[offset:0]\n[00:01.500]第一行",
	}
	for name, raw := range timed {
		t.Run(name, func(t *testing.T) {
			plain, ok := plainLyrics(raw)
			if !ok || strings.TrimSpace(plain) != "合成曲 (Live)\n第一行" {
				t.Fatalf("timed %t: %q", ok, plain)
			}
		})
	}
	for name, raw := range map[string]string{
		"no time code":               "[ver:v1.0]\n第一行",
		"sung line without a time":   "[ver:v1.0]\n[00:00.00]第一行\n第二行",
		"text before the first time": "[ver:v1.0]\n第一行\n[00:00.00]第二行",
		"Chinese section":            "[00:00.00]第一行\n[合唱:甲]\n[00:01.00]第二行",
		"section in brackets":        "[00:00.00]第一行\n[Chorus: all together]\n[00:01.00]第二行",
	} {
		t.Run(name, func(t *testing.T) {
			if plain, ok := plainLyrics(raw); ok || plain != raw {
				t.Fatalf("timed %t: %q", ok, plain)
			}
		})
	}
}

// The tag of the copy holds readable text, and the time codes go to the .lrc file.
func TestTimedLyricsWithVersionHeaderArePublishedTimed(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	const raw = "[ver:v1.0]\n[00:00.000]第一行\n[00:00.500]第二行"
	if err := taglib.WriteTags(src, map[string][]string{"LYRICS": {raw}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	var lyrics, copied string
	for _, f := range j.Owned {
		b, err := s.output.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.Path, ".lrc") {
			lyrics = string(b)
		} else if !strings.HasSuffix(f.Path, ".txt") {
			copied = f.Path
		}
	}
	tags, err := taglib.ReadTags(s.OutputPath + "/" + copied)
	if err != nil {
		t.Fatal(err)
	}
	if lyrics != raw+"\n" || strings.Join(tags["LYRICS"], "") != "第一行\n第二行" {
		t.Fatalf("lyric file %q, tag %q, files %v", lyrics, tags["LYRICS"], j.Owned)
	}
}

// An older version saved such lyrics as plain. The scan of the unchanged file
// corrects that one time, and only where no decision of a person depends on it.
func TestScanReadsOldLyricsAgain(t *testing.T) {
	const raw = "[歌名:合成曲]\n[00:00.000]第一行\n[00:00.500]第二行"
	for _, tc := range []struct {
		name    string
		change  func(*testing.T, *Store, *Job)
		correct bool
	}{
		{"track in review", func(*testing.T, *Store, *Job) {}, true},
		{"draft of a person", func(_ *testing.T, _ *Store, j *Job) {
			j.Draft, j.DraftNote = map[string]string{"TITLE": "Typed"}, "Note"
		}, true},
		{"held record", func(*testing.T, *Store, *Job) {}, false},
		{"approved track", func(_ *testing.T, _ *Store, j *Job) {
			approved := j.Proposed
			j.Approved, j.ApprovedSourceHash = &approved, j.SourceHash
		}, false},
		{"published track", func(t *testing.T, s *Store, j *Job) {
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			if *j = runJob(t, s); j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
		}, false},
		{"saved complete review", func(_ *testing.T, _ *Store, j *Job) {
			j.InitialReview = &InitialReview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash}
		}, false},
		{"locked lyrics", func(_ *testing.T, _ *Store, j *Job) {
			j.FieldPolicies = map[string]FieldPolicy{"LYRICS": {Locked: true, Digest: fieldDigest(j.Proposed, "LYRICS")}}
			j.fieldPolicyEdit = true
		}, false},
		{"plain lyrics", func(_ *testing.T, _ *Store, j *Job) {
			j.Proposed.Lyrics = "[歌名:合成曲]\n第一行"
			j.Proposed.Tags["LYRICS"] = []string{j.Proposed.Lyrics}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			if err := taglib.WriteTags(src, map[string][]string{"LYRICS": {raw}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if !j.Proposed.TimedLyrics {
				t.Fatal("the new reading is not timed")
			}
			// The record as the older version saved it.
			j.Proposed.TimedLyrics, j.Proposed.Tags["LYRICS"] = false, []string{raw}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			tc.change(t, s, &j)
			if j.State != "published" {
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if tc.name == "held record" {
				var body string
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(body), "synthetic hold"); err != nil {
					t.Fatal(err)
				}
			}
			before := mustJob(t, s)
			for range 2 {
				if n, err := s.Scan(t.Context()); err != nil || n != 0 {
					t.Fatal(n, err)
				}
			}
			after := mustJob(t, s)
			want := before
			if tc.correct {
				want.Revision++ // one save, not one for each scan
				want.Proposed.TimedLyrics = true
				want.Proposed.Tags["LYRICS"] = []string{"第一行\n第二行"}
			}
			if !reflect.DeepEqual(after, want) {
				t.Fatalf("revision %d, want %d; timed %t; lyrics %q\n%+v", after.Revision, want.Revision, after.Proposed.TimedLyrics, after.Proposed.Tags["LYRICS"], after)
			}
		})
	}
}
