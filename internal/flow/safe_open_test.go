package flow

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// forceOpenFallback makes the kernel look as if it had no openat2, as on the
// Linux 4.4 NAS, so safe opens take the component walk.
func forceOpenFallback(t *testing.T) {
	t.Helper()
	old := openat2
	missing := openat2Missing.Load()
	openat2 = func(int, string, *unix.OpenHow) (int, error) { return -1, unix.ENOSYS }
	openat2Missing.Store(true)
	t.Cleanup(func() {
		openat2 = old
		openat2Missing.Store(missing)
	})
}

// The walk gives the same file or the same error as openat2 for every path
// shape a safe open can meet: links at any position, a file used as a
// parent, a FIFO, missing names and a search-only parent.
func TestOpenFallbackMatchesOpenat2(t *testing.T) {
	root := t.TempDir()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "dir", "sub"), 0755))
	must(os.WriteFile(filepath.Join(root, "dir", "file"), []byte("x"), 0644))
	must(os.WriteFile(filepath.Join(root, "dir", "sub", "deep"), []byte("y"), 0644))
	must(unix.Mkfifo(filepath.Join(root, "dir", "fifo"), 0644))
	must(os.Symlink("dir", filepath.Join(root, "linkdir")))
	must(os.Symlink("file", filepath.Join(root, "dir", "linkfile")))
	must(os.Symlink("sub", filepath.Join(root, "dir", "linksub")))
	must(os.Symlink("/", filepath.Join(root, "dir", "abs")))
	must(os.Mkdir(filepath.Join(root, "search"), 0755))
	must(os.WriteFile(filepath.Join(root, "search", "hidden"), []byte("z"), 0644))
	must(os.Chmod(filepath.Join(root, "search"), 0111))
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "search"), 0755) })
	dir, err := os.Open(root)
	must(err)
	defer dir.Close()

	probe, err := unix.Openat2(int(dir.Fd()), ".", &unix.OpenHow{Flags: unix.O_PATH, Resolve: unix.RESOLVE_BENEATH})
	if errors.Is(err, unix.ENOSYS) {
		t.Skip("this kernel has no openat2 to compare with")
	}
	must(err)
	unix.Close(probe)

	read := uint64(unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOCTTY | unix.O_NONBLOCK)
	flagSets := map[string]uint64{
		"read":      read,
		"directory": read | unix.O_DIRECTORY,
		"path":      unix.O_PATH | unix.O_CLOEXEC,
		"pathdir":   unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC,
	}
	paths := []string{".", "dir", "dir/file", "dir/sub/deep", "dir/fifo", "linkdir", "linkdir/file", "dir/linkfile",
		"dir/linksub/deep", "dir/abs", "dir/abs/etc", "dir/file/x", "dir/missing", "missing/x", "search/hidden", "search"}
	type outcome struct {
		err  error
		ino  uint64
		mode uint32
	}
	open := func(p string, flags uint64) outcome {
		fd, err := openNoSymlinks(int(dir.Fd()), p, &unix.OpenHow{Flags: flags, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
		if err != nil {
			return outcome{err: err}
		}
		defer unix.Close(fd)
		var st unix.Stat_t
		must(unix.Fstat(fd, &st))
		return outcome{ino: st.Ino, mode: st.Mode}
	}
	orig, origMissing := openat2, openat2Missing.Load()
	t.Cleanup(func() { openat2 = orig; openat2Missing.Store(origMissing) })
	missing := func(int, string, *unix.OpenHow) (int, error) { return -1, unix.ENOSYS }
	compared := 0
	for name, flags := range flagSets {
		for _, p := range paths {
			openat2, _ = unix.Openat2, openat2Missing.Swap(false)
			want := open(p, flags)
			openat2, _ = missing, openat2Missing.Swap(true)
			forced := open(p, flags)
			var wantErrno, gotErrno syscall.Errno
			errors.As(want.err, &wantErrno)
			errors.As(forced.err, &gotErrno)
			if wantErrno != gotErrno || want.ino != forced.ino || want.mode != forced.mode {
				t.Errorf("%s %q: openat2 gave %v (ino %d), the walk gave %v (ino %d)", name, p, want.err, want.ino, forced.err, forced.ino)
			}
			compared++
		}
	}
	if compared != len(flagSets)*len(paths) {
		t.Fatal(compared)
	}
}

// With the walk, the store's safe opens still refuse a link at any position
// with the same safety hold, and the audit root check refuses an absolute
// path through a link.
func TestOpenFallbackRefusesLinks(t *testing.T) {
	forceOpenFallback(t)
	base := t.TempDir()
	inputPath := filepath.Join(base, "input")
	if e := os.MkdirAll(filepath.Join(inputPath, "album"), 0755); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(inputPath, "album", "track.flac"), []byte("audio"), 0644); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("album", filepath.Join(inputPath, "alias")); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("input", filepath.Join(base, "input-link")); e != nil {
		t.Fatal(e)
	}
	root, err := os.OpenRoot(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	openat2Missing.Store(false)
	if err := checkSafeOpen(root); err != nil {
		t.Fatalf("startup check refused the walk: %v", err)
	}
	if _, err := openRegular(root, "../input/album/track.flac"); err == nil {
		t.Fatal("a path outside the root opened")
	}
	if fd, err := openNoSymlinks(unix.AT_FDCWD, base, &unix.OpenHow{Flags: unix.O_RDWR | unix.O_TMPFILE, Resolve: unix.RESOLVE_NO_SYMLINKS}); err == nil {
		unix.Close(fd)
		t.Error("walk created a temporary file")
	}
	for p, want := range map[string]error{"../x": unix.EXDEV, "a/../b": unix.EXDEV, "/etc": unix.EXDEV, "": unix.ENOENT} {
		fd, err := openNoSymlinks(unix.AT_FDCWD, p, &unix.OpenHow{Flags: unix.O_PATH, Resolve: unix.RESOLVE_BENEATH})
		if err == nil {
			unix.Close(fd)
		}
		if !errors.Is(err, want) {
			t.Errorf("walk %q: got %v, want %v", p, err, want)
		}
	}
	f, err := openRegular(root, "album/track.flac")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	for _, p := range []string{"alias/track.flac", "alias"} {
		_, err := openRegularMetadata(root, p)
		var hold safetyHold
		if !errors.As(err, &hold) || !strings.Contains(err.Error(), "symbolic links are not supported") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := openDirectory(root, "alias"); err == nil || !strings.Contains(err.Error(), "symbolic links are not supported") {
		t.Errorf("directory through a link: %v", err)
	}
	info, err := os.Stat(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkAuditRootPath(inputPath, info); err != nil {
		t.Fatalf("audit root: %v", err)
	}
	if err := checkAuditRootPath(filepath.Join(base, "input-link"), info); err == nil || !errors.Is(err, unix.ELOOP) {
		t.Fatalf("audit root through a link: %v", err)
	}
	if !openat2Missing.Load() {
		t.Fatal("the startup check did not choose the walk")
	}
}

// A refusal other than ENOSYS, such as a seccomp denial, is not a reason to
// walk: startup still fails.
func TestOpenFallbackOnlyForMissingCall(t *testing.T) {
	old, oldMissing := openat2, openat2Missing.Load()
	openat2 = func(int, string, *unix.OpenHow) (int, error) { return -1, unix.EPERM }
	openat2Missing.Store(false)
	t.Cleanup(func() { openat2 = old; openat2Missing.Store(oldMissing) })
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := checkSafeOpen(root); !errors.Is(err, unix.EPERM) {
		t.Fatalf("seccomp denial accepted: %v", err)
	}
	if openat2Missing.Load() {
		t.Fatal("a denial switched to the walk")
	}
}
