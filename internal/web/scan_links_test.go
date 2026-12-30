package web

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestManualScanNamesSkippedLinks(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler, err := NewWithAnonymousAccess(store, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(input, "folder & link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("absent.flac", filepath.Join(input, "song.flac")); err != nil {
		t.Fatal(err)
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest("GET", "/jobs", nil))
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())[1]
	r := httptest.NewRequest("POST", "/scan", strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range page.Result().Cookies() {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 303 {
		t.Fatalf("a finished scan answers %d: %s", w.Code, w.Body)
	}
	answer := httptest.NewRecorder()
	handler.ServeHTTP(answer, httptest.NewRequest("GET", w.Header().Get("Location"), nil))
	if want := "It skipped 2 links: folder &amp; link and 1 more."; !strings.Contains(answer.Body.String(), want) {
		t.Errorf("the answer does not say %q", want)
	}
	page = httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest("GET", "/jobs", nil))
	for _, want := range []string{"Scan: complete", "· 2 links skipped", "Last complete", "Links that the scan skipped", `<span class="path">folder &amp; link</span>`, "This is a linked folder.", `<span class="path">song.flac</span>`} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(page.Body.String(), "Files that the scan refused") {
		t.Error("the page shows a link as a refused file")
	}
}
