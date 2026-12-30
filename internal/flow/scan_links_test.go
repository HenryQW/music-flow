package flow

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A link can stay in a library for good. The scan names it, does not follow
// it, and is complete without an error.
func TestScanSkipsAndNamesLinks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	outside := t.TempDir()
	in := func(name string) string { return filepath.Join(s.InputPath, name) }
	good, err := os.ReadFile(in("Artist/Album/03 Track.flac"))
	if err = errors.Join(err,
		os.WriteFile(filepath.Join(outside, "unseen.flac"), append(good, 0), 0600),
		os.WriteFile(in("cover.txt"), nil, 0600),
		os.Symlink(outside, in("folder")),
		os.Symlink(outside, in("folder.mp3")),
		os.Symlink("Artist/Album/03 Track.flac", in("song.flac")),
		os.Symlink("absent", in("lost")),
		os.Symlink(".", in("loop")),
		os.Symlink("cover.txt", in("cover link.txt")),
		os.Symlink(outside, in(".hidden")),
	); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("scan: %d %v", n, err)
	}
	if d := s.Discovery(); d.State != "complete" || d.LastComplete.IsZero() || d.Errors != 0 || d.Problem != "" || d.Links != 5 {
		t.Fatalf("a scan with links only: %+v", d)
	}
	list, total, err := s.ScanLinks(10)
	if err != nil || total != 5 {
		t.Fatalf("links: %d %+v %v", total, list, err)
	}
	for i, want := range [][2]string{{"folder", "linked folder"}, {"folder.mp3", "linked folder"}, {"loop", "linked folder"}, {"lost", "cannot reach its target"}, {"song.flac", "linked file"}} {
		if list[i].Path != want[0] || !strings.Contains(list[i].Reason, want[1]) {
			t.Errorf("link %d: %+v, want %q", i, list[i], want)
		}
	}
	// A real file or folder in the place of a link leaves the list and is read.
	if err := errors.Join(os.Remove(in("song.flac")), os.WriteFile(in("song.flac"), append(good, 0, 0), 0600), os.Remove(in("folder")), os.Mkdir(in("folder"), 0700),
		os.WriteFile(in("folder/unseen.flac"), append(good, 0), 0600)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 2 || err != nil {
		t.Fatalf("scan of the real files: %d %v", n, err)
	}
	if list, total, err = s.ScanLinks(10); err != nil || total != 3 || list[0].Path != "folder.mp3" {
		t.Fatalf("links after the change: %+v %v", list, err)
	}
}

// A link must not hide a refused file or a real error, and a restart keeps
// the count. A file that becomes a link leaves the refusal list.
func TestScanLinksBesideErrors(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	in := func(name string) string { return filepath.Join(s.InputPath, name) }
	if err := errors.Join(os.WriteFile(in("a.flac"), []byte("no audio"), 0600), os.WriteFile(in("z.flac"), []byte("no audio"), 0600)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); !errors.As(err, new(ScanRefused)) {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(in("a.flac")), os.Symlink("z.flac", in("a.flac")), os.Mkdir(in("m"), 0700)); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if err := os.WriteFile(in(filepath.Join("m", strconv.Itoa(i))), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanPartial) {
		t.Fatal(err)
	}
	if list, _, err := s.ScanRefusals(10); err != nil || len(list) != 1 || list[0].Path != "z.flac" {
		t.Fatalf("refused files: %+v %v", list, err)
	}
	s.Close()
	s = reopen()
	_, err := s.Scan(t.Context())
	if refused, ok := err.(ScanRefused); !ok || refused.Files != 1 {
		t.Fatalf("scan with a link and a refused file: %v", err)
	}
	if d := s.Discovery(); d.State != "complete" || d.Links != 1 || d.Refused != 1 || d.Errors != 1 {
		t.Fatalf("scan with a link and a refused file: %+v", d)
	}
	if err := errors.Join(os.RemoveAll(in("m")), os.WriteFile(in("b.flac"), nil, 0)); err != nil {
		t.Fatal(err)
	}
	before := s.Discovery().LastComplete
	_, err = s.Scan(t.Context())
	if err == nil || !strings.Contains(err.Error(), "1 problem prevented") || !strings.Contains(err.Error(), "b.flac") {
		t.Fatalf("scan with a link and an unreadable file: %v", err)
	}
	if d := s.Discovery(); d.State != "error" || d.Links != 1 || !d.LastComplete.Equal(before) {
		t.Fatalf("scan with a link and an unreadable file: %+v", d)
	}
}

// After a kill, the text about the interruption goes at the end of the
// traversal, and the error from before the kill stays.
func TestInterruptedTextGoesAtTheEnd(t *testing.T) {
	for name, mode := range map[string]os.FileMode{"refused": 0600, "unreadable": 0} {
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			in := func(name string) string { return filepath.Join(s.InputPath, name) }
			if err := errors.Join(os.WriteFile(in("a.flac"), []byte("no audio"), mode), os.Mkdir(in("m"), 0700)); err != nil {
				t.Fatal(err)
			}
			for i := range 2000 {
				if err := os.WriteFile(in(filepath.Join("m", strconv.Itoa(i))), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Scan(t.Context()); !errors.Is(err, errScanPartial) {
				t.Fatal(err)
			}
			d := s.Discovery()
			d.State = "running"
			if err := s.saveDiscovery(d); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			if d = s.Discovery(); d.State != "partial" || !strings.HasPrefix(d.Problem, "Scan interrupted") {
				t.Fatalf("after the kill: %+v", d)
			}
			_, err := s.Scan(t.Context())
			if err == nil || !strings.Contains(err.Error(), `"a.flac": `) {
				t.Errorf("the answer does not name the file: %v", err)
			}
			if d = s.Discovery(); d.Cursor != "" || strings.Contains(d.Problem, "interrupted") || !strings.HasPrefix(d.Problem, `"a.flac": `) {
				t.Errorf("at the end: %+v", d)
			}
		})
	}
}
