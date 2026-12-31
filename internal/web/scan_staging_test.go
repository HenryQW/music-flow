package web

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestScanStagingAdvisoryAfterRestart(t *testing.T) {
	base := t.TempDir()
	data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(output, ".staging", "check-possible")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	publication := filepath.Join(output, ".staging", "job-1-synthetic")
	if err := os.Mkdir(publication, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(publication, "source.flac"), []byte("saved evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, values url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/jobs", nil, nil); w.Code != http.StatusSeeOther || strings.Contains(w.Body.String(), "Private staging check") {
		t.Fatal("unauthenticated warning exposed", w.Code)
	}
	login := request("GET", "/login", nil, nil)
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(login.Body.String())
	if len(match) != 2 {
		t.Fatal("login token missing")
	}
	signed := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {match[1]}}, login.Result().Cookies())
	if signed.Code != http.StatusSeeOther {
		t.Fatal("login failed", signed.Code)
	}
	overview := request("GET", "/", nil, signed.Result().Cookies())
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(overview.Body.String())
	if len(csrf) != 2 {
		t.Fatal("overview token missing")
	}
	repair := request("GET", "/repair", nil, signed.Result().Cookies())
	for _, text := range []string{"Private staging check", "1 work entry", "1 publication entry", "Ownership unknown", "Stop the service before inspection", "Keep publication staging files"} {
		if !strings.Contains(repair.Body.String(), text) {
			t.Fatalf("missing %q", text)
		}
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(publication, "source.flac")); err != nil || string(got) != "saved evidence" {
		t.Fatalf("publication staging changed: %q %v", got, err)
	}
	for _, name := range []string{"lookup-possible", "fingerprint-possible"} {
		if err := os.Mkdir(filepath.Join(filepath.Dir(stage), name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	repair = request("GET", "/repair", nil, signed.Result().Cookies())
	if !strings.Contains(repair.Body.String(), "3 work entries") {
		t.Fatal("lookup and fingerprint copies were not reported")
	}
	for _, name := range []string{"lookup-possible", "fingerprint-possible"} {
		if err := os.Remove(filepath.Join(filepath.Dir(stage), name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(stage, filepath.Join(filepath.Dir(stage), "renamed-leftover")); err != nil {
		t.Fatal(err)
	}
	repair = request("GET", "/repair", nil, signed.Result().Cookies())
	if !strings.Contains(repair.Body.String(), "1 publication entry") || !strings.Contains(repair.Body.String(), "Stop the service before inspection") {
		t.Fatal("publication-only staging needs safe inspection guidance")
	}
	if err := os.Rename(publication, filepath.Join(filepath.Dir(stage), "renamed-publication")); err != nil {
		t.Fatal(err)
	}
	repair = request("GET", "/repair", nil, signed.Result().Cookies())
	if strings.Contains(repair.Body.String(), "Private staging check") || strings.Contains(repair.Body.String(), "Stop the service before inspection") {
		t.Fatal("zero matches should not suggest inspection")
	}
	if err := os.Rename(filepath.Join(filepath.Dir(stage), "renamed-publication"), publication); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(filepath.Dir(stage), "renamed-leftover"), stage); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Dir(stage)
	if err := os.Rename(staging, staging+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(input, staging); err != nil {
		t.Fatal(err)
	}
	repair = request("GET", "/repair", nil, signed.Result().Cookies())
	if repair.Code != http.StatusOK || !strings.Contains(repair.Body.String(), "Private staging check incomplete") {
		t.Fatal("incomplete check not shown", repair.Code)
	}
	if err := os.Remove(staging); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(staging+"-saved", staging); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE jobs"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/jobs"} {
		failed := request("GET", path, nil, signed.Result().Cookies())
		for _, text := range []string{"Cannot read jobs", "1 immediate scan-*, check-*, lookup-* or fingerprint-* names", "1 job-* name", "Do not remove publication staging", "incomplete: false", "ownership is unknown", "No matching names do not prove staging is clear"} {
			if failed.Code != http.StatusInternalServerError || !strings.Contains(failed.Body.String(), text) {
				t.Fatalf("%s: database error response: status=%d missing %q: %s", path, failed.Code, text, failed.Body.String())
			}
		}
	}
	pathAction := request("POST", "/notifications/lidarr/action", url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"1"}, "action": {"retry"}}, signed.Result().Cookies())
	if pathAction.Code != http.StatusInternalServerError || !strings.Contains(pathAction.Body.String(), "Cannot read path reports") || !strings.Contains(pathAction.Body.String(), "1 immediate scan-*, check-*, lookup-* or fingerprint-* names") {
		t.Fatalf("path report error omitted staging: status=%d body=%s", pathAction.Code, pathAction.Body.String())
	}
	partialRequest := httptest.NewRequest("GET", "/jobs", nil)
	partialRequest.Header.Set("HX-Request", "true")
	partialRequest.Header.Set("HX-Request-Type", "partial")
	for _, c := range signed.Result().Cookies() {
		partialRequest.AddCookie(c)
	}
	partialResponse := httptest.NewRecorder()
	handler.ServeHTTP(partialResponse, partialRequest)
	for _, text := range []string{"Cannot read jobs", `id="job-list"`, `hx-trigger="every 30s"`, "<code>job-</code>: 1", "Do not remove publication staging", "incomplete: false", "ownership is unknown"} {
		if partialResponse.Code != http.StatusInternalServerError || !strings.Contains(partialResponse.Body.String(), text) {
			t.Fatalf("poll error response: status=%d missing %q: %s", partialResponse.Code, text, partialResponse.Body.String())
		}
	}
	if err := os.Rename(staging, staging+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(input, staging); err != nil {
		t.Fatal(err)
	}
	repair = request("GET", "/jobs", nil, signed.Result().Cookies())
	if repair.Code != http.StatusInternalServerError || !strings.Contains(repair.Body.String(), "incomplete: true") {
		t.Fatalf("incomplete check not shown with database error: status=%d body=%s", repair.Code, repair.Body.String())
	}
	if w := request("GET", "/jobs", nil, nil); w.Code != http.StatusSeeOther || strings.Contains(w.Body.String(), "staging") {
		t.Fatal("unauthenticated error exposed staging", w.Code)
	}
}
