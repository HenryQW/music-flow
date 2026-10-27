package flow

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

type OwnedFile struct{ Path, Hash string }
type NewFile struct{ Path, Hash, Stage string }
type Journal struct {
	Old       []OwnedFile
	New       []NewFile
	Directory string
}

// Refuse symbolic links, including links that remain inside a configured root.
func regularPath(root *os.Root, p string, missing bool) error {
	if !filepath.IsLocal(p) {
		return errors.New("path must remain inside its root")
	}
	parts := strings.Split(filepath.Clean(p), string(filepath.Separator))
	for i := range parts {
		info, e := root.Lstat(filepath.Join(parts[:i+1]...))
		if e != nil {
			if missing && errors.Is(e, fs.ErrNotExist) {
				return nil
			}
			return e
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("symbolic links are not supported")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return errors.New("parent is not a directory")
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() {
			return errors.New("expected a regular file")
		}
	}
	return nil
}
func rootHash(root *os.Root, p string) (string, error) {
	if e := regularPath(root, p, false); e != nil {
		return "", e
	}
	f, e := root.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return "", e
	}
	if info.Size() > 512<<20 {
		return "", errors.New("audio or sidecar exceeds 512 MiB")
	}
	return digest(f)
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
	if e := regularPath(root, rel, false); e != nil {
		return "", e
	}
	in, e := root.Open(rel)
	if e != nil {
		return "", e
	}
	defer in.Close()
	info, e := in.Stat()
	if e != nil {
		return "", e
	}
	if info.Size() > 512<<20 {
		return "", errors.New("source exceeds 512 MiB")
	}
	out, e := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", e
	}
	_, e = io.Copy(out, io.LimitReader(in, (512<<20)+1))
	closeErr := out.Close()
	if e != nil {
		return "", e
	}
	if closeErr != nil {
		return "", closeErr
	}
	hash, e := fileHash(dest)
	if e != nil {
		return "", e
	}
	current, e := rootHash(root, rel)
	if e != nil {
		return "", e
	}
	if current != hash {
		return "", errors.New("source changed during copy; scan completed files again")
	}
	return hash, nil
}
func checkOwned(root *os.Root, files []OwnedFile) error {
	for _, f := range files {
		h, e := rootHash(root, f.Path)
		if e != nil || h != f.Hash {
			return fmt.Errorf("owned output changed or is missing: %s; restore the saved file or retain the external change outside this workflow", f.Path)
		}
	}
	return nil
}
func preflight(root *os.Root, j Journal) error {
	if e := checkOwned(root, j.Old); e != nil {
		return e
	}
	old := map[string]string{}
	for _, f := range j.Old {
		old[f.Path] = f.Hash
	}
	for _, f := range j.New {
		if e := regularPath(root, f.Path, true); e != nil {
			return e
		}
		if old[f.Path] != "" {
			continue
		}
		_, e := root.Lstat(f.Path)
		if !errors.Is(e, fs.ErrNotExist) {
			return fmt.Errorf("unrelated output collision: %s", f.Path)
		}
	}
	return nil
}

// Exchange keeps the previous file in private staging, even if another writer
// changes it after the integrity check. Recovery inspects both sides.
func move(root *os.Root, a, b string, flags uint) error {
	ad, e := root.Open(filepath.Dir(a))
	if e != nil {
		return e
	}
	defer ad.Close()
	bd, e := root.Open(filepath.Dir(b))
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
		if e := regularPath(root, f.Path, true); e != nil {
			return e
		}
		current, e := rootHash(root, f.Path)
		if e != nil && !errors.Is(e, fs.ErrNotExist) {
			return e
		}
		if current == f.Hash {
			if old[f.Path] == "" {
				if _, err := root.Lstat(f.Stage); !errors.Is(err, fs.ErrNotExist) {
					return fmt.Errorf("unrelated output collision: %s", f.Path)
				}
			}
			// An interrupted exchange must still have the unchanged previous bytes.
			if old[f.Path] != "" && old[f.Path] != f.Hash {
				h, e := rootHash(root, f.Stage)
				if e != nil || h != old[f.Path] {
					return fmt.Errorf("replacement backup changed: %s; both files are retained", f.Path)
				}
			}
			continue
		}
		if old[f.Path] != "" && current != old[f.Path] {
			return fmt.Errorf("owned output changed or is missing: %s", f.Path)
		}
		if old[f.Path] == "" && e == nil {
			return fmt.Errorf("unrelated output collision: %s", f.Path)
		}
		h, e := rootHash(root, f.Stage)
		if e != nil || h != f.Hash {
			return fmt.Errorf("validated stage changed or is missing: %s", f.Stage)
		}
		if e = root.MkdirAll(filepath.Dir(f.Path), 0755); e != nil {
			return e
		}
		if old[f.Path] != "" {
			if e = move(root, f.Stage, f.Path, unix.RENAME_EXCHANGE); e != nil {
				return e
			}
			h, e = rootHash(root, f.Stage)
			if e != nil || h != old[f.Path] {
				return fmt.Errorf("output changed during replacement: %s; previous bytes remain in staging", f.Path)
			}
		} else {
			if e = move(root, f.Stage, f.Path, unix.RENAME_NOREPLACE); e != nil {
				return fmt.Errorf("publish without overwrite: %w", e)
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
		h, e := rootHash(root, f.Path)
		if e != nil || h != f.Hash {
			return fmt.Errorf("published file changed: %s", f.Path)
		}
	}
	for i, f := range j.Old {
		if next[f.Path] {
			continue
		}
		backup := filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i))
		h, e := rootHash(root, f.Path)
		if errors.Is(e, fs.ErrNotExist) {
			saved, err := rootHash(root, backup)
			if err == nil && saved == f.Hash {
				continue
			}
			return fmt.Errorf("superseded output missing: %s", f.Path)
		}
		if e != nil || h != f.Hash {
			return fmt.Errorf("superseded output changed: %s", f.Path)
		}
		if e = move(root, f.Path, backup, unix.RENAME_NOREPLACE); e != nil {
			return e
		}
		if h, e = rootHash(root, backup); e != nil || h != f.Hash {
			return fmt.Errorf("superseded output changed during retirement: %s; retained in staging", f.Path)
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
func cleanupStage(root *os.Root, j Journal, source, sourceHash string) {
	remove := func(p, h string) {
		if got, e := rootHash(root, p); e == nil && got == h {
			_ = root.Remove(p)
		}
	}
	old := map[string]string{}
	for i, f := range j.Old {
		old[f.Path] = f.Hash
		remove(filepath.Join(j.Directory, fmt.Sprintf("obsolete-%d", i)), f.Hash)
	}
	for _, f := range j.New {
		h := old[f.Path]
		if h == "" {
			h = f.Hash
		}
		remove(f.Stage, h)
	}
	remove(filepath.Join(j.Directory, "source"+strings.ToLower(filepath.Ext(source))), sourceHash)
	_ = root.Remove(j.Directory)
}
