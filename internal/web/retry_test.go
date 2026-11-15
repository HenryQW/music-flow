package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestPublicationRetryOrdinaryPagesAndCancel(t *testing.T) {
	dir := t.TempDir()
	input, output, data := filepath.Join(dir, "input"), filepath.Join(dir, "output"), filepath.Join(dir, "data")
	if e := os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	s, e := flow.Open(data, input, output)
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	db, e := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	due := time.Date(2099, 1, 2, 3, 4, 5, 0, time.UTC)
	for id := int64(1); id <= 2; id++ {
		j := flow.Job{ID: id, Revision: 7, Source: "track.m4a", SourceHash: "synthetic", State: "queued", FullHistory: true,
			Retry: &flow.PublicationRetry{Count: 2, Due: due, Cause: "Identifier check: <sample> stale file handle"}}
		if id == 2 {
			j.Source = "pending.m4a"
			j.Pending = &flow.Journal{Directory: ".staging/pending"}
		}
		j.Message = "Automatic retry 2 of 3 queued; not before " + due.Format(time.RFC3339Nano) + ". Cause: " + j.Retry.Cause
		b, e := json.Marshal(j)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", id, j.Source, string(b)); e != nil {
			t.Fatal(e)
		}
		if _, e = db.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(?, ?, 1, 'queued', ?, 0, 'synthetic', '')", id, time.Now().UTC().Format(time.RFC3339Nano), j.Message); e != nil {
			t.Fatal(e)
		}
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	s, e = flow.Open(data, input, output)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
	}
	var cookies []*http.Cookie
	partial := false
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token.FindStringSubmatch(w.Body.String())[1]}, "password": {"synthetic-password-for-tests"}})
	if w.Code != 303 {
		t.Fatal("login failed", w.Code)
	}
	cookies = w.Result().Cookies()
	for _, page := range []struct {
		path    string
		partial bool
	}{{"/jobs", false}, {"/jobs", true}, {"/history?id=1", false}, {"/history?id=2", false}} {
		path := page.path
		partial = page.partial
		w = request("GET", path, nil)
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, "Automatic retry 2 of 3") || !strings.Contains(body, "2099-01-02 03:04:05") || !strings.Contains(body, "Identifier check: &lt;sample&gt; stale file handle") || strings.Contains(body, "<sample>") {
			t.Fatal("retry detail missing or not escaped", path, w.Code)
		}
		if strings.Contains(body, "Cancellation is not available") != (path != "/history?id=1") {
			t.Fatal("retry journal warning changed", path)
		}
	}
	partial = false
	w = request("GET", "/jobs", nil)
	body := w.Body.String()
	if !strings.Contains(body, `id="job-1-cancel"`) || strings.Contains(body, `id="job-2-cancel"`) || !strings.Contains(body, "Cancellation is not available") {
		t.Fatal("queued cancellation did not follow journal rules")
	}
	form := url.Values{"csrf": {token.FindStringSubmatch(body)[1]}, "id": {"1"}, "revision": {"6"}, "action": {"cancel"}}
	before, e := s.Get(1)
	if e != nil {
		t.Fatal(e)
	}
	if w = request("POST", "/action", form); w.Code != 400 {
		t.Fatal("stale cancel accepted", w.Code)
	}
	got, e := s.Get(1)
	if e != nil || !reflect.DeepEqual(got, before) {
		t.Fatal("stale form changed wait or budget", e)
	}
	form.Set("revision", "7")
	form.Set("id", "2")
	if w = request("POST", "/action", form); w.Code != 400 {
		t.Fatal("pending journal cancelled", w.Code)
	}
	form.Set("id", "1")
	if w = request("POST", "/action", form); w.Code != 303 {
		t.Fatal("ordinary cancel failed", w.Code)
	}
	got, e = s.Get(1)
	if e != nil || got.State != "skipped" || got.Retry != nil || got.SkippedSourceHash != before.SourceHash {
		t.Fatal("cancel did not save skip and clear retry", e)
	}
	if w = request("POST", "/action", form); w.Code != 400 {
		t.Fatal("repeated cancel accepted", w.Code)
	}
	if w = request("GET", "/history?id=1", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "Automatic retry 2 of 3 queued") || !strings.Contains(w.Body.String(), "Queued work cancelled") {
		t.Fatal("cancel removed earlier retry history")
	}
}
