package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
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

func TestChineseAlbumArtistWebControls(t *testing.T) {
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "track.flac"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("source")))
	m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"First", "繁體中文", "Third"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}}}
	j := flow.Job{ID: 1, Revision: 1, State: "failed", Source: "track.flac", SourceHash: hash, ApprovedSourceHash: hash, Approved: &m, Proposed: m, Release: &flow.Membership{ID: 1}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	login := request("GET", "/login", nil)
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(login.Body.String())
	if len(match) != 2 {
		t.Fatal("missing login token")
	}
	if w := request("POST", "/login", url.Values{"csrf": {match[1]}, "password": {"synthetic-password-for-tests"}}); w.Code != 303 {
		t.Fatal(w.Code)
	}
	page := request("GET", "/release/correct?release=1", nil)
	match = regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatal("missing form token")
	}
	csrf := match[1]
	displayed := func(page *httptest.ResponseRecorder) string {
		t.Helper()
		match := regexp.MustCompile(`name="displayed" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
		if len(match) != 2 {
			t.Fatal("missing displayed release snapshot")
		}
		return html.UnescapeString(match[1])
	}
	form := url.Values{"csrf": {csrf}, "release": {"1"}, "index": {"1"}, "displayed": {displayed(page)}, "evidence": {"Chinese artist on booklet"}, "chinese": {"yes"}}
	if w := request("POST", "/release/convert-album-artist", form); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	// An older album-only preview has no field discriminator. It cannot be approved.
	var previewBody string
	if err := db.QueryRow("SELECT body FROM release_previews WHERE release=1 ORDER BY id DESC LIMIT 1").Scan(&previewBody); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]json.RawMessage
	if err := json.Unmarshal([]byte(previewBody), &legacy); err != nil {
		t.Fatal(err)
	}
	var conversion map[string]json.RawMessage
	if err := json.Unmarshal(legacy["Conversion"], &conversion); err != nil {
		t.Fatal(err)
	}
	delete(conversion, "Field")
	delete(conversion, "OriginalAlbum")
	legacy["Conversion"], err = json.Marshal(conversion)
	if err != nil {
		t.Fatal(err)
	}
	legacyBody, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE release_previews SET body=? WHERE release=1", string(legacyBody)); err != nil {
		t.Fatal(err)
	}
	legacyPage := request("GET", "/release/correct?release=1", nil)
	if legacyPage.Code != 200 || !strings.Contains(legacyPage.Body.String(), "preview it again") || strings.Contains(legacyPage.Body.String(), "Original album artist at position") || strings.Contains(legacyPage.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatalf("earlier preview was mislabeled or offered approval: %d", legacyPage.Code)
	}
	if _, err := db.Exec("UPDATE release_previews SET body=? WHERE release=1", previewBody); err != nil {
		t.Fatal(err)
	}
	// Submit the actual old form after another action reorders the approved values.
	j.Revision++
	j.Approved.Tags["ALBUMARTIST"] = []string{"繁體中文", "First", "Third"}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "/release/convert-album-artist", form); w.Code != 400 || !strings.Contains(strings.ToLower(w.Body.String()), "release values or members changed") {
		t.Fatalf("stale form: %d %s", w.Code, w.Body.String())
	}
	var previews int
	if err := db.QueryRow("SELECT count(*) FROM release_previews WHERE release=1").Scan(&previews); err != nil || previews != 0 {
		t.Fatalf("stale form retained a preview: %d %v", previews, err)
	}
	// Restore the original order at a new revision and obtain a fresh form.
	j.Revision++
	j.Approved.Tags["ALBUMARTIST"] = []string{"First", "繁體中文", "Third"}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	page = request("GET", "/release/correct?release=1", nil)
	form.Set("displayed", displayed(page))
	j.Revision++ // A change to any member is stale even if displayed values stay equal.
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	if w := request("POST", "/release/convert-album-artist", form); w.Code != 400 || !strings.Contains(strings.ToLower(w.Body.String()), "release values or members changed") {
		t.Fatalf("stale member revision: %d %s", w.Code, w.Body.String())
	}
	if err := db.QueryRow("SELECT count(*) FROM release_previews WHERE release=1").Scan(&previews); err != nil || previews != 0 {
		t.Fatalf("stale revision created a preview: %d %v", previews, err)
	}
	// A long, valid unrelated album value must not make the selected artist form exceed the body limit.
	j.Revision++
	j.Approved.Tags["ALBUM"] = []string{strings.Repeat("繁", 21845)}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	page = request("GET", "/release/correct?release=1", nil)
	form.Set("displayed", displayed(page))
	if w := request("POST", "/release/convert-album-artist", form); w.Code != 303 {
		t.Fatalf("valid long album prevented artist preview: status %d", w.Code)
	}
	j.Revision++
	j.Approved.Tags["ALBUM"] = []string{"Album"}
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	page = request("GET", "/release/correct?release=1", nil)
	form.Set("displayed", displayed(page))
	if w := request("POST", "/release/convert-album-artist", form); w.Code != 303 {
		t.Fatalf("fresh preview: %d %s", w.Code, w.Body.String())
	}
	page = request("GET", "/release/correct?release=1", nil)
	for _, text := range []string{`for="album-artist-index"`, `action="/release/convert-album-artist/apply"`, "Original album artist at position 2", "繁體中文", "繁体中文"} {
		if !strings.Contains(page.Body.String(), text) {
			t.Fatalf("missing %q", text)
		}
	}
	match = regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatal("missing preview")
	}
	apply := url.Values{"csrf": {csrf}, "release": {"1"}, "preview": {match[1]}, "note": {"Booklet"}, "credit": {"yes"}, "accept": {"yes"}}
	if w := request("POST", "/release/convert-album/apply", apply); w.Code != 400 {
		t.Fatal("album route accepted artist preview")
	}
	for _, index := range []string{"-1", "99999999999999999999", "3"} {
		form.Set("index", index)
		if w := request("POST", "/release/convert-album-artist", form); w.Code != 400 {
			t.Fatalf("invalid index %q accepted", index)
		}
		if w := request("POST", "/release/convert-album-artist/apply", apply); w.Code != 400 {
			t.Fatal("invalid request did not supersede preview")
		}
	}
	form.Set("index", "1")
	if w := request("POST", "/release/convert-album-artist", form); w.Code != 303 {
		t.Fatal(w.Code)
	}
	page = request("GET", "/release/correct?release=1", nil)
	match = regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatal("missing replacement preview")
	}
	apply.Set("preview", match[1])
	if w := request("POST", "/release/convert-album-artist/apply", apply); w.Code != 303 {
		t.Fatalf("apply: %d %s", w.Code, w.Body.String())
	}
	page = request("GET", "/correct-track?id=1", nil)
	for _, text := range []string{"Selected album artist position: 2", "Original album artists in order", "First", "繁體中文", "Third"} {
		if !strings.Contains(page.Body.String(), text) {
			t.Fatalf("missing history %q", text)
		}
	}
	badCSRF := url.Values{}
	for key, values := range form {
		badCSRF[key] = append([]string(nil), values...)
	}
	badCSRF.Set("csrf", "expired")
	if w := request("POST", "/release/convert-album-artist", badCSRF); w.Code != 403 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
		t.Fatalf("csrf warning: %d %s", w.Code, w.Body.String())
	}
	unauth := httptest.NewRequest("POST", "/release/convert-album-artist", strings.NewReader(form.Encode()))
	unauth.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, unauth)
	if w.Code != 401 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
		t.Fatalf("authentication warning: %d %s", w.Code, w.Body.String())
	}
	malformed := httptest.NewRequest("POST", "/release/convert-album-artist", strings.NewReader("release=%zz"))
	malformed.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, malformed)
	if w.Code != 400 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
		t.Fatalf("malformed warning: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/release/correct", "/release/convert-album", "/release/convert-album-artist"} {
		crossOrigin := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
		crossOrigin.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		crossOrigin.Header.Set("Origin", "https://other.example")
		w = httptest.NewRecorder()
		h.ServeHTTP(w, crossOrigin)
		if w.Code != 403 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
			t.Errorf("origin warning for %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}
