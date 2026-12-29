package flow

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

var errPrivateCopyReplaced = errors.New("another process replaced or changed a private copy; the file was kept")

// beforePrivateRemoval lets a test act before the name moves away, and again
// with the private name before that file is checked.
var beforePrivateRemoval = func(name string) {}

// removeOwned removes name from dir only while it is still the wanted file.
// The caller keeps that file open, so no other file can take its inode number.
// Linux has no unlink by descriptor, so the name first moves to a random private
// name, which is checked and then removed. A source.* copy in job staging keeps
// that prefix, so the startup cleanup can still remove it after a crash.
func removeOwned(dir *os.File, name string, want fs.FileInfo) error {
	suffix, err := newScanOperation()
	if err != nil {
		return err
	}
	beforePrivateRemoval(name)
	fd, parked := int(dir.Fd()), name+".remove-"+suffix
	if err = unix.Renameat(fd, name, fd, parked); err != nil {
		return err
	}
	beforePrivateRemoval(parked)
	var got unix.Stat_t
	err = unix.Fstatat(fd, parked, &got, unix.AT_SYMLINK_NOFOLLOW)
	st := want.Sys().(*syscall.Stat_t)
	if err == nil && got.Dev == st.Dev && got.Ino == st.Ino && got.Size == st.Size && got.Mtim.Nano() == st.Mtim.Nano() {
		return unix.Unlinkat(fd, parked, 0)
	}
	// A failed return keeps the file under its private name.
	return errors.Join(errPrivateCopyReplaced, err, unix.Renameat2(fd, parked, fd, name, unix.RENAME_NOREPLACE))
}

// openVerified opens name only when it holds the expected bytes.
func openVerified(dir *os.File, name, hash string) (*os.File, fs.FileInfo, error) {
	f, err := openConfinedAt(dir, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, false)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	var got string
	if err == nil {
		got, err = digest(contextReader{context.Background(), f})
	}
	if err == nil && got != hash {
		err = errPrivateCopyReplaced
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// removeCreated removes path only while it is still created, and closes created.
func removeCreated(path string, created *os.File) error {
	defer created.Close()
	want, err := created.Stat()
	if err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return removeOwned(dir, filepath.Base(path), want)
}
