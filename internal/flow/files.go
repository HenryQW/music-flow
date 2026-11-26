package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// OwnedFile is a published file and its content hash. External marks bytes
// written outside this service that the administrator chose to retain; a
// rebuild keeps them in private staging instead of removing them.
type OwnedFile struct {
	Path, Hash string
	External   bool `json:",omitempty"`
}
type NewFile struct{ Path, Hash, Stage string }
type Journal struct {
	Old       []OwnedFile
	New       []NewFile
	Directory string
}

var errFileChangedDuringScan = errors.New("file changed during scan")
var errSourceChangedDuringCopy = errors.New("source changed during copy; scan completed files again")

// safetyHold marks a failure that needs review, not a technical retry.
// Unwrap keeps the original cause available to errors.Is and errors.As.
type safetyHold struct{ error }

func (e safetyHold) Unwrap() error { return e.error }

// Use only when the operation reads a file that must still exist. A missing
// temporary directory or tool is a technical failure, not an integrity hold.
func holdMissing(e error) error {
	if errors.Is(e, fs.ErrNotExist) {
		return safetyHold{e}
	}
	return e
}

// checkHash distinguishes an integrity failure from an unreadable file.
func checkHash(root *os.Root, p, want, problem string) error {
	return checkHashContext(context.Background(), root, p, want, problem)
}

func checkHashContext(ctx context.Context, root *os.Root, p, want, problem string) error {
	h, e := rootHashContext(ctx, root, p)
	if e != nil {
		return holdMissing(fmt.Errorf("check file integrity %s: %w", p, e))
	}
	if h != want {
		return safetyHold{errors.New(problem)}
	}
	return nil
}

