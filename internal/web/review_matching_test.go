package web

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewCountsTracksStillInMatching(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-metadata", "title=Song", filepath.Join(input, "song.flac")).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	handler, err := NewWithAnonymousAccess(s, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	page := func() string {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/review", nil))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if got := page(); !strings.Contains(got, "Tracks that automatic matching still checks: 1.") || !strings.Contains(got, "Nothing to review yet") {
		t.Fatal("Review does not say that a track is still in matching")
	}
	_, revision, err := s.AutoMatchPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoMatchEnabled(false, revision); err != nil {
		t.Fatal(err)
	}
	if got := page(); strings.Contains(got, "review-matching") || !strings.Contains(got, "song.flac") {
		t.Fatal("Review still counts a track after matching stopped")
	}
}
