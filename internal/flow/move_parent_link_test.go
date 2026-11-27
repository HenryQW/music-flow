package flow

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// move builds an interrupted publication fixture without checking its hashes.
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

func TestPublicationRefusesReplacedDirectory(t *testing.T) {
	for _, name := range []string{"replacement", "retirement", "staging", "symlink"} {
		t.Run(name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			for _, dir := range []string{"library", "other", ".staging/held"} {
				if err := root.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			const owned, staged = "library/track.m4a", ".staging/held/audio.m4a"
			parent, trigger, leaf := "library", "audio.m4a", "track.m4a"
			if name == "retirement" {
				trigger = "track.m4a"
			}
			if name == "staging" {
				parent, leaf = ".staging/held", "audio.m4a"
			}
			for p, v := range map[string]string{owned: "old owned bytes", staged: "new validated bytes", filepath.Join("other", leaf): "unrelated bytes"} {
				if err := root.WriteFile(p, []byte(v), 0600); err != nil {
					t.Fatal(err)
				}
			}
			oldHash, err := rootHash(root, owned)
			if err != nil {
				t.Fatal(err)
			}
			newHash, err := rootHash(root, staged)
			if err != nil {
				t.Fatal(err)
			}
			j := Journal{Directory: ".staging/held", Old: []OwnedFile{{Path: owned, Hash: oldHash}}}
			switch name {
			case "replacement", "symlink":
				j.New = []NewFile{{Path: owned, Stage: staged, Hash: newHash}}
			case "staging":
				j.New = []NewFile{{Path: "library/new.m4a", Stage: staged, Hash: newHash}}
			}
			originalDigest := digest
			defer func() { digest = originalDigest }()
			swapped := false
			digest = func(r io.Reader) (string, error) {
				h, err := originalDigest(r)
				cr, ok := r.(contextReader)
				if !ok || err != nil || swapped {
					return h, err
				}
				if f := hashReaderFile(cr.r); f != nil && filepath.Base(f.Name()) == trigger {
					if err := root.Rename(parent, "original"); err != nil {
						t.Fatal(err)
					}
					if name == "symlink" {
						if err := root.Symlink("other", parent); err != nil {
							t.Fatal(err)
						}
					} else if err := root.Rename("other", parent); err != nil {
						t.Fatal(err)
					}
					swapped = true
				}
				return h, err
			}
			err = publish(root, j)
			var hold safetyHold
			if !swapped || !errors.As(err, &hold) {
				t.Errorf("directory replacement did not cause a hold: swapped=%t error=%v", swapped, err)
			}
			unrelated := filepath.Join(parent, leaf)
			if name == "symlink" {
				unrelated = filepath.Join("other", leaf)
			}
			unchanged := map[string]string{unrelated: "unrelated bytes"}
			if name == "staging" {
				unchanged["original/audio.m4a"] = "new validated bytes"
				unchanged[owned] = "old owned bytes"
				if _, err := root.Lstat("library/new.m4a"); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("unrelated staged file reached output: %v", err)
				}
			} else {
				unchanged["original/track.m4a"] = "old owned bytes"
				unchanged[staged] = "new validated bytes"
			}
			for p, want := range unchanged {
				if got, err := root.ReadFile(p); err != nil || string(got) != want {
					t.Errorf("%s changed: %q %v", p, got, err)
				}
			}
		})
	}
}
