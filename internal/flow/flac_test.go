package flow

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"go.senan.xyz/taglib"
)

const flacTestSeconds = 6

// syntheticFLAC writes generated noise as a tagged FLAC file.
func syntheticFLAC(t *testing.T, path, format string) []byte {
	t.Helper()
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "anoisesrc=d=6:c=pink:r=44100:seed=7", "-ac", "2", "-sample_fmt", format, path); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(path, map[string][]string{"TITLE": {"合成曲"}, "ARTIST": {"甲"}, "ALBUM": {"测试专辑"}, "ALBUMARTIST": {"甲"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"}}, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFLACConversionUsesTheHeaderMD5(t *testing.T) {
	// The bytes look like the start of another frame.
	tail := []byte{0x00, 0xff, 0xf8, 0xc9, 0x18, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0xff, 0xf0}
	withTail := func(b []byte) []byte { return append(b, tail...) }
	zeroMD5 := func(b []byte) []byte { clear(b[26:42]); return b }
	damage := func(at int) func([]byte) []byte {
		return func(b []byte) []byte {
			for i := range 8 {
				b[at+i] ^= 0x55
			}
			return b
		}
	}
	size := len(syntheticFLAC(t, filepath.Join(t.TempDir(), "size.flac"), "s16"))
	for _, tc := range []struct {
		name, format string
		change       []func([]byte) []byte
		good         bool
	}{
		{"good", "s16", nil, true},
		{"good 24 bit", "s32", nil, true},
		{"extra bytes at the end", "s16", []func([]byte) []byte{withTail}, true},
		{"extra bytes at the end, 24 bit", "s32", []func([]byte) []byte{withTail}, true},
		{"damaged in the middle", "s16", []func([]byte) []byte{damage(size / 2)}, false},
		{"damaged at the end", "s16", []func([]byte) []byte{damage(size - 400)}, false},
		{"damaged with extra bytes at the end", "s16", []func([]byte) []byte{damage(size / 2), withTail}, false},
		{"cut", "s16", []func([]byte) []byte{func(b []byte) []byte { return b[:len(b)*2/3] }}, false},
		{"cut in the last frame", "s16", []func([]byte) []byte{func(b []byte) []byte { return b[:len(b)-200] }}, false},
		{"no MD5", "s16", []func([]byte) []byte{zeroMD5}, true},
		{"no MD5, damaged in the middle", "s16", []func([]byte) []byte{zeroMD5, damage(size / 2)}, false},
		{"no MD5, damaged at the end", "s16", []func([]byte) []byte{zeroMD5, damage(size - 400)}, false},
		{"no MD5, cut", "s16", []func([]byte) []byte{zeroMD5, func(b []byte) []byte { return b[:len(b)*2/3] }}, false},
		{"no MD5, cut in the last frame", "s16", []func([]byte) []byte{zeroMD5, func(b []byte) []byte { return b[:len(b)-200] }}, false},
		{"no MD5, extra bytes at the end", "s16", []func([]byte) []byte{zeroMD5, withTail}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "source.flac")
			b := syntheticFLAC(t, src, tc.format)
			for _, change := range tc.change {
				b = change(b)
			}
			if err := os.WriteFile(src, b, 0600); err != nil {
				t.Fatal(err)
			}
			m, err := readMetadata(src)
			if err != nil {
				t.Fatal(err)
			}
			copied, _, err := renderAudio(context.Background(), src, t.TempDir(), m, Profiles[0])
			if !tc.good {
				if err == nil {
					t.Fatal("damaged or unproven audio was converted")
				}
				t.Log(err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if after, err := os.ReadFile(src); err != nil || !bytes.Equal(after, b) {
				t.Fatal("conversion changed the source", err)
			}
			// The noise has the same level everywhere: a missing part would be silent or short.
			pcm := filepath.Join(t.TempDir(), "copy.pcm")
			if _, err = tool(t.Context(), "ffmpeg", "-v", "error", "-xerror", "-i", copied, "-map", "0:a:0", "-ac", "1", "-ar", "8000", "-f", "s16le", pcm); err != nil {
				t.Fatal(err)
			}
			samples, err := os.ReadFile(pcm)
			if err != nil {
				t.Fatal(err)
			}
			if seconds := float64(len(samples)) / 16000; math.Abs(seconds-flacTestSeconds) > 0.05 {
				t.Fatalf("the copy has %.3f s of audio, want %d s", seconds, flacTestSeconds)
			}
			for part := samples[:len(samples)-len(samples)%1600]; len(part) > 0; part = part[1600:] {
				if bytes.Count(part[:1600], []byte{0}) > 400 {
					t.Fatal("the copy has a silent part")
				}
			}
		})
	}
}

func TestFLACFingerprintUsesTheHeaderMD5(t *testing.T) {
	src := filepath.Join(t.TempDir(), "source.flac")
	good := syntheticFLAC(t, src, "s16")
	want, err := chromaprint(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, append(bytes.Clone(good), 0x00, 0xff, 0xf8, 0xc9, 0x18, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0xff, 0xf0), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := chromaprint(t.Context(), src); err != nil || got != want {
		t.Fatalf("extra bytes at the end changed the fingerprint: %v", err)
	}
	if err := os.WriteFile(src, good[:len(good)-200], 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := chromaprint(t.Context(), src); err == nil {
		t.Fatal("a cut file gave a fingerprint")
	}
}
