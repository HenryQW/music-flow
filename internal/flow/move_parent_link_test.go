package flow

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// A parent swapped for a symbolic link after the publication checks must not
// redirect the exchange to another directory's file.
func TestMoveRefusesParentSwappedForLink(t *testing.T) {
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
	files := map[string]string{
		"library/track.m4a":       "old owned bytes",
		"other/track.m4a":         "unrelated bytes",
		".staging/held/audio.m4a": "new validated bytes",
	}
	for p, v := range files {
		if err := root.WriteFile(p, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// The external change happens after regularPath and the hash checks.
	if err := root.Rename("library", "library-original"); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink("other", "library"); err != nil {
		t.Fatal(err)
	}
	err = move(root, ".staging/held/audio.m4a", "library/track.m4a", unix.RENAME_EXCHANGE)
	var hold safetyHold
	if !errors.As(err, &hold) {
		t.Fatalf("exchange through a parent link: %v", err)
	}
	for p, want := range map[string]string{
		"other/track.m4a":            "unrelated bytes",
		"library-original/track.m4a": "old owned bytes",
		".staging/held/audio.m4a":    "new validated bytes",
	} {
		if got, err := root.ReadFile(p); err != nil || string(got) != want {
			t.Fatalf("%s changed: %q %v", p, got, err)
		}
	}
}
