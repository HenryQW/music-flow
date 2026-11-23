package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestDateCorrectionHistoryPages(t *testing.T) {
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
	j := flow.Job{ID: 1, Revision: 1, State: "review", Source: "sample.flac", Proposed: flow.Metadata{Tags: map[string][]string{}}, DateCorrectionHistory: []flow.TrackCorrection{{
		Before: []string{"<first>", "<second>"}, Values: []string{"<corrected>"}, Source: "source<prior>.flac", SourceHash: "prior-hash", Note: "<edition evidence>", At: time.Date(2026, 2, 3, 4, 5, 6, 123456789, time.UTC),
	}}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	h, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	m := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
	if len(m) != 2 {
		t.Fatal("missing login token")
	}
	w = request("POST", "/login", url.Values{"csrf": {m[1]}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	for _, path := range []string{"/review?id=1", "/history?id=1", "/correct-track?id=1"} {
		w = request("GET", path, nil)
		page := w.Body.String()
		for _, want := range []string{"Historical date correction evidence", "do not approve a later identity or establish the current date", "&lt;first&gt;", "&lt;second&gt;", "&lt;corrected&gt;", "source&lt;prior&gt;.flac", "prior-hash", "&lt;edition evidence&gt;", "2026-02-03 04:05:06.123456789"} {
			if w.Code != 200 || !strings.Contains(page, want) {
				t.Fatalf("%s missing %q: status %d", path, want, w.Code)
			}
		}
		if strings.Index(page, "&lt;first&gt;") > strings.Index(page, "&lt;second&gt;") {
			t.Fatalf("%s changed the order of prior values", path)
		}
	}
}
