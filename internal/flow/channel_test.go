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
