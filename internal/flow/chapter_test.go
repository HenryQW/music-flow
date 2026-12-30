package flow

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// withCuePoints adds cue points without names, as audio editors write them.
func withCuePoints(t *testing.T, wav []byte, samples ...uint32) []byte {
	t.Helper()
	le := binary.LittleEndian
	chunk := le.AppendUint32([]byte("cue "), uint32(4+24*len(samples)))
	chunk = le.AppendUint32(chunk, uint32(len(samples)))
	for i, at := range samples {
		chunk = le.AppendUint32(chunk, uint32(i+1))
		chunk = le.AppendUint32(chunk, at)
		chunk = append(chunk, "data"...)
		chunk = le.AppendUint32(chunk, 0)
		chunk = le.AppendUint32(chunk, 0)
		chunk = le.AppendUint32(chunk, at)
	}
	wav = append(wav, chunk...)
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	return wav
}

// probeWarnings returns the chapters and each complaint about the file.
func probeWarnings(t *testing.T, path string) (chapters, warnings string) {
	t.Helper()
	var out, problems strings.Builder
	c := exec.CommandContext(t.Context(), "ffprobe", "-v", "warning", "-show_entries", "chapter_tags=title:chapter=id", "-of", "csv=p=0", path)
	c.Stdout, c.Stderr = &out, &problems
	if err := c.Run(); err != nil {
		t.Fatal(err, problems.String())
	}
	return strings.TrimSpace(out.String()), problems.String()
}

// The copy holds no chapter names, so it must hold no chapters: an M4A file
// would then point to a chapter track that does not exist.
func TestConversionLeavesNoBrokenChapterLink(t *testing.T) {
	dir := t.TempDir()
	wav := filepath.Join(dir, "source.wav")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=3", "-ac", "2", "-c:a", "pcm_s16le", wav); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(wav)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wav, withCuePoints(t, b, 0, 44100, 88200), 0600); err != nil {
		t.Fatal(err)
	}
	named, mp3 := filepath.Join(dir, "chapters.txt"), filepath.Join(dir, "source.mp3")
	if err := os.WriteFile(named, []byte(";FFMETADATA1\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=0\nEND=1000\ntitle=Part one\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=1000\nEND=3000\ntitle=Part two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	// 32 kHz is no supported rate for a copy, so this MP3 file is encoded again.
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=3", "-i", named, "-map", "0:a", "-map_chapters", "1", "-ac", "2", "-ar", "32000", mp3); err != nil {
		t.Fatal(err)
	}
	for src, count := range map[string]int{wav: 3, mp3: 2} {
		if chapters, _ := probeWarnings(t, src); strings.Count(chapters, "\n") != count-1 {
			t.Fatalf("%s needs %d chapters, has %q", filepath.Base(src), count, chapters)
		}
		for _, p := range Profiles {
			audio, _, err := renderAudio(t.Context(), src, t.TempDir(), metadata(), p)
			if err != nil {
				t.Fatal(p, err)
			}
			if chapters, warnings := probeWarnings(t, audio); chapters != "" || warnings != "" {
				t.Errorf("%s to %s: chapters %q, warnings %q", filepath.Base(src), filepath.Base(audio), chapters, warnings)
			}
		}
	}
}
