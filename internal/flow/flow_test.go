package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

var sourceFLAC struct {
	sync.Mutex
	data []byte
}

func source(t *testing.T, s *Store, ext string) string {
	t.Helper()
	p := filepath.Join(s.InputPath, "Artist", "Album", "03 Track."+ext)
	if e := os.MkdirAll(filepath.Dir(p), 0700); e != nil {
		t.Fatal(e)
	}
	if ext == "flac" {
		sourceFLAC.Lock()
		defer sourceFLAC.Unlock()
		if sourceFLAC.data != nil {
			f, e := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
			if e != nil {
				t.Fatal(e)
			}
			_, e = f.Write(sourceFLAC.data)
			if closeErr := f.Close(); e == nil {
				e = closeErr
			}
			if e != nil {
				t.Fatal(e)
			}
			return p
		}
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
	if ext == "flac" {
		var e error
		sourceFLAC.data, e = os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
	}
	return p
}

func TestSourceFLACFixtureIsolation(t *testing.T) {
	first := source(t, &Store{InputPath: t.TempDir()}, "flac")
	second := source(t, &Store{InputPath: t.TempDir()}, "flac")
	original, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(first, map[string][]string{"TITLE": {"changed"}}, 0); err != nil {
		t.Fatal(err)
	}
	changed, err := os.ReadFile(first)
	if err != nil || bytes.Equal(changed, original) {
		t.Fatalf("fixture edit did not change bytes: %v", err)
	}
	third := source(t, &Store{InputPath: t.TempDir()}, "flac")
	for _, path := range []string{second, third} {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, original) {
			t.Fatalf("fixture changed after editing another file: %v", err)
		}
	}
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
			if e = s.Approve(j.ID, j.Revision, m, "", false, false, false, true, j.Profile); e == nil {
				t.Fatal("missing identity evidence accepted")
			}
			if e = s.Approve(j.ID, j.Revision, m, "Synthetic release material and listening check; no catalogue identifier.", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			delete(m.Tags, "MUSICBRAINZ_TRACKID")
			if e = s.Approve(j.ID, j.Revision, m, "duplicate", false, false, false, true, j.Profile); e == nil {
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
			if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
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
			if e = s.Action(j.ID, j.Revision, "rebuild"); e == nil {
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
	if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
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
	if e := s.Action(j.ID, j.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	m := metadata()
	m.Tags["TITLE"] = []string{"Saved correction"}
	if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e != nil {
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
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "New release material", false, false, false, true, j.Profile); e == nil {
		t.Fatal("corrections carried without identity confirmation")
	}
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and edition", true, false, false, true, j.Profile); e != nil {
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
			if e := s.Approve(j.ID, j.Revision, metadata(), "Manual release check", false, false, false, true, j.Profile); e != nil {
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
			if e := s.Action(j.ID, j.Revision, "retry"); e == nil {
				t.Fatal("external edit/deletion was accepted")
			}
			if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
				t.Fatal("external changes were automatically replaced")
			}
		})
	}
}

// Retaining keeps an edited file and does not recreate a deleted one. It
// applies only to the state the administrator saw; later edits hold again, and
// a later rebuild keeps the retained bytes in private staging.
func TestRetainExternalOutputChanges(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, metadata(), "Manual release check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || len(j.Owned) != 2 {
		t.Fatal(j.Message)
	}
	audio, sidecar := j.Owned[0].Path, j.Owned[1].Path
	edit := func(text string) {
		t.Helper()
		if e := s.output.WriteFile(audio, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	seen := func() (Job, []string) {
		t.Helper()
		current, checks, e := s.Outputs(t.Context(), j.ID)
		if e != nil {
			t.Fatal(e)
		}
		var hashes []string
		for _, c := range checks {
			hashes = append(hashes, c.Current)
		}
		return current, hashes
	}
	edit("first edit")
	if e := s.output.Remove(sidecar); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j, hashes := seen()
	if j.State != "held" || hashes[1] != "" || hashes[0] == j.Owned[0].Hash {
		t.Fatalf("%s %v", j.State, hashes)
	}
	// A further edit after the check refuses the retain request.
	edit("second edit")
	if e := s.Retain(j.ID, j.Revision, hashes); e == nil {
		t.Fatal("retained a state the administrator did not see")
	}
	j, hashes = seen()
	if e := s.Retain(j.ID, j.Revision-1, hashes); e == nil {
		t.Fatal("stale revision accepted")
	}
	if e := s.Retain(j.ID, j.Revision, hashes); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if j.State != "published" || len(j.Owned) != 1 || j.Owned[0] != (OwnedFile{audio, hashes[0], true}) {
		t.Fatalf("retained state not saved: %s %v", j.State, j.Owned)
	}
	if b, e := s.output.ReadFile(audio); e != nil || string(b) != "second edit" {
		t.Fatal("retained file changed")
	}
	if _, e := s.output.Stat(sidecar); !os.IsNotExist(e) {
		t.Fatal("deleted file recreated")
	}
	if e := s.Retain(j.ID, j.Revision, hashes); e == nil {
		t.Fatal("retained a track that is not held")
	}
	// An edit of the retained file holds the rebuild.
	edit("third edit")
	if e := s.Action(j.ID, j.Revision, "rebuild"); e == nil || mustJob(t, s).State != "held" {
		t.Fatal("rebuild accepted a further edit")
	}
	j, hashes = seen()
	if e := s.Retain(j.ID, j.Revision, hashes); e != nil {
		t.Fatal(e)
	}
	// An edit after the rebuild is queued holds before any file changes.
	j = mustJob(t, s)
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	edit("fourth edit")
	if j = runJob(t, s); j.State != "held" || j.Pending != nil {
		t.Fatalf("processing accepted a further edit: %s", j.Message)
	}
	if b, e := s.output.ReadFile(audio); e != nil || string(b) != "fourth edit" {
		t.Fatal("edited file replaced")
	}
	j, hashes = seen()
	if e := s.Retain(j.ID, j.Revision, hashes); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); j.State != "published" || len(j.Owned) != 2 || j.Owned[0].External {
		t.Fatalf("rebuild after retain: %s", j.Message)
	}
	if e := checkOwned(s.output, j.Owned); e != nil {
		t.Fatal(e)
	}
	var kept bool
	filepath.WalkDir(filepath.Join(s.OutputPath, ".staging"), func(p string, d os.DirEntry, e error) error {
		if b, err := os.ReadFile(p); e == nil && err == nil && string(b) == "fourth edit" {
			kept = true
		}
		return e
	})
	if !kept {
		t.Fatal("rebuild removed retained external bytes")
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
			// The old audio holds retained external bytes; the old sidecar does not.
			old := []OwnedFile{{Path: "library/track.m4a", Hash: write("library/track.m4a", "old retained external audio"), External: true}, {Path: "library/track.lrc", Hash: write("library/track.lrc", "old timed lyrics")}}
			next := []NewFile{{"library/track.m4a", write(".staging/job/audio.m4a", audio(t, metadata().Tags)), ".staging/job/audio.m4a"}, {"library/track.txt", write(".staging/job/lyrics.txt", "new plain lyrics"), ".staging/job/lyrics.txt"}}
			journal := Journal{Old: old, New: next, Directory: ".staging/job"}
			if e := preflight(s.output, journal); e != nil {
				t.Fatal(e)
			}
			m := metadata()
			if e := s.input.WriteFile("track.flac", []byte("approved source"), 0600); e != nil {
				t.Fatal(e)
			}
			sourceHash, e := rootHash(s.input, "track.flac")
			if e != nil {
				t.Fatal(e)
			}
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
				if e := s.Action(j.ID, j.Revision, "retry"); e == nil {
					t.Fatal("retry accepted an unknown journal approval")
				}
				// The owned files differ from the record, but the journal still needs them.
				if e := s.Retain(j.ID, mustJob(t, s).Revision, []string{next[0].Hash, ""}); e == nil || !strings.Contains(e.Error(), "journal is pending") {
					t.Fatal("retained outputs of a pending journal:", e)
				}
				if e := checkOwned(s.output, []OwnedFile{{Path: next[0].Stage, Hash: old[0].Hash}, {Path: ".staging/job/obsolete-1", Hash: old[1].Hash}, {Path: next[0].Path, Hash: next[0].Hash}, {Path: next[1].Path, Hash: next[1].Hash}}); e != nil {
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
			if e := checkOwned(s.output, []OwnedFile{{Path: next[0].Stage, Hash: old[0].Hash}}); e != nil {
				t.Fatal("replaced external bytes were removed:", e)
			}
			if _, e := s.output.Stat(".staging/job/obsolete-1"); !os.IsNotExist(e) {
				t.Fatal("retired owned sidecar was not cleaned up")
			}
		})
	}
}
func TestInterruptedPublicationDoesNotRestoreExternalDeletion(t *testing.T) {
	for _, deleted := range []string{"new-output", "obsolete-output", "owned-output"} {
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
			j := Journal{Directory: ".staging/job", New: []NewFile{{"library/new.m4a", h, ".staging/job/audio"}}, Old: []OwnedFile{{Path: "library/old.txt", Hash: oldHash}}}
			flags := uint(unix.RENAME_NOREPLACE)
			if deleted == "owned-output" {
				j.New[0].Path = j.Old[0].Path
				flags = unix.RENAME_EXCHANGE
			}
			if e := move(s.output, ".staging/job/audio", j.New[0].Path, flags); e != nil {
				t.Fatal(e)
			}
			path := j.New[0].Path
			if deleted == "obsolete-output" {
				path = "library/old.txt"
			}
			if e := s.output.Remove(path); e != nil {
				t.Fatal(e)
			}
			var hold safetyHold
			e := publish(s.output, j)
			if !errors.As(e, &hold) {
				t.Fatalf("external deletion was not held: %v", e)
			}
			var pathErr *os.PathError
			if !errors.Is(e, os.ErrNotExist) || !errors.As(e, &pathErr) {
				t.Fatalf("external deletion lost its cause: %v", e)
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
	j := Journal{Old: []OwnedFile{{Path: "library/a.mp3", Hash: old}}, New: []NewFile{{"library/a.mp3", next, ".staging/job/a.mp3"}}, Directory: ".staging/job"}
	if e := s.output.WriteFile("library/a.mp3", []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	// Simulate an external write after the preflight check and before exchange.
	if e := move(s.output, ".staging/job/a.mp3", "library/a.mp3", unix.RENAME_EXCHANGE); e != nil {
		t.Fatal(e)
	}
	var hold safetyHold
	if e := publish(s.output, j); !errors.As(e, &hold) {
		t.Fatalf("external edit was not held during recovery: %v", e)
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
	var hold safetyHold
	if e := preflight(s.output, Journal{New: []NewFile{{Path: "library/escape/outside.mp3"}}}); !errors.As(e, &hold) {
		t.Fatalf("output symbolic link was not held: %v", e)
	}
	b, e := os.ReadFile(outside)
	if e != nil || string(b) != "private bytes" {
		t.Fatal("outside file changed")
	}
}

// A path can be swapped after any earlier check, so the open itself must refuse
// symbolic links in every component and must not block on a FIFO.
func TestReadsRefuseSwappedPaths(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	in := s.InputPath
	if e := os.MkdirAll(filepath.Join(in, "a"), 0700); e != nil {
		t.Fatal(e)
	}
	for p, text := range map[string]string{"a/track.mp3": "source", "a/target.mp3": "target", "a/track.lrc": "[00:01.00]line"} {
		if e := os.WriteFile(filepath.Join(in, p), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, e := range []error{
		unix.Mkfifo(filepath.Join(in, "a/fifo.mp3"), 0600),
		unix.Mkfifo(filepath.Join(in, "a/track.txt"), 0600),
		os.Symlink("target.mp3", filepath.Join(in, "a/link.mp3")),
		os.Symlink("a", filepath.Join(in, "b")),
		s.output.WriteFile("library/kept.m4a", []byte("output"), 0600),
		unix.Mkfifo(filepath.Join(s.OutputPath, "library/fifo.m4a"), 0600),
		s.output.Symlink("kept.m4a", "library/link.m4a"),
	} {
		if e != nil {
			t.Fatal(e)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for p, want := range map[string]string{"a/fifo.mp3": "expected a regular file", "a/link.mp3": "symbolic links", "b/track.mp3": "symbolic links", "a/missing.mp3": "no such file"} {
			_, e := copySource(s.input, p, filepath.Join(t.TempDir(), "copy"))
			var hold safetyHold
			if !errors.As(e, &hold) || !strings.Contains(e.Error(), want) {
				t.Errorf("copy %s: %v, want hold with %q", p, e, want)
			}
			if p == "a/missing.mp3" {
				wrapped := fmt.Errorf("Source copy: %w", e)
				var path *os.PathError
				if !errors.Is(wrapped, os.ErrNotExist) || !errors.As(wrapped, &path) || path.Path != p {
					t.Errorf("missing source lost its cause: %v", wrapped)
				}
			}
		}
		if h, e := copySource(s.input, "a/track.mp3", filepath.Join(t.TempDir(), "copy")); e != nil || h != digestText("source") {
			t.Errorf("regular source not copied: %v", e)
		}
		// A missing destination directory is not a missing source.
		_, e := copySource(s.input, "a/track.mp3", filepath.Join(t.TempDir(), "missing", "copy"))
		var hold safetyHold
		if !errors.Is(e, os.ErrNotExist) || errors.As(e, &hold) {
			t.Errorf("temporary copy failure was not technical: %v", e)
		}
		if f := lyricFiles(s.input, "a/track.mp3"); f[0].Text == "" || !strings.Contains(f[1].Problem, "regular file") {
			t.Errorf("lyric files: %+v", f)
		}
		if f := lyricFiles(s.input, "b/track.mp3"); !strings.Contains(f[0].Problem, "symbolic links") {
			t.Errorf("lyric file through a linked folder: %+v", f)
		}
		checks := observe(s.output, []OwnedFile{{Path: "library/kept.m4a"}, {Path: "library/fifo.m4a"}, {Path: "library/link.m4a"}, {Path: "library/gone.m4a"}})
		if checks[0].Current != digestText("output") || !strings.Contains(checks[1].Problem, "regular file") || !strings.Contains(checks[2].Problem, "symbolic links") || checks[3].Current != "" || checks[3].Problem != "" {
			t.Errorf("output checks: %+v", checks)
		}
		if checkOwned(s.output, []OwnedFile{{Path: "library/fifo.m4a", Hash: digestText("output")}}) == nil {
			t.Error("FIFO accepted as owned output")
		}
		// Exchange the regular source with an internal link or a FIFO while it is read.
		for _, other := range []string{"a/link.mp3", "a/fifo.mp3"} {
			stop := make(chan struct{})
			swapped := make(chan struct{})
			go func() {
				defer close(swapped)
				for {
					select {
					case <-stop:
						return
					default:
						_ = unix.Renameat2(unix.AT_FDCWD, filepath.Join(in, "a/track.mp3"), unix.AT_FDCWD, filepath.Join(in, other), unix.RENAME_EXCHANGE)
					}
				}
			}()
			for range 5000 {
				if h, e := rootHash(s.input, "a/track.mp3"); e == nil && h != digestText("source") {
					t.Errorf("read through %s", other)
					break
				}
			}
			close(stop)
			<-swapped
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a read blocked on a FIFO")
	}
}
func digestText(s string) string {
	h, _ := digest(strings.NewReader(s))
	return h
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
	if e = s.Approve(first.ID, first.Revision, metadata(), "Release material", false, false, false, true, first.Profile); e != nil {
		t.Fatal(e)
	}
	if e = s.SetSettings(0, true); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
		t.Fatal("pause did not stop new work")
	}
	first, e = s.Get(first.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Action(first.ID, first.Revision, "cancel"); e != nil {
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
	if e = s.Action(first.ID, first.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	first, e = s.Get(first.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(first.ID, first.Revision, metadata(), "Same recording and edition", true, false, false, true, first.Profile); e != nil {
		t.Fatal(e)
	}
	correction := metadata()
	correction.Tags["ALBUM"] = []string{"Different album credit"}
	if e = s.Approve(second.ID, second.Revision, correction, "Release material", false, false, false, true, second.Profile); e == nil {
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
	if e := s.Approve(j.ID, j.Revision, metadata(), "Release material", false, false, false, true, 7); e != nil {
		t.Fatal(e)
	}
	staging := filepath.Join(s.OutputPath, ".staging")
	if e := os.Rename(staging, staging+".offline"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "failed" {
		t.Fatalf("expected technical failure: %s", j.Message)
	}
	if e := s.SetSettings(1, false); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(staging+".offline", staging); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if got := mustJob(t, s); got.Profile != 7 || !reflect.DeepEqual(got.Approved, j.Approved) || s.Settings().Profile != 1 {
		t.Fatal("restart changed the saved mono approval or settings")
	}
	if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Profile != 7 || !strings.HasSuffix(j.Owned[0].Path, ".m4a") {
		t.Fatal("retry silently used a profile that was not approved", j.Message)
	}
	info, e := inspect(t.Context(), filepath.Join(s.OutputPath, j.Owned[0].Path))
	if e != nil || info.Channels != 1 {
		t.Fatal("retry did not keep the mono approval", info, e)
	}
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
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
		outcome[2].State != "published" || outcome[2].Profile != 7 || !strings.HasSuffix(outcome[2].Outputs[0], ".m4a") ||
		outcome[3].State != "published" || outcome[3].Profile != 1 || !strings.HasSuffix(outcome[3].Outputs[0], ".mp3") ||
		outcome[3].SourceHash != j.SourceHash || !j.FullHistory || !queued["Retry"] || !queued["Rebuild"] {
		t.Fatalf("history lost an attempt or its context: %+v %v", outcome, queued)
	}
	info, e = inspect(t.Context(), filepath.Join(s.OutputPath, j.Owned[0].Path))
	if e != nil || info.Channels != 2 {
		t.Fatal("explicit rebuild did not use the new stereo profile", info, e)
	}
	if hash, e := fileHash(src); e != nil || hash != j.ApprovedSourceHash {
		t.Fatal("retry or rebuild changed source bytes", e)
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
		if e != nil || info.Codec != strings.ToLower(p.Codec()) || info.Rate != p.Rate || info.Channels != p.Channels || filepath.Ext(out) != "."+p.Format || !strings.Contains(summary, p.Summary()) {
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
			if e := s.Approve(j.ID, j.Revision, metadata(), "Original synthetic release", false, false, false, true, j.Profile); e != nil {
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
			j = mustJob(t, s)
			if e = s.Action(j.ID, j.Revision, "retry"); e == nil {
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
			if e = s.Approve(j.ID, j.Revision, *j.Approved, "Original recording restored and checked", true, false, false, true, j.Profile); e != nil {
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

// A different recording or edition at the same path starts from the new
// source and carries only selected corrections. Decision and approval are
// separate, bound to the review revision and current source version, and the
// published copy stays until its replacement is validated.
func TestDifferentIdentityReview(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	write := func(tags map[string][]string) {
		t.Helper()
		if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
			t.Fatal(e)
		}
	}
	scan := func() Job {
		t.Helper()
		if _, e := s.Scan(context.Background()); e != nil {
			t.Fatal(e)
		}
		return mustJob(t, s)
	}
	oldTags := metadata().Tags
	oldTags["COMPOSER"] = []string{"Saved composer"}
	oldTags["MUSICBRAINZ_TRACKID"] = []string{"11111111-1111-4111-8111-111111111111"}
	write(oldTags)
	png := filepath.Join(t.TempDir(), "cover.png")
	if _, e := tool(context.Background(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=8x8", "-frames:v", "1", png); e != nil {
		t.Fatal(e)
	}
	art, e := os.ReadFile(png)
	if e != nil {
		t.Fatal(e)
	}
	if e = taglib.WriteImage(src, art); e != nil {
		t.Fatal(e)
	}
	j := scan()
	m := j.Proposed
	m.Tags["TITLE"], m.Tags["ARTIST"] = []string{"Saved title"}, []string{"Saved artist"}
	m.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Evidence: "Release material lists this recording"}}
	if e = s.Approve(j.ID, j.Revision, m, "Original release material", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || len(j.Owned) != 2 || j.Approved.ArtworkBytes == 0 {
		t.Fatalf("first publication: %s", j.Message)
	}
	if got, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path)); e != nil || got.Value("MUSICBRAINZ_TRACKID") != oldTags["MUSICBRAINZ_TRACKID"][0] {
		t.Fatalf("verified identifier not published: %v %v", got.Tags, e)
	}
	old := slices.Clone(j.Owned)
	// A different recording with its own identifier, no artwork and no lyrics.
	if _, e = tool(context.Background(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=880:duration=1", "-ac", "2", "-y", src); e != nil {
		t.Fatal(e)
	}
	newTags := metadata().Tags
	newTags["TITLE"], newTags["ARTIST"] = []string{"New recording"}, []string{"丙"}
	newTags["COMPOSER"] = []string{"New composer"}
	newTags["MUSICBRAINZ_TRACKID"] = []string{"22222222-2222-4222-8222-222222222222"}
	delete(newTags, "LYRICS")
	write(newTags)
	j = scan()
	if !j.SourceChanged() || j.Fresh() {
		t.Fatalf("changed source review: %s", j.State)
	}
	if e = s.Approve(j.ID, j.Revision, *j.Approved, "Looks fine", false, false, false, true, j.Profile); e == nil {
		t.Fatal("approved a changed source without an identity decision")
	}
	if e = s.DecideIdentity(j.ID, j.Revision, true, nil, " "); e == nil {
		t.Fatal("different identity recorded without evidence")
	}
	if e = s.DecideIdentity(j.ID, j.Revision, true, []string{"ALBUM"}, "New edition"); e == nil {
		t.Fatal("carried a value that is not a saved manual correction")
	}
	if e = s.DecideIdentity(j.ID, j.Revision, true, []string{"TITLE"}, "New edition"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if !j.Fresh() || j.Shown("TITLE") != "Saved title" || j.Shown("ARTIST") != "丙" || j.State != "review" {
		t.Fatalf("different identity review: %v %q %q", j.Fresh(), j.Shown("TITLE"), j.Shown("ARTIST"))
	}
	// Returning to the saved approval discards the decision.
	if e = s.DecideIdentity(j.ID, j.Revision, false, nil, ""); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.Fresh() || j.Draft != nil || j.Shown("ARTIST") != "Saved artist" {
		t.Fatal("same-identity review not restored")
	}
	// Neither a skip nor a decision outlives the source version it was made for.
	if e = s.DecideIdentity(j.ID, j.Revision, true, []string{"TITLE"}, "New edition"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e = s.Action(j.ID, j.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	newTags["COMMENT"] = []string{"second version"}
	write(newTags)
	if j = scan(); j.State != "review" || j.Fresh() || j.Draft != nil || j.DraftNote != "" {
		t.Fatalf("skip or decision carried to a new source version: %s", j.State)
	}
	newTags["COMMENT"] = []string{"third version"}
	write(newTags)
	if e = s.DecideIdentity(j.ID, j.Revision, true, nil, "New edition"); e == nil {
		t.Fatal("decision accepted for an unscanned source version")
	}
	j = scan()
	rev := j.Revision
	if e = s.DecideIdentity(j.ID, rev, true, []string{"TITLE"}, "New edition"); e != nil {
		t.Fatal(e)
	}
	if e = s.DecideIdentity(j.ID, rev, true, nil, "New edition"); e == nil {
		t.Fatal("stale identity decision accepted")
	}
	j = mustJob(t, s)
	m = Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	if e = s.Approve(j.ID, rev, m, "New edition", false, false, false, true, j.Profile); e == nil {
		t.Fatal("approval from before the decision accepted")
	}
	if e = s.Approve(j.ID, j.Revision, m, "", true, false, false, true, j.Profile); e == nil {
		t.Fatal("different identity approved without evidence")
	}
	if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
		t.Fatal("the identity decision queued work")
	}
	if e = s.Approve(j.ID, j.Revision, m, "New edition", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	a := j.Approved
	if a.Value("TITLE") != "Saved title" || a.Value("ARTIST") != "丙" || a.Value("COMPOSER") != "New composer" || a.Value("MUSICBRAINZ_TRACKID") != newTags["MUSICBRAINZ_TRACKID"][0] || a.ArtworkBytes != 0 || a.Value("LYRICS") != "" || len(a.Verified) != 0 {
		t.Fatalf("old metadata or identifier verification carried to the new identity: %v %v", a.Tags, a.Verified)
	}
	if j.FieldSources["TITLE"] != "manual" || j.FieldSources["ARTIST"] != "imported" {
		t.Fatalf("field sources: %v", j.FieldSources)
	}
	if e = checkOwned(s.output, old); e != nil || !slices.Equal(j.Owned, old) {
		t.Fatal("approval changed the published copy or its ownership:", e)
	}
	// An external edit holds the replacement; restored files publish after a restart.
	output := filepath.Join(s.OutputPath, old[0].Path)
	saved, e := os.ReadFile(output)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(output, []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); j.State != "held" || !slices.Equal(j.Owned, old) {
		t.Fatalf("external edit not held: %s", j.State)
	}
	if b, e := os.ReadFile(output); e != nil || string(b) != "external edit" {
		t.Fatal("held replacement overwrote the external edit")
	}
	if e = os.WriteFile(output, saved, 0644); e != nil {
		t.Fatal(e)
	}
	if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if j = runJob(t, s); j.State != "published" || len(j.Owned) != 1 || j.Owned[0].Path != old[0].Path {
		t.Fatalf("replacement: %s %v", j.Message, j.Owned)
	}
	if _, e = os.Stat(filepath.Join(s.OutputPath, old[1].Path)); !os.IsNotExist(e) {
		t.Fatal("previous lyric sidecar remains")
	}
	got, e := readMetadata(output)
	// The new identity's identifier was not verified, so the copy omits it.
	if e != nil || got.Value("TITLE") != "Saved title" || got.Value("COMPOSER") != "New composer" || got.Tags["MUSICBRAINZ_TRACKID"] != nil || got.ArtworkBytes != 0 || got.Value("LYRICS") != "" {
		t.Fatalf("published tags: %v %v", got.Tags, e)
	}
}

// Until release-wide approval exists, a track marked as a different identity
// still fixes the shared album of its folder: its published copy keeps the
// saved approval, even while the track is skipped.
func TestDifferentIdentityKeepsFolderGuard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	other := filepath.Join(filepath.Dir(src), "04 Track.flac")
	if e = os.WriteFile(other, data, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	jobs, e := s.List()
	if e != nil || len(jobs) != 2 {
		t.Fatal("expected two review tracks")
	}
	for _, j := range jobs {
		if e = s.Approve(j.ID, j.Revision, metadata(), "Release material", false, false, false, true, j.Profile); e != nil {
			t.Fatal(e)
		}
		if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
			t.Fatal("publication did not run")
		}
	}
	first, second := jobs[1].ID, jobs[0].ID
	secondJob, _ := s.Get(second)
	outputs := slices.Clone(secondJob.Owned)
	edition := metadata().Tags
	edition["ALBUM"] = []string{"New edition album"}
	for _, p := range []string{src, other} {
		if e = taglib.WriteTags(p, edition, taglib.Clear); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	for _, n := range []int64{first, second} {
		j, _ := s.Get(n)
		if e = s.DecideIdentity(n, j.Revision, true, nil, "New edition"); e != nil {
			t.Fatal(e)
		}
	}
	secondJob, _ = s.Get(second)
	if e = s.Action(second, secondJob.Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	j, _ := s.Get(first)
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	if e = s.Approve(first, j.Revision, m, "New edition", false, false, false, true, j.Profile); e == nil || !strings.Contains(e.Error(), "ALBUM must agree") {
		t.Fatal("new album approved while another published track keeps the old one:", e)
	}
	m.Tags["ALBUM"] = metadata().Tags["ALBUM"]
	if e = s.Approve(first, j.Revision, m, "New edition", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal("approved track did not run")
	}
	if j, _ = s.Get(first); j.State != "published" {
		t.Fatal(j.Message)
	}
	if secondJob, _ = s.Get(second); secondJob.State != "skipped" || !slices.Equal(secondJob.Owned, outputs) {
		t.Fatal("skipped different-identity track changed")
	}
	if e = checkOwned(s.output, outputs); e != nil {
		t.Fatal("skipped track's published copy changed:", e)
	}
}

// A linked source inherits approved metadata without an approved source
// version. If it changes before approval, it can still be reviewed as a
// different identity, and nothing runs until its own explicit approval.
func TestLinkedSourceChangedBeforeApproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	old := mustJob(t, s)
	m := metadata()
	m.Tags["TITLE"] = []string{"Saved title"}
	if e := s.Approve(old.ID, old.Revision, m, "Release material", false, false, false, true, old.Profile); e != nil {
		t.Fatal(e)
	}
	old = runJob(t, s)
	owned := slices.Clone(old.Owned)
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	upgrade := filepath.Join(filepath.Dir(src), "03 Track (upgrade).flac")
	if e = os.WriteFile(upgrade, data, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	jobs, _ := s.List()
	j := jobs[0]
	if e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and edition"); e != nil {
		t.Fatal(e)
	}
	tags := metadata().Tags
	tags["TITLE"] = []string{"Other recording"}
	if e = taglib.WriteTags(upgrade, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	if j, _ = s.Get(j.ID); !j.SourceChanged() || j.ApprovedSourceHash != "" {
		t.Fatalf("changed linked source not offered an identity decision: %s", j.State)
	}
	if e = s.Approve(j.ID, j.Revision, *j.Approved, "Looks fine", false, false, false, true, j.Profile); e == nil {
		t.Fatal("approved without an identity decision")
	}
	if e = s.DecideIdentity(j.ID, j.Revision, true, []string{"TITLE"}, "Different recording"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
		t.Fatal("linked source ran before its own approval")
	}
	if e = checkOwned(s.output, owned); e != nil {
		t.Fatal("published copy changed before approval:", e)
	}
	j, _ = s.Get(j.ID)
	m = Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	if e = s.Approve(j.ID, j.Revision, m, "Different recording", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal("approved linked source did not run")
	}
	if j, _ = s.Get(j.ID); j.State != "published" || j.Owned[0].Path != owned[0].Path || j.Approved.Value("TITLE") != "Saved title" {
		t.Fatalf("linked replacement: %s %v", j.Message, j.Owned)
	}
}

// Same-identity reapproval and a linked source keep the saved provenance of
// unchanged fields, even when the new source's tags hold the same values.
func TestReapprovalKeepsFieldProvenance(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	scan := func() {
		t.Helper()
		if _, e := s.Scan(context.Background()); e != nil {
			t.Fatal(e)
		}
	}
	get := func(id int64) Job {
		t.Helper()
		j, e := s.Get(id)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	scan()
	j := mustJob(t, s)
	m := j.Proposed
	m.Tags["TITLE"] = []string{"Saved title"}
	if e := s.Approve(j.ID, j.Revision, m, "Release material", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	// Historical edition provenance stays saved; an older field lacks a source.
	j.FieldSources["ALBUM"], j.FieldSources["ALBUMARTIST"], j.FieldSources["DISCNUMBER"] = "iTunes", "iTunes", "manual"
	delete(j.FieldSources, "TRACKNUMBER")
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	// The upgraded source carries the corrected title but different edition tags.
	tags := metadata().Tags
	tags["TITLE"] = []string{"Saved title"}
	tags["ALBUM"], tags["ALBUMARTIST"], tags["DISCNUMBER"], tags["TRACKNUMBER"] = []string{"New imported album"}, []string{"New imported credit"}, []string{"1/2"}, []string{"1/10"}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	scan()
	j = mustJob(t, s)
	m = *j.Approved
	m.Tags["ARTIST"] = []string{"丙"}
	if e := s.Approve(j.ID, j.Revision, m, "Same recording", true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	want := map[string]string{"TITLE": "manual", "ARTIST": "manual", "ALBUM": "iTunes", "ALBUMARTIST": "iTunes", "DISCNUMBER": "manual"}
	if j = runJob(t, s); j.State != "published" || !reflect.DeepEqual(j.FieldSources, want) {
		t.Fatalf("same-identity reapproval: %s %v", j.State, j.FieldSources)
	}
	for _, k := range []string{"ALBUM", "ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"} {
		if j.Approved.Value(k) != metadata().Value(k) {
			t.Fatal("same identity replaced saved edition field", k)
		}
	}
	approved := j.Approved
	// A linked copy with the same tags keeps the provenance too.
	data, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	upgrade := filepath.Join(filepath.Dir(src), "03 Track (upgrade).flac")
	if e = os.WriteFile(upgrade, data, 0600); e != nil {
		t.Fatal(e)
	}
	scan()
	jobs, _ := s.List()
	linked := jobs[0]
	if e = s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Same recording and edition"); e != nil {
		t.Fatal(e)
	}
	linked = get(linked.ID)
	if e = s.Approve(linked.ID, linked.Revision, *linked.Approved, "Same recording", true, false, false, true, linked.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal("linked source did not run:", e)
	}
	if linked = get(linked.ID); linked.State != "published" || !reflect.DeepEqual(linked.FieldSources, want) || !reflect.DeepEqual(linked.Approved, approved) {
		t.Fatalf("linked reapproval: %s %v", linked.State, linked.FieldSources)
	}
	// A later different identity can still carry both manual corrections, and
	// nothing else.
	tags["TITLE"] = []string{"Other recording"}
	if e = taglib.WriteTags(upgrade, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	scan()
	linked = get(linked.ID)
	if e = s.DecideIdentity(linked.ID, linked.Revision, true, []string{"ALBUMARTIST"}, "Different recording"); e == nil {
		t.Fatal("carried a provider value to a different identity")
	}
	if e = s.DecideIdentity(linked.ID, linked.Revision, true, []string{"TITLE", "ARTIST"}, "Different recording"); e != nil {
		t.Fatal(e)
	}
	linked = get(linked.ID)
	m = Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(linked.Shown(k), "\n")
	}
	if e = s.Approve(linked.ID, linked.Revision, m, "Different recording", false, false, false, true, linked.Profile); e != nil {
		t.Fatal(e)
	}
	want = map[string]string{"TITLE": "manual", "ARTIST": "manual", "ALBUM": "imported", "ALBUMARTIST": "imported", "DISCNUMBER": "imported", "TRACKNUMBER": "imported"}
	if linked = get(linked.ID); linked.Approved.Value("TITLE") != "Saved title" || !reflect.DeepEqual(linked.FieldSources, want) {
		t.Fatalf("different identity: %v", linked.FieldSources)
	}
	for _, k := range []string{"ALBUM", "ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"} {
		if linked.Approved.Value(k) != linked.Proposed.Value(k) {
			t.Fatal("different identity retained old edition field", k)
		}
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
	if e := s.Approve(j.ID, j.Revision, metadata(), "Synthetic release", false, false, false, true, j.Profile); e != nil {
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
	if e = s.Approve(j.ID, j.Revision, *j.Approved, "Same recording; synthetic frame damage", true, false, false, true, j.Profile); e != nil {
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
	if e := s.Approve(j.ID, j.Revision, metadata(), "Synthetic release", false, false, false, true, j.Profile); e != nil {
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
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "Explicit approval of the current source", true, false, false, true, j.Profile); e != nil {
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
	// Invalid required artist text still discards the song; title alone need not.
	search[3].(map[string]any)["artistName"] = "Unreadable\u0007"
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
	s.Catalogue.Base = f.URL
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

func TestLookupSimplifiedChineseFallback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("country") == "CN" {
			fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
			return true
		}
		return false
	}
	j, _ := lookupSource(t, s, f)
	q := Query{Store: SimplifiedChineseStores, By: "artist"}
	if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if f.count() != 2 || j.Lookup.Store != "HK" || len(j.Lookup.Candidates) == 0 || !reflect.DeepEqual(j.Lookup.Attempts, []LookupAttempt{{"CN", "empty"}, {"HK", "candidates returned"}, {"TW", "not attempted"}}) {
		t.Fatalf("unexpected fallback result: %+v", j.Lookup)
	}
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(http.StatusForbidden); return true }
	f.mu.Unlock()
	q.Fresh = true
	if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if f.count() != 3 || j.Lookup.Store != "HK" || len(j.Lookup.Candidates) == 0 || j.Lookup.Failure == "" || j.Lookup.Attempts[0].Status != "failed" || j.Lookup.Attempts[1].Status != "not attempted" {
		t.Fatalf("failure did not preserve earlier candidates: %+v", j.Lookup)
	}
}

func TestLookupSimplifiedChineseEmptyAndUnreadable(t *testing.T) {
	for _, unreadable := range []bool{false, true} {
		t.Run(fmt.Sprint(unreadable), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			f := newFakeITunes(t)
			f.reply = func(w http.ResponseWriter, r *http.Request) bool {
				if unreadable {
					fmt.Fprint(w, `{"resultCount":1,"results":[{"wrapperType":"track","kind":"song","trackId":1}]}`)
				} else {
					fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
				}
				return true
			}
			j, _ := lookupSource(t, s, f)
			q := Query{Store: SimplifiedChineseStores, By: "artist"}
			if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if unreadable {
				if f.count() != 1 || j.Lookup.Failure == "" || j.Lookup.Attempts[0].Status != "failed" {
					t.Fatalf("unreadable result treated as empty: %+v", j.Lookup)
				}
				return
			}
			if f.count() != 3 || j.Lookup.Failure != "" || j.Lookup.Attempts[2].Status != "empty" {
				t.Fatalf("empty search: %+v", j.Lookup)
			}
			if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil || f.count() != 3 {
				t.Fatalf("empty results were not cached: %v, %d requests", err, f.count())
			}
			j = mustJob(t, s)
			q.Fresh = true
			if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil || f.count() != 6 {
				t.Fatalf("retry did not bypass each cache: %v, %d requests", err, f.count())
			}
		})
	}
}

func TestLookupSimplifiedChineseStopsWhenReviewChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	started, release := make(chan struct{}), make(chan struct{})
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		close(started)
		<-release
		fmt.Fprint(w, `{"resultCount":0,"results":[]}`)
		return true
	}
	j, _ := lookupSource(t, s, f)
	done := make(chan error, 1)
	go func() {
		done <- s.Lookup(context.Background(), j.ID, j.Revision, nil, Query{Store: SimplifiedChineseStores, By: "artist"})
	}()
	<-started
	current := mustJob(t, s)
	if err := s.SaveDraft(current.ID, current.Revision, map[string]string{"ALBUM": "Changed review"}); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err == nil || f.count() != 1 {
		t.Fatalf("stale lookup continued: %v, %d requests", err, f.count())
	}
	if got := mustJob(t, s); got.Lookup != nil || got.Draft["ALBUM"] != "Changed review" {
		t.Fatalf("stale lookup changed the review: %+v", got.Lookup)
	}
}

func TestLookupRejectsInvalidAndAmbiguousResults(t *testing.T) {
	for _, body := range []string{
		`{"results":[{}]}`,
		`{"results":[{"wrapperType":"unexpected"}]}`,
		`{"results":[{"wrapperType":"track","kind":"song","trackId":1,"collectionId":1,"trackName":"Song","artistName":"Artist","collectionName":"One"},{"wrapperType":"track","kind":"song","trackId":1,"collectionId":2,"trackName":"Song","artistName":"Artist","collectionName":"Two"}]}`,
	} {
		t.Run(body, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			f := newFakeITunes(t)
			f.reply = func(w http.ResponseWriter, r *http.Request) bool { fmt.Fprint(w, body); return true }
			j, _ := lookupSource(t, s, f)
			q := Query{Store: SimplifiedChineseStores, By: "artist"}
			if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if f.count() != 1 || j.Lookup.Failure == "" || j.Lookup.Attempts[0].Status != "failed" {
				t.Fatalf("invalid response accepted: %+v", j.Lookup)
			}
			f.mu.Lock()
			f.reply = nil
			f.mu.Unlock()
			if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, q); err != nil || f.count() != 2 {
				t.Fatalf("invalid response remained cached: %v, %d requests", err, f.count())
			}
		})
	}
}

func TestLookupSimplifiedChineseCancellationKeepsEarlierCandidates(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	started, release := make(chan struct{}), make(chan struct{})
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		close(started)
		<-release
		fmt.Fprint(w, `{"results":[]}`)
		return true
	}
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- s.Lookup(ctx, j.ID, j.Revision, nil, Query{Store: SimplifiedChineseStores, By: "artist", Fresh: true})
	}()
	<-started
	s.mu.Lock()
	close(release)
	cancel()
	s.mu.Unlock()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lookup returned %v", err)
	}
	if got := mustJob(t, s); got.Lookup.Store != "HK" || len(got.Lookup.Candidates) == 0 || f.count() != 2 {
		t.Fatalf("cancelled lookup changed earlier candidates: %+v", got.Lookup)
	}
}

func TestLookupSelectionRejectsSavedDuplicate(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	duplicate := j.Lookup.Candidates[0]
	duplicate.CollectionID++
	j.Lookup.Candidates = append(j.Lookup.Candidates, duplicate)
	s.mu.Lock()
	err := s.save(&j)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(context.Background(), j.ID, j.Revision, nil, duplicate.TrackID); err == nil || f.count() != 1 {
		t.Fatalf("ambiguous candidate reached collection lookup: %v, %d requests", err, f.count())
	}
}

func TestLookupSelectionRejectsUnscannedSourceChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, src := lookupSource(t, s, f)
	if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := os.WriteFile(src, []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Select(context.Background(), j.ID, j.Revision, nil, j.Lookup.Candidates[0].TrackID); err == nil || f.count() != 1 {
		t.Fatalf("changed source reached collection lookup: %v, %d requests", err, f.count())
	}
	if got := mustJob(t, s); got.Selected != nil {
		t.Fatal("changed source received a candidate selection")
	}
}

func TestLookupMainlandChinaStorefront(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	if err := s.Lookup(context.Background(), j.ID, j.Revision, nil, Query{Store: "CN", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if f.last().Get("country") != "CN" || j.Lookup.Store != "CN" || len(j.Lookup.Candidates) == 0 || j.Lookup.Candidates[0].Store != "CN" {
		t.Fatalf("mainland China lookup lost its storefront: %+v", j.Lookup)
	}
}

func TestLookupKeepsEditionEvidenceSeparate(t *testing.T) {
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
	// Storefront edition fields remain evidence, including per-disc totals.
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, nil, 3001); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Selected.AlbumArtist != "Various Artists" || j.Selected.Value("DISCNUMBER") != "2/2" || j.Selected.Value("TRACKNUMBER") != "4/20" || j.Shown("ALBUM") != "My album" || j.Default("ALBUM") != "" {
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
	if sel == nil || sel.Listed != 2 || sel.Total != 11 || sel.AlbumArtist != "周杰倫" || sel.Value("TRACKNUMBER") != "3/11" || j.Shown("ALBUM") != "My album" {
		t.Fatalf("selection: %+v", sel)
	}
	// The incomplete candidate cannot fill missing required edition fields.
	for _, k := range []string{"ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"} {
		if j.Default(k) != "" || j.Shown(k) != "" {
			t.Fatal("candidate filled missing field", k)
		}
	}
	if s.Approve(j.ID, j.Revision, shownMetadata(j), "Booklet", false, false, false, true, j.Profile) == nil {
		t.Fatal("missing edition fields approved")
	}
	// Explicit corrections can equal candidate text, but their source is manual.
	if e := s.SaveDraft(j.ID, j.Revision, map[string]string{"ALBUMARTIST": "周杰倫", "DISCNUMBER": "1/1", "TRACKNUMBER": "3/11"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	// Candidate evidence cannot replace the written note; the manual album stays manual.
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	if e := s.Approve(j.ID, j.Revision, m, "", false, false, false, true, j.Profile); e == nil {
		t.Fatal("candidate replaced written identity evidence")
	}
	if e := s.Approve(j.ID, j.Revision, m, "Booklet and listening check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.FieldSources["ALBUM"] != "manual" || j.FieldSources["ALBUMARTIST"] != "manual" || j.FieldSources["DISCNUMBER"] != "manual" || j.FieldSources["TRACKNUMBER"] != "manual" || j.FieldSources["TITLE"] != "imported" || j.Draft != nil || j.Lookup != nil || j.Query != nil || j.DraftNote != "" || j.Selected == nil {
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
	want := map[string]string{"TITLE": j.Proposed.Value("TITLE"), "ARTIST": "周杰倫", "ALBUM": "My album", "ALBUMARTIST": "周杰倫", "DISCNUMBER": "1/1", "TRACKNUMBER": "3/11"}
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

func TestCandidateEditionFieldsStayImportedOrManual(t *testing.T) {
	for _, mode := range []string{"different", "equal", "manual candidate text"} {
		t.Run(mode, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			if err := taglib.WriteTags(src, map[string][]string{"ALBUMARTIST": {"Imported album artist"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			hash, _ := fileHash(src)
			j := priorityCandidate(t, s, mustJob(t, s), "Store title")
			j.Selected.Artist = "Store artist"
			if mode != "equal" {
				j.Selected.Album, j.Selected.AlbumArtist = "Store album", "Store album artist"
				j.Selected.Disc, j.Selected.Discs, j.Selected.Track, j.Selected.Tracks = 1, 1, 1, 1
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			keys := []string{"ALBUM", "ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"}
			for _, k := range keys {
				if j.Shown(k) != j.Proposed.Value(k) {
					t.Fatal("candidate replaced imported field", k)
				}
			}
			if mode != "equal" {
				if !strings.Contains(j.ITunesTitleProblem(), "position conflicts") || !strings.Contains(j.ITunesArtistProblem(), "position conflicts") {
					t.Fatal("candidate positions hid imported conflicts")
				}
				if s.ReviewITunesTitle(j.ID, j.Revision, artistForm(s, j), strings.Join(s.Settings().Priority, "|"), "Booklet", true) == nil || s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Booklet", true) == nil {
					t.Fatal("conflicting title or artist review accepted")
				}
			}
			want := shownMetadata(j)
			origin := "imported"
			if mode == "manual candidate text" {
				origin = "manual"
				draft := form(j)
				for _, k := range keys {
					draft[k] = j.Selected.Value(k)
					want.Tags[k] = strings.Split(draft[k], "\n")
				}
				if err := s.SaveDraft(j.ID, j.Revision, draft); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Imported edition checked", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			for _, k := range keys {
				if j.FieldSources[k] != origin || j.Approved.Value(k) != want.Value(k) || out.Value(k) != want.Value(k) {
					t.Fatal("wrong edition value or provenance", k, j.FieldSources)
				}
			}
			approved, provenance := j.Approved, j.FieldSources
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(j.Approved, approved) || !reflect.DeepEqual(j.FieldSources, provenance) {
				t.Fatal("rebuild failed or changed edition snapshot", j.Message)
			}
			if got, _ := fileHash(src); got != hash {
				t.Fatal("source changed")
			}
		})
	}
}

func TestLookupFailuresKeepProposalAndCorrections(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, src := lookupSource(t, s, f)
	if e := taglib.WriteTags(src, map[string][]string{"ALBUM": {"Imported album"}, "ALBUMARTIST": {"Imported credit"}, "DISCNUMBER": {"2/3"}, "TRACKNUMBER": {"3/12"}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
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
		if j.Shown("ALBUM") != "Imported album" || j.Shown("DISCNUMBER") != "2/3" || j.Shown("TRACKNUMBER") != "3/12" {
			t.Fatal("failed lookup replaced imported edition fields")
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
				"collectionName": "2004無與倫比演唱會 (Live)", "discNumber": 2, "discCount": 2, "trackNumber": 5, "trackCount": 12, "trackTimeMillis": 300000,
				"trackViewUrl": "https://music.apple.com/hk/album/1?i=1", "collectionViewUrl": "https://example.invalid/not-apple", "releaseDate": "2003-07-31T12:00:00Z"}}})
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
	if sel := j.Selection(); sel == nil || sel.TrackID != 2001 || sel.Value("TRACKNUMBER") != "5/12" || j.Default("TRACKNUMBER") != "3/12" || j.Shown("ALBUM") != "葉惠美" || j.Shown("ALBUMARTIST") != "Manual credit" {
		t.Fatalf("corrected release was not used after Retry lookup: %s", j.Lookup.Failure)
	}
	f.mu.Lock()
	f.reply = nil
	f.mu.Unlock()
	// A result that arrives after the review changed is discarded. The provider
	// call runs without the store lock, or this change would wait forever.
	f.mu.Lock()
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		current := mustJob(t, s)
		if e := s.Action(current.ID, current.Revision, "skip"); e != nil {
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
	if e := s.Action(j.ID, j.Revision, "review"); e != nil {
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
	if e := s.Approve(j.ID, j.Revision, m, "", false, false, false, true, j.Profile); e == nil {
		t.Fatal("approval without evidence accepted after the source changed")
	}
}

// The cache outlives a restart for an hour, keeps empty results, and drops a
// release that could not be used.
func TestITunesCacheSurvivesRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/search" {
			return false
		}
		w.Write([]byte(`{"resultCount":0,"results":[]}`))
		return true
	}
	ctx := context.Background()
	ask := func(want int) {
		t.Helper()
		s.Catalogue.Base = f.URL
		found, _, e := s.Catalogue.Search(ctx, "JP", "no match", false)
		if e != nil || len(found) != 0 {
			t.Fatal(found, e)
		}
		if _, e = s.Catalogue.Album(ctx, "HK", 1721464893, false); e != nil {
			t.Fatal(e)
		}
		if f.count() != want {
			t.Fatalf("%d requests, want %d", f.count(), want)
		}
	}
	ask(2)
	s.Close()
	s = reopen()
	ask(2)
	if e := s.Catalogue.ForgetAlbum("HK", 1721464893); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	ask(3)
	if _, e := s.db.Exec("UPDATE itunes_cache SET at=at-?", time.Hour.Nanoseconds()); e != nil {
		t.Fatal(e)
	}
	ask(5)
}

func TestITunesRateLimit(t *testing.T) {
	f := newFakeITunes(t)
	s, _ := testStore(t)
	defer s.Close()
	c := s.Catalogue
	c.Base = f.URL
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
	// The candidate's album is still a manual correction, not the default.
	values = form(j)
	values["ALBUM"] = "Hits Compilation"
	if e := s.Lookup(ctx, j.ID, j.Revision, values, Query{Store: "HK", By: "artist"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Draft["ALBUM"] != "Hits Compilation" {
		t.Fatalf("candidate-equal correction was not kept: %v", j.Draft)
	}
	// Returning to the imported value removes the correction.
	values = form(j)
	values["ALBUM"] = j.Proposed.Value("ALBUM")
	if e := s.Lookup(ctx, j.ID, j.Revision, values, Query{Store: "HK", By: "artist"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if _, ok := j.Draft["ALBUM"]; ok || j.Shown("ALBUM") != j.Proposed.Value("ALBUM") {
		t.Fatalf("a deliberate return to the imported value kept the correction: %v", j.Draft)
	}
}

const (
	mbReleaseID = "987f3e2d-22a6-4a4f-b840-c80c26b8b91a"
	mbTrack     = "22222222-2222-4222-8222-222222222222"
	mbRecording = "11111111-1111-4111-8111-111111111111"
	mbOther     = "33333333-3333-4333-8333-333333333333"
)

// fakeMusicBrainz answers release lookups like the MusicBrainz web service.
// track is the imported release track on disc 2 of 3; reply can replace an
// answer and runs while the store is unlocked.
type fakeMusicBrainz struct {
	*httptest.Server
	mu       sync.Mutex
	requests []*http.Request
	at       []time.Time
	track    map[string]any
	reply    func(w http.ResponseWriter, r *http.Request) bool
}

func newFakeMusicBrainz(t *testing.T) *fakeMusicBrainz {
	t.Helper()
	credit := func(name string) []any { return []any{map[string]any{"name": name, "joinphrase": ""}} }
	f := &fakeMusicBrainz{track: map[string]any{"id": mbTrack, "position": 3, "title": "合成曲", "length": 1000,
		"artist-credit": credit("Johann Sebastian Bach"), "recording": map[string]any{"id": mbRecording, "title": "合成曲", "artist-credit": credit("甲")}}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests, f.at = append(f.requests, r), append(f.at, time.Now())
		reply := f.reply
		f.mu.Unlock()
		if reply != nil && reply(w, r) {
			return
		}
		if r.URL.Path != "/ws/2/release/"+mbReleaseID {
			w.WriteHeader(404)
			return
		}
		medium := func(n, count int, tracks ...any) map[string]any {
			return map[string]any{"position": n, "track-count": count, "tracks": tracks}
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "title": "测试专辑",
			"artist-credit": []any{map[string]any{"name": "甲", "joinphrase": " & "}, map[string]any{"name": "乙", "joinphrase": ""}},
			"media":         []any{medium(1, 0), medium(2, 12, f.track), medium(3, 0)}})
	}))
	t.Cleanup(f.Close)
	return f
}
func (f *fakeMusicBrainz) set(k string, v any) { f.mu.Lock(); f.track[k] = v; f.mu.Unlock() }
func (f *fakeMusicBrainz) respond(reply func(w http.ResponseWriter, r *http.Request) bool) {
	f.mu.Lock()
	f.reply = reply
	f.mu.Unlock()
}
func (f *fakeMusicBrainz) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.requests) }

// MusicBrainz agreement and conflict are evidence beside the review: they
// change no field, edit or iTunes candidate, and are saved only on request
// with an explicit approval that still needs written evidence.
func TestMusicBrainzEvidenceNeedsExplicitApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	it, mb := newFakeITunes(t), newFakeMusicBrainz(t)
	s.Catalogue.Base, s.MusicBrainz.Base, s.MusicBrainz.interval = it.URL, mb.URL, 0
	// MP3 stores the recording in a UFID frame and the others in TXXX frames.
	src := source(t, s, "mp3")
	ids := map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {strings.ToUpper(mbRecording)}}
	if e := taglib.WriteTags(src, ids, 0); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, metadata(), "Release material", false, true, false, true, j.Profile); e == nil {
		t.Fatal("evidence saved before any check")
	}
	if e := s.Lookup(ctx, j.ID, j.Revision, map[string]string{"ALBUM": "My album"}, Query{Store: "HK", By: "artist"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.CheckMusicBrainz(ctx, j.ID, j.Revision-1, nil, false); e == nil || mb.count() != 0 {
		t.Fatal("stale review revision reached MusicBrainz")
	}
	check := func(fresh bool) Job {
		t.Helper()
		j := mustJob(t, s)
		if e := s.CheckMusicBrainz(ctx, j.ID, j.Revision, nil, fresh); e != nil {
			t.Fatal(e)
		}
		return mustJob(t, s)
	}
	results := func(j Job) string {
		var out []string
		for _, c := range j.MusicBrainzChecks() {
			out = append(out, c.Result)
		}
		return strings.Join(out, " ")
	}
	// A first failure has no earlier evidence to keep.
	mb.respond(func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(404); return true })
	if j = check(false); j.MusicBrainzChecks() != nil || !strings.Contains(j.Message, "No MusicBrainz evidence was received") {
		t.Fatalf("first failure: %s", j.Message)
	}
	mb.respond(nil)
	j = check(false)
	r := mb.requests[0]
	if r.URL.Path != "/ws/2/release/"+mbReleaseID || r.URL.Query().Get("inc") != "recordings artist-credits" || r.URL.Query().Get("fmt") != "json" || r.Header.Get("User-Agent") != userAgent {
		t.Fatalf("unexpected request %s %q", r.URL, r.Header.Get("User-Agent"))
	}
	// The classical composer credit on the track is shown, never mapped.
	e := j.MusicBrainz
	if results(j) != "agrees agrees agrees agrees agrees" || e.ReleaseArtist != "甲 & 乙" || e.TrackArtist != "Johann Sebastian Bach" || e.Disc != 2 || e.Media != 3 {
		t.Fatalf("agreeing evidence: %s %+v", results(j), e)
	}
	if j.Shown("ARTIST") != "甲\n乙" || j.Draft["ALBUM"] != "My album" || len(j.Lookup.Candidates) != 3 || j.State != "review" || j.Approved != nil {
		t.Fatalf("the check changed the review: %q %v", j.Shown("ARTIST"), j.Draft)
	}
	n := mb.count()
	if check(false); mb.count() != n {
		t.Fatal("repeated check did not use the cache")
	}
	if check(true); mb.count() != n+1 {
		t.Fatal("Check again did not bypass the cache")
	}
	// A different recording, position and duration are conflicts, not changes.
	mb.set("recording", map[string]any{"id": mbOther, "title": "合成曲 (Live)"})
	mb.set("position", 4)
	mb.set("length", 200000)
	j = check(true)
	if results(j) != "agrees conflicts agrees conflicts conflicts" || j.Shown("TRACKNUMBER") != "3/12" || !strings.Contains(j.Message, "3 of 5 checks conflict") {
		t.Fatalf("conflicting evidence: %s %s", results(j), j.Message)
	}
	mb.set("length", nil)
	if j = check(true); !strings.HasSuffix(results(j), "unknown") {
		t.Fatalf("null duration: %s", results(j))
	}
	// Failures keep the earlier evidence, edits and candidates. Only an
	// unavailable or busy service is retried.
	for _, c := range []struct {
		status, requests int
		want             string
	}{{503, 2, "HTTP 503"}, {404, 1, "no release"}, {200, 1, "could not be read"}} {
		mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
			w.WriteHeader(c.status)
			w.Write([]byte(`{"id": 1`))
			return true
		})
		n := mb.count()
		j = check(true)
		if mb.count()-n != c.requests || !strings.Contains(j.MusicBrainz.Failure, c.want) || j.MusicBrainz.RecordingID != mbOther || j.Draft["ALBUM"] != "My album" || len(j.Lookup.Candidates) != 3 {
			t.Fatalf("%d: %d requests, %+v", c.status, mb.count()-n, j.MusicBrainz)
		}
	}
	// A result that arrives after the review changed is discarded.
	mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		current := mustJob(t, s)
		if e := s.Action(current.ID, current.Revision, "skip"); e != nil {
			t.Error(e)
		}
		return false
	})
	if e := s.CheckMusicBrainz(ctx, j.ID, j.Revision, nil, true); e == nil || !strings.Contains(e.Error(), "discarded") {
		t.Fatalf("stale result accepted: %v", e)
	}
	mb.respond(nil)
	if j = mustJob(t, s); j.State != "skipped" || j.MusicBrainz.Number != 9 {
		t.Fatal("discarded result was saved")
	}
	// A new source version clears the evidence; invalid or missing identifiers
	// are refused before any request.
	if e := s.Action(j.ID, j.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	if e := taglib.WriteTags(src, map[string][]string{"MUSICBRAINZ_TRACKID": {"not-an-identifier"}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	n = mb.count()
	if e := s.CheckMusicBrainz(ctx, j.ID, j.Revision, nil, false); e == nil || !strings.Contains(e.Error(), "recording identifier is not one valid") || mb.count() != n || j.MusicBrainz != nil {
		t.Fatalf("invalid identifier: %v, evidence %+v", e, j.MusicBrainz)
	}
	if p := (Metadata{Tags: map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID, mbReleaseID}}}).Identifiers().Problem; !strings.Contains(p, "release identifier is not one valid") {
		t.Fatalf("two release identifiers: %q", p)
	}
	if p := (Metadata{}).Identifiers().Problem; !strings.Contains(p, "no MusicBrainz release identifier") {
		t.Fatalf("missing identifiers: %q", p)
	}
	if e := taglib.WriteTags(src, map[string][]string{"MUSICBRAINZ_TRACKID": {mbRecording}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	j = check(false)
	// Evidence never replaces the written decision. Saving it keeps every value.
	if e := s.Approve(j.ID, j.Revision, metadata(), "", false, true, false, true, j.Profile); e == nil {
		t.Fatal("MusicBrainz evidence approved without written evidence")
	}
	if e := s.Approve(j.ID, j.Revision, metadata(), "Release material", false, true, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.MusicBrainz == nil || !j.MusicBrainz.Accepted || !strings.Contains(j.Message, "MusicBrainz evidence saved: release "+mbReleaseID) || !strings.Contains(j.Message, "2 of 5 checks conflict") {
		t.Fatalf("saved evidence: %s", j.Message)
	}
	if j.Approved.Value("ARTIST") != "甲\n乙" || j.Approved.Value("TRACKNUMBER") != "3/12" || j.FieldSources["ARTIST"] != "imported" {
		t.Fatalf("approval took MusicBrainz values: %v", j.FieldSources)
	}
}

// Requests are at least one second apart; a busy answer is retried once after
// the pause it asks for, and a pause beyond the deadline fails at once.
func TestMusicBrainzRateLimit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	mb := newFakeMusicBrainz(t)
	c := s.MusicBrainz
	c.Base = mb.URL
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if _, e := c.Release(ctx, mbReleaseID, true); e != nil {
			t.Fatal(e)
		}
	}
	if gap := mb.at[1].Sub(mb.at[0]); gap < 990*time.Millisecond {
		t.Fatalf("second request after %v", gap)
	}
	// A busy answer pauses the request already waiting as well as the retry;
	// both still start one second apart.
	var busy atomic.Int32
	var paused time.Time
	mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		if busy.Add(1) > 1 {
			return false
		}
		time.Sleep(200 * time.Millisecond)
		paused = time.Now()
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(503)
		return true
	})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := c.Release(ctx, mbReleaseID, true); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	if mb.count() != 5 || mb.at[3].Sub(paused) < 1990*time.Millisecond || mb.at[4].Sub(mb.at[3]) < 990*time.Millisecond {
		t.Fatalf("%d requests; after the pause at %v, then %v apart", mb.count(), mb.at[3].Sub(paused), mb.at[4].Sub(mb.at[3]))
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, e := c.Release(short, mbReleaseID, true)
	var provider *ProviderError
	if !errors.As(e, &provider) || !strings.Contains(e.Error(), "one request per second") || mb.count() != 5 {
		t.Fatalf("a request inside the pause was not refused: %v", e)
	}
}

// A long Retry-After pause, as delay-seconds or an HTTP-date relative to the
// response Date, is kept in full: the retry beyond the deadline is refused at
// once, and so is a later request. A value too large for a Duration saturates.
func TestMusicBrainzLongRetryAfter(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	mb := newFakeMusicBrainz(t)
	c := s.MusicBrainz
	c.Base = mb.URL
	date := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, v := range []struct{ after, date, want string }{
		{"3600", "", "Wait 3600 seconds"},
		{date.Add(2 * time.Hour).Format(http.TimeFormat), date.Format(http.TimeFormat), "Wait 7200 seconds"},
		{"99999999999999999999", "", "Wait "},
	} {
		c.next = time.Time{}
		mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
			if v.date != "" {
				w.Header().Set("Date", v.date)
			}
			w.Header().Set("Retry-After", v.after)
			w.WriteHeader(429)
			return true
		})
		n := mb.count()
		for i := 0; i < 2; i++ {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			_, e := c.Release(ctx, mbReleaseID, true)
			cancel()
			if e == nil || !strings.Contains(e.Error(), "asked for a pause. "+v.want) || mb.count() != n+1 {
				t.Fatalf("Retry-After %s: %d requests, %v", v.after, mb.count()-n, e)
			}
		}
	}
}

// A release that is JSON but not readable is never cached, so a corrected
// answer is used at once, also after a restart.
func TestMusicBrainzCachesOnlyValidReleases(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	mb := newFakeMusicBrainz(t)
	ctx := context.Background()
	release := func(requests int) error {
		t.Helper()
		s.MusicBrainz.Base, s.MusicBrainz.interval = mb.URL, 0
		_, e := s.MusicBrainz.Release(ctx, mbReleaseID, false)
		if mb.count() != requests {
			t.Fatalf("%d requests, want %d", mb.count(), requests)
		}
		return e
	}
	mb.set("recording", map[string]any{"id": "not-an-identifier", "title": "合成曲"})
	if e := release(1); e == nil || !strings.Contains(e.Error(), "could not be read") {
		t.Fatalf("invalid release accepted: %v", e)
	}
	s.Close()
	s = reopen()
	mb.set("recording", map[string]any{"id": mbRecording, "title": "合成曲"})
	if e := release(2); e != nil {
		t.Fatal(e)
	}
	if e := release(2); e != nil {
		t.Fatal("corrected release was not cached:", e)
	}
}

func TestMusicBrainzReleaseMatchesRequestedIdentity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	c := s.MusicBrainz
	c.interval = 0
	var key string
	calls, id := 0, mbOther
	c.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		key = r.URL.RequestURI()
		body := fmt.Sprintf(`{"id":%q,"title":"Synthetic release"}`, id)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	if _, err := c.Release(t.Context(), mbReleaseID, true); err == nil {
		t.Error("accepted a different release from MusicBrainz")
	}
	var saved int
	if err := s.db.QueryRow("SELECT count(*) FROM musicbrainz_cache").Scan(&saved); err != nil || saved != 0 {
		t.Errorf("cached the wrong release: %d entries, error %v", saved, err)
	}
	if err := keep(s.db, "musicbrainz_cache", key, time.Now(), c.ttl, mbRelease{ID: mbOther, Title: "Older wrong release"}); err != nil {
		t.Fatal(err)
	}
	id = mbReleaseID
	for range 2 {
		release, err := c.Release(t.Context(), mbReleaseID, false)
		if err != nil || release.ID != mbReleaseID || calls != 2 {
			t.Fatalf("lookup did not replace the mismatched cache entry: %s, %d requests, %v", release.ID, calls, err)
		}
	}
}

// On-request provider operations share two slots, whichever provider they
// ask. A third waits without sending and keeps its saved draft; failed,
// cancelled and stale operations return their slots. Every wait is bounded.
func TestMetadataJobsShareTwoSlots(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for range 100 {
		done, e := s.metadataJob(stopped)
		if e == nil {
			done()
			t.Fatal("a stopped request acquired a free slot")
		}
		if !strings.Contains(e.Error(), "stopped before work began") {
			t.Fatalf("incorrect cancellation message: %v", e)
		}
	}
	if len(s.slots) != 0 {
		t.Fatal("a stopped request retained a slot")
	}
	it, mb := newFakeITunes(t), newFakeMusicBrainz(t)
	s.Catalogue.Base, s.MusicBrainz.Base, s.MusicBrainz.interval = it.URL, mb.URL, 0
	src := source(t, s, "flac")
	tags := map[string][]string{"TITLE": {"晴天"}, "ARTIST": {"周杰倫"}, "MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	// The first iTunes request and every MusicBrainz request wait; later iTunes
	// requests fail. Cleanup runs before the servers close.
	started, release := make(chan string, 4), make(chan struct{}, 1)
	t.Cleanup(func() { close(release) })
	it.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if it.count() > 1 {
			w.WriteHeader(500)
			return true
		}
		started <- "iTunes"
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return false
	}
	mb.respond(func(w http.ResponseWriter, r *http.Request) bool {
		started <- "MusicBrainz"
		<-r.Context().Done()
		return true
	})
	bounded := func(c chan error) error {
		t.Helper()
		select {
		case e := <-c:
			return e
		case <-time.After(15 * time.Second):
			t.Fatal("metadata job did not finish")
		}
		return nil
	}
	begin := func(want string, run func(Job) error) chan error {
		t.Helper()
		j, done := mustJob(t, s), make(chan error, 1)
		go func() { done <- run(j) }()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("%s answered, want %s", got, want)
			}
		case <-time.After(15 * time.Second):
			t.Fatal(want, " was not asked")
		}
		return done
	}
	query := Query{Store: "HK", By: "artist", Fresh: true}
	stale := begin("iTunes", func(j Job) error { return s.Lookup(ctx, j.ID, j.Revision, nil, query) })
	checking, cancelCheck := context.WithCancel(ctx)
	defer cancelCheck()
	cancelled := begin("MusicBrainz", func(j Job) error { return s.CheckMusicBrainz(checking, j.ID, j.Revision, nil, false) })

	j := mustJob(t, s)
	waiting, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if e := s.Lookup(waiting, j.ID, j.Revision, map[string]string{"ALBUM": "My album"}, query); e == nil || !strings.Contains(e.Error(), "stopped before work began") || it.count() != 1 {
		t.Fatalf("third job admitted: %v, %d iTunes requests", e, it.count())
	}
	if j = mustJob(t, s); j.Draft["ALBUM"] != "My album" || len(s.slots) != 2 {
		t.Fatalf("waiting job lost its draft or took a slot: %v, %d slots", j.Draft, len(s.slots))
	}
	// A waiting job is admitted only when the cancelled check returns its slot;
	// its own provider failure then returns the slot too.
	waiting, cancel = context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	failing := make(chan error, 1)
	go func() { failing <- s.Lookup(waiting, j.ID, j.Revision, nil, query) }()
	time.Sleep(200 * time.Millisecond)
	if it.count() != 1 {
		t.Fatal("a job ran without a slot")
	}
	cancelCheck()
	if e := bounded(cancelled); e == nil {
		t.Fatal("cancelled MusicBrainz check reported success")
	}
	// Release the first iTunes request so the admitted request can use the
	// same provider. Its result is stale because the review already changed.
	release <- struct{}{}
	if e := bounded(stale); e == nil || !strings.Contains(e.Error(), "discarded") {
		t.Fatalf("stale lookup result kept: %v", e)
	}
	if e := bounded(failing); e != nil || it.count() < 2 {
		t.Fatalf("waiting job not admitted: %v, %d iTunes requests", e, it.count())
	}
	if j = mustJob(t, s); j.Lookup == nil || j.Lookup.Failure == "" || len(j.Lookup.Candidates) != 0 || j.MusicBrainz != nil || len(s.slots) != 0 {
		t.Fatalf("unexpected result or slot held: %+v, %d slots", j.Lookup, len(s.slots))
	}
}

// AcoustID evidence needs an application key and a request, and is saved only
// with an explicit approval. The key and fingerprint never appear in an
// address, the saved review or its history. Results, including none and
// ambiguous ones, change no field; failures keep the earlier evidence.
func TestAcoustIDEvidenceNeedsExplicitApproval(t *testing.T) {
	const (
		key     = "synthetic-key-0123"
		acTrack = "44444444-4444-4444-8444-444444444444"
		acOther = "55555555-5555-4555-8555-555555555555"
	)
	s, _ := testStore(t)
	defer s.Close()
	var mu sync.Mutex
	var requests []*http.Request
	var forms []url.Values
	var at []time.Time
	var reply func(w http.ResponseWriter)
	ac := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		mu.Lock()
		requests, forms, at = append(requests, r), append(forms, r.PostForm), append(at, time.Now())
		answer := reply
		mu.Unlock()
		answer(w)
	}))
	defer ac.Close()
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(requests) }
	answer := func(status int, body string) {
		mu.Lock()
		reply = func(w http.ResponseWriter) {
			if status == 302 {
				w.Header().Set("Location", "/elsewhere")
			}
			w.WriteHeader(status)
			w.Write([]byte(body))
		}
		mu.Unlock()
	}
	s.AcoustID.Base = ac.URL
	ctx := context.Background()
	// One second of audio gives no fingerprint items, so it is never sent.
	short := source(t, s, "flac")
	if _, e := chromaprint(ctx, short, filepath.Join(t.TempDir(), "fingerprint")); e == nil || !strings.Contains(e.Error(), "too short") {
		t.Fatalf("empty fingerprint accepted: %v", e)
	}
	// Ten seconds of six-channel synthetic noise replace it: the scan accepts
	// up to eight channels, and the Chromaprint muxer takes at most two.
	src := filepath.Join(filepath.Dir(short), "04 Noise.flac")
	if _, e := tool(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "anoisesrc=d=10:c=pink:r=48000:seed=7", "-ac", "6", src); e != nil {
		t.Fatal(e)
	}
	tags := metadata().Tags
	tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(short); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	// Without a key nothing is sent and the rejected request saves nothing.
	if e := s.CheckFingerprint(ctx, j.ID, j.Revision, map[string]string{"ALBUM": "My album"}); e == nil || !strings.Contains(e.Error(), "not set up") || count() != 0 {
		t.Fatalf("lookup without a key: %v, %d requests", e, count())
	}
	if j = mustJob(t, s); j.Draft != nil || j.AcoustID != nil {
		t.Fatal("a request without a key saved the review")
	}
	if e := s.AcoustID.SetKey("two words"); e == nil {
		t.Fatal("invalid key accepted")
	}
	if e := s.AcoustID.SetKey(key); e != nil {
		t.Fatal(e)
	}
	if e := s.Approve(j.ID, j.Revision, metadata(), "Release material", false, false, true, true, j.Profile); e == nil {
		t.Fatal("fingerprint evidence saved before any check")
	}
	check := func(draft map[string]string) Job {
		t.Helper()
		j := mustJob(t, s)
		if e := s.CheckFingerprint(ctx, j.ID, j.Revision, draft); e != nil {
			t.Fatal(e)
		}
		return mustJob(t, s)
	}
	answer(200, `{"status":"ok","results":[{"id":"`+acTrack+`","score":0.93,"recordings":[{"id":"`+mbRecording+`"}]}]}`)
	j = check(map[string]string{"ALBUM": "My album"})
	if check(nil); at[1].Sub(at[0]) < 330*time.Millisecond {
		t.Fatalf("second request after %v", at[1].Sub(at[0]))
	}
	s.AcoustID.interval = 0
	// A fingerprint check takes one of the two shared metadata job slots. A
	// request that cannot get a slot before its deadline stops without copying
	// the source or sending; every finished request returns its slot.
	for range 2 {
		select {
		case s.slots <- struct{}{}:
		default:
			t.Fatal("a previous fingerprint check did not return its slot")
		}
	}
	waiting, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	j = mustJob(t, s)
	if e := s.CheckFingerprint(waiting, j.ID, j.Revision, nil); e == nil || !strings.Contains(e.Error(), "stopped before work began") || count() != 2 {
		t.Fatalf("request admitted beyond two slots: %v, %d requests", e, count())
	}
	cancel()
	if staged, _ := os.ReadDir(filepath.Join(s.OutputPath, ".staging")); len(staged) != 0 {
		t.Fatalf("a waiting request copied the source: %v", staged)
	}
	// A waiting request is admitted when a slot is returned. The request is
	// stopped and every wait is bounded, so a failure cannot hang the test.
	j = mustJob(t, s)
	waiting, cancel = context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.CheckFingerprint(waiting, j.ID, j.Revision, nil) }()
	time.Sleep(200 * time.Millisecond)
	if count() != 2 {
		t.Fatal("a request ran without a slot")
	}
	<-s.slots
	select {
	case e := <-done:
		if e != nil || count() != 3 {
			t.Fatalf("waiting request not admitted: %v", e)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("waiting request did not finish")
	}
	if len(s.slots) != 1 {
		t.Fatalf("%d metadata job slots held, want only the test's own", len(s.slots))
	}
	<-s.slots
	// A POST form carries the key and a fingerprint that FFmpeg computed from
	// the synthetic source.
	r, form := requests[0], forms[0]
	print := form.Get("fingerprint")
	if r.Method != "POST" || r.URL.Path != "/v2/lookup" || r.URL.RawQuery != "" || r.Header.Get("User-Agent") != userAgent ||
		form.Get("client") != key || form.Get("duration") != "10" || form.Get("meta") != "recordingids" || form.Get("format") != "json" ||
		!regexp.MustCompile(`^AQ[A-Za-z0-9_-]{100,}$`).MatchString(print) {
		t.Fatalf("unexpected request %s %s %v", r.Method, r.URL, form)
	}
	if f := j.AcoustID; len(f.Results) != 1 || f.Results[0].ID != acTrack || !slices.Equal(f.Recordings(), []string{mbRecording}) ||
		!strings.Contains(j.Message, "one MusicBrainz recording") || !strings.Contains(j.Message, "imported recording identifier is among them") {
		t.Fatalf("evidence %+v: %s", f, j.Message)
	}
	if j.State != "review" || j.Approved != nil || j.Draft["ALBUM"] != "My album" || j.Shown("TITLE") != "合成曲" || j.Shown("TRACKNUMBER") != "3/12" {
		t.Fatal("the check changed or approved the review")
	}
	// No result and several recordings are evidence too, never a choice.
	answer(200, `{"status":"ok","results":[]}`)
	if j = check(nil); len(j.AcoustID.Results) != 0 || !strings.Contains(j.Message, "returned no match") {
		t.Fatalf("no result: %s", j.Message)
	}
	answer(200, `{"status":"ok","results":[{"id":"`+acTrack+`","score":0.9,"recordings":[{"id":"`+mbOther+`"},{"id":"`+mbRecording+`"}]},{"id":"`+acOther+`","score":0.5,"recordings":[{"id":"`+mbOther+`"}]}]}`)
	if j = check(nil); len(j.AcoustID.Recordings()) != 2 || !strings.Contains(j.Message, "Ambiguous: AcoustID returned 2 different") || j.Shown("TITLE") != "合成曲" {
		t.Fatalf("ambiguous result: %s", j.Message)
	}
	// Failures keep the earlier evidence and edits. Only an unavailable or busy
	// service is asked again; a redirect is not followed.
	for _, c := range []struct {
		status   int
		body     string
		requests int
		want     string
	}{
		{503, "", 2, "HTTP 503"},
		{400, `{"status":"error","error":{"code":4,"message":"invalid API key ` + key + `"}}`, 1, "HTTP 400, error code 4"},
		{302, "", 1, "unexpected response (HTTP 302)"},
		{200, `{"status":"ok","results":[{"id":"not-an-identifier","score":1}]}`, 1, "could not be read"},
		{200, `{"status":"ok","results":[{"id":"` + acTrack + `","score":1,"recordings":[{"id":"x"}]}]}`, 1, "could not be read"},
		{200, `{"status":"ok"}`, 1, "could not be read"},
		{200, `{"status":"ok","results":[{"id":"` + acTrack + `","recordings":[{"id":"` + mbRecording + `"}]}]}`, 1, "could not be read"},
		{200, `{"status":"ok","results":[{"id":"` + acTrack + `","score":null,"recordings":[{"id":"` + mbRecording + `"}]}]}`, 1, "could not be read"},
		{200, `{"status":"ok","results":[]}` + strings.Repeat(" ", 1<<20), 1, "could not be read"},
	} {
		answer(c.status, c.body)
		n := count()
		j = check(nil)
		if count()-n != c.requests || !strings.Contains(j.AcoustID.Failure, c.want) || len(j.AcoustID.Recordings()) != 2 || j.Draft["ALBUM"] != "My album" {
			t.Fatalf("%d %q: %d requests, %+v", c.status, c.want, count()-n, j.AcoustID)
		}
	}
	// Neither the key nor the fingerprint is saved with the review or its history.
	var body string
	if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); e != nil {
		t.Fatal(e)
	}
	events, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range events {
		body += v.Message
	}
	if strings.Contains(body, key) || strings.Contains(body, print) {
		t.Fatal("the key or fingerprint was saved")
	}
	// A result that arrives after the review changed is discarded.
	mu.Lock()
	reply = func(w http.ResponseWriter) {
		current := mustJob(t, s)
		if e := s.Action(current.ID, current.Revision, "skip"); e != nil {
			t.Error(e)
		}
		w.Write([]byte(`{"status":"ok","results":[]}`))
	}
	mu.Unlock()
	if e := s.CheckFingerprint(ctx, j.ID, j.Revision, nil); e == nil || !strings.Contains(e.Error(), "discarded") {
		t.Fatalf("stale result accepted: %v", e)
	}
	if j = mustJob(t, s); j.State != "skipped" || len(j.AcoustID.Recordings()) != 2 {
		t.Fatal("discarded result was saved")
	}
	// Changed source bytes are refused before any request; the new source
	// version starts without evidence.
	if e := s.Action(j.ID, j.Revision, "review"); e != nil {
		t.Fatal(e)
	}
	if e := taglib.WriteTags(src, map[string][]string{"COMMENT": {"changed"}}, 0); e != nil {
		t.Fatal(e)
	}
	j, n := mustJob(t, s), count()
	if e := s.CheckFingerprint(ctx, j.ID, j.Revision, nil); e == nil || !strings.Contains(e.Error(), "source changed") || count() != n {
		t.Fatalf("changed source: %v", e)
	}
	if _, e := s.Scan(ctx); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.AcoustID != nil || len(s.slots) != 0 {
		t.Fatal("evidence kept for a new source version, or a refused request kept its slot")
	}
	// Saving the evidence keeps every value and still needs written evidence.
	answer(200, `{"status":"ok","results":[{"id":"`+acTrack+`","score":0.93,"recordings":[{"id":"`+mbOther+`"}]}]}`)
	j = check(nil)
	if e := s.Approve(j.ID, j.Revision, metadata(), "", false, false, true, true, j.Profile); e == nil {
		t.Fatal("AcoustID evidence approved without written evidence")
	}
	if e := s.Approve(j.ID, j.Revision, metadata(), "Release material", false, false, true, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.AcoustID == nil || !j.AcoustID.Accepted || !strings.Contains(j.Message, "AcoustID evidence saved: 1 match(es), 1 recording identifier(s)") ||
		j.Approved.Value("TITLE") != "合成曲" || j.FieldSources["TITLE"] != "imported" {
		t.Fatalf("saved evidence: %s", j.Message)
	}
}

func TestAcoustIDRejectsSourceChangesDuringLookup(t *testing.T) {
	for _, retry := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry=%t", retry), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			ctx := context.Background()
			short := source(t, s, "flac")
			src := filepath.Join(filepath.Dir(short), "synthetic-noise.flac")
			if _, err := tool(ctx, "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "anoisesrc=d=10:c=pink:r=48000:seed=7", src); err != nil {
				t.Fatal(err)
			}
			if err := taglib.WriteTags(src, metadata().Tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(short); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(ctx); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if err := s.AcoustID.SetKey("synthetic-key"); err != nil {
				t.Fatal(err)
			}
			s.AcoustID.interval = 0
			var mu sync.Mutex
			calls := 0
			var writeErr error
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				calls++
				if calls == 1 {
					writeErr = os.WriteFile(src, []byte("changed synthetic source"), 0600)
				}
				mu.Unlock()
				if retry {
					http.Error(w, "temporary failure", http.StatusServiceUnavailable)
					return
				}
				w.Write([]byte(`{"status":"ok","results":[]}`))
			}))
			defer provider.Close()
			s.AcoustID.Base = provider.URL
			err := s.CheckFingerprint(ctx, j.ID, j.Revision, nil)
			mu.Lock()
			n, mutationErr := calls, writeErr
			mu.Unlock()
			if mutationErr != nil {
				t.Fatal(mutationErr)
			}
			if err == nil || !strings.Contains(err.Error(), "source changed") || n != 1 {
				t.Fatalf("changed source was not refused: error=%v requests=%d", err, n)
			}
			if current := mustJob(t, s); current.AcoustID != nil {
				t.Fatal("fingerprint evidence was saved for changed source bytes")
			}
		})
	}
}

// Retaining output never publishes a source version without its own approval:
// a changed source, or a record without the approved source version, returns
// to review and the worker does not take it.
func TestRetainKeepsUnapprovedSourceInReview(t *testing.T) {
	for _, variant := range []string{"changed source", "unknown approved source"} {
		t.Run(variant, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			ctx := context.Background()
			if _, e := s.Scan(ctx); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := s.Approve(j.ID, j.Revision, metadata(), "Synthetic release", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			if j = runJob(t, s); j.State != "published" {
				t.Fatal(j.Message)
			}
			if variant == "changed source" {
				if e := taglib.WriteTags(src, map[string][]string{"COMMENT": {"new version"}}, 0); e != nil {
					t.Fatal(e)
				}
				if _, e := s.Scan(ctx); e != nil || mustJob(t, s).State != "review" {
					t.Fatal("changed source did not enter review", e)
				}
			}
			if e := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e := s.Scan(ctx); e != nil {
				t.Fatal(e)
			}
			if variant == "unknown approved source" {
				if _, e := s.db.Exec(`UPDATE jobs SET body=json_remove(body, '$.ApprovedSourceHash') WHERE id=?`, j.ID); e != nil {
					t.Fatal(e)
				}
			}
			j, checks, e := s.Outputs(t.Context(), j.ID)
			if e != nil || j.State != "held" {
				t.Fatalf("%s: %v", j.State, e)
			}
			if variant == "changed source" && j.SourceHash == j.ApprovedSourceHash {
				t.Fatal("the source change was not scanned")
			}
			var seen []string
			for _, c := range checks {
				seen = append(seen, c.Current)
			}
			if e = s.Retain(j.ID, j.Revision, seen); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if j.State != "review" || !j.Owned[0].External || !strings.Contains(j.Message, "retained") || !strings.Contains(j.Message, "no saved approval") {
				t.Fatalf("%s: %s", j.State, j.Message)
			}
			if ran, e := s.ProcessOne(ctx); ran || e != nil {
				t.Fatal("unapproved source reached the worker")
			}
		})
	}
}

// A source upgrade with a new filename becomes a new job. Linking it moves the
// approved metadata and output to it in one transaction without changing a
// file; only its own approval and normal publication replace the copy at the
// retained stem. The replaced path never yields another job or copy.
func TestLinkNewSourceToPublishedTrack(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	get := func(id int64) Job {
		t.Helper()
		j, e := s.Get(id)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	events := func(id int64) []Event {
		t.Helper()
		v, e := s.History(id)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	oldSource := source(t, s, "mp3")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	old := mustJob(t, s)
	m := metadata()
	m.Tags["TITLE"] = []string{"Saved correction"}
	if e := s.Approve(old.ID, old.Revision, m, "Release material", false, false, false, true, old.Profile); e != nil {
		t.Fatal(e)
	}
	if old = runJob(t, s); old.State != "published" || len(old.Owned) != 2 {
		t.Fatal(old.Message)
	}
	published := old.Owned
	if e := s.output.WriteFile("library/Artist/Album/notes.txt", []byte("unrelated"), 0600); e != nil {
		t.Fatal(e)
	}
	newSource := source(t, s, "flac")
	newHash, e := fileHash(newSource)
	if e != nil {
		t.Fatal(e)
	}
	if n, e := s.Scan(context.Background()); e != nil || n != 1 {
		t.Fatalf("scan %d: %v", n, e)
	}
	jobs, _ := s.List()
	j := jobs[0]
	if j.Source != "Artist/Album/03 Track.flac" || j.State != "review" || get(old.ID).Revision != old.Revision {
		t.Fatal("new path was not a separate review, or the published track changed")
	}
	// Refused: no evidence, stale versions, the wrong direction, itself.
	for _, c := range []struct {
		id, target     int64
		rev, targetRev int
		note           string
	}{{j.ID, old.ID, j.Revision, old.Revision, " "}, {j.ID, old.ID, j.Revision - 1, old.Revision, "x"}, {j.ID, old.ID, j.Revision, old.Revision - 1, "x"},
		{old.ID, j.ID, old.Revision, j.Revision, "x"}, {j.ID, j.ID, j.Revision, j.Revision, "x"}} {
		if e := s.Link(c.id, c.rev, c.target, c.targetRev, c.note); e == nil {
			t.Fatalf("link accepted: %+v", c)
		}
	}
	// An external output edit holds the published track and changes nothing else.
	saved, e := s.output.ReadFile(published[0].Path)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.output.WriteFile(published[0].Path, []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "x"); e == nil || get(old.ID).State != "held" || get(j.ID).Approved != nil {
		t.Fatal("link accepted changed output:", e)
	}
	if b, _ := s.output.ReadFile(published[0].Path); string(b) != "external edit" {
		t.Fatal("edited output changed")
	}
	if e = s.output.WriteFile(published[0].Path, saved, 0600); e != nil {
		t.Fatal(e)
	}
	old = get(old.ID)
	if e = s.Action(old.ID, old.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil || get(old.ID).State != "published" {
		t.Fatal("restored track not published again:", e)
	}
	// A failure while saving the second job rolls back the first.
	old, j = get(old.ID), get(j.ID)
	before := [2]int{len(events(old.ID)), len(events(j.ID))}
	if _, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse BEFORE UPDATE ON jobs WHEN old.id = %d BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", old.ID)); e != nil {
		t.Fatal(e)
	}
	if e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "x"); e == nil {
		t.Fatal("link saved despite a failure")
	}
	if _, e = s.db.Exec("DROP TRIGGER refuse"); e != nil {
		t.Fatal(e)
	}
	if got := get(j.ID); got.Revision != j.Revision || got.Approved != nil || [2]int{len(events(old.ID)), len(events(j.ID))} != before {
		t.Fatal("partial link saved")
	}
	if e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same release; listening check"); e != nil {
		t.Fatal(e)
	}
	// Stale, duplicate and pending links are refused.
	if e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "x"); e == nil {
		t.Fatal("stale duplicate link accepted")
	}
	source(t, s, "m4a")
	if n, e := s.Scan(context.Background()); e != nil || n != 1 {
		t.Fatalf("scan %d: %v", n, e)
	}
	third, _ := s.List()
	for _, target := range []int64{old.ID, j.ID} {
		if e = s.Link(third[0].ID, third[0].Revision, target, get(target).Revision, "x"); e == nil {
			t.Fatal("linked to a replaced or unapproved track")
		}
	}
	if e = s.Action(third[0].ID, third[0].Revision, "skip"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	old, j = get(old.ID), get(j.ID)
	if old.State != "replaced" || old.Owned != nil || old.ReplacedBy != j.ID || old.Approved == nil {
		t.Fatalf("replaced track: %s %v", old.State, old.Owned)
	}
	if j.State != "review" || j.Replaces != old.ID || !reflect.DeepEqual(j.Owned, published) || j.PublishedStem != "library/Artist/Album/03 Track" ||
		j.Approved.Value("TITLE") != "Saved correction" || j.ApprovedSourceHash != "" || j.DraftNote != "Same release; listening check" {
		t.Fatalf("link not saved: %+v", j)
	}
	if e = checkOwned(s.output, published); e != nil {
		t.Fatal("link changed output:", e)
	}
	if ran, e := s.ProcessOne(context.Background()); ran || e != nil {
		t.Fatal("link processed without approval")
	}
	if h := events(old.ID); h[len(h)-1].State != "replaced" || !slices.ContainsFunc(h, func(v Event) bool { return v.State == "published" }) {
		t.Fatal("replaced history lost")
	}
	// The old path still present, gone, then back with other bytes: no job or copy.
	count := len(events(old.ID))
	if n, e := s.Scan(context.Background()); e != nil || n != 0 || len(events(old.ID)) != count {
		t.Fatalf("present replaced source rescanned: %d %v", n, e)
	}
	if e = os.Remove(oldSource); e != nil {
		t.Fatal(e)
	}
	if n, e := s.Scan(context.Background()); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	source(t, s, "mp3")
	if e = taglib.WriteTags(oldSource, map[string][]string{"TITLE": {"Returned"}}, 0); e != nil {
		t.Fatal(e)
	}
	if n, e := s.Scan(context.Background()); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if jobs, _ = s.List(); len(jobs) != 3 || get(old.ID).State != "replaced" || !strings.Contains(get(old.ID).Message, "different file") || get(third[0].ID).State != "skipped" {
		t.Fatal("returning source created work or lost a skip")
	}
	// The new source needs its own same-identity approval; an interrupted run
	// changes no file, and normal publication replaces the copy at the stem.
	j = get(j.ID)
	if e = s.Approve(j.ID, j.Revision, *j.Approved, j.DraftNote, false, false, false, true, j.Profile); e == nil {
		t.Fatal("carried metadata approved without identity confirmation")
	}
	if e = s.Approve(j.ID, j.Revision, *j.Approved, j.DraftNote, true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e = s.ProcessOne(ctx); e != nil || get(j.ID).State != "queued" || checkOwned(s.output, published) != nil {
		t.Fatal("interrupted run changed output:", e)
	}
	s.Close()
	s = reopen()
	if ran, e := s.ProcessOne(context.Background()); !ran || e != nil {
		t.Fatal(ran, e)
	}
	j = get(j.ID)
	if j.State != "published" || j.Owned[0].Path != "library/Artist/Album/03 Track.m4a" || j.Owned[1].Path != published[1].Path {
		t.Fatalf("%s: %s %v", j.State, j.Message, j.Owned)
	}
	if _, e = s.output.Stat(published[0].Path); !os.IsNotExist(e) {
		t.Fatal("superseded audio extension remains")
	}
	if b, e := s.output.ReadFile("library/Artist/Album/notes.txt"); e != nil || string(b) != "unrelated" {
		t.Fatal("unrelated file changed")
	}
	if got, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path)); e != nil || got.Value("TITLE") != "Saved correction" {
		t.Fatal("carried correction not published", e)
	}
	if h, e := fileHash(newSource); e != nil || h != newHash || get(old.ID).State != "replaced" {
		t.Fatal("source changed or replaced track ran")
	}
}

// A metadata refresh asks iTunes afresh for the saved candidate, offers only
// changed titles and track artists that came from iTunes, and changes nothing
// until individual values are explicitly approved. Failures, conflicts, stale
// previews and changed sources or outputs keep the saved metadata and copy.
func TestMetadataRefreshNeedsExplicitApproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	j, src := lookupSource(t, s, f)
	credits := map[string][]string{"COMPOSER": {"作曲 甲", "Composer B"}, "CONDUCTOR": {"Conductor"}, "PERFORMER": {"Performer"}, "WORK": {"Work"}, "MOVEMENTNAME": {"Movement"}, "MOVEMENTNUMBER": {"2"}, "MOVEMENTCOUNT": {"4"}}
	if e := taglib.WriteTags(src, credits, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	sourceHash, _ := fileHash(src)
	ctx := context.Background()
	if e := s.PreviewRefresh(ctx, j.ID, j.Revision); e == nil || f.count() != 0 {
		t.Fatal("an unapproved track was refreshed")
	}
	if e := s.Lookup(ctx, j.ID, j.Revision, map[string]string{"ALBUM": "Manual album"}, Query{Store: "HK", By: "artist"}); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Select(ctx, j.ID, j.Revision, nil, 1721464906); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	m := Metadata{Tags: map[string][]string{}}
	for k, v := range form(j) {
		m.Tags[k] = strings.Split(v, "\n")
	}
	// Explicit edition corrections are needed; the candidate fills none.
	m.Tags["ALBUMARTIST"], m.Tags["DISCNUMBER"], m.Tags["TRACKNUMBER"] = []string{"周杰倫"}, []string{"1/1"}, []string{"3/11"}
	// Model an existing iTunes title snapshot. New candidates no longer supply
	// an unverified title, but existing approvals must keep their refresh path.
	m.Tags["TITLE"] = []string{j.Selected.Title}
	if e := s.Approve(j.ID, j.Revision, m, "Booklet and listening check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	j.FieldSources["TITLE"] = "iTunes"
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || !j.Refreshable() {
		t.Fatal(j.Message)
	}
	saved, sources := j.Approved.Tags, j.FieldSources
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	original, e := os.ReadFile(output)
	if e != nil {
		t.Fatal(e)
	}
	listing := func(track int64, n int, millis int64) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.reply = func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/lookup" {
				return false
			}
			json.NewEncoder(w).Encode(map[string]any{"results": []any{
				map[string]any{"wrapperType": "collection", "collectionId": 1721464893, "artistName": "Jay Chou", "collectionName": "Ye Hui Mei", "trackCount": 11},
				map[string]any{"wrapperType": "track", "kind": "song", "trackId": track, "collectionId": 1721464893, "trackName": "晴天 (Remaster)", "artistName": "Jay Chou",
					"collectionName": "Ye Hui Mei", "discNumber": 1, "discCount": 1, "trackNumber": n, "trackCount": 11, "trackTimeMillis": millis}}})
			return true
		}
	}
	unchanged := func(why string) Job {
		t.Helper()
		j := mustJob(t, s)
		if !reflect.DeepEqual(j.Approved.Tags, saved) || !reflect.DeepEqual(j.FieldSources, sources) {
			t.Fatalf("%s changed the saved metadata", why)
		}
		if b, _ := os.ReadFile(output); !bytes.Equal(b, original) {
			t.Fatalf("%s changed the published copy", why)
		}
		return j
	}
	// The preview asks for the saved storefront, release and track, bypassing
	// the cached release, and offers only changed fields that came from iTunes.
	// A length exactly 10 seconds from the saved one is not a conflict.
	listing(1721464906, 3, 269747-10000)
	if e := s.PreviewRefresh(ctx, j.ID, j.Revision-1); e == nil {
		t.Fatal("a stale page previewed a refresh")
	}
	n := f.count()
	if e := s.PreviewRefresh(ctx, j.ID, j.Revision); e != nil {
		t.Fatal(e)
	}
	if q := f.last(); f.count() != n+1 || q.Get("id") != "1721464893" || q.Get("country") != "HK" {
		t.Fatalf("refresh did not ask afresh for the saved release: %v", q)
	}
	j = unchanged("a preview")
	offered := map[string]string{}
	for _, x := range j.RefreshFields() {
		if x.Offered {
			offered[x.Key] = x.Fetched
		} else if x.Key == "ALBUM" && !strings.Contains(x.Reason, "release-shared") {
			t.Fatalf("album reason: %s", x.Reason)
		}
	}
	// Candidate equality did not grant artist provenance at first approval.
	if len(offered) != 1 || offered["TITLE"] != "晴天 (Remaster)" || j.FieldSources["ARTIST"] != "imported" || j.State != "published" {
		t.Fatalf("offered %v in state %s", offered, j.State)
	}
	// Manual, imported and unknown-source values are never offered.
	k := j
	k.FieldSources = map[string]string{"TITLE": "manual", "ARTIST": "imported"}
	for _, x := range k.RefreshFields() {
		if x.Offered {
			t.Fatalf("%s offered without iTunes provenance", x.Key)
		}
	}
	// Approval needs current versions, written evidence and offered fields only.
	number := j.Refresh.Number
	for _, c := range []struct {
		rev, number int
		keys        []string
		note        string
	}{{j.Revision - 1, number, []string{"TITLE"}, "Booklet"}, {j.Revision, number + 1, []string{"TITLE"}, "Booklet"}, {j.Revision, number, []string{"TITLE"}, " "},
		{j.Revision, number, nil, "Booklet"}, {j.Revision, number, []string{"ALBUM"}, "Booklet"}, {j.Revision, number, []string{"TRACKNUMBER"}, "Booklet"}} {
		if e := s.ApplyRefresh(j.ID, c.rev, c.number, c.keys, c.note); e == nil {
			t.Fatalf("refused refresh applied: %+v", c)
		}
	}
	unchanged("a refused approval")
	// A rebuild neither applies nor needs the preview, and makes the page stale.
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	n = f.count()
	if j = runJob(t, s); j.State != "published" || f.count() != n {
		t.Fatal("rebuild asked iTunes or failed: " + j.Message)
	}
	original, _ = os.ReadFile(output)
	if unchanged("a rebuild"); s.ApplyRefresh(j.ID, j.Revision-3, number, []string{"TITLE"}, "Booklet") == nil {
		t.Fatal("a preview page from before the rebuild was applied")
	}
	// Provider failure, a release without the track and a moved track offer nothing.
	for _, c := range []struct {
		reply func()
		want  string
	}{
		{func() {
			f.mu.Lock()
			f.reply = func(w http.ResponseWriter, r *http.Request) bool { w.WriteHeader(503); return true }
			f.mu.Unlock()
		}, "unavailable"},
		{func() { listing(1721464907, 3, 0) }, "does not include the chosen track"},
		{func() { listing(1721464906, 4, 0) }, "another disc or track position"},
		{func() { listing(1721464906, 3, 269747+10001) }, "length of 4:39 instead of 4:29"},
	} {
		c.reply()
		j = mustJob(t, s)
		if e := s.PreviewRefresh(ctx, j.ID, j.Revision); e != nil {
			t.Fatal(e)
		}
		j = unchanged(c.want)
		if r := j.Refresh; r == nil || r.Fetched != nil || !strings.Contains(r.Failure+r.Conflict, c.want) || j.RefreshFields() != nil || j.State != "published" {
			t.Fatalf("%s: %+v", c.want, j.Refresh)
		}
		if s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet") == nil {
			t.Fatalf("%s: applied without values", c.want)
		}
	}
	// An external output edit holds the track at approval; a changed source
	// refuses it. An unknown length is not a conflict.
	listing(1721464906, 3, 0)
	if e := s.PreviewRefresh(ctx, j.ID, j.Revision); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := os.WriteFile(output, []byte("external edit"), 0644); e != nil {
		t.Fatal(e)
	}
	if e := s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet"); e == nil {
		t.Fatal("refresh applied over an edited output")
	}
	if j = mustJob(t, s); j.State != "held" || !reflect.DeepEqual(j.Approved.Tags, saved) {
		t.Fatal("edited output did not hold the track: " + j.Message)
	}
	if e := os.WriteFile(output, original, 0644); e != nil {
		t.Fatal(e)
	}
	if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	original, _ = os.ReadFile(output)
	if e := s.PreviewRefresh(ctx, j.ID, j.Revision); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	before, _ := os.ReadFile(src)
	if e := os.WriteFile(src, []byte("different source"), 0644); e != nil {
		t.Fatal(e)
	}
	if e := s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet"); e == nil {
		t.Fatal("refresh applied to a changed source")
	}
	if e := os.WriteFile(src, before, 0644); e != nil {
		t.Fatal(e)
	}
	j = unchanged("a changed source")
	if s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Booklet") == nil {
		t.Fatal("restoring source bytes revived a retired preview")
	}
	j = savedRetry(t, s, j)
	if e := s.PreviewRefresh(ctx, j.ID, j.Revision); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	// Only the chosen value changes; the published copy stays until a validated
	// replacement, across a restart and a failed publication.
	if e := s.ApplyRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Sleeve credit, Booklet"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.State != "queued" || j.Approved.Value("TITLE") != "晴天 (Remaster)" || j.Approved.Value("ARTIST") != "周杰倫" || j.Approved.Value("ALBUM") != "Manual album" ||
		!reflect.DeepEqual(j.FieldSources, sources) || j.Refresh != nil || j.Retry != nil || j.RefreshNote != "Sleeve credit, Booklet" {
		t.Fatalf("applied refresh: %v %v %s", j.Approved.Tags, j.FieldSources, j.State)
	}
	if b, _ := os.ReadFile(output); !bytes.Equal(b, original) {
		t.Fatal("approval changed the published copy before validation")
	}
	if e := os.WriteFile(output, []byte("external edit"), 0644); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if j = runJob(t, s); j.State != "held" || j.Approved.Value("TITLE") != "晴天 (Remaster)" {
		t.Fatal("publication over an edited output was not held: " + j.Message)
	}
	if b, _ := os.ReadFile(output); string(b) != "external edit" {
		t.Fatal("held publication replaced the edited output")
	}
	if e := os.WriteFile(output, original, 0644); e != nil {
		t.Fatal(e)
	}
	if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatal(j.Message)
	}
	got, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if e != nil {
		t.Fatal(e)
	}
	for k, v := range credits {
		if !reflect.DeepEqual(got.Tags[k], v) || !reflect.DeepEqual(j.Approved.Tags[k], v) {
			t.Fatalf("metadata refresh changed %s: %v", k, got.Tags[k])
		}
	}
	for k, v := range map[string]string{"TITLE": "晴天 (Remaster)", "ARTIST": "周杰倫", "ALBUM": "Manual album", "ALBUMARTIST": "周杰倫", "DISCNUMBER": "1/1", "TRACKNUMBER": "3/11"} {
		if got.Value(k) != v {
			t.Fatalf("published %s=%q, want %q", k, got.Value(k), v)
		}
	}
	if after, _ := fileHash(src); after != sourceHash {
		t.Fatal("source bytes changed")
	}
	events, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	refreshes := 0
	for _, v := range events {
		for _, secret := range []string{"Remaster", "Jay Chou", "Ye Hui Mei", "Booklet", "Manual album", f.URL} {
			if strings.Contains(v.Message, secret) {
				t.Fatalf("history recorded %q: %s", secret, v.Message)
			}
		}
		if strings.HasPrefix(v.Message, "Metadata refresh") {
			refreshes++
		}
	}
	if refreshes < 7 {
		t.Fatalf("refresh steps missing from history: %d", refreshes)
	}
	// Refresh evidence stays with the same identity and is cleared when a
	// different recording or edition is approved.
	change := func(comment string) Job {
		t.Helper()
		if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"晴天"}, "ARTIST": {"周杰倫"}, "COMMENT": {comment}}, taglib.Clear); e != nil {
			t.Fatal(e)
		}
		if _, e := s.Scan(ctx); e != nil {
			t.Fatal(e)
		}
		return mustJob(t, s)
	}
	j = change("same pressing")
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "Same pressing", true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); j.State != "published" || j.RefreshNote != "Sleeve credit, Booklet" {
		t.Fatalf("same identity lost the refresh evidence: %q %s", j.RefreshNote, j.Message)
	}
	j = change("other edition")
	if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "Other edition"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.RefreshNote == "" {
		t.Fatal("deciding the identity approved or cleared anything")
	}
	if e := s.Approve(j.ID, j.Revision, metadata(), "Other edition", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.RefreshNote != "" {
		t.Fatalf("a different identity kept the old refresh evidence: %q", j.RefreshNote)
	}
}

