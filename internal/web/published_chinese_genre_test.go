package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestPublishedChineseGenrePageReview(t *testing.T) {
	dir := t.TempDir()
	input, data, output := filepath.Join(dir, "input"), filepath.Join(dir, "data"), filepath.Join(dir, "output")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "track.flac"), []byte("synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.WriteFile(filepath.Join(output, "track.m4a"), []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Title"}, "ARTIST": {"Artist"}, "GENRE": {"First <genre>", "繁體中文", "Last"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}}}
	j := flow.Job{ID: 1, Revision: 1, State: "published", Source: "track.flac", SourceHash: hash("synthetic source"), ApprovedSourceHash: hash("synthetic source"), ApprovalNote: "Saved identity evidence", Approved: &m, Proposed: m, Profile: 1, Owned: []flow.OwnedFile{{Path: "track.m4a", Hash: hash("synthetic output"), External: true}}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
	token := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		m := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatal("missing csrf token")
		}
		return m[1]
	}
	if w := request("GET", "/convert-genre?id=1", nil); w.Code != 303 {
		t.Fatal("unprotected page", w.Code)
	}
	if w := request("POST", "/convert-genre", nil); w.Code != 401 {
		t.Fatal("unprotected action", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	w = request("GET", "/convert-genre?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "First &lt;genre&gt;") || !strings.Contains(w.Body.String(), "繁體中文") {
		t.Fatal("missing escaped artists", w.Code, w.Body.String())
	}
	form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {"1"}, "action": {"preview"}, "index": {"1"}, "evidence": {"Booklet <Chinese>"}, "chinese": {"yes"}}
	if w = request("POST", "/convert-genre", form); w.Code != 303 {
		t.Fatal("preview", w.Code, w.Body.String())
	}
	j, err = s.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/convert-genre?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "繁体中文") || !strings.Contains(w.Body.String(), "Booklet &lt;Chinese&gt;") {
		t.Fatal("preview not shown", w.Code, w.Body.String())
	}
	for _, invalid := range []string{"-1", "not-an-index"} {
		form.Set("csrf", token(w))
		form.Set("revision", strconv.Itoa(j.Revision))
		form.Set("index", invalid)
		if w = request("POST", "/convert-genre", form); w.Code != 400 {
			t.Fatal("invalid artist index accepted", invalid, w.Code)
		}
		w = request("GET", "/convert-genre?id=1", nil)
		if strings.Contains(w.Body.String(), "Save conversion and queue") {
			t.Fatal("failed replacement preview left an earlier artist preview actionable", invalid)
		}
		j, err = s.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		form.Set("csrf", token(w))
		form.Set("revision", strconv.Itoa(j.Revision))
		form.Set("index", "1")
		if w = request("POST", "/convert-genre", form); w.Code != 303 {
			t.Fatal("new valid preview", w.Code, w.Body.String())
		}
		j, err = s.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		w = request("GET", "/convert-genre?id=1", nil)
	}
	apply := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"apply"}, "same_identity": {"yes"}}
	if w = request("POST", "/convert-genre", apply); w.Code != 400 {
		t.Fatal("missing consent accepted", w.Code)
	}
	apply.Set("accept", "yes")
	if w = request("POST", "/convert-genre", apply); w.Code != 303 {
		t.Fatal("apply", w.Code, w.Body.String())
	}
	j, err = s.Get(1)
	if err != nil || j.State != "queued" || len(j.PublishedChineseGenreHistory) != 1 || j.TrackCorrections["GENRE"].Note != "" {
		t.Fatal("missing conversion record", err)
	}
	w = request("GET", "/correct-genre?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Historical Chinese genre conversions") || !strings.Contains(w.Body.String(), "Chinese language evidence: Booklet &lt;Chinese&gt;") || strings.Contains(w.Body.String(), "Independent genre rationale: Booklet") {
		t.Fatal("wrong evidence label", w.Code, w.Body.String())
	}
}
