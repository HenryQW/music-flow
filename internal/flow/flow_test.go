package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

func testStore(t *testing.T) (*Store, func() *Store) {
	t.Helper()
	dir := t.TempDir()
	in := filepath.Join(dir, "input")
	if e := os.Mkdir(in, 0700); e != nil {
		t.Fatal(e)
	}
	open := func() *Store {
		s, e := Open(filepath.Join(dir, "data"), in, filepath.Join(dir, "output"))
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	s := open()
	return s, open
}
func metadata() Metadata {
	return Metadata{Tags: map[string][]string{"TITLE": {"合成曲"}, "ARTIST": {"甲", "乙"}, "ALBUM": {"测试专辑"}, "ALBUMARTIST": {"甲", "乙"}, "TRACKNUMBER": {"3/12"}, "DISCNUMBER": {"2/3"}, "LYRICS": {"第一行\n第二行"}}}
}
func source(t *testing.T, s *Store, ext string) string {
	t.Helper()
	p := filepath.Join(s.InputPath, "Artist", "Album", "03 Track."+ext)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	args := []string{"-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2"}
	if ext == "mp3" {
		args = append(args, "-b:a", "320k")
	}
	args = append(args, p)
	if _, e := tool(context.Background(), "ffmpeg", args...); e != nil {
		t.Fatal(e)
	}
	if e := taglib.WriteTags(p, metadata().Tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	return p
}
func mustJob(t *testing.T, s *Store) Job {
	t.Helper()
	jobs, e := s.List()
	if e != nil || len(jobs) != 1 {
		t.Fatalf("jobs=%v error=%v", jobs, e)
	}
	return jobs[0]
}
func runJob(t *testing.T, s *Store) Job {
	t.Helper()
	ran, e := s.ProcessOne(context.Background())
	if e != nil || !ran {
		t.Fatalf("ran=%v error=%v", ran, e)
	}
	return mustJob(t, s)
}

func TestManualApprovalAndSavedRebuild(t *testing.T) {
	for _, ext := range []string{"flac", "mp3"} {
		t.Run(ext, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, ext)
			if ext == "flac" {
				tags := metadata().Tags
				tags["LYRICS"] = []string{"[00:00.00]第一行\n[00:00.50]第二行"}
				if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
					t.Fatal(e)
				}
			}
			before, e := fileHash(src)
			if e != nil {
				t.Fatal(e)
			}
			n, e := s.Scan(context.Background())
			if e != nil || n != 1 {
				t.Fatalf("scan %d: %v", n, e)
			}
			j := mustJob(t, s)
			if j.State != "review" || j.Approved != nil {
				t.Fatal("scan bypassed approval")
			}
			if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
				t.Fatal("unapproved work ran")
			}
			m := j.Proposed
			m.Tags["TITLE"] = []string{"手动更正"}
			m.Tags["MUSICBRAINZ_TRACKID"] = []string{"must-not-be-accepted"}
			if e = s.Approve(j.ID, j.Revision, m, "", false); e == nil {
				t.Fatal("missing identity evidence accepted")
			}
			if e = s.Approve(j.ID, j.Revision, m, "Synthetic release material and listening check; no catalogue identifier.", false); e != nil {
				t.Fatal(e)
			}
			delete(m.Tags, "MUSICBRAINZ_TRACKID")
			if e = s.Approve(j.ID, j.Revision, m, "duplicate", false); e == nil {
				t.Fatal("stale approval accepted")
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatalf("%s: %s", j.State, j.Message)
			}
			if j.Approved.Value("TITLE") != "手动更正" || j.Approved.Value("MUSICBRAINZ_TRACKID") != "" {
				t.Fatal("correction lost or identifier invented")
			}
			target := filepath.Join(s.OutputPath, j.Owned[0].Path)
			got, e := readMetadata(target)
			if e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(got.Tags, m.Tags) {
				t.Fatalf("tags differ: %v", got.Tags)
			}
			lyrics, e := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[1].Path))
			wantLyrics, wantExt := m.LyricSidecar()
			if e != nil || string(lyrics) != wantLyrics+"\n" || !strings.HasSuffix(j.Owned[1].Path, wantExt) {
				t.Fatal("lyric sidecar and embedded lyrics do not use the same selection")
			}
			if ext == "mp3" {
				if !strings.HasSuffix(target, ".mp3") {
					t.Fatal("compatible higher-bitrate MP3 was converted to selected AAC")
				}
				a, e := encodedHash(context.Background(), src)
				if e != nil {
					t.Fatal(e)
				}
				b, e := encodedHash(context.Background(), target)
				if e != nil || a != b {
					t.Fatal("compatible encoded audio changed")
				}
			}
			if e = s.SetSettings(1, false); e != nil {
				t.Fatal(e)
			}
			if e = s.Action(j.ID, "rebuild"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatalf("rebuild: %s", j.Message)
			}
			if !strings.HasSuffix(j.Owned[0].Path, ".mp3") || j.Approved.Value("TITLE") != "手动更正" {
				t.Fatal("profile rebuild lost approval")
			}
			if ext == "flac" {
				if _, e = os.Stat(target); !os.IsNotExist(e) {
					t.Fatal("obsolete owned extension remains")
				}
			}
			after, e := fileHash(src)
			if e != nil || before != after {
				t.Fatal("source bytes changed")
			}
			n, e = s.Scan(context.Background())
			if e != nil || n != 0 {
				t.Fatal("unchanged completed work was scanned again")
			}
			// A corrupt upgrade cannot replace the valid listening copy or reuse approval silently.
			outputBefore, e := fileHash(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(src, []byte("not audio"), 0600); e != nil {
				t.Fatal(e)
			}
			if e = s.Action(j.ID, "rebuild"); e == nil {
				t.Fatal("source upgrade bypassed review")
			}
			outputAfter, e := fileHash(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if e != nil || outputBefore != outputAfter {
				t.Fatal("valid output lost on invalid upgrade")
			}
		})
	}
}
func TestSkipAndChangedSourceReview(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Action(j.ID, "skip"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.State != "skipped" {
		t.Fatal("skip did not persist")
	}
	if e := s.Action(j.ID, "review"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	m := metadata()
	m.Tags["TITLE"] = []string{"Saved correction"}
	if e := s.Approve(j.ID, j.Revision, m, "Release material", false); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	changed := metadata()
	changed.Tags["TITLE"] = []string{"New unapproved source title"}
	if e := taglib.WriteTags(src, changed.Tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.State != "review" || j.Approved.Value("TITLE") != "Saved correction" {
		t.Fatal("source upgrade erased saved correction")
	}
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "New release material", false); e == nil {
		t.Fatal("corrections carried without identity confirmation")
	}
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and edition", true); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Approved.Value("TITLE") != "Saved correction" {
		t.Fatalf("upgrade: %s", j.Message)
	}
}
func TestCollisionAndExternalChanges(t *testing.T) {
	for _, change := range []string{"collision", "audio-edit", "sidecar-delete"} {
		t.Run(change, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			source(t, s, "flac")
			if _, e := s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			dest := filepath.Join(s.OutputPath, "library/Artist/Album/03 Track.m4a")
			if change == "collision" {
				if e := os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(dest, []byte("unrelated user file"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if e := s.Approve(j.ID, j.Revision, metadata(), "Manual release check", false); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if change == "collision" {
				got, e := os.ReadFile(dest)
				if e != nil || string(got) != "unrelated user file" || j.State != "held" {
					t.Fatal("collision overwrote unrelated file")
				}
				return
			}
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			if change == "audio-edit" {
				if e := os.WriteFile(dest, []byte("external edit"), 0600); e != nil {
					t.Fatal(e)
				}
			} else {
				if e := os.Remove(filepath.Join(s.OutputPath, j.Owned[1].Path)); e != nil {
					t.Fatal(e)
				}
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.State != "held" {
				t.Fatal("restart failed to hold external edit/deletion")
			}
			if e := s.Action(j.ID, "retry"); e == nil {
				t.Fatal("external edit/deletion was accepted")
			}
			if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
				t.Fatal("external changes were automatically replaced")
			}
		})
	}
}
func TestPublicationRestartAtEachBoundary(t *testing.T) {
	for step := 0; step <= 4; step++ {
		name := fmt.Sprint(step)
		if step == 4 {
			name = "unknown-source-approval"
		}
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			write := func(p, v string) string {
				t.Helper()
				if e := s.output.MkdirAll(filepath.Dir(p), 0700); e != nil {
					t.Fatal(e)
				}
				if e := s.output.WriteFile(p, []byte(v), 0600); e != nil {
					t.Fatal(e)
				}
				h, e := rootHash(s.output, p)
				if e != nil {
					t.Fatal(e)
				}
				return h
			}
			old := []OwnedFile{{"library/track.m4a", write("library/track.m4a", "old validated audio")}, {"library/track.lrc", write("library/track.lrc", "old timed lyrics")}}
			next := []NewFile{{"library/track.m4a", write(".staging/job/audio.m4a", "new validated audio"), ".staging/job/audio.m4a"}, {"library/track.txt", write(".staging/job/lyrics.txt", "new plain lyrics"), ".staging/job/lyrics.txt"}}
			journal := Journal{Old: old, New: next, Directory: ".staging/job"}
			if e := preflight(s.output, journal); e != nil {
				t.Fatal(e)
			}
			m := metadata()
			sourceHash := write(".staging/job/source.flac", "approved source")
			j := Job{Source: "track.flac", SourceHash: sourceHash, ApprovedSourceHash: sourceHash, State: "active", Approved: &m, Owned: old, Pending: &journal}
			if step == 4 {
				j.ApprovedSourceHash = ""
			}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			if step >= 1 {
				if e := move(s.output, next[0].Stage, next[0].Path, unix.RENAME_EXCHANGE); e != nil {
					t.Fatal(e)
				}
			}
			if step >= 2 {
				if e := move(s.output, next[1].Stage, next[1].Path, unix.RENAME_NOREPLACE); e != nil {
					t.Fatal(e)
				}
			}
			if step >= 3 {
				if e := move(s.output, old[1].Path, ".staging/job/obsolete-1", unix.RENAME_NOREPLACE); e != nil {
					t.Fatal(e)
				}
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if step == 4 {
				if j.State != "held" || j.Pending == nil {
					t.Fatal("journal without source approval was accepted")
				}
				if e := s.Action(j.ID, "retry"); e == nil {
					t.Fatal("retry accepted an unknown journal approval")
				}
				if e := checkOwned(s.output, []OwnedFile{{next[0].Stage, old[0].Hash}, {".staging/job/obsolete-1", old[1].Hash}, {next[0].Path, next[0].Hash}, {next[1].Path, next[1].Hash}}); e != nil {
					t.Fatal("unknown journal files changed:", e)
				}
				return
			}
			if j.State != "published" || j.Pending != nil {
				t.Fatalf("recovery: %s", j.Message)
			}
			if e := checkOwned(s.output, j.Owned); e != nil {
				t.Fatal(e)
			}
			if _, e := s.output.Stat(old[1].Path); !os.IsNotExist(e) {
				t.Fatal("obsolete sidecar remains")
			}
		})
	}
}
func TestInterruptedPublicationDoesNotRestoreExternalDeletion(t *testing.T) {
	for _, deleted := range []string{"new-output", "obsolete-output"} {
		t.Run(deleted, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if e := s.output.MkdirAll(".staging/job", 0700); e != nil {
				t.Fatal(e)
			}
			if e := s.output.WriteFile(".staging/job/audio", []byte("new audio"), 0600); e != nil {
				t.Fatal(e)
			}
			h, _ := rootHash(s.output, ".staging/job/audio")
			if e := s.output.WriteFile("library/old.txt", []byte("old lyrics"), 0600); e != nil {
				t.Fatal(e)
			}
			oldHash, _ := rootHash(s.output, "library/old.txt")
			j := Journal{Directory: ".staging/job", New: []NewFile{{"library/new.m4a", h, ".staging/job/audio"}}, Old: []OwnedFile{{"library/old.txt", oldHash}}}
			if e := move(s.output, ".staging/job/audio", "library/new.m4a", unix.RENAME_NOREPLACE); e != nil {
				t.Fatal(e)
			}
			path := "library/new.m4a"
			if deleted == "obsolete-output" {
				path = "library/old.txt"
			}
			if e := s.output.Remove(path); e != nil {
				t.Fatal(e)
			}
			if e := publish(s.output, j); e == nil {
				t.Fatal("external deletion was treated as interrupted work")
			}
			if _, e := s.output.Stat(path); !os.IsNotExist(e) {
				t.Fatal("external deletion recreated")
			}
		})
	}
}
func TestReplacementRetainsEditedBytes(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if e := s.output.MkdirAll(".staging/job", 0700); e != nil {
		t.Fatal(e)
	}
	for p, v := range map[string]string{"library/a.mp3": "old", ".staging/job/a.mp3": "new"} {
		if e := s.output.WriteFile(p, []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	old, _ := rootHash(s.output, "library/a.mp3")
	next, _ := rootHash(s.output, ".staging/job/a.mp3")
	j := Journal{Old: []OwnedFile{{"library/a.mp3", old}}, New: []NewFile{{"library/a.mp3", next, ".staging/job/a.mp3"}}, Directory: ".staging/job"}
	if e := s.output.WriteFile("library/a.mp3", []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	// Simulate an external write after the preflight check and before exchange.
	if e := move(s.output, ".staging/job/a.mp3", "library/a.mp3", unix.RENAME_EXCHANGE); e != nil {
		t.Fatal(e)
	}
	if e := publish(s.output, j); e == nil {
		t.Fatal("external edit accepted during recovery")
	}
	b, e := s.output.ReadFile(".staging/job/a.mp3")
	if e != nil || !bytes.Equal(b, []byte("external edit")) {
		t.Fatal("external bytes erased")
	}
}
func TestPathAndOwnershipBoundaries(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	if e := os.WriteFile(outside, []byte("private bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(s.InputPath, "escape.mp3")); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(context.Background()); e == nil {
		t.Fatal("source symbolic link accepted")
	}
	if _, e := Open(filepath.Join(t.TempDir(), "data"), s.InputPath, s.OutputPath); e == nil {
		t.Fatal("second owner accepted")
	}
	if _, e := Open(filepath.Join(t.TempDir(), "data"), s.InputPath, filepath.Join(s.InputPath, "output")); e == nil {
		t.Fatal("nested source and output accepted")
	}
	if _, e := os.Stat(filepath.Join(s.InputPath, "output")); !os.IsNotExist(e) {
		t.Fatal("invalid configuration wrote into the source root")
	}
	if e := s.output.Symlink(filepath.Dir(outside), "library/escape"); e != nil {
		t.Fatal(e)
	}
	if e := preflight(s.output, Journal{New: []NewFile{{Path: "library/escape/outside.mp3"}}}); e == nil {
		t.Fatal("output symbolic link accepted")
	}
	b, e := os.ReadFile(outside)
	if e != nil || string(b) != "private bytes" {
		t.Fatal("outside file changed")
	}
}

func TestQueueControlsAndSharedCredits(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(filepath.Dir(src), "04 Track.flac"), data, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.List()
	if e != nil || len(jobs) != 2 {
		t.Fatal("expected two review tracks")
	}
	first, second := jobs[1], jobs[0]
	if e = s.Approve(first.ID, first.Revision, metadata(), "Release material", false); e != nil {
		t.Fatal(e)
	}
	if e = s.SetSettings(0, true); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
		t.Fatal("pause did not stop new work")
	}
	if e = s.Action(first.ID, "cancel"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	first, e = s.Get(first.ID)
	if e != nil {
		t.Fatal(e)
	}
	if first.State != "skipped" || !s.Settings().Paused {
		t.Fatal("cancel or pause was not durable")
	}
	if e = s.Action(first.ID, "review"); e != nil {
		t.Fatal(e)
	}
	first, e = s.Get(first.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(first.ID, first.Revision, metadata(), "Same recording and edition", true); e != nil {
		t.Fatal(e)
	}
	correction := metadata()
	correction.Tags["ALBUM"] = []string{"Different album credit"}
	if e = s.Approve(second.ID, second.Revision, correction, "Release material", false); e == nil {
		t.Fatal("shared album conflict was approved")
	}
	order := s.Settings().Priority
	for _, bad := range [][]string{order[1:], append(slices.Clone(order[1:]), order[1]), append(slices.Clone(order[1:]), "Unknown source"), append(slices.Clone(order), "Extra")} {
		if e = s.SetPriority(bad); e == nil {
			t.Fatalf("invalid source order accepted: %v", bad)
		}
	}
	slices.Reverse(order)
	if e = s.SetPriority(order); e != nil {
		t.Fatal(e)
	}
	if !s.Settings().Paused || s.Settings().Profile != 0 || !slices.Equal(s.Settings().Priority, order) {
		t.Fatal("priority order lost or changed worker/profile settings")
	}
	if e = s.SetSettings(0, false); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal("resumed queue did not process")
	}
	first, e = s.Get(first.ID)
	if e != nil || first.State != "published" {
		t.Fatalf("publication: %s %v", first.Message, e)
	}
	second, e = s.Get(second.ID)
	if e != nil || second.State != "review" {
		t.Fatal("independent track review was changed")
	}
}

func TestRetryKeepsApprovedProfileAndHistory(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, metadata(), "Release material", false); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(src, src+".offline"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "failed" {
		t.Fatalf("expected technical failure: %s", j.Message)
	}
	if e := s.SetSettings(1, false); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(src+".offline", src); e != nil {
		t.Fatal(e)
	}
	if e := s.Action(j.ID, "retry"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || !strings.HasSuffix(j.Owned[0].Path, ".m4a") {
		t.Fatal("retry silently used a profile that was not approved")
	}
	if e := s.Action(j.ID, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	s.Close()
	s = reopen()
	before, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	events, e := s.History(j.ID)
	if e != nil || len(events) != len(before) {
		t.Fatal("unchanged rescan added history")
	}
	// Each attempt keeps its own outcome and context, including the earlier failure.
	outcome := map[int]Event{}
	queued := map[string]bool{}
	for i, v := range events {
		if i > 0 && v.Time.Before(events[i-1].Time) {
			t.Fatal("history out of order")
		}
		if v.State == "failed" || v.State == "published" {
			outcome[v.Attempt] = v
		}
		if v.State == "queued" {
			queued[strings.SplitN(v.Message, " ", 2)[0]] = true
		}
	}
	if outcome[1].State != "failed" || !strings.HasPrefix(outcome[1].Message, "Source copy: ") ||
		outcome[2].State != "published" || outcome[2].Profile != 0 || !strings.HasSuffix(outcome[2].Outputs[0], ".m4a") ||
		outcome[3].State != "published" || outcome[3].Profile != 1 || !strings.HasSuffix(outcome[3].Outputs[0], ".mp3") ||
		outcome[3].SourceHash != j.SourceHash || !j.FullHistory || !queued["Retry"] || !queued["Rebuild"] {
		t.Fatalf("history lost an attempt or its context: %+v %v", outcome, queued)
	}
}

func TestEveryProfileEncodesLosslessSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	for i, p := range Profiles {
		out, summary, e := renderAudio(context.Background(), src, t.TempDir(), metadata(), p)
		if e != nil {
			t.Fatalf("profile %d: %v", i, e)
		}
		info, e := inspect(context.Background(), out)
		if e != nil || info.Codec != strings.ToLower(p.Codec()) || info.Rate != p.Rate || info.Channels != 2 || filepath.Ext(out) != "."+p.Format || !strings.Contains(summary, p.Summary()) {
			t.Fatalf("profile %d produced %+v %s %q %v", i, info, out, summary, e)
		}
	}
}

func TestMediaRejectsExternalFileReferences(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "mp3")
	playlist := filepath.Join(t.TempDir(), "disguised.m4a")
	text := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:1,\n" + src + "\n#EXT-X-ENDLIST\n"
	if e := os.WriteFile(playlist, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := inspect(context.Background(), playlist); e == nil {
		t.Fatal("a disguised playlist followed an external file reference")
	}
}

func TestChangedSourceApprovalSurvivesOutputHold(t *testing.T) {
	for _, change := range []string{"edit", "delete"} {
		t.Run(change, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			if _, e := s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := s.Approve(j.ID, j.Revision, metadata(), "Original synthetic release", false); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			old := append([]OwnedFile(nil), j.Owned...)
			output := filepath.Join(s.OutputPath, old[0].Path)
			saved, e := os.ReadFile(output)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = tool(context.Background(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=880:duration=1", "-ac", "2", "-y", src); e != nil {
				t.Fatal(e)
			}
			if e = taglib.WriteTags(src, metadata().Tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			if mustJob(t, s).State != "review" {
				t.Fatal("changed source did not enter review")
			}
			if change == "edit" {
				e = os.WriteFile(output, []byte("external edit"), 0600)
			} else {
				e = os.Remove(output)
			}
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			if mustJob(t, s).State != "held" {
				t.Fatal("output change did not hold the track")
			}
			s.Close()
			s = reopen()
			if e = os.WriteFile(output, saved, 0644); e != nil {
				t.Fatal(e)
			}
			if e = s.Action(j.ID, "retry"); e == nil {
				t.Fatal("retry queued a new source with the previous source's approval")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.State != "review" {
				t.Fatalf("restored output has no usable review path: %s", j.State)
			}
			if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
				t.Fatal("unapproved source reached the worker")
			}
			if e = checkOwned(s.output, old); e != nil {
				t.Fatal("unapproved source replaced published files:", e)
			}
			// Restore the original recording with changed container metadata. The user
			// can now truthfully confirm unchanged identity and explicitly approve it.
			if _, e = tool(context.Background(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", "-y", src); e != nil {
				t.Fatal(e)
			}
			tags := metadata().Tags
			tags["COMMENT"] = []string{"Restored recording, new source version"}
			if e = taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if e = s.Approve(j.ID, j.Revision, *j.Approved, "Original recording restored and checked", true); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatalf("explicit reapproval did not resume safe processing: %s", j.Message)
			}
		})
	}
}

func TestDamagedSourceRetainsPublishedCopy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, metadata(), "Synthetic release", false); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	old := append([]OwnedFile(nil), j.Owned...)
	b, e := tool(context.Background(), "ffprobe", "-v", "error", "-select_streams", "a:0", "-show_packets", "-show_entries", "packet=pos,size", "-of", "json", src)
	if e != nil {
		t.Fatal(e)
	}
	var packets struct{ Packets []struct{ Pos, Size string } }
	if e = json.Unmarshal(b, &packets); e != nil {
		t.Fatal(e)
	}
	if len(packets.Packets) < 3 {
		t.Fatal("synthetic source has too few audio frames")
	}
	pos, e := strconv.Atoi(packets.Packets[2].Pos)
	if e != nil {
		t.Fatal(e)
	}
	size, e := strconv.Atoi(packets.Packets[2].Size)
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	// This generated frame has a six-byte header and an eight-sample predictor.
	// After its subframe header and sixteen warm-up bytes, 0xf is a reserved
	// coefficient precision. The frame header stays valid for the parser.
	data[pos+23] |= 0xf0
	// Keep the frame checksum valid so the decoder, not frame resynchronization,
	// rejects the reserved precision. The cyclic redundancy check uses polynomial 0x8005.
	var checksum uint16
	for _, b := range data[pos : pos+size-2] {
		checksum ^= uint16(b) << 8
		for bit := 0; bit < 8; bit++ {
			if checksum&0x8000 != 0 {
				checksum = checksum<<1 ^ 0x8005
			} else {
				checksum <<= 1
			}
		}
	}
	data[pos+size-2] = byte(checksum >> 8)
	data[pos+size-1] = byte(checksum)
	if e = os.WriteFile(src, data, 0600); e != nil {
		t.Fatal(e)
	}
	diagnostic, e := tool(context.Background(), "ffmpeg", "-v", "error", "-nostdin", "-i", src, "-map", "0:a:0", "-f", "null", "-")
	if e != nil || !strings.Contains(string(diagnostic), "Error while decoding") {
		t.Fatalf("corruption did not produce the expected nonfatal decoder error: %v %s", e, diagnostic)
	}
	t.Logf("Without strict decoding, FFmpeg exited successfully and reported: %s", diagnostic)
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e = s.Approve(j.ID, j.Revision, *j.Approved, "Same recording; synthetic frame damage", true); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "failed" || !strings.Contains(j.Message, "ffmpeg failed") {
		t.Errorf("damaged source was not stopped by conversion: %s: %s", j.State, j.Message)
	}
	if e = checkOwned(s.output, old); e != nil {
		t.Error("previous published copy changed:", e)
	}
}

func TestRecoveryRequiresKnownApprovedSource(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, metadata(), "Synthetic release", false); e != nil {
		t.Fatal(e)
	}
	// A record from before source-bound approvals must not inherit permission
	// from its last scanned hash when interrupted work is recovered.
	if _, e := s.db.Exec(`UPDATE jobs SET body=json_set(json_remove(body, '$.ApprovedSourceHash'), '$.State', 'active') WHERE id=?`, j.ID); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	j = runJob(t, s)
	if j.State != "review" || len(j.Owned) != 0 {
		t.Fatalf("unknown source approval was reused after restart: %s", j.State)
	}
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "Explicit approval of the current source", true); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
}

// fakeITunes answers like the public iTunes endpoints. reply can replace an
// answer; it runs while the store is unlocked.
type fakeITunes struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
	reply    func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeITunes(t *testing.T) *fakeITunes {
	t.Helper()
	song := func(track, collection int64, title, album string, disc, discs, n, tracks int, millis int64) map[string]any {
		return map[string]any{"wrapperType": "track", "kind": "song", "trackId": track, "collectionId": collection, "trackName": title, "artistName": "周杰倫",
			"collectionName": album, "discNumber": disc, "discCount": discs, "trackNumber": n, "trackCount": tracks, "trackTimeMillis": millis,
			"trackViewUrl": "https://music.apple.com/hk/album/1?i=1", "collectionViewUrl": "https://example.invalid/not-apple", "releaseDate": "2003-07-31T12:00:00Z"}
	}
	wrapper := func(collection int64, artist, album string, tracks int) map[string]any {
		return map[string]any{"wrapperType": "collection", "collectionType": "Album", "collectionId": collection, "artistName": artist, "collectionName": album, "trackCount": tracks}
	}
	search := []any{
		song(2001, 2000, "晴天 (Live)", "2004無與倫比演唱會 (Live)", 2, 2, 5, 12, 300000),
		song(3001, 3000, "晴天", "Hits Compilation", 2, 2, 4, 20, 269000),
		song(1721464906, 1721464893, "晴天", "葉惠美", 1, 1, 3, 11, 269747),
		song(5001, 5000, "晴天\u0007", "Broken", 1, 1, 1, 1, 1000),
		map[string]any{"wrapperType": "track", "kind": "music-video", "trackId": 9, "collectionId": 9, "trackName": "晴天", "artistName": "周杰倫", "collectionName": "Video"},
	}
	albums := map[string][]any{
		"1721464893": {wrapper(1721464893, "周杰倫", "葉惠美", 11), song(1721464906, 1721464893, "晴天", "葉惠美", 1, 1, 3, 11, 269747), song(1721464907, 1721464893, "三年二班", "葉惠美", 1, 1, 4, 11, 280000)},
		"3000":       {wrapper(3000, "Various Artists", "Hits Compilation", 40), song(3001, 3000, "晴天", "Hits Compilation", 2, 2, 4, 20, 269000)},
		"2000":       {wrapper(2000, "周杰倫", "2004無與倫比演唱會 (Live)", 25)},
	}
	f := &fakeITunes{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path+"?"+r.URL.RawQuery)
		reply := f.reply
		f.mu.Unlock()
		if reply != nil && reply(w, r) {
			return
		}
		results := []any{}
		switch r.URL.Path {
		case "/search":
			results = search
		case "/lookup":
			results = albums[r.URL.Query().Get("id")]
		}
		json.NewEncoder(w).Encode(map[string]any{"resultCount": len(results), "results": results})
	}))
	t.Cleanup(f.Close)
	return f
}
func (f *fakeITunes) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.requests) }
func (f *fakeITunes) last() url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, _ := url.Parse(f.requests[len(f.requests)-1])
	return u.Query()
}

