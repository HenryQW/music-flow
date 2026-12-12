package flow

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// compatibleMP3 returns a one-second 320 kbps stereo MP3 that starts with its
// Info frame, so a render keeps its audio by stream copy.
func compatibleMP3(t *testing.T) []byte {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tone.mp3")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", "-b:a", "320k", "-id3v2_version", "0", p); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func renderMP3Bytes(t *testing.T, b []byte) error {
	t.Helper()
	src := filepath.Join(t.TempDir(), "source.mp3")
	if err := os.WriteFile(src, b, 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err := renderAudio(t.Context(), src, t.TempDir(), metadata(), Profiles[1])
	return err
}

func TestRenderRejectsOutputDurationChange(t *testing.T) {
	b := compatibleMP3(t)
	i := bytes.Index(b[:200], []byte("Info"))
	if i < 0 || b[i+7]&1 == 0 {
		t.Fatal("setup: no Info frame count")
	}
	// The source header claims three times its frames; the copied output gets a true header.
	frames := binary.BigEndian.Uint32(b[i+8:])
	binary.BigEndian.PutUint32(b[i+8:], 3*frames)
	if err := renderMP3Bytes(t, b); err == nil || err.Error() != "output duration or audio profile validation failed" {
		t.Fatalf("source header with %d frames for %d: %v", 3*frames, frames, err)
	}
}

func TestRenderRejectsUndecodableAudio(t *testing.T) {
	b := compatibleMP3(t)
	var starts []int
	for o := 0; o+36 <= len(b) && b[o] == 0xFF && b[o+1]&0xE0 == 0xE0; o += 1044 + int(b[o+2]>>1&1) {
		starts = append(starts, o)
	}
	if len(starts) < 30 {
		t.Fatalf("setup: %d frames", len(starts))
	}
	// Invalid side information in middle frames: demuxing and stream copy still work, decoding does not.
	for _, o := range starts[len(starts)/2 : len(starts)/2+3] {
		copy(b[o+4:o+36], bytes.Repeat([]byte{0xFF}, 32))
	}
	if err := renderMP3Bytes(t, b); err == nil || !strings.Contains(err.Error(), "big_values too big") {
		t.Fatalf("damaged middle frames: %v", err)
	}
}
