package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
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
	// New replacement journals reserve a private backup name before any file move.
	ParkedReplacement bool `json:",omitempty"`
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

type hashObservationKey struct{}

// earlyHashesKey carries digests computed before Store.mu was taken.
type earlyHashesKey struct{}

type earlyHash struct {
	hash string
	info fs.FileInfo
}

type earlyHashes struct {
	root  *os.Root
	files map[string]earlyHash
}

// earlySourceHash reads the source of a job before Store.mu is taken, so a slow
// disk does not stop the worker and the other pages. A file that did not change
// since the scan hashed it is not read again. Publication copies the source and
// compares each byte with the approved hash, so an approval publishes no other bytes.
func (s *Store) earlySourceHash(id int64) context.Context {
	ctx := context.WithValue(context.Background(), statWitnessKey{}, &statWitness{db: s.db})
	var source string
	if s.db.QueryRow("SELECT source FROM jobs WHERE id=?", id).Scan(&source) != nil {
		return ctx
	}
	hash, info, err := scanHash(ctx, s.input, source)
	if err != nil {
		return ctx // The check under the lock names the problem.
	}
	return context.WithValue(ctx, earlyHashesKey{}, earlyHashes{s.input, map[string]earlyHash{source: {hash, info}}})
}

// hashWithEarlyRead reopens a selected source under the normal read rules. If its
// witness changed, hash the newly opened file instead of trusting the early read.
func hashWithEarlyRead(ctx context.Context, root *os.Root, p string) (string, fs.FileInfo, error) {
	hashes, _ := ctx.Value(earlyHashesKey{}).(earlyHashes)
	saved, ok := hashes.files[p]
	if !ok || hashes.root != root {
		return scanHash(ctx, root, p)
	}
	f, err := openRegular(root, p)
	if err != nil {
		return "", nil, err
	}
	info, err := f.Stat()
	if err != nil || !sameSource(saved.info, info) {
		return scanHashOpened(ctx, f)
	}
	if err := f.Close(); err != nil {
		return "", nil, scanHashCloseError{fmt.Errorf("close hashed file: %w", err)}
	}
	return saved.hash, info, nil
}

func rootHashContext(ctx context.Context, root *os.Root, p string) (string, error) {
	hash, info, err := hashWithEarlyRead(ctx, root, p)
	if err == nil {
		if observe, ok := ctx.Value(hashObservationKey{}).(func(*os.Root, string, fs.FileInfo)); ok {
			observe(root, p, info)
		}
	}
	return hash, err
}

// syncDirAncestors persists each directory entry from the child to the root.
func syncDirAncestors(root *os.Root, dir string) error {
	for {
		if err := syncDir(root, dir); err != nil {
			return err
		}
		if dir == "." {
			return nil
		}
		dir = filepath.Dir(dir)
	}
}

func syncDir(root *os.Root, p string) error {
	f, e := openDirectory(root, p)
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
	hash, created, err := copySourceTracked(ctx, root, rel, dest)
	if created != nil {
		created.Close()
	}
	return hash, err
}

// copySourceTracked returns the open destination that this call created, also
// after a later failure. A failed exclusive create returns no file and must never
// authorize removal of an existing destination. The caller closes the file.
func copySourceTracked(ctx context.Context, root *os.Root, rel, dest string) (string, *os.File, error) {
	in, e := openRegular(root, rel)
	if e != nil {
		return "", nil, holdMissing(e)
	}
	defer in.Close()
	info, e := in.Stat()
	if e != nil {
		return "", nil, e
	}
	if info.Size() > 512<<20 {
		return "", nil, safetyHold{errors.New("source exceeds 512 MiB")}
	}
	out, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", nil, e
	}
	// Closing one descriptor reports write errors. The other keeps the identity.
	fd, e := unix.FcntlInt(out.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if e != nil {
		return "", out, e
	}
	created := os.NewFile(uintptr(fd), dest)
	_, e = io.Copy(out, contextReader{ctx, io.LimitReader(in, (512<<20)+1)})
	closeErr := out.Close()
	if e != nil {
		return "", created, e
	}
	if closeErr != nil {
		return "", created, closeErr
	}
	snapshot, e := os.Open(dest)
	if e != nil {
		return "", created, e
	}
	hash, e := digest(contextReader{ctx, snapshot})
	snapshot.Close()
	if e != nil {
		return "", created, e
	}
	current, _, e := scanHash(ctx, root, rel)
	if e != nil {
		return "", created, holdMissing(e)
	}
	if current != hash {
		return "", created, safetyHold{errSourceChangedDuringCopy}
	}
	return hash, created, nil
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
	return observeContext(context.Background(), root, files)
}