// lookupSource makes a source tagged with only its title and artist.
func lookupSource(t *testing.T, s *Store, f *fakeITunes) (Job, string) {
	t.Helper()
	s.Catalogue = NewITunes(f.URL)
	src := source(t, s, "flac")
	if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"晴天"}, "ARTIST": {"周杰倫"}}, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if j.Duration < 0.9 || j.Duration > 1.1 || !j.CanLookup() {
		t.Fatalf("scan did not record the source duration: %v", j.Duration)
	}
	return j, src
}

func TestLookupProposesCatalogueValuesForApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, src := lookupSource(t, s, f)
	before, _ := fileHash(src)
	ctx := context.Background()
	hk := Query{Store: "HK", By: "artist"}
	if e := s.Lookup(ctx, j.ID, j.Revision-1, nil, hk); e == nil || f.count() != 0 {
		t.Fatal("stale review revision reached the provider")
	}
	// A manual album correction sent with the request is kept as a draft.
	if e := s.Lookup(ctx, j.ID, j.Revision, map[string]string{"TITLE": "晴天", "ALBUM": "My album"}, hk); e != nil {
		t.Fatal(e)
	}
	q := f.last()
	if q.Get("term") != "晴天 周杰倫" || q.Get("country") != "HK" || q.Get("entity") != "song" || q.Get("media") != "music" || q.Get("limit") != "25" {
		t.Fatalf("unexpected search: %v", q)
	}
	j = mustJob(t, s)
	l := j.Lookup
	if l == nil || len(l.Candidates) != 3 || l.Skipped != 1 || j.Draft["ALBUM"] != "My album" || j.Draft["TITLE"] != "" {
		t.Fatalf("lookup result or draft: %+v %v", l, j.Draft)
	}
	// Equal evidence keeps the provider's order; only Apple links are kept.
	if a, b := l.Candidates[0], l.Candidates[1]; a.TrackID != 3001 || b.TrackID != 1721464906 || !a.TitleMatch || !b.ArtistMatch || b.TrackURL == "" || b.AlbumURL != "" {
		t.Fatalf("exact title and artist should rank first: %+v", l.Candidates)
	}
	if c := l.Candidates[2]; c.TrackID != 2001 || c.TitleMatch {
		t.Fatal("a different title must rank last but stay listed")
	}
	// The cache answers a repeated lookup; retry asks iTunes again.
	n := f.count()
	if e := s.Lookup(ctx, j.ID, j.Revision, nil, hk); e != nil || f.count() != n {
		t.Fatal("repeated lookup did not use the cache")
	}
	j = mustJob(t, s)
	if e := s.Lookup(ctx, j.ID, j.Revision, nil, Query{"HK", "artist", true}); e != nil || f.count() != n+1 {
		t.Fatal("retry did not bypass the cache")
	}
	// A compilation's album artist comes from its release, with per-disc totals.
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, nil, 3001); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Default("ALBUMARTIST") != "Various Artists" || j.Default("DISCNUMBER") != "2/2" || j.Default("TRACKNUMBER") != "4/20" || j.Shown("ALBUM") != "My album" || j.Default("ALBUM") != "Hits Compilation" {
		t.Fatalf("compilation selection: %+v drafts %v", j.Selected, j.Draft)
	}
	if e := s.Select(ctx, j.ID, j.Revision, nil, 42); e == nil {
		t.Fatal("an unlisted track was accepted")
	}
	if e := s.Select(ctx, j.ID, j.Revision, nil, 1721464906); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	sel := j.Selection()
	if sel == nil || sel.Listed != 2 || sel.Total != 11 || j.Default("ALBUMARTIST") != "周杰倫" || j.Default("TRACKNUMBER") != "3/11" || j.Shown("ALBUM") != "My album" {
		t.Fatalf("selection: %+v", sel)
	}
	// Candidate evidence replaces the written note; the manual album stays manual.
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	if e := s.Approve(j.ID, j.Revision, m, "", false); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.FieldSources["ALBUM"] != "manual" || j.FieldSources["ALBUMARTIST"] != "iTunes" || j.FieldSources["TITLE"] != "iTunes" || j.Draft != nil || j.Lookup != nil || j.Query != nil || j.DraftNote != "" || j.Selected == nil {
		t.Fatalf("approval provenance: %v", j.FieldSources)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	got, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if e != nil {
		t.Fatal(e)
	}
	want := map[string]string{"TITLE": "晴天", "ARTIST": "周杰倫", "ALBUM": "My album", "ALBUMARTIST": "周杰倫", "DISCNUMBER": "1/1", "TRACKNUMBER": "3/11"}
	for k, v := range want {
		if got.Value(k) != v {
			t.Fatalf("published %s=%q, want %q", k, got.Value(k), v)
		}
	}
	if after, _ := fileHash(src); after != before {
		t.Fatal("source bytes changed")
	}
	events, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	var lookups int
	for _, v := range events {
		if strings.Contains(v.Message, "晴天") || strings.Contains(v.Message, "My album") || strings.Contains(v.Message, "itunes") {
			t.Fatalf("history recorded query, tag or address text: %s", v.Message)
		}
		if strings.HasPrefix(v.Message, "Lookup ") {
			lookups++
		}
	}
	if lookups != 3 {
		t.Fatalf("expected three recorded lookups, got %d", lookups)
	}
}