// A same-stem lyric file replaces the imported lyrics only when the
// administrator chooses the version they inspected, confirms that it matches
// the recording and resolves competing lyrics. Approval saves its text, so a
// rebuild ignores later changes to the input file. A different identity can
// choose the other type, which retires the earlier sidecar.
func TestLyricFileChoice(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	stem := strings.TrimSuffix(src, ".flac")
	write := func(ext, text string) {
		t.Helper()
		if e := os.WriteFile(stem+ext, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	timed := "\uFEFF[ar:甲]\r\n[00:00.10]歌词一\r\n[00:00.60]歌词二\r\n"
	write(".LrC", timed)
	write(".TxT", "plain line")
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	audio, e := fileHash(src)
	if e != nil {
		t.Fatal(e)
	}
	inspect := func() []string {
		t.Helper()
		_, files, e := s.LyricFiles(j.ID)
		if e != nil {
			t.Fatal(e)
		}
		var seen []string
		for _, f := range files {
			seen = append(seen, f.Seen())
		}
		return seen
	}
	refuse := func(why string, rev int, ext string, seen []string, matches, replace bool) error {
		t.Helper()
		e := s.ChooseLyrics(j.ID, rev, ext, seen, matches, replace)
		if e == nil {
			t.Fatal(why)
		}
		if after, _ := s.Get(j.ID); after.Revision != j.Revision {
			t.Fatal(why + " changed the review")
		}
		return e
	}
	seen := inspect()
	// Use an intermediate name: a direct case-only rename can be a no-op.
	if e := os.Rename(stem+".LrC", stem+".saved"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(stem+".saved", stem+".LRC"); e != nil {
		t.Fatal(e)
	}
	refuse("case-only rename accepted", j.Revision, ".lrc", seen, true, true)
	if e := os.Rename(stem+".LRC", stem+".saved"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(stem+".saved", stem+".LrC"); e != nil {
		t.Fatal(e)
	}
	// Equal-content name conflicts require a case-sensitive source directory.
	if _, e := os.Stat(stem + ".lrc"); os.IsNotExist(e) {
		write(".lrc", timed)
		refuse("new equal-content conflict accepted", j.Revision, ".txt", seen, true, true)
		refuse("plain choice bypassed timed conflict", j.Revision, ".txt", inspect(), true, true)
		if e := os.Remove(stem + ".lrc"); e != nil {
			t.Fatal(e)
		}
	} else if e != nil {
		t.Fatal(e)
	} else {
		t.Log("case-insensitive source directory: case-only conflicts cannot be created")
	}
	if e := os.Rename(stem+".LrC", stem+".saved"); e != nil {
		t.Fatal(e)
	}
	missing := inspect()
	if e := os.Symlink(filepath.Base(stem)+".saved", stem+".LrC"); e != nil {
		t.Fatal(e)
	}
	refuse("unreadable timed state accepted", j.Revision, ".txt", missing, true, true)
	if e := os.Remove(stem + ".LrC"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(stem+".saved", stem+".LrC"); e != nil {
		t.Fatal(e)
	}
	refuse("matching filename accepted without confirmation", j.Revision, ".lrc", seen, false, true)
	refuse("imported lyrics replaced without resolution", j.Revision, ".lrc", seen, true, false)
	refuse("stale review accepted", j.Revision-1, ".lrc", seen, true, true)
	if e := refuse("plain text replaced the timed file silently", j.Revision, ".txt", seen, true, false); !strings.Contains(e.Error(), "timed lyric file") {
		t.Fatalf("timed competitor not named: %v", e)
	}
	write(".LrC", timed+"[00:01.00]改\n")
	refuse("file changed after inspection accepted", j.Revision, ".lrc", seen, true, true)
	write(".LrC", timed)
	// Malformed, oversized, non-UTF-8 and symbolic-link files are reported, never offered.
	for _, c := range [][2]string{{".lrc", "plain words\n[00:01.00]half timed"}, {".txt", "[00:01.00]timed text"}, {".txt", "\xff\xfe"}, {".txt", "tab\there"}, {".txt", strings.Repeat("a\n", 40000)}, {".lrc", "link"}} {
		if c[1] == "link" {
			write(".TxT", "plain line")
			if e := os.Remove(stem + ".LrC"); e != nil {
				t.Fatal(e)
			}
			if e := os.Symlink(filepath.Base(stem)+".TxT", stem+".LrC"); e != nil {
				t.Fatal(e)
			}
		} else {
			write(map[string]string{".lrc": ".LrC", ".txt": ".TxT"}[c[0]], c[1])
		}
		_, files, _ := s.LyricFiles(j.ID)
		if f := files[slices.IndexFunc(files, func(f LyricFile) bool { return f.Ext == c[0] })]; f.Problem == "" || f.Text != "" {
			t.Fatalf("%s %q offered", c[0], c[1])
		}
		refuse(c[0]+" problem file accepted", j.Revision, c[0], inspect(), true, true)
		write(".TxT", "plain line")
	}
	if e := os.Remove(stem + ".LrC"); e != nil {
		t.Fatal(e)
	}
	write(".LrC", timed)
	if e := s.ChooseLyrics(j.ID, j.Revision, ".lrc", inspect(), true, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if c := j.LyricChoice(); c == nil || c.Text != timed || len(c.Replaced) != 1 {
		t.Fatalf("choice not saved exactly: %+v", j.ChosenLyrics)
	}
	// Approval uses the saved text, not the file as it is now.
	write(".LrC", "[00:00.10]changed after the choice")
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic listening check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	raw, plain := "[ar:甲]\n[00:00.10]歌词一\n[00:00.60]歌词二", "歌词一\n歌词二"
	j = runJob(t, s)
	check := func(ext, sidecar, embedded string) {
		t.Helper()
		if j.State != "published" || len(j.Owned) != 2 || !strings.HasSuffix(j.Owned[1].Path, ext) {
			t.Fatalf("%s: %+v", j.Message, j.Owned)
		}
		got, e := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[1].Path))
		if e != nil || string(got) != sidecar+"\n" {
			t.Fatalf("sidecar %q: %v", got, e)
		}
		m, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
		if e != nil || m.Value("LYRICS") != embedded {
			t.Fatalf("embedded lyrics %q: %v", m.Value("LYRICS"), e)
		}
	}
	check(".lrc", raw, plain)
	// A rebuild after the input file disappears, and a restart, reuse the snapshot.
	if e = os.Remove(stem + ".LrC"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	check(".lrc", raw, plain)
	// For an approved track a choice only previews a lyric refresh.
	if e = s.ChooseLyrics(j.ID, j.Revision, ".txt", inspect(), true, true); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.State != "published" || !j.Approved.TimedLyrics || j.LyricPreview() == nil {
		t.Fatal("a lyric file choice changed an approved track")
	}
	if after, e := fileHash(src); e != nil || after != audio {
		t.Fatal("source audio changed")
	}
	// A different identity chooses plain text; publication retires the .lrc sidecar.
	changed := metadata()
	changed.Tags["TITLE"] = []string{"Other recording"}
	if e = taglib.WriteTags(src, changed.Tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.LyricRefresh != nil {
		t.Fatal("a new source version kept the lyric refresh preview")
	}
	if e = s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e = s.ChooseLyrics(j.ID, j.Revision, ".txt", inspect(), true, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Different recording, synthetic check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	old := filepath.Join(s.OutputPath, j.Owned[1].Path)
	j = runJob(t, s)
	check(".txt", "plain line", "plain line")
	if _, e = os.Stat(old); !os.IsNotExist(e) {
		t.Fatal("superseded .lrc sidecar remains")
	}
	if got, e := os.ReadFile(stem + ".TxT"); e != nil || string(got) != "plain line" {
		t.Fatal("input lyric file changed")
	}
}

// A lyric refresh of a published track previews a same-stem file beside the
// approved lyrics and changes nothing until a separate approval, which
// rechecks the track, source, output and both files. Plain text needs the
// explicit rejection of competing timed lyrics. Approval changes only the
// lyrics, keeps the published copy until a validated replacement, survives a
// restart and a held publication, and retires the other sidecar type; later
// changes to the input file do not affect rebuilds.
func TestLyricRefreshNeedsSeparateApproval(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	stem := strings.TrimSuffix(src, ".flac")
	audio, _ := fileHash(src)
	write := func(p, text string) {
		t.Helper()
		if e := os.WriteFile(p, []byte(text), 0644); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic listening check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if j = runJob(t, s); j.State != "published" || !strings.HasSuffix(j.Owned[1].Path, ".txt") {
		t.Fatal(j.Message)
	}
	approved, sources, note := j.Approved.Tags, j.FieldSources, j.ApprovalNote
	audioOut, txtOut := filepath.Join(s.OutputPath, j.Owned[0].Path), filepath.Join(s.OutputPath, j.Owned[1].Path)
	published, _ := os.ReadFile(audioOut)
	timed := "[00:00.10]新一\r\n[00:00.60]新二\r\n"
	write(stem+".LrC", timed)
	write(stem+".TxT", "第一行\n第二行")
	seen := func() []string {
		t.Helper()
		_, files, e := s.LyricFiles(j.ID)
		if e != nil {
			t.Fatal(e)
		}
		var out []string
		for _, f := range files {
			out = append(out, f.Seen())
		}
		return out
	}
	unchanged := func(why string) Job {
		t.Helper()
		j := mustJob(t, s)
		if !reflect.DeepEqual(j.Approved.Tags, approved) || j.Approved.TimedLyrics {
			t.Fatalf("%s changed the approved lyrics", why)
		}
		if b, _ := os.ReadFile(audioOut); !bytes.Equal(b, published) {
			t.Fatalf("%s changed the published copy", why)
		}
		return j
	}
	// Preview refusals: a stale page, a file changed after inspection, no
	// confirmation of the recording, the approved text itself and a symbolic link.
	files := seen()
	write(stem+".LrC", timed+"[00:01.00]改\n")
	for why, err := range map[string]error{
		"stale page":      s.ChooseLyrics(j.ID, j.Revision-1, ".lrc", seen(), true, false),
		"changed file":    s.ChooseLyrics(j.ID, j.Revision, ".lrc", files, true, false),
		"no confirmation": s.ChooseLyrics(j.ID, j.Revision, ".lrc", seen(), false, false),
		"no preview":      s.ApplyLyrics(j.ID, j.Revision),
	} {
		if err == nil {
			t.Fatalf("%s accepted", why)
		}
	}
	if e := s.ChooseLyrics(j.ID, j.Revision, ".txt", seen(), true, true); e == nil || !strings.Contains(e.Error(), "nothing to refresh") {
		t.Fatalf("approved text previewed: %v", e)
	}
	if e := os.Remove(stem + ".LrC"); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(filepath.Base(stem)+".TxT", stem+".LrC"); e != nil {
		t.Fatal(e)
	}
	if s.ChooseLyrics(j.ID, j.Revision, ".lrc", seen(), true, false) == nil {
		t.Fatal("symbolic link previewed")
	}
	os.Remove(stem + ".LrC")
	write(stem+".LrC", timed)
	// The preview is saved without changing the approval or the published copy.
	if e := s.ChooseLyrics(j.ID, j.Revision, ".lrc", seen(), true, false); e != nil {
		t.Fatal(e)
	}
	j = unchanged("a preview")
	if m := j.LyricProposal(); j.State != "published" || m == nil || m.Lyrics != "[00:00.10]新一\n[00:00.60]新二" || m.Value("LYRICS") != "新一\n新二" || !m.TimedLyrics {
		t.Fatalf("preview %s: %+v", j.State, m)
	}
	// Old saved previews have hashes only, or no observed file states.
	_, observed, e := s.LyricFiles(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	for _, oldSeen := range [][]string{{observed[0].Hash, observed[1].Hash}, nil} {
		j.LyricRefresh.Seen = oldSeen
		if e := s.save(&j); e != nil {
			t.Fatal(e)
		}
		s.Close()
		s = reopen()
		j = mustJob(t, s)
		if e := s.ApplyLyrics(j.ID, j.Revision); e == nil || !strings.Contains(e.Error(), "inspect the lyric files again") {
			t.Fatalf("old saved preview accepted: %v", e)
		}
		if after := unchanged("an old saved preview"); !reflect.DeepEqual(after, j) {
			t.Fatal("refusing an old saved preview changed the job")
		}
	}
	if e := s.ChooseLyrics(j.ID, j.Revision, ".lrc", seen(), true, false); e != nil {
		t.Fatal(e)
	}
	j = unchanged("a new preview after an old saved preview")
	// Approval rechecks exact stored paths, conflicts and unreadable states too.
	// Use an intermediate name: a direct case-only rename can be a no-op.
	if e := os.Rename(stem+".LrC", stem+".saved"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(stem+".saved", stem+".LRC"); e != nil {
		t.Fatal(e)
	}
	if s.ApplyLyrics(j.ID, j.Revision) == nil {
		t.Fatal("case-only rename approved")
	}
	unchanged("a path-only change")
	if e := os.Rename(stem+".LRC", stem+".saved"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(stem+".saved", stem+".LrC"); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(stem + ".lrc"); os.IsNotExist(e) {
		write(stem+".lrc", timed)
		if s.ApplyLyrics(j.ID, j.Revision) == nil {
			t.Fatal("new equal-content conflict approved")
		}
		unchanged("a conflicting name")
		if e := os.Remove(stem + ".lrc"); e != nil {
			t.Fatal(e)
		}
	} else if e != nil {
		t.Fatal(e)
	} else {
		t.Log("case-insensitive source directory: case-only conflicts cannot be created")
	}
	if e := os.Rename(stem+".TxT", stem+".saved"); e != nil {
		t.Fatal(e)
	}
	if e := s.ChooseLyrics(j.ID, j.Revision, ".lrc", seen(), true, false); e != nil {
		t.Fatal(e)
	}
	j = unchanged("a preview with no plain file")
	if e := os.Symlink(filepath.Base(stem)+".saved", stem+".TxT"); e != nil {
		t.Fatal(e)
	}
	if s.ApplyLyrics(j.ID, j.Revision) == nil {
		t.Fatal("unreadable companion state approved")
	}
	unchanged("an unreadable companion")
	if e := os.Remove(stem + ".TxT"); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(stem+".saved", stem+".TxT"); e != nil {
		t.Fatal(e)
	}
	if e := s.ChooseLyrics(j.ID, j.Revision, ".lrc", seen(), true, false); e != nil {
		t.Fatal(e)
	}
	j = unchanged("a new complete preview")
	// Approval rechecks the page, the lyric files and the source.
	write(stem+".TxT", "plain changed")
	if s.ApplyLyrics(j.ID, j.Revision-1) == nil || s.ApplyLyrics(j.ID, j.Revision) == nil {
		t.Fatal("stale page or changed lyric file approved")
	}
	write(stem+".TxT", "第一行\n第二行")
	before, _ := os.ReadFile(src)
	write(src, "different source")
	if s.ApplyLyrics(j.ID, j.Revision) == nil {
		t.Fatal("changed source approved")
	}
	write(src, string(before))
	j = savedRetry(t, s, unchanged("a refused approval"))
	if e := s.ApplyLyrics(j.ID, j.Revision); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	want := maps.Clone(approved)
	want["LYRICS"] = []string{"新一\n新二"}
	if j.State != "queued" || j.Retry != nil || !reflect.DeepEqual(j.Approved.Tags, want) || !reflect.DeepEqual(j.FieldSources, sources) || j.ApprovalNote != note || j.LyricRefresh != nil || j.ChosenLyrics == nil {
		t.Fatalf("approved lyric refresh: %s %v %v", j.State, j.Approved.Tags, j.FieldSources)
	}
	if b, _ := os.ReadFile(audioOut); !bytes.Equal(b, published) {
		t.Fatal("approval changed the published copy before validation")
	}
	// A restart and an edited output hold publication and keep the edit.
	write(audioOut, "external edit")
	s.Close()
	s = reopen()
	if j = runJob(t, s); j.State != "held" {
		t.Fatal("publication over an edited output was not held: " + j.Message)
	}
	if b, _ := os.ReadFile(audioOut); string(b) != "external edit" {
		t.Fatal("held publication replaced the edited output")
	}
	write(audioOut, string(published))
	if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	check := func(ext, sidecar, embedded string) {
		t.Helper()
		if j.State != "published" || len(j.Owned) != 2 || !strings.HasSuffix(j.Owned[1].Path, ext) {
			t.Fatalf("%s: %+v", j.Message, j.Owned)
		}
		if got, e := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[1].Path)); e != nil || string(got) != sidecar+"\n" {
			t.Fatalf("sidecar %q: %v", got, e)
		}
		m, e := readMetadata(audioOut)
		if e != nil || m.Value("LYRICS") != embedded {
			t.Fatalf("embedded lyrics %q: %v", m.Value("LYRICS"), e)
		}
		for _, k := range Core {
			if m.Value(k) != (Metadata{Tags: approved}).Value(k) {
				t.Fatalf("published %s changed to %q", k, m.Value(k))
			}
		}
	}
	j = runJob(t, s)
	check(".lrc", "[00:00.10]新一\n[00:00.60]新二", "新一\n新二")
	if _, e := os.Stat(txtOut); !os.IsNotExist(e) {
		t.Fatal("superseded .txt sidecar remains")
	}
	// A later change to the input file does not affect a rebuild.
	write(stem+".LrC", "[00:00.10]later edit")
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	check(".lrc", "[00:00.10]新一\n[00:00.60]新二", "新一\n新二")
	// Plain text needs the explicit rejection of the approved timed lyrics and
	// the timed file; its approval retires the .lrc sidecar.
	write(stem+".TxT", "plain line")
	lrcOut := filepath.Join(s.OutputPath, j.Owned[1].Path)
	if e := s.ChooseLyrics(j.ID, j.Revision, ".txt", seen(), true, false); e == nil || !strings.Contains(e.Error(), "approved timed lyrics") || !strings.Contains(e.Error(), "timed lyric file") {
		t.Fatalf("plain text replaced timed lyrics silently: %v", e)
	}
	if e := s.ChooseLyrics(j.ID, j.Revision, ".txt", seen(), true, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.ApplyLyrics(j.ID, j.Revision); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	check(".txt", "plain line", "plain line")
	if _, e := os.Stat(lrcOut); !os.IsNotExist(e) {
		t.Fatal("superseded .lrc sidecar remains")
	}
	if after, _ := fileHash(src); after != audio {
		t.Fatal("source audio changed")
	}
	if got, _ := os.ReadFile(stem + ".TxT"); string(got) != "plain line" {
		t.Fatal("input lyric file changed")
	}
}

func TestMusicBrainzCheckRejectsChangedSource(t *testing.T) {
	for _, during := range []bool{false, true} {
		t.Run(fmt.Sprintf("during-request=%t", during), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			mb := newFakeMusicBrainz(t)
			s.MusicBrainz.Base, s.MusicBrainz.interval = mb.URL, 0
			src := source(t, s, "mp3")
			ids := map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}
			if err := taglib.WriteTags(src, ids, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			change := func() {
				if err := os.WriteFile(src, []byte("changed synthetic source"), 0600); err != nil {
					t.Error(err)
				}
			}
			if during {
				mb.respond(func(http.ResponseWriter, *http.Request) bool { change(); return false })
			} else {
				change()
			}
			err := s.CheckMusicBrainz(context.Background(), j.ID, j.Revision, nil, true)
			if err == nil || !strings.Contains(err.Error(), "source changed") {
				t.Fatalf("changed source accepted: %v", err)
			}
			if got := mustJob(t, s); got.MusicBrainz != nil {
				t.Fatal("changed source received MusicBrainz evidence")
			}
			if !during && mb.count() != 0 {
				t.Fatal("stale source reached MusicBrainz")
			}
		})
	}
}
