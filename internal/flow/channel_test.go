package flow

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMonoProfileKeepsCompatibleStereoAudio(t *testing.T) {
	for _, ext := range []string{"mp3", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, ext)
			hash, e := fileHash(src)
			if e != nil {
				t.Fatal(e)
			}
			encoded, e := encodedHash(t.Context(), src)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, 7); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" || !strings.HasSuffix(j.Owned[0].Path, "."+ext) {
				t.Fatal("compatible audio was not published in its source format", j.Message)
			}
			out := filepath.Join(s.OutputPath, j.Owned[0].Path)
			info, e := inspect(t.Context(), out)
			if e != nil || info.Channels != 2 {
				t.Fatal("mono profile changed compatible stereo channels", info, e)
			}
			if got, e := encodedHash(t.Context(), out); e != nil || got != encoded {
				t.Fatal("compatible encoded stream changed", e)
			}
			if got, e := fileHash(src); e != nil || got != hash {
				t.Fatal("source bytes changed", e)
			}
		})
	}
}

func TestCompatibleLossyKeepsOriginalSampleRate(t *testing.T) {
	src := filepath.Join(t.TempDir(), "source.m4a")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ar", "48000", "-ac", "2", src); err != nil {
		t.Fatal(err)
	}
	original, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := encodedHash(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := renderAudio(t.Context(), src, t.TempDir(), metadata(), Profiles[0])
	if err != nil {
		t.Fatal(err)
	}
	info, err := inspect(t.Context(), out)
	if err != nil || info.Rate != 48000 {
		t.Fatal("compatible input did not retain its sample rate", info, err)
	}
	if hash, err := encodedHash(t.Context(), out); err != nil || hash != encoded {
		t.Fatal("compatible encoded audio changed", err)
	}
	if hash, err := fileHash(src); err != nil || hash != original {
		t.Fatal("source bytes changed", err)
	}
}

func TestWrongCodecEncodeKeepsPublishedCopy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, 0); err != nil {
		t.Fatal(err)
	}
	before := runJob(t, s)
	if before.State != "published" {
		t.Fatal(before.Message)
	}
	if err := s.Action(before.ID, before.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	// Produce MP3 bytes with the selected AAC profile's output filename.
	script := fmt.Sprintf("#!/bin/bash\nargs=(\"$@\")\nfor ((i=0; i<${#args[@]}; i++)); do\n  if [[ ${args[i]} == -c:a && ${args[i+1]} == aac ]]; then\n    args[i+1]=libmp3lame\n    args=(\"${args[@]:0:${#args[@]}-1}\" -f mp3 \"${args[-1]}\")\n    break\n  fi\ndone\nexec %q \"${args[@]}\"\n", encoder)
	if err = os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	j = runJob(t, s)
	if j.State != "failed" || j.Pending != nil || !strings.Contains(j.Message, "output codec validation failed") || !reflect.DeepEqual(j.Owned, before.Owned) {
		t.Fatal("wrong-codec output was not refused before publication", j.Message)
	}
	if err = checkOwned(s.output, before.Owned); err != nil {
		t.Fatal("previous output changed", err)
	}
	if hash, err := fileHash(src); err != nil || hash != before.ApprovedSourceHash {
		t.Fatal("source bytes changed", err)
	}
	stages, err := filepath.Glob(filepath.Join(s.OutputPath, ".staging", "job-*", "audio.m4a"))
	if err != nil || len(stages) != 1 {
		t.Fatal("failed stage was not retained", stages, err)
	}
	info, err := inspect(t.Context(), stages[0])
	if err != nil || info.Codec != "mp3" {
		t.Fatal("test did not produce wrong-codec audio", info, err)
	}
}

func TestWrongSampleRateEncodeKeepsPublishedCopy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, 0); err != nil {
		t.Fatal(err)
	}
	before := runJob(t, s)
	if before.State != "published" {
		t.Fatal(before.Message)
	}
	if err := s.Action(before.ID, before.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	encoder, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	// Keep the real encoder, but produce a compatible rate different from the selected profile.
	script := fmt.Sprintf("#!/bin/bash\nargs=(\"$@\")\nfor ((i=0; i<${#args[@]}; i++)); do\n  if [[ ${args[i]} == -ar ]]; then args[i+1]=48000; fi\ndone\nexec %q \"${args[@]}\"\n", encoder)
	if err = os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	j = runJob(t, s)
	if j.State != "failed" || j.Pending != nil || !strings.Contains(j.Message, "output sample rate validation failed") || !reflect.DeepEqual(j.Owned, before.Owned) {
		t.Fatal("wrong-rate output was not refused before publication", j.Message)
	}
	if err = checkOwned(s.output, before.Owned); err != nil {
		t.Fatal("previous output changed", err)
	}
	if hash, err := fileHash(src); err != nil || hash != before.ApprovedSourceHash {
		t.Fatal("source bytes changed", err)
	}
	stages, err := filepath.Glob(filepath.Join(s.OutputPath, ".staging", "job-*", "audio.m4a"))
	if err != nil || len(stages) != 1 {
		t.Fatal("failed stage was not retained", stages, err)
	}
	info, err := inspect(t.Context(), stages[0])
	if err != nil || info.Rate != 48000 {
		t.Fatal("test did not produce wrong-rate audio", info, err)
	}
}

func TestWrongChannelEncodeKeepsPublishedCopy(t *testing.T) {
	for _, profile := range []int{0, 7} {
		t.Run(Profiles[profile].Summary(), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, 0); e != nil {
				t.Fatal(e)
			}
			before := runJob(t, s)
			if before.State != "published" {
				t.Fatal(before.Message)
			}
			if e := s.SetSettings(profile, false); e != nil {
				t.Fatal(e)
			}
			if e := s.Action(before.ID, before.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
			encoder, e := exec.LookPath("ffmpeg")
			if e != nil {
				t.Fatal(e)
			}
			bin := t.TempDir()
			wrong := 3 - Profiles[profile].Channels
			// Use real audio tools, but force the encoder to produce the other channel count.
			script := fmt.Sprintf("#!/bin/bash\nargs=(\"$@\")\nfor ((i=0; i<${#args[@]}; i++)); do\n  if [[ ${args[i]} == -ac ]]; then args[i+1]=%d; fi\ndone\nexec %q \"${args[@]}\"\n", wrong, encoder)
			if e = os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte(script), 0700); e != nil {
				t.Fatal(e)
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			j = runJob(t, s)
			if j.State != "failed" || j.Pending != nil || !strings.Contains(j.Message, "output channel validation failed") || !reflect.DeepEqual(j.Owned, before.Owned) {
				t.Fatal("wrong-channel output was not refused before publication", j.Message)
			}
			if e = checkOwned(s.output, before.Owned); e != nil {
				t.Fatal("previous output changed", e)
			}
			if hash, e := fileHash(src); e != nil || hash != before.ApprovedSourceHash {
				t.Fatal("source bytes changed", e)
			}
			stages, e := filepath.Glob(filepath.Join(s.OutputPath, ".staging", "job-*", "audio.m4a"))
			if e != nil || len(stages) != 1 {
				t.Fatal("failed stage was not retained", stages, e)
			}
			info, e := inspect(t.Context(), stages[0])
			if e != nil || info.Channels != wrong {
				t.Fatal("test did not produce wrong-channel audio", info, e)
			}
			if hash, e := fileHash(filepath.Join(filepath.Dir(stages[0]), "source.flac")); e != nil || hash != before.ApprovedSourceHash {
				t.Fatal("private source copy was not retained unchanged", e)
			}
		})
	}
}
