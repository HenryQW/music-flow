package flow

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChineseTitleConversionRejectsUnsafeResults(t *testing.T) {
	for _, tt := range []struct {
		name, script, want string
		fail               bool
	}{
		{"valid", `printf '繁体中文'`, "繁体中文", false},
		{"zero exit with diagnostic", `printf 'converted'; printf 'invalid configuration' >&2`, "", true},
		{"invalid UTF-8", `printf '\377'`, "", true},
		{"empty result", `:`, "", true},
		{"oversized result", `head -c 2048 /dev/zero | tr '\000' a`, "", true},
		{"nonzero exit", `printf 'converted'; exit 1`, "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "opencc")
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"+tt.script+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			got, err := convertChineseTitleWith(context.Background(), "繁體中文", path)
			if tt.fail {
				if err == nil || got != "" {
					t.Fatalf("unsafe conversion accepted: %q, %v", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("conversion = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestChineseTitleConversionRejectsInvalidInputAndCancellation(t *testing.T) {
	for _, input := range []string{"", string([]byte{0xff}), "a\nb", strings.Repeat("a", 1025)} {
		if got, err := convertChineseTitle(context.Background(), input); err == nil || got != "" {
			t.Fatalf("accepted input %q: %q, %v", input, got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := convertChineseTitle(ctx, "繁體"); err == nil || got != "" {
		t.Fatalf("accepted cancelled conversion: %q, %v", got, err)
	}
}
