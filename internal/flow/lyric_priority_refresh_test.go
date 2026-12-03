package flow

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLyricPriorityRejectsOtherStoreChanges(t *testing.T) {
	for _, change := range []string{"priority", "source"} {
		t.Run(change, func(t *testing.T) {
			s, j, _, _ := publishedLRCLIBFixture(t)
			if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if change == "priority" {
				settings := s.Settings()
				settings.Priority[0], settings.Priority[1] = settings.Priority[1], settings.Priority[0]
				settings.PriorityEpoch++
				raw, err := json.Marshal(settings)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = s.db.Exec("INSERT INTO settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(raw)); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", "other.flac", j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, j.PublishedLRCLIB.WinnerExt, true); err == nil {
				t.Fatal("accepted changed persisted evidence")
			}
		})
	}
}

func TestPublishedLyricPriorityRefresh(t *testing.T) {
	for _, qqFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "lrclib", true: "qq"}[qqFirst], func(t *testing.T) {
			s, j, _, body := publishedLRCLIBFixture(t)
			order := s.Settings().Priority
			if qqFirst != (slices.Index(order, "QQ Music") < slices.Index(order, "LRCLIB")) {
				a, b := slices.Index(order, "QQ Music"), slices.Index(order, "LRCLIB")
				order[a], order[b] = order[b], order[a]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			result := QQMusicResult{ID: 42, MID: "sample", Title: "Song", Artist: "Artist"}
			now := time.Now().UTC()
			j.QQMusicApproval = &QQMusicSearch{Source: j.Source, SourceHash: j.SourceHash, Status: "results", ResultAt: now, ResultRevision: 1, Results: []QQMusicResult{result}, Selected: &QQMusicSelection{Source: j.Source, SourceHash: j.SourceHash, ResultRevision: 1, Candidate: result, Identity: "Compared recording", LyricExt: ".lrc", Lyric: "[00:01.00] QQ synthetic lyrics", LyricIdentity: "Same recording", LyricRights: "Licensed for publishing", At: now}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if qqFirst {
				*body = bytes.ReplaceAll(*body, []byte(`"syncedLyrics":"[00:00.10]New synthetic lyric"`), []byte(`"syncedLyrics":null`))
			}
			if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			want := "LRCLIB"
			if qqFirst {
				want = "QQ Music"
			}
			if j.PublishedLRCLIB.Winner != want {
				t.Fatalf("winner: %+v", j.PublishedLRCLIB)
			}
			if qqFirst {
				name := strings.TrimSuffix(filepath.Join(s.InputPath, j.Source), filepath.Ext(j.Source)) + ".lrc"
				if err := os.WriteFile(name, []byte("[00:01.00] Different words"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, j.PublishedLRCLIB.WinnerExt, true); err == nil {
					t.Fatal("accepted a new competing lyric file")
				}
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			other := slices.Clone(order)
			a, b := slices.Index(other, "QQ Music"), slices.Index(other, "LRCLIB")
			other[a], other[b] = other[b], other[a]
			if err := s.SetPriority(other); err != nil {
				t.Fatal(err)
			}
			if err := s.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, j.PublishedLRCLIB.WinnerExt, true); err == nil {
				t.Fatal("accepted stale preview")
			}
			if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, j.PublishedLRCLIB.WinnerExt, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if (want == "QQ Music") != strings.Contains(j.Approved.Lyrics, "QQ synthetic") || j.retainedLRCLIBLyrics() == nil || j.Approved.LyricRanking == nil || j.Approved.LyricRanking.ResponseSHA256 == "" {
				t.Fatal("wrong lyric or lost ranking and LRCLIB authority")
			}
			if qqFirst {
				j = runJob(t, s)
				if j.State != "published" {
					t.Fatal(j.Message)
				}
				j.ChosenLyrics = nil
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				s.LRCLIB.disabled = true
				if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if j.PublishedLRCLIB.Winner != "QQ Music" || j.PublishedLRCLIB.Failure == "" {
					t.Fatal("failed LRCLIB lookup hid fallback or failure")
				}
				if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, j.PublishedLRCLIB.WinnerExt, true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if j.Approved.LyricRanking.LRCLIBRetrievalStatus != "failed" || j.Approved.LyricRanking.LRCLIBRetrievalFailure == "" {
					t.Fatal("lost failed provider provenance")
				}
				s.LRCLIB.disabled = false
				if err := s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.ApplyPublishedLRCLIBLyrics(j.ID, j.Revision, j.PublishedLRCLIB.WinnerExt, true); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if j.State != "published" || j.Approved.LyricRanking.ResponseSHA256 == "" {
					t.Fatal("unchanged winner did not save refreshed evidence")
				}
			}
		})
	}
}
