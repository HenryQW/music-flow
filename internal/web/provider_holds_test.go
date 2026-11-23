package web

import (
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

func TestJobsReportsInterruptedProviderRequests(t *testing.T) {
	base := t.TempDir()
	data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO lrclib_cooldown(id,until) VALUES(1,'pending')"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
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
	if w := request("GET", "/jobs", nil, nil); w.Code != http.StatusSeeOther || strings.Contains(w.Body.String(), "Provider requests need investigation") {
		t.Fatal("unauthenticated hold exposed", w.Code)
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
	jobs := request("GET", "/jobs", nil, signed.Result().Cookies())
	for _, text := range []string{"Provider requests need investigation", "LRCLIB", "Stop the service before inspecting the database", "No automatic recovery is available"} {
		if jobs.Code != http.StatusOK || !strings.Contains(jobs.Body.String(), text) {
			t.Fatalf("missing %q: %d", text, jobs.Code)
		}
	}

	// If jobs cannot be read, provider cooldowns may also be unreadable. Both
	// full and partial responses must retain the investigation guidance.
	store.Close()
	for _, partial := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/jobs", nil)
		for _, c := range signed.Result().Cookies() {
			r.AddCookie(c)
		}
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if partial && !strings.Contains(w.Body.String(), `<section id="job-list"`) {
			t.Fatalf("partial response is not the jobs fragment: %d %s", w.Code, w.Body.String())
		}
		for _, text := range []string{"LRCLIB", "Cover Art Archive", "could not be checked", "Preserve the database and its companion files together"} {
			if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), text) {
				t.Fatalf("partial=%t: missing %q: %d %s", partial, text, w.Code, w.Body.String())
			}
		}
	}
}