func observeContext(ctx context.Context, root *os.Root, files []OwnedFile) []OutputCheck {
	var out []OutputCheck
	for _, f := range files {
		c := OutputCheck{OwnedFile: f}
		h, e := rootHashContext(ctx, root, f.Path)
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

type collisionError struct{ file NewFile }

func (e collisionError) Error() string {
	return fmt.Sprintf("unrelated output collision: %s", e.file.Path)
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
		if j.ParkedReplacement {
			if err := absent(root, f.Stage+".previous"); err != nil {
				return err
			}
		}
		if old[f.Path] != "" {
			continue
		}
		_, e := root.Lstat(f.Path)
		if e == nil {
			return safetyHold{collisionError{file: f}}
		}
		if !errors.Is(e, fs.ErrNotExist) {
			return e
		}
	}
	return ctx.Err()
}

// A publication entry keeps its parent open from the integrity check through
// rename and sync, so a different directory cannot receive the operation.
type publicationEntry struct {
	path   string
	parent *os.File
}

func openPublicationEntry(root *os.Root, path string) (publicationEntry, error) {
	if !filepath.IsLocal(path) {
		return publicationEntry{}, safetyHold{errors.New("path must remain inside its root")}
	}
	parent, err := openDirectory(root, filepath.Dir(path))
	return publicationEntry{path, parent}, err
}

func (e publicationEntry) hash() (string, error) {
	f, err := openConfinedAt(e.parent, filepath.Base(e.path), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOCTTY|unix.O_NONBLOCK, false)
	if err != nil {
		return "", err
	}
	hash, _, err := scanHashOpened(context.Background(), f)
	return hash, err
}

func (e publicationEntry) checkHash(want, problem string) error {
	hash, err := e.hash()
	if err != nil {
		return holdMissing(fmt.Errorf("check file integrity %s: %w", e.path, err))
	}
	if hash != want {
		return safetyHold{errors.New(problem)}
	}
	return nil
}

func (e publicationEntry) checkParent(root *os.Root) error {
	path := filepath.Dir(e.path)
	current, err := openDirectory(root, path)
	if err != nil {
		return holdMissing(err)
	}
	defer current.Close()
	checked, err := e.parent.Stat()
	if err != nil {
		return err
	}
	named, err := current.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(checked, named) {
		return safetyHold{fmt.Errorf("publication parent changed: %s", path)}
	}
	return nil
}

func movePublicationEntries(root *os.Root, from, to publicationEntry, flags uint) error {
	if err := from.checkParent(root); err != nil {
		return err
	}
	if err := to.checkParent(root); err != nil {
		return err
	}
	return unix.Renameat2(int(from.parent.Fd()), filepath.Base(from.path), int(to.parent.Fd()), filepath.Base(to.path), flags)
}

func publish(root *os.Root, j Journal) error {
	old := map[string]string{}
	for _, f := range j.Old {
		old[f.Path] = f.Hash
	}
	next := map[string]bool{}
	for _, f := range j.New {
		next[f.Path] = true
		if err := publishFile(root, f, old[f.Path], j.ParkedReplacement); err != nil {
			return err
		}
	}
	// Confirm the entire new set before removing superseded owned files.
	for _, f := range j.New {
		if err := checkHash(root, f.Path, f.Hash, fmt.Sprintf("published file changed: %s", f.Path)); err != nil {
			return err
		}
	}
	for i, f := range j.Old {
		if next[f.Path] {
			continue
		}
		backup := filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i))
		if err := retireFile(root, f, backup); err != nil {
			return err
		}
	}
	return nil
}

