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

func TestManualScanSaysThatItRefusedFiles(t *testing.T) {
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
	for _, name := range []string{"a.flac", "b.flac"} {
		if err := os.WriteFile(filepath.Join(input, name), []byte("no audio"), 0600); err != nil {
			t.Fatal(err)
		}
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
	page = httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest("GET", w.Header().Get("Location"), nil))
	for _, want := range []string{"The scan finished.", "refused 2 files", "Scan: complete", "· 2 refused", "Last complete", `<span class="path">a.flac</span>`, `<span class="path">b.flac</span>`} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(page.Body.String(), "2 errors") {
		t.Error("the page shows refused files as errors")
	}
	if strings.Contains(page.Body.String(), "Action not completed") {
		t.Error("the page says that the action did not complete")
	}
}

// The list also shows a file that the scan could not read, so its name says so.
func TestJobsListNamesRefusedAndUncheckedFiles(t *testing.T) {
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
	for name, mode := range map[string]os.FileMode{"a.flac": 0600, "b.flac": 0} {
		if err := os.WriteFile(filepath.Join(input, name), []byte("no audio"), mode); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "1 problem prevented") {
		t.Fatalf("scan: %v", err)
	}
	page := httptest.NewRecorder()
	handler.ServeHTTP(page, httptest.NewRequest("GET", "/jobs", nil))
	for _, want := range []string{"· 1 refused · 1 error", "Files that the scan refused or could not check", `<span class="path">a.flac</span>`, `<span class="path">b.flac</span>`} {
		if !strings.Contains(page.Body.String(), want) {
			t.Errorf("the page does not say %q", want)
		}
	}
}
