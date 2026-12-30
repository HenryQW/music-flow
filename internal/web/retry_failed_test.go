package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestJobsRetriesAllFailedTracks(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"First", "Second"} {
		if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2",
			"-metadata", "title="+title, "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist",
			"-metadata", "disc=1", "-metadata", "track=1", filepath.Join(input, title+".flac")).CombinedOutput(); err != nil {
			t.Fatal(string(b), err)
		}
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	for id := int64(1); id <= 2; id++ {
		j, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Approve(id, j.Revision, j.Proposed, "", false, false, false, true, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ProcessOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/jobs", nil).Body.String()
	if !strings.Contains(page, "Failed tracks: 2.") || !strings.Contains(page, `action="/jobs/retry-failed"`) || !strings.Contains(page, "Play the source file") {
		t.Fatal("Jobs does not offer the retry or does not explain the failure")
	}
	if w := request("POST", "/jobs/retry-failed", url.Values{"csrf": {"wrong"}}); w.Code != 403 {
		t.Fatal("a form without its token was accepted", w.Code)
	}
	form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}}
	// The browser leaves the page at once; the retry continues.
	gone, leave := context.WithCancel(t.Context())
	leave()
	r := httptest.NewRequestWithContext(gone, "POST", "/jobs/retry-failed", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	handler.ServeHTTP(httptest.NewRecorder(), r)
	for id := int64(1); id <= 2; id++ {
		j, err := s.Get(id)
		if err != nil || j.State != "queued" {
			t.Fatal("the closed page stopped the retry", j.State, err)
		}
		if _, err := s.ProcessOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"Queued again with the saved approval: 2.", "No failed track needs a retry."} {
		w := request("POST", "/jobs/retry-failed", form)
		location, err := w.Result().Location()
		if w.Code != 303 || err != nil || !strings.Contains(location.Query().Get("notice"), want) {
			t.Fatal(w.Code, location, err)
		}
		if page = request("GET", location.String(), nil).Body.String(); strings.Contains(page, `action="/jobs/retry-failed"`) {
			t.Fatal("Jobs offers a retry without a failed track")
		}
	}
}