func publishFile(root *os.Root, f NewFile, old string, parkedReplacement bool) error {
	if err := regularPath(root, f.Path); err != nil {
		return err
	}
	dest, err := openPublicationEntry(root, f.Path)
	var current string
	if err == nil {
		defer dest.parent.Close()
		current, err = dest.hash()
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if parkedReplacement {
		stage, stageErr := openPublicationEntry(root, f.Stage)
		if stageErr == nil {
			defer stage.parent.Close()
			parked := publicationEntry{path: f.Stage + ".previous", parent: stage.parent}
			var st unix.Stat_t
			parkedErr := unix.Fstatat(int(stage.parent.Fd()), filepath.Base(parked.path), &st, unix.AT_SYMLINK_NOFOLLOW)
			if parkedErr == nil {
				if old == "" || old == f.Hash || dest.parent == nil {
					return safetyHold{fmt.Errorf("unexpected replacement backup: %s", parked.path)}
				}
				return publishParked(root, f, old, dest, stage, parked)
			}
			if !errors.Is(parkedErr, fs.ErrNotExist) {
				return parkedErr
			}
		} else if !errors.Is(stageErr, fs.ErrNotExist) {
			return stageErr
		}
	}
	if current != f.Hash {
		if old != "" && current != old {
			return safetyHold{errors.Join(fmt.Errorf("owned output changed or is missing: %s", f.Path), err)}
		}
		if old == "" && err == nil {
			return safetyHold{fmt.Errorf("unrelated output collision: %s", f.Path)}
		}
	}
	stage, err := openPublicationEntry(root, f.Stage)
	if err != nil {
		if current != f.Hash || old != "" && old != f.Hash {
			return holdMissing(fmt.Errorf("check file integrity %s: %w", f.Stage, err))
		}
		return err
	}
	defer stage.parent.Close()
	if current == f.Hash {
		if old == "" {
			var stat unix.Stat_t
			err := unix.Fstatat(int(stage.parent.Fd()), filepath.Base(f.Stage), &stat, unix.AT_SYMLINK_NOFOLLOW)
			if err == nil {
				return safetyHold{fmt.Errorf("unrelated output collision: %s", f.Path)}
			}
			if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		// An interrupted exchange must still have the unchanged previous bytes.
		if old != "" && old != f.Hash {
			if err := stage.checkHash(old, fmt.Sprintf("replacement backup changed: %s; both files are retained", f.Path)); err != nil {
				return err
			}
		}
	} else {
		if err := stage.checkHash(f.Hash, fmt.Sprintf("validated stage changed or is missing: %s", f.Stage)); err != nil {
			return err
		}
		if dest.parent == nil {
			if err := root.MkdirAll(filepath.Dir(f.Path), 0755); err != nil {
				return err
			}
			dest, err = openPublicationEntry(root, f.Path)
			if err != nil {
				return err
			}
			defer dest.parent.Close()
		}
	}
	// Persist the ancestors before the move. A prior attempt may already have
	// moved the file, but failed to sync these directories.
	if err := syncDirAncestors(root, filepath.Dir(filepath.Dir(f.Path))); err != nil {
		return err
	}
	if current != f.Hash {
		if old != "" {
			if err := stage.checkParent(root); err != nil {
				return err
			}
			if err := dest.checkParent(root); err != nil {
				return err
			}
			if err := unix.Renameat2(int(stage.parent.Fd()), filepath.Base(stage.path), int(dest.parent.Fd()), filepath.Base(dest.path), unix.RENAME_EXCHANGE); err != nil {
				if parkedReplacement && (errors.Is(err, unix.EINVAL) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS)) {
					parked := publicationEntry{path: f.Stage + ".previous", parent: stage.parent}
					return publishParked(root, f, old, dest, stage, parked)
				}
				return holdMissing(err)
			}
			if err := stage.checkHash(old, fmt.Sprintf("output changed during replacement: %s; previous bytes remain in staging", f.Path)); err != nil {
				return err
			}
		} else if err := movePublicationEntries(root, stage, dest, unix.RENAME_NOREPLACE); err != nil {
			err = fmt.Errorf("publish without overwrite: %w", err)
			if errors.Is(err, fs.ErrExist) {
				return safetyHold{err}
			}
			return holdMissing(err)
		}
	}
	return syncPublicationEntries(root, dest, stage)
}

// publishParked advances only through arrangements containing both known copies.
// Each observed arrangement is synced before the next move, including retries.
func publishParked(root *os.Root, f NewFile, old string, dest, stage, parked publicationEntry) error {
	if err := syncDirAncestors(root, filepath.Dir(filepath.Dir(f.Path))); err != nil {
		return err
	}
	for {
		hashes := make([]string, 3)
		for i, entry := range []publicationEntry{dest, stage, parked} {
			hash, err := entry.hash()
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			hashes[i] = hash
		}
		var from, to publicationEntry
		done := false
		switch {
		case hashes[0] == old && hashes[1] == f.Hash && hashes[2] == "":
			from, to = dest, parked
		case hashes[0] == "" && hashes[1] == f.Hash && hashes[2] == old:
			from, to = stage, dest
		case hashes[0] == f.Hash && hashes[1] == "" && hashes[2] == old:
			from, to = parked, stage
		case hashes[0] == f.Hash && hashes[1] == old && hashes[2] == "":
			done = true
		default:
			return safetyHold{fmt.Errorf("replacement copies changed, missing or collided: %s", f.Path)}
		}
		if err := syncPublicationEntries(root, dest, stage); err != nil {
			return err
		}
		if done {
			return nil
		}
		if err := movePublicationEntries(root, from, to, unix.RENAME_NOREPLACE); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return safetyHold{fmt.Errorf("replacement backup collision: %w", err)}
			}
			return holdMissing(err)
		}
	}
}