// Refuse symbolic links, including links that remain inside a configured root.
// A missing path is valid; reads use openRegular, which checks at the open.
func regularPath(root *os.Root, p string) error {
	if !filepath.IsLocal(p) {
		return safetyHold{errors.New("path must remain inside its root")}
	}
	parts := strings.Split(filepath.Clean(p), string(filepath.Separator))
	for i := range parts {
		info, e := root.Lstat(filepath.Join(parts[:i+1]...))
		if e != nil {
			if errors.Is(e, fs.ErrNotExist) {
				return nil
			}
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return safetyHold{errors.New("symbolic links are not supported")}
		}
		if i < len(parts)-1 && !info.IsDir() {
			return safetyHold{errors.New("parent is not a directory")}
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() {
			return safetyHold{errors.New("expected a regular file")}
		}
	}
	return nil
}

// openRegular opens a regular file beneath root for reading. Linux openat2
// refuses symbolic links in every component, even links inside the root, at
// the open itself, so a path swapped after an earlier check cannot redirect
// the read. O_NONBLOCK keeps a FIFO from blocking and O_NOCTTY keeps a terminal
// from becoming the controlling terminal; both are refused after the open.
func openRegular(root *os.Root, p string) (*os.File, error) {
	return openRead(root, p, false)
}

// openDirectory uses the same confined, no-symbolic-link open for directory reads.
func openDirectory(root *os.Root, p string) (*os.File, error) {
	return openRead(root, p, true)
}

// openRegularMetadata obtains no read access. O_PATH permits f.Stat on an
// unreadable regular file, but still requires searchable parents. Do not add
// O_NOFOLLOW: with O_PATH it can return the final symlink itself. The resolve
// flags below instead reject every symlink during this one atomic lookup.
func openRegularMetadata(root *os.Root, p string) (*os.File, error) {
	return openConfined(root, p, unix.O_PATH|unix.O_CLOEXEC, false)
}

func openRead(root *os.Root, p string, directory bool) (*os.File, error) {
	flags := uint64(unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOCTTY | unix.O_NONBLOCK)
	if directory {
		flags |= unix.O_DIRECTORY
	}
	return openConfined(root, p, flags, directory)
}

func openConfined(root *os.Root, p string, flags uint64, directory bool) (*os.File, error) {
	if !filepath.IsLocal(p) {
		return nil, safetyHold{errors.New("path must remain inside its root")}
	}
	dir, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer dir.Close()
	return openConfinedAt(dir, p, flags, directory)
}

// openConfinedAt resolves beneath an already-open directory without following links.
func openConfinedAt(dir *os.File, p string, flags uint64, directory bool) (*os.File, error) {
	if !filepath.IsLocal(p) {
		return nil, safetyHold{errors.New("path must remain inside its root")}
	}
	fd, e := openNoSymlinks(int(dir.Fd()), filepath.Clean(p), &unix.OpenHow{
		Flags:   flags,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	})
	switch {
	case errors.Is(e, unix.ELOOP):
		return nil, safetyHold{fmt.Errorf("symbolic links are not supported: %w", &fs.PathError{Op: "open", Path: p, Err: e})}
	case errors.Is(e, unix.ENOTDIR), errors.Is(e, unix.EXDEV):
		return nil, safetyHold{&fs.PathError{Op: "open", Path: p, Err: e}}
	case e != nil:
		return nil, &fs.PathError{Op: "open", Path: p, Err: e}
	}
	f := os.NewFile(uintptr(fd), p)
	info, e := f.Stat()
	if e == nil && !directory && !info.Mode().IsRegular() {
		e = safetyHold{errors.New("expected a regular file")}
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return f, nil
}

// checkSafeOpen fails fast when the container system-call filter refuses the
// open that openRegular needs. When openat2 reports ENOSYS (the kernel or the
// seccomp profile lacks it), the component walk of openNoSymlinks is used
// instead. It opens only the root.
func checkSafeOpen(root *os.Root) error {
	dir, e := root.Open(".")
	if e != nil {
		return e
	}
	defer dir.Close()
	how := &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC | unix.O_DIRECTORY,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS,
	}
	fd, e := openNoSymlinks(int(dir.Fd()), ".", how)
	if useOpenWalk(e) {
		fd, e = openNoSymlinks(int(dir.Fd()), ".", how)
	}
	if e != nil {
		return fmt.Errorf("safe file reads need openat2, or an ENOSYS from the kernel or seccomp profile so the per-component walk is used; another refusal stops startup: %w", e)
	}
	return unix.Close(fd)
}
func rootHash(root *os.Root, p string) (string, error) {
	return rootHashContext(context.Background(), root, p)
}

func rootHashContext(ctx context.Context, root *os.Root, p string) (string, error) {
	f, e := openRegular(root, p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return "", e
	}
	if info.Size() > 512<<20 {
		return "", safetyHold{errors.New("audio or sidecar exceeds 512 MiB")}
	}
	return digest(contextReader{ctx, f})
}
func syncDir(root *os.Root, p string) error {
	f, e := root.Open(p)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func syncFile(p string) error {
	f, e := os.OpenFile(p, os.O_RDWR, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func copySource(root *os.Root, rel, dest string) (string, error) {
	return copySourceContext(context.Background(), root, rel, dest)
}

func copySourceContext(ctx context.Context, root *os.Root, rel, dest string) (string, error) {
	hash, _, err := copySourceTracked(ctx, root, rel, dest)
	return hash, err
}

// copySourceTracked reports whether this call created the destination. A failed
// exclusive create must never authorize removal of an existing destination.
func copySourceTracked(ctx context.Context, root *os.Root, rel, dest string) (string, bool, error) {
	in, e := openRegular(root, rel)
	if e != nil {
		return "", false, holdMissing(e)
	}
	defer in.Close()
	info, e := in.Stat()
	if e != nil {
		return "", false, e
	}
	if info.Size() > 512<<20 {
		return "", false, safetyHold{errors.New("source exceeds 512 MiB")}
	}
	out, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", false, e
	}
	_, e = io.Copy(out, contextReader{ctx, io.LimitReader(in, (512<<20)+1)})
	closeErr := out.Close()
	if e != nil {
		return "", true, e
	}
	if closeErr != nil {
		return "", true, closeErr
	}
	snapshot, e := os.Open(dest)
	if e != nil {
		return "", true, e
	}
	hash, e := digest(contextReader{ctx, snapshot})
	snapshot.Close()
	if e != nil {
		return "", true, e
	}
	current, _, e := scanHash(ctx, root, rel)
	if e != nil {
		return "", true, holdMissing(e)
	}
	if current != hash {
		return "", true, safetyHold{errSourceChangedDuringCopy}
	}
	return hash, true, nil
}
func checkOwned(root *os.Root, files []OwnedFile) error {
	return checkOwnedContext(context.Background(), root, files)
}

func checkOwnedContext(ctx context.Context, root *os.Root, files []OwnedFile) error {
	for _, f := range files {
		if e := checkHashContext(ctx, root, f.Path, f.Hash, fmt.Sprintf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", f.Path)); e != nil {
			return e
		}
	}
	return nil
}

// OutputCheck is the observed state of one owned file. Current is its hash
// now, empty when it is missing; Problem explains a state that cannot be
// retained, such as a symbolic link, a directory or an unreadable file.
type OutputCheck struct {
	OwnedFile
	Current, Problem string
}

func observe(root *os.Root, files []OwnedFile) []OutputCheck {
	var out []OutputCheck
	for _, f := range files {
		c := OutputCheck{OwnedFile: f}
		h, e := rootHash(root, f.Path)
		switch {
		case e == nil:
			c.Current = h
		case !errors.Is(e, fs.ErrNotExist):
			c.Problem = e.Error()
		}
		out = append(out, c)
	}
	return out
}
func preflight(root *os.Root, j Journal) error {
	return preflightContext(context.Background(), root, j)
}

func preflightContext(ctx context.Context, root *os.Root, j Journal) error {
	if e := checkOwnedContext(ctx, root, j.Old); e != nil {
		return e
	}
	old := map[string]string{}
	for _, f := range j.Old {
		old[f.Path] = f.Hash
	}
	for _, f := range j.New {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := regularPath(root, f.Path); e != nil {
			return e
		}
		if old[f.Path] != "" {
			continue
		}
		_, e := root.Lstat(f.Path)
		if e == nil {
			return safetyHold{fmt.Errorf("unrelated output collision: %s", f.Path)}
		}
		if !errors.Is(e, fs.ErrNotExist) {
			return e
		}
	}
	return ctx.Err()
}

// Exchange keeps the previous file in private staging, even if another writer
// changes it after the integrity check. Recovery inspects both sides. Both
// parents open without symbolic links, so a parent swapped for a link after
// the checks cannot redirect the rename to a file outside the journal.
func move(root *os.Root, a, b string, flags uint) error {
	ad, e := openDirectory(root, filepath.Dir(a))
	if e != nil {
		return e
	}
	defer ad.Close()
	bd, e := openDirectory(root, filepath.Dir(b))
	if e != nil {
		return e
	}
	defer bd.Close()
	return unix.Renameat2(int(ad.Fd()), filepath.Base(a), int(bd.Fd()), filepath.Base(b), flags)
}
func publish(root *os.Root, j Journal) error {
	old := map[string]string{}
	for _, f := range j.Old {
		old[f.Path] = f.Hash
	}
	next := map[string]bool{}
	for _, f := range j.New {
		next[f.Path] = true
		if e := regularPath(root, f.Path); e != nil {
			return e
		}
		current, e := rootHash(root, f.Path)
		if e != nil && !errors.Is(e, fs.ErrNotExist) {
			return e
		}
		if current == f.Hash {
			if old[f.Path] == "" {
				if _, err := root.Lstat(f.Stage); err == nil {
					return safetyHold{fmt.Errorf("unrelated output collision: %s", f.Path)}
				} else if !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			// An interrupted exchange must still have the unchanged previous bytes.
			if old[f.Path] != "" && old[f.Path] != f.Hash {
				if e := checkHash(root, f.Stage, old[f.Path], fmt.Sprintf("replacement backup changed: %s; both files are retained", f.Path)); e != nil {
					return e
				}
			}
			// A previous attempt can have moved the file but failed to sync.
			if e = syncDir(root, filepath.Dir(f.Path)); e != nil {
				return e
			}
			if e = syncDir(root, filepath.Dir(f.Stage)); e != nil {
				return e
			}
			continue
		}
		if old[f.Path] != "" && current != old[f.Path] {
			return safetyHold{errors.Join(fmt.Errorf("owned output changed or is missing: %s", f.Path), e)}
		}
		if old[f.Path] == "" && e == nil {
			return safetyHold{fmt.Errorf("unrelated output collision: %s", f.Path)}
		}
		if e := checkHash(root, f.Stage, f.Hash, fmt.Sprintf("validated stage changed or is missing: %s", f.Stage)); e != nil {
			return e
		}
		if e = root.MkdirAll(filepath.Dir(f.Path), 0755); e != nil {
			return e
		}
		if old[f.Path] != "" {
			if e = move(root, f.Stage, f.Path, unix.RENAME_EXCHANGE); e != nil {
				return holdMissing(e)
			}
			if e = checkHash(root, f.Stage, old[f.Path], fmt.Sprintf("output changed during replacement: %s; previous bytes remain in staging", f.Path)); e != nil {
				return e
			}
		} else {
			if e = move(root, f.Stage, f.Path, unix.RENAME_NOREPLACE); e != nil {
				e = fmt.Errorf("publish without overwrite: %w", e)
				if errors.Is(e, fs.ErrExist) {
					return safetyHold{e}
				}
				return holdMissing(e)
			}
		}
		if e = syncDir(root, filepath.Dir(f.Path)); e != nil {
			return e
		}
		if e = syncDir(root, filepath.Dir(f.Stage)); e != nil {
			return e
		}
	}
	// Confirm the entire new set before removing superseded owned files.
	for _, f := range j.New {
		if e := checkHash(root, f.Path, f.Hash, fmt.Sprintf("published file changed: %s", f.Path)); e != nil {
			return e
		}
	}
	for i, f := range j.Old {
		if next[f.Path] {
			continue
		}
		backup := filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i))
		h, e := rootHash(root, f.Path)
		if errors.Is(e, fs.ErrNotExist) {
			if e = checkHash(root, backup, f.Hash, fmt.Sprintf("superseded output missing: %s", f.Path)); e != nil {
				return e
			}
			if e = syncDir(root, filepath.Dir(f.Path)); e != nil {
				return e
			}
			if e = syncDir(root, j.Directory); e != nil {
				return e
			}
			continue
		}
		if e != nil {
			return e
		}
		if h != f.Hash {
			return safetyHold{fmt.Errorf("superseded output changed: %s", f.Path)}
		}
		if e = move(root, f.Path, backup, unix.RENAME_NOREPLACE); e != nil {
			if errors.Is(e, fs.ErrExist) {
				return safetyHold{fmt.Errorf("retirement backup collision %s: %w", backup, e)}
			}
			return holdMissing(e)
		}
		if e = checkHash(root, backup, f.Hash, fmt.Sprintf("superseded output changed during retirement: %s; retained in staging", f.Path)); e != nil {
			return e
		}
		if e = syncDir(root, filepath.Dir(f.Path)); e != nil {
			return e
		}
		if e = syncDir(root, j.Directory); e != nil {
			return e
		}
	}
	return nil
}

// Delete only known, unchanged private files after the completed job is durable.
// Unknown files and incomplete stages remain for operator inspection.
func (s *Store) cleanupStage(j Journal, source, sourceHash string) {
	// An archived directory is permanent evidence, even if a caller supplies
	// its old journal again. A database failure also leaves all files intact.
	if filepath.Dir(j.Directory) != ".staging" || filepath.Clean(j.Directory) != j.Directory {
		return
	}
	var archived int
	if e := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", j.Directory).Scan(&archived); e != nil || archived != 0 {
		return
	}
	root := s.output
	remove := func(p, h string) {
		if filepath.Dir(p) != j.Directory || filepath.Clean(p) != p {
			return
		}
		if got, e := rootHash(root, p); e == nil && got == h {
			_ = root.Remove(p)
		}
	}
	// Retained external bytes stay in staging after they are replaced or retired.
	old := map[string]OwnedFile{}
	for i, f := range j.Old {
		old[f.Path] = f
		if !f.External {
			remove(filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i)), f.Hash)
		}
	}
	for _, f := range j.New {
		previous, replaced := old[f.Path]
		switch {
		case !replaced:
			remove(f.Stage, f.Hash)
		case !previous.External:
			remove(f.Stage, previous.Hash)
		}
	}
	remove(filepath.Join(j.Directory, "source"+strings.ToLower(filepath.Ext(source))), sourceHash)
	_ = root.Remove(j.Directory)
}
