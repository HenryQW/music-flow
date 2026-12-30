package flow

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// Builds before partial.m4a wrote an unfinished conversion under its final name.
// A failed attempt of such a build left a whole source copy and that file.
func TestSupersededStagingOfAnOldBuild(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := filepath.Join(s.InputPath, "track.flac")
	b := syntheticFLAC(t, src, "s16")
	// Junk after the last frame stops the direct conversion, but the audio is whole.
	b = append(b, bytes.Repeat([]byte("synthetic junk "), 400)...)
	if err := os.WriteFile(src, b, 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, metadata(), "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(s.OutputPath, ".staging")
	name := func(suffix string) string { return "job-" + strconv.FormatInt(j.ID, 10) + "-" + suffix }
	put := func(folder, file string, content []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(staging, folder), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(staging, folder, file), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	gone := func(folder string) bool {
		_, err := os.Stat(filepath.Join(staging, folder))
		return os.IsNotExist(err)
	}
	// The command of the old build, with its final name.
	p := Profiles[j.Profile]
	old := filepath.Join(t.TempDir(), "audio.m4a")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-threads", "1", "-protocol_whitelist", "file,pipe", "-i", src, "-map", "0:a:0", "-map_metadata", "-1",
		"-c:a", "aac", "-b:a", strconv.Itoa(p.Bitrate)+"k", "-ar", strconv.Itoa(p.Rate), "-ac", strconv.Itoa(p.Channels), "-threads", "1", "-n", old); err == nil {
		t.Fatal("the synthetic source does not stop the old conversion")
	}
	cut, err := os.ReadFile(old)
	if err != nil || len(cut) < 200 {
		t.Fatalf("%d bytes, %v", len(cut), err)
	}

	put(name("failed"), "source.flac", b)
	put(name("failed"), "audio.m4a", cut)
	if j = runJob(t, s); j.State != "published" {
		t.Fatalf("%s: %s", j.State, j.Message)
	}
	if !gone(name("failed")) {
		t.Error("the retry succeeded, but the folder of the failed attempt stays")
	}

	published, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	other := bytes.Clone(cut)
	other[len(other)-1] ^= 1
	keep := map[string][]byte{
		"changed":  other,                                                   // one byte that is nowhere else
		"longer":   append(bytes.Clone(published[:len(published)-1]), 0, 1), // not a file of this app
		"external": published,                                               // a finished file, also when it is equal
		"empty":    {},
	}
	for suffix, content := range keep {
		put(name(suffix), "source.flac", b)
		put(name(suffix), "audio.m4a", content)
	}
	put(name("note"), "audio.m4a", cut)
	put(name("note"), "note.txt", []byte("external"))
	put("job-999-other", "audio.m4a", cut)
	// The data folder of the old build has the leftover of a published track.
	put(name("left"), "source.flac", b)
	put(name("left"), "audio.m4a", cut)
	s.Close()
	s = reopen()
	if !gone(name("left")) {
		t.Error("the start keeps the leftover of a published track")
	}
	for suffix, content := range keep {
		if got, err := os.ReadFile(filepath.Join(staging, name(suffix), "audio.m4a")); err != nil || !bytes.Equal(got, content) {
			t.Errorf("%s: a file that is not proven was removed: %v", suffix, err)
		}
	}
	if gone(name("note")) || gone("job-999-other") {
		t.Error("a folder with a foreign file or of another job was removed")
	}
	if now, err := os.ReadFile(src); err != nil || !bytes.Equal(now, b) {
		t.Error("the source changed", err)
	}
	if now, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path)); err != nil || !bytes.Equal(now, published) {
		t.Error("the published copy changed", err)
	}
	// Without a verified published copy nothing is proven.
	put(name("unproven"), "audio.m4a", cut)
	if err := os.WriteFile(filepath.Join(s.OutputPath, j.Owned[0].Path), append(published, 0), 0600); err != nil {
		t.Fatal(err)
	}
	s.removeSupersededStaging(0)
	if gone(name("unproven")) {
		t.Error("a changed published copy proved a leftover")
	}
}
