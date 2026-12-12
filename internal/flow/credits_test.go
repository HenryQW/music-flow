package flow

import (
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestCreditsStaySeparateThroughApprovalAndRebuild(t *testing.T) {
	for _, ext := range []string{"flac", "mp3", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, ext)
			tags := metadata().Tags
			maps.Copy(tags, map[string][]string{
				"COMPOSER": {"作曲 甲", "Composer B"}, "CONDUCTOR": {"指揮 甲", "Conductor B"},
				"PERFORMER": {"演奏 甲", "Performer B"}, "WORK": {"作品 甲", "Work B"},
				"MOVEMENTNAME": {"楽章 甲", "Movement B"}, "MOVEMENTNUMBER": {"2"}, "MOVEMENTCOUNT": {"4"},
				"MUSICBRAINZ_WORKID": {"eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"}, "COMMENT": {"Other raw tag"},
			})
			if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			before, e := fileHash(src)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if !reflect.DeepEqual(j.Proposed.Tags, tags) {
				t.Fatalf("source tags did not round-trip: %v", j.Proposed.Tags)
			}
			if credits := j.CreditTags(); len(credits) != 7 {
				t.Fatalf("review must show only the present credit, work and movement tags: %v", credits)
			} else {
				for _, c := range credits {
					if len(c.Saved) != 0 || !reflect.DeepEqual(c.Imported, tags[c.Key]) {
						t.Fatal("imported credits shown as saved:", c)
					}
				}
			}
			// Approval accepts core edits only; it must take credits from the
			// source snapshot, not from a submitted field or an artist credit.
			m := metadata()
			m.Tags["COMPOSER"] = []string{"Not an offered edit"}
			if e = s.Approve(j.ID, j.Revision, m, "Synthetic release evidence", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			for _, action := range []string{"publish", "rebuild"} {
				if action == "rebuild" {
					// A lossless source changes from M4A to MP3 on rebuild;
					// compatible sources keep their original encoded audio.
					if e = s.SetSettings(1, false); e != nil {
						t.Fatal(e)
					}
					if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
						t.Fatal(e)
					}
				}
				j = runJob(t, s)
				if j.State != "published" || !reflect.DeepEqual(j.Approved.Tags, tags) {
					t.Fatalf("%s: %s; approval=%v", action, j.Message, j.Approved)
				}
				want := maps.Clone(tags)
				delete(want, "MUSICBRAINZ_WORKID")
				if got := published(t, s, j); !reflect.DeepEqual(got, want) {
					t.Fatalf("%s changed roles, artists or raw tags, or emitted an unverified work identifier: %v", action, got)
				}
			}
			if after, e := fileHash(src); e != nil || after != before {
				t.Fatal("source changed:", e)
			}
		})
	}
}

func TestCreditTagValidationKeepsPublishedCopy(t *testing.T) {
	for key, values := range map[string][]string{
		"PERFORMER:VIOLIN": {"奏者 A", "Player B"},
		"MOVEMENTNUMBER":   {"2/4"},
		"MOVEMENTCOUNT":    {"4", "5"},
	} {
		t.Run(key, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			tags := metadata().Tags
			tags[key] = values
			if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			if e := s.SetSettings(1, false); e != nil {
				t.Fatal(e)
			}
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release evidence", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			if j = runJob(t, s); j.State != "published" || !reflect.DeepEqual(published(t, s, j)[key], values) {
				t.Fatalf("MP3 did not preserve %s: %s", key, j.Message)
			}
			owned := j.Owned
			if e := s.SetSettings(0, false); e != nil {
				t.Fatal(e)
			}
			if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "failed" || !strings.Contains(j.Message, "tag validation failed for "+key) || j.Pending != nil || !reflect.DeepEqual(j.Owned, owned) {
				t.Fatalf("lossy tag write was not stopped before publication: %s: %s", j.State, j.Message)
			}
			for _, f := range owned {
				if h, e := fileHash(filepath.Join(s.OutputPath, f.Path)); e != nil || h != f.Hash {
					t.Fatal("failed rebuild changed previous output:", e)
				}
			}
		})
	}
}