func retireFile(root *os.Root, f OwnedFile, backup string) error {
	old, err := openPublicationEntry(root, f.Path)
	var hash string
	if err == nil {
		defer old.parent.Close()
		hash, err = old.hash()
	}
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	if !missing && hash != f.Hash {
		return safetyHold{fmt.Errorf("superseded output changed: %s", f.Path)}
	}
	stage, err := openPublicationEntry(root, backup)
	if err != nil {
		return holdMissing(err)
	}
	defer stage.parent.Close()
	if missing {
		if err := stage.checkHash(f.Hash, fmt.Sprintf("superseded output missing: %s", f.Path)); err != nil {
			return err
		}
		if old.parent == nil {
			return safetyHold{fmt.Errorf("cannot confirm retirement directory: %s", filepath.Dir(f.Path))}
		}
	} else {
		if err := movePublicationEntries(root, old, stage, unix.RENAME_NOREPLACE); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return safetyHold{fmt.Errorf("retirement backup collision %s: %w", backup, err)}
			}
			return holdMissing(err)
		}
		if err := stage.checkHash(f.Hash, fmt.Sprintf("superseded output changed during retirement: %s; retained in staging", f.Path)); err != nil {
			return err
		}
	}
	return syncPublicationEntries(root, stage, old)
}

func syncPublicationEntries(root *os.Root, first, second publicationEntry) error {
	if err := first.parent.Sync(); err != nil {
		return err
	}
	if err := second.parent.Sync(); err != nil {
		return err
	}
	if err := first.checkParent(root); err != nil {
		return err
	}
	return second.checkParent(root)
}

// Delete only known, unchanged private files after the completed job is durable.
// Unknown files and incomplete stages remain for operator inspection.
func (s *Store) cleanupStage(ctx context.Context, j Journal, source, sourceHash string) {
	// An archived directory is permanent evidence, even if a caller supplies
	// its old journal again. A database failure also leaves all files intact.
	if filepath.Dir(j.Directory) != ".staging" || filepath.Clean(j.Directory) != j.Directory {
		return
	}
	var archived int
	if e := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE directory=?", j.Directory).Scan(&archived); e != nil || archived != 0 {
		return
	}
	parent, err := openDirectory(s.output, ".staging")
	if err != nil {
		return
	}
	defer parent.Close()
	name := filepath.Base(j.Directory)
	stage, err := openConfinedAt(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, true)
	if err != nil {
		return
	}
	defer stage.Close()
	remove := func(p, h string) {
		if filepath.Dir(p) != j.Directory || filepath.Clean(p) != p {
			return
		}
		f, info, e := openVerified(stage, filepath.Base(p), h)
		if e == nil {
			e = removeOwned(stage, filepath.Base(p), info)
			f.Close()
		}
		if e != nil && !errors.Is(e, fs.ErrNotExist) {
			log.Printf("kept publication staging %s: %v", p, e)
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
	// The check of superseded stages follows, and names a copy that stays here.
	if s.checkOriginal(ctx, source, sourceHash) == nil {
		remove(filepath.Join(j.Directory, "source"+strings.ToLower(filepath.Ext(source))), sourceHash)
	}
	// Only remove an empty directory. Preserve a file or link at the old name.
	_ = unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
}
