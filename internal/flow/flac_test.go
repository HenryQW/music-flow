package flow

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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
	sample := filepath.Join(t.TempDir(), "sample.flac")
	size := len(syntheticFLAC(t, sample, "s16"))
	packets, err := tool(t.Context(), "ffprobe", "-v", "error", "-show_entries", "packet=pos", "-of", "csv=p=0", sample)
	if err != nil {
		t.Fatal(err)
	}
	var frames []int
	for _, line := range strings.Fields(string(packets)) {
		at, err := strconv.Atoi(strings.Trim(line, ","))
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, at)
	}
	withoutFrames := func(from, to int) func([]byte) []byte {
		return func(b []byte) []byte { return slices.Delete(b, frames[from], frames[to]) }
	}
	withoutLast := func(b []byte) []byte { return b[:frames[len(frames)-1]] }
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
		{"whole frames missing", "s16", []func([]byte) []byte{withoutFrames(20, 40)}, false},
		{"last frame missing", "s16", []func([]byte) []byte{withoutLast}, false},
		{"no MD5, whole frames missing", "s16", []func([]byte) []byte{zeroMD5, withoutFrames(20, 40)}, false},
		{"no MD5, one frame missing", "s16", []func([]byte) []byte{zeroMD5, withoutFrames(20, 21)}, false},
		{"no MD5, last frame missing", "s16", []func([]byte) []byte{zeroMD5, withoutLast}, false},
		{"no MD5, damaged, extra bytes at the end", "s16", []func([]byte) []byte{zeroMD5, damage(size / 2), withTail}, false},
		{"no MD5", "s16", []func([]byte) []byte{zeroMD5}, true},
		{"no MD5, damaged in the middle", "s16", []func([]byte) []byte{zeroMD5, damage(size / 2)}, false},
		{"no MD5, damaged at the end", "s16", []func([]byte) []byte{zeroMD5, damage(size - 400)}, false},
		{"no MD5, cut", "s16", []func([]byte) []byte{zeroMD5, func(b []byte) []byte { return b[:len(b)*2/3] }}, false},
		{"no MD5, cut in the last frame", "s16", []func([]byte) []byte{zeroMD5, func(b []byte) []byte { return b[:len(b)-200] }}, false},
		{"no MD5, extra bytes at the end", "s16", []func([]byte) []byte{zeroMD5, withTail}, true},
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
			dir := t.TempDir()
			copied, _, err := renderAudio(context.Background(), src, dir, m, Profiles[0])
			if !tc.good {
				if err == nil {
					t.Fatal("damaged audio was converted")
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
			if left, err := os.ReadDir(dir); err != nil || len(left) != 1 {
				t.Fatalf("conversion left other files: %v, %v", left, err)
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

// FFmpeg gives each sample size left-aligned in 32 bits. The MD5 of a FLAC file
// uses the smallest number of whole bytes, without alignment.
func TestFLACCheckPacksEachSampleSize(t *testing.T) {
	for bits, want := range map[int][]byte{8: {5, 0xfd}, 12: {5, 0, 0xfd, 0xff}, 16: {5, 0, 0xfd, 0xff}, 20: {5, 0, 0, 0xfd, 0xff, 0xff}, 24: {5, 0, 0, 0xfd, 0xff, 0xff}} {
		var pcm []byte
		for _, sample := range []int32{5, -3} {
			pcm = binary.LittleEndian.AppendUint32(pcm, uint32(sample<<(32-bits)))
		}
		audio := flacAudio{md5: md5.Sum(want), bits: bits, channels: 1}
		check := audio.check()
		// A pipe can split the data inside a sample.
		for _, part := range [][]byte{pcm[:3], pcm[3:5], pcm[5:]} {
			if _, err := check.Write(part); err != nil {
				t.Fatal(err)
			}
		}
		if !check.complete() {
			t.Errorf("%d bits: wrong MD5", bits)
		}
	}
}
