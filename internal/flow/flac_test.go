package flow

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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
	// Two ID3v2 tags of 20 bytes, the second with a footer.
	withID3 := func(b []byte) []byte {
		first := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x14"), make([]byte, 20)...)
		second := append([]byte("ID3\x04\x00\x10\x00\x00\x00\x14"), make([]byte, 20)...)
		return slices.Concat(first, second, []byte("3DI\x04\x00\x10\x00\x00\x00\x14"), b)
	}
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
		{"after ID3 tags", "s16", []func([]byte) []byte{withID3}, true},
		{"after ID3 tags, extra bytes at the end", "s16", []func([]byte) []byte{withID3, withTail}, true},
		{"after ID3 tags, whole frames missing", "s16", []func([]byte) []byte{withoutFrames(20, 40), withID3}, false},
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

// withPictures inserts PICTURE blocks after the first metadata block.
func withPictures(b []byte, bodies ...[]byte) []byte {
	var blocks []byte
	for _, body := range bodies {
		n := len(body)
		blocks = append(append(blocks, 6, byte(n>>16), byte(n>>8), byte(n)), body...)
	}
	return slices.Concat(b[:42], blocks, b[42:])
}

func pictureBlock(kind uint32, mime string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, kind)
	b = append(binary.BigEndian.AppendUint32(b, uint32(len(mime))), mime...)
	b = append(b, make([]byte, 4+16)...) // no description, unknown size and colours
	return append(binary.BigEndian.AppendUint32(b, uint32(len(data))), data...)
}

// An odd picture says nothing about the audio. It must neither stop a good file
// nor hide a damaged one.
func TestFLACConversionIgnoresOddPictures(t *testing.T) {
	dir := t.TempDir()
	cover := func(name string) []byte {
		path := filepath.Join(dir, name)
		if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=64x64", "-frames:v", "1", path); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	jpeg, webp := cover("cover.jpg"), cover("cover.webp")
	good := pictureBlock(3, "image/jpeg", jpeg)
	cut := good[:len(good)-len(jpeg)/2]
	tail := []byte{0x00, 0xff, 0xf8, 0xc9, 0x18, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0xff, 0xf0}
	audio := syntheticFLAC(t, filepath.Join(dir, "audio.flac"), "s16")
	damaged := bytes.Clone(audio)
	for i := range 8 {
		damaged[len(damaged)/2+i] ^= 0x55
	}
	for name, pictures := range map[string][][]byte{
		"WebP":                     {pictureBlock(3, "image/webp", webp)},
		"image/pjpeg":              {pictureBlock(3, "image/pjpeg", jpeg)},
		"image/":                   {pictureBlock(3, "image/", jpeg)},
		"no type name":             {pictureBlock(3, "", jpeg)},
		"unknown kind":             {pictureBlock(99, "image/jpeg", jpeg)},
		"no picture data":          {pictureBlock(3, "image/jpeg", nil)},
		"cut picture":              {cut},
		"good, then an empty one":  {good, pictureBlock(3, "image/jpeg", nil)},
		"good, then a cut one":     {good, cut},
		"good, then a cut heading": {good, good[:6]},
	} {
		t.Run(name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "source.flac")
			render := func(b []byte) error {
				t.Helper()
				if err := os.WriteFile(src, withPictures(b, pictures...), 0600); err != nil {
					t.Fatal(err)
				}
				m, err := readMetadata(src)
				if err != nil {
					t.Fatal(err)
				}
				_, _, err = renderAudio(t.Context(), src, t.TempDir(), m, Profiles[0])
				return err
			}
			if err := render(audio); err != nil {
				t.Error("a picture stopped good audio:", err)
			}
			if err := render(append(bytes.Clone(audio), tail...)); err != nil {
				t.Error("a picture stopped good audio with extra bytes:", err)
			}
			if _, err := chromaprint(t.Context(), src); err != nil {
				t.Error("a picture stopped the fingerprint:", err)
			}
			if err := render(damaged); !errors.Is(err, errFLACDamaged) {
				t.Error("damaged audio with an odd picture was not refused as damaged:", err)
			}
		})
	}
}

// A shutdown or a full disk in the steps for extra bytes says nothing about the source.
func TestFLACExtraBytesStepsDoNotBlameTheSource(t *testing.T) {
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "source.flac")
	b := append(syntheticFLAC(t, src, "s16"), 0x00, 0xff, 0xf8, 0xc9, 0x18, 0x00, 0x11, 0x22, 0x33, 0x44, 0x55, 0xff, 0xf0)
	if err := os.WriteFile(src, b, 0600); err != nil {
		t.Fatal(err)
	}
	m, err := readMetadata(src)
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	render := func(t *testing.T, ctx context.Context, script string) error {
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/bash\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+":"+path)
		dir := t.TempDir()
		_, _, err := renderAudio(ctx, src, dir, m, Profiles[0])
		if err == nil {
			t.Fatal("the failed step was ignored")
		}
		if errors.Is(err, errFLACDamaged) {
			t.Fatal("a good source was called damaged:", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "clean.flac")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatal("the temporary file was left behind", statErr)
		}
		return err
	}
	t.Run("shutdown", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := filepath.Join(t.TempDir(), "started")
		go func() {
			for ctx.Err() == nil {
				if _, err := os.Stat(started); err == nil {
					cancel()
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		err := render(t, ctx, fmt.Sprintf("if [[ \" $* \" == *\" -max_error_rate \"* ]]; then touch %q; exec sleep 60; fi\nexec %q \"$@\"\n", started, encoder))
		if !shutdownInterrupted(ctx, err) {
			t.Fatal("the shutdown was reported as a failure:", err)
		}
	})
	t.Run("temporary file cut", func(t *testing.T) {
		err := render(t, t.Context(), fmt.Sprintf("%q \"$@\" || exit\nif [[ ${@: -1} == */clean.flac ]]; then truncate -s 200000 \"${@: -1}\"; fi\n", encoder))
		if !strings.Contains(err.Error(), "temporary") {
			t.Fatal("the error does not name the temporary file:", err)
		}
	})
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
