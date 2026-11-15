package flow

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLyricFilesStoredNames(t *testing.T) {
	bases := []string{t.TempDir()}
	if base := os.Getenv("MUSIC_FLOW_CASE_INSENSITIVE_TEST_DIR"); base != "" {
		dir, e := os.MkdirTemp(base, "lyrics-")
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		bases = append(bases, dir)
	}
	for i, base := range bases {
		root, e := os.OpenRoot(base)
		if e != nil {
			t.Fatal(e)
		}
		defer root.Close()
		write := func(name, text string) {
			t.Helper()
			if e := os.WriteFile(filepath.Join(base, name), []byte(text), 0600); e != nil {
				t.Fatal(e)
			}
		}
		write("song.txt", "Wrong stem")
		write("Song.extra.LRC", "[00:01.00]Wrong stem")
		for _, f := range lyricFiles(root, "Song.flac") {
			if f.Hash != "" || f.Problem != "" {
				t.Fatalf("inexact stem matched: %+v", f)
			}
		}
		if e := root.Remove("song.txt"); e != nil {
			t.Fatal(e)
		}
		write("Song.LrC", "[00:01.00]Synthetic line")
		write("Song.tXt", "Synthetic plain line")
		files := lyricFiles(root, "Song.flac")
		if len(files) != 2 || files[0].Ext != ".lrc" || files[0].Path != "Song.LrC" || files[0].Text != "[00:01.00]Synthetic line" || files[1].Ext != ".txt" || files[1].Path != "Song.tXt" {
			t.Fatalf("stored names not retained: %+v", files)
		}
		// Probe the real fixture, not a simulated case-folding implementation.
		_, e = root.Stat("Song.lrc")
		insensitive := e == nil
		if i == 1 && !insensitive {
			t.Fatal("the requested native fixture is not case-insensitive")
		}
		if insensitive {
			t.Log("native case-insensitive fixture: one candidate per stored name")
			// Linux shared mounts can treat a rename to a case alias as a no-op.
			// Use an intermediate name to make an actual stored-name change.
			if e := root.Rename("Song.LrC", "rename.tmp"); e != nil {
				t.Fatal(e)
			}
			if e := root.Rename("rename.tmp", "Song.LRC"); e != nil {
				t.Fatal(e)
			}
			got := lyricFiles(root, "Song.flac")
			if got[0].Path != "Song.LRC" || got[0].Hash != files[0].Hash || got[0].Seen() == files[0].Seen() || got[0].Problem != "" {
				t.Fatalf("case-only rename lost: %+v", got)
			}
			continue
		}
		if !errors.Is(e, fs.ErrNotExist) {
			t.Fatal(e)
		}
		// Equal bytes, and even a link to the same inode, are still two names.
		if e := os.Link(filepath.Join(base, "Song.LrC"), filepath.Join(base, "Song.lrc")); e != nil {
			t.Fatal(e)
		}
		for _, f := range lyricFiles(root, "Song.flac") {
			if f.Text != "" || !strings.Contains(f.Problem, `"Song.LrC", "Song.lrc"`) {
				t.Fatalf("conflict offered or names hidden: %+v", f)
			}
		}
		stem := strings.Repeat("長", 80)
		for _, ext := range []string{".lrc", ".lrC", ".lRc", ".lRC", ".Lrc", ".LrC", ".LRc", ".LRC"} {
			write(stem+ext, "[00:01.00]Line")
		}
		for _, f := range lyricFiles(root, stem+".flac") {
			if f.Text != "" || len(f.Problem) > 1036 || !strings.HasSuffix(f.Problem, " [truncated]") {
				t.Fatalf("conflict details not bounded: %d bytes", len(f.Problem))
			}
		}
	}
}

func TestLyricFilesUnsafeAndBounded(t *testing.T) {
	base := t.TempDir()
	root, e := os.OpenRoot(base)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	for _, c := range []struct{ name, text, problem string }{
		{"Song.TXT", strings.Repeat("a", maxLyricFile), ""},
		{"Song.TXT", strings.Repeat("a", maxLyricFile+1), "64 KiB"},
		{"Song.TXT", "\xff", "UTF-8"},
		{"Song.TXT", "tab\there", "control characters"},
		{"Song.TXT", "\r\n", "no lyric text"},
		{"Song.TXT", "[00:01.00]Timed", "not plain text"},
		{"Song.LRC", "Plain", "every lyric line"},
	} {
		if e := os.WriteFile(filepath.Join(base, c.name), []byte(c.text), 0600); e != nil {
			t.Fatal(e)
		}
		for _, f := range lyricFiles(root, "Song.flac") {
			if f.Path == c.name && ((c.problem == "" && f.Text != c.text) || (c.problem != "" && (f.Text != "" || !strings.Contains(f.Problem, c.problem)))) {
				t.Fatalf("text boundary: %s: %s", c.name, f.Problem)
			}
		}
		if e := root.Remove(c.name); e != nil {
			t.Fatal(e)
		}
	}
	if e := unix.Mkfifo(filepath.Join(base, "Song.LRC"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("Song.LRC", filepath.Join(base, "Song.TXT")); e != nil {
		t.Fatal(e)
	}
	sources := []string{"Song.flac", "link/Song.flac", "missing/Song.flac"}
	if os.Geteuid() != 0 {
		if e := root.Mkdir("denied", 0000); e != nil {
			t.Fatal(e)
		}
		defer root.Chmod("denied", 0700)
		sources = append(sources, "denied/Song.flac")
	}
	for _, source := range sources {
		if source == "link/Song.flac" {
			if e := os.Symlink(".", filepath.Join(base, "link")); e != nil {
				t.Fatal(e)
			}
		}
		for _, f := range lyricFiles(root, source) {
			if f.Problem == "" || f.Text != "" || f.Hash != "" {
				t.Fatalf("unsafe or unreadable path offered: %+v", f)
			}
		}
	}
}

// A directory can return entries and an error in the same call. Neither those
// entries nor entries from an earlier successful batch make a complete list.
type lyricDirectoryError struct {
	fs.ReadDirFile
	entries []fs.DirEntry
	calls   int
	err     error
}

func (d *lyricDirectoryError) ReadDir(n int) ([]fs.DirEntry, error) {
	d.calls++
	if d.calls == 1 {
		return d.entries, nil
	}
	return d.entries, d.err
}

func TestLyricDirectoryPartialReadRefused(t *testing.T) {
	base := t.TempDir()
	if e := os.WriteFile(filepath.Join(base, "Song.LRC"), []byte("[00:01.00]Line"), 0600); e != nil {
		t.Fatal(e)
	}
	entries, e := os.ReadDir(base)
	if e != nil {
		t.Fatal(e)
	}
	if names, e := lyricNames(&lyricDirectoryError{entries: entries, err: io.ErrUnexpectedEOF}, "Song"); !errors.Is(e, io.ErrUnexpectedEOF) || names != nil {
		t.Fatalf("partial directory accepted: %v, %v", names, e)
	}
	if names, e := lyricNames(&lyricDirectoryError{entries: entries}, "Other"); e == nil || !strings.Contains(e.Error(), "10000 entries") || names != nil {
		t.Fatalf("unbounded directory accepted: %v, %v", names, e)
	}
}