func TestLookupFailuresKeepProposalAndCorrections(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, src := lookupSource(t, s, f)
	ctx := context.Background()
	hk := Query{Store: "HK", By: "artist"}
	if e := s.Lookup(ctx, j.ID, j.Revision, map[string]string{"ALBUMARTIST": "Manual credit"}, hk); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, nil, 1721464906); e != nil {
		t.Fatal(e)
	}
	failures := []struct {
		name, want string
		requests   int
		reply      func(w http.ResponseWriter, r *http.Request) bool
	}{
		{"unavailable", "unavailable (HTTP 503)", 2, func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(503); return true }},
		{"refused", "refused the request (HTTP 403)", 1, func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(403); return true }},
		{"malformed", "could not be read", 1, func(w http.ResponseWriter, r *http.Request) bool { w.Write([]byte(`{"results": "x"`)); return true }},
	}
	for _, c := range failures {
		f.mu.Lock()
		f.reply = c.reply
		f.mu.Unlock()
		n := f.count()
		j = mustJob(t, s)
		if e := s.Lookup(ctx, j.ID, j.Revision, nil, Query{"HK", "artist", true}); e != nil {
			t.Fatal(c.name, e)
		}
		j = mustJob(t, s)
		if f.count()-n != c.requests || !strings.Contains(j.Lookup.Failure, c.want) || len(j.Lookup.Candidates) != 3 || j.Selection() == nil || j.Shown("ALBUMARTIST") != "Manual credit" {
			t.Fatalf("%s: %d requests, %+v", c.name, f.count()-n, j.Lookup)
		}
		if strings.Contains(j.Message, "晴天") || strings.Contains(j.Message, "search?") {
			t.Fatalf("%s: message exposes the query: %s", c.name, j.Message)
		}
	}
	// No match is a result: the list empties, the chosen candidate stays.
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		w.Write([]byte(`{"resultCount":0,"results":[]}`))
		return true
	}
	f.mu.Unlock()
	j = mustJob(t, s)
	if e := s.Lookup(ctx, j.ID, j.Revision, nil, Query{"JP", "artist", true}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if len(j.Lookup.Candidates) != 0 || j.Lookup.Failure != "" || !strings.Contains(j.Message, "no songs found") || j.Selection() == nil {
		t.Fatalf("no match: %+v %s", j.Lookup, j.Message)
	}
	// Title and album search; a release that does not list the track is refused.
	f.mu.Lock()
	f.reply = nil
	f.mu.Unlock()
	if e := s.Lookup(ctx, j.ID, j.Revision, map[string]string{"ALBUM": "葉惠美"}, Query{Store: "HK", By: "album"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if f.last().Get("term") != "晴天 葉惠美" || !j.Lookup.Candidates[0].AlbumMatch {
		t.Fatalf("title and album search: %v", f.last())
	}
	if e := s.Select(ctx, j.ID, j.Revision, nil, 2001); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if !strings.Contains(j.Lookup.Failure, "does not include the chosen track") || j.Selection().TrackID != 1721464906 || j.Shown("ALBUMARTIST") != "Manual credit" {
		t.Fatal("a release without the chosen track replaced the selection or the corrections")
	}
	// Once the provider lists the track, Retry lookup and a new choice recover:
	// the rejected release is not reused from the cache.
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/lookup" || r.URL.Query().Get("id") != "2000" {
			return false
		}
		json.NewEncoder(w).Encode(map[string]any{"results": []any{
			map[string]any{"wrapperType": "collection", "collectionId": 2000, "artistName": "周杰倫", "collectionName": "2004無與倫比演唱會 (Live)", "trackCount": 25},
			map[string]any{"wrapperType": "track", "kind": "song", "trackId": 2001, "collectionId": 2000, "trackName": "晴天 (Live)", "artistName": "周杰倫",
				"collectionName": "2004無與倫比演唱會 (Live)", "discNumber": 2, "discCount": 2, "trackNumber": 5, "trackCount": 12, "trackTimeMillis": 300000}}})
		return true
	}
	f.mu.Unlock()
	j = mustJob(t, s)
	if e := s.Lookup(ctx, j.ID, j.Revision, form(j), Query{"HK", "album", true}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, form(j), 2001); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if sel := j.Selection(); sel == nil || sel.TrackID != 2001 || j.Default("TRACKNUMBER") != "5/12" || j.Shown("ALBUMARTIST") != "Manual credit" {
		t.Fatalf("corrected release was not used after Retry lookup: %s", j.Lookup.Failure)
	}
	f.mu.Lock()
	f.reply = nil
	f.mu.Unlock()
	// A result that arrives after the review changed is discarded. The provider
	// call runs without the store lock, or this change would wait forever.
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if e := s.Action(j.ID, "skip"); e != nil {
			t.Error(e)
		}
		return false
	}
	f.mu.Unlock()
	if e := s.Lookup(ctx, j.ID, j.Revision, nil, Query{"US", "artist", true}); e == nil || !strings.Contains(e.Error(), "discarded") {
		t.Fatalf("stale result accepted: %v", e)
	}
	f.mu.Lock()
	f.reply = nil
	f.mu.Unlock()
	j = mustJob(t, s)
	if j.State != "skipped" || j.Lookup.Store != "HK" {
		t.Fatal("discarded result was saved")
	}
	// A new source version clears lookup evidence and drafts.
	if e := s.Action(j.ID, "review"); e != nil {
		t.Fatal(e)
	}
	if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"晴天"}, "ARTIST": {"周杰倫"}, "COMMENT": {"new version"}}, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Lookup != nil || j.Selected != nil || j.Draft != nil {
		t.Fatal("old lookup evidence survived a new source version")
	}
	m := Metadata{Tags: map[string][]string{"TITLE": {"晴天"}, "ARTIST": {"周杰倫"}, "ALBUM": {"葉惠美"}, "ALBUMARTIST": {"周杰倫"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"3/11"}}}
	if e := s.Approve(j.ID, j.Revision, m, "", false); e == nil {
		t.Fatal("approval without evidence accepted after the source changed")
	}
}

