package flow

import (
	"errors"
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// openat2 is the kernel call. Tests replace it to run the fallback walk on
// kernels that have openat2.
var openat2 = unix.Openat2

// openat2Missing is set once, by the startup check, when openat2 is missing.
// A later ENOSYS is an ordinary error, never a switch to the walk.
var openat2Missing atomic.Bool

// openNoSymlinks opens path without following any symbolic link. Resolve may
// hold only RESOLVE_NO_SYMLINKS and RESOLVE_BENEATH; with RESOLVE_BENEATH the
// caller has already refused absolute paths and "..". Linux 5.6 or later does
// this in one openat2 call. Only when the kernel has no openat2 (ENOSYS, for
// example Linux 4.4) does it walk one component at a time: each parent is
// opened with O_PATH and O_NOFOLLOW and refused unless fstat shows a
// directory, and the last component is opened with O_NOFOLLOW. A symbolic
// link at any position fails with ELOOP, as openat2 does. The walk is safe
// only because no caller passes ".." (relative paths pass filepath.IsLocal and
// absolute roots are cleaned): openat2 retries ".." after a concurrent rename
// or mount, and the walk refuses it instead.
func openNoSymlinks(dirfd int, path string, how *unix.OpenHow) (int, error) {
	if !openat2Missing.Load() {
		return openat2(dirfd, path, how)
	}
	if how.Resolve&^(unix.RESOLVE_BENEATH|unix.RESOLVE_NO_SYMLINKS) != 0 || how.Flags&unix.O_CREAT != 0 || how.Flags&unix.O_TMPFILE == unix.O_TMPFILE {
		return -1, unix.EINVAL
	}
	if path == "" {
		return -1, unix.ENOENT
	}
	for _, name := range strings.Split(path, "/") {
		if name == ".." {
			return -1, unix.EXDEV
		}
	}
	if how.Resolve&unix.RESOLVE_BENEATH != 0 && filepath.IsAbs(path) {
		return -1, unix.EXDEV
	}
	return openWalk(dirfd, filepath.Clean(path), int(how.Flags))
}

// useOpenWalk records the startup decision when openat2 reports ENOSYS: the
// kernel (Linux 4.4 on the NAS) or the container seccomp profile lacks it.
func useOpenWalk(err error) bool {
	if !errors.Is(err, unix.ENOSYS) {
		return false
	}
	if !openat2Missing.Swap(true) {
		log.Print("openat2 is not available (kernel or container seccomp profile); safe opens walk one path component at a time and refuse every symbolic link")
	}
	return true
}

func openWalk(dirfd int, path string, flags int) (int, error) {
	start := dirfd
	if filepath.IsAbs(path) {
		root, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return -1, err
		}
		defer unix.Close(root)
		start, path = root, strings.TrimPrefix(path, "/")
		if path == "" {
			path = "."
		}
	}
	parts := strings.Split(path, "/")
	cur := start
	defer func() {
		if cur != start {
			unix.Close(cur)
		}
	}()
	for _, name := range parts[:len(parts)-1] {
		next, err := unix.Openat(cur, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return -1, err
		}
		if err = requireDirectory(next); err != nil {
			unix.Close(next)
			return -1, err
		}
		if cur != start {
			unix.Close(cur)
		}
		cur = next
	}
	last := parts[len(parts)-1]
	if last == "." {
		return unix.Openat(cur, last, flags|unix.O_CLOEXEC, 0)
	}
	fd, err := unix.Openat(cur, last, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		// With O_DIRECTORY the kernel reports a final link as ENOTDIR;
		// report it as the link it is.
		var st unix.Stat_t
		if errors.Is(err, unix.ENOTDIR) && unix.Fstatat(cur, last, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
			return -1, unix.ELOOP
		}
		return -1, err
	}
	// O_PATH with O_NOFOLLOW opens a final link itself instead of failing.
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
		err = unix.ELOOP
	}
	if err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

func requireDirectory(fd int) error {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFDIR:
		return nil
	case unix.S_IFLNK:
		return unix.ELOOP
	default:
		return unix.ENOTDIR
	}
}