func TestITunesRateLimit(t *testing.T) {
	f := newFakeITunes(t)
	c := NewITunes(f.URL)
	c.limit, c.window = 2, 300*time.Millisecond
	start := time.Now()
	for i := 0; i < 3; i++ {
		if _, _, e := c.Search(context.Background(), "HK", fmt.Sprint("term ", i), false); e != nil {
			t.Fatal(e)
		}
	}
	if time.Since(start) < 300*time.Millisecond {
		t.Fatal("third call inside the window was not delayed")
	}
	// After an idle period longer than several windows, the limit still applies
	// to new calls: old reservations must not make room in the past.
	time.Sleep(time.Second)
	start = time.Now()
	for i := 0; i < 3; i++ {
		if _, _, e := c.Search(context.Background(), "HK", fmt.Sprint("idle ", i), false); e != nil {
			t.Fatal(e)
		}
	}
	if time.Since(start) < 290*time.Millisecond {
		t.Fatalf("after idle, three calls took %v inside one window", time.Since(start))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	c.Search(ctx, "HK", "a", false)
	_, _, e := c.Search(ctx, "HK", "b", false)
	var provider *ProviderError
	if !errors.As(e, &provider) || !strings.Contains(e.Error(), "limit") {
		t.Fatalf("a call beyond the deadline was not refused: %v", e)
	}
}

// form is the full set of core fields a browser submits for the job as shown.
func form(j Job) map[string]string {
	values := map[string]string{}
	for _, k := range Core {
		values[k] = j.Shown(k)
	}
	return values
}

// A manual value stays a manual correction while it is submitted unchanged,
// even when a chosen candidate happens to propose the same value.
func TestManualCorrectionSurvivesCandidateChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	ctx := context.Background()
	values := form(j)
	values["ALBUM"] = "葉惠美"
	if e := s.Lookup(ctx, j.ID, j.Revision, values, Query{Store: "HK", By: "artist"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, form(j), 1721464906); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, form(j), 3001); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Selection().TrackID != 3001 || j.Shown("ALBUM") != "葉惠美" || j.Draft["ALBUM"] != "葉惠美" {
		t.Fatalf("manual album was replaced by the next candidate: shown %q, draft %v", j.Shown("ALBUM"), j.Draft)
	}
	// Changing the field to the candidate's value removes the correction.
	values = form(j)
	values["ALBUM"] = "Hits Compilation"
	if e := s.Lookup(ctx, j.ID, j.Revision, values, Query{Store: "HK", By: "artist"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if _, ok := j.Draft["ALBUM"]; ok || j.Shown("ALBUM") != "Hits Compilation" {
		t.Fatalf("a deliberate return to the proposal kept the correction: %v", j.Draft)
	}
}
