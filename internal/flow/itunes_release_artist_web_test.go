package flow_test

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"github.com/HenryQW/music-flow/internal/web"
)

func TestITunesReleaseArtistAuthenticatedForms(t *testing.T) {
	s, j := flow.PublishedArtistWebFixture(t)
	const secret = "synthetic-sign-in-for-artist-test"
	h, err := web.New(s, secret, "http://localhost:8080", web.LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/release/itunes-album-artist-refresh"
	id := fmt.Sprint(j.Release.ID)
	page := path + "?release=" + id
	var cookies []*http.Cookie
	request := func(method, route string, form url.Values, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, route, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d: %s", method, route, w.Code, status, w.Body.String())
		}
		if fresh := w.Result().Cookies(); len(fresh) > 0 {
			cookies = fresh
		}
		return w.Body.String()
	}
	field := func(body, name string) string {
		t.Helper()
		match := regexp.MustCompile(`name="` + name + `" value="([^"]+)"`).FindStringSubmatch(body)
		if len(match) != 2 {
			t.Fatalf("missing form field %s", name)
		}
		return match[1]
	}
	request("POST", path+"/apply", nil, 401)
	login := request("GET", "/login", nil, 200)
	request("POST", "/login", url.Values{"csrf": {field(login, "csrf")}, "password": {secret}}, 303)
	if !strings.Contains(request("GET", "/releases", nil, 200), `href="`+page+`"`) {
		t.Fatal("missing release action")
	}
	body := request("GET", page, nil, 200)
	csrf := field(body, "csrf")
	observe := url.Values{"release": {id}, "csrf": {csrf}, "snapshot": {field(body, "snapshot")}}
	request("POST", path+"/observe", observe, 400)
	for _, action := range [][]string{{"wrong"}, {"observe", "observe"}, {"apply"}} {
		observe["action"] = action
		request("POST", path+"/observe", observe, 400)
	}
	if !strings.Contains(body, `<button class="btn btn-secondary" name="action" value="observe">`) || strings.Contains(body, `name="request_consent"`) {
		t.Fatal("request form lacks its active submitter")
	}
	observe.Set("action", "observe")
	request("POST", path+"/observe", observe, 303)
	body = request("GET", page, nil, 200)
	if !strings.Contains(body, "Duet &lt;A&gt; &amp; B") {
		t.Fatal("missing escaped collection credit")
	}
	preview := url.Values{"release": {id}, "csrf": {csrf}, "attempt": {field(body, "attempt")}, "credit": {"Booklet credits both artists"}, "language": {"Release uses one language"}, "applicability": {"This label issues pop recordings"}, "credit_consent": {"yes"}, "language_consent": {"yes"}}
	refused := request("POST", path+"/preview", preview, 400)
	for _, typed := range []string{"Booklet credits both artists</textarea>", "Release uses one language</textarea>", "This label issues pop recordings</textarea>"} {
		if !strings.Contains(refused, typed) {
			t.Fatal("refused preview lost typed evidence", typed)
		}
	}
	if !strings.Contains(refused, `name="credit_consent"`) || regexp.MustCompile(`<input[^>]*\schecked`).MatchString(refused) {
		t.Fatal("refused preview retained consent")
	}
	preview.Set("applicability_consent", "yes")
	for _, name := range []string{"credit_consent", "language_consent"} {
		preview.Del(name)
		request("POST", path+"/preview", preview, 400)
		preview.Set(name, "yes")
	}
	preview.Del("credit")
	request("POST", path+"/preview", preview, 400)
	preview.Set("credit", "Booklet credits both artists")
	restore := flow.BreakITunesArtistReviewWrites(t, s)
	failed := request("POST", path+"/preview", preview, 500)
	if !strings.Contains(failed, "storage error") || !strings.Contains(failed, "Booklet credits both artists</textarea>") {
		t.Fatal("storage failure was not distinct or lost typed evidence")
	}
	restore()
	request("POST", path+"/preview", preview, 303)
	body = request("GET", page, nil, 200)
	if !strings.Contains(body, j.Source) {
		t.Fatal("no source in preview")
	}
	apply := url.Values{"release": {id}, "csrf": {csrf}, "preview": {field(body, "preview")}, "token": {field(body, "token")}}
	request("POST", path+"/apply", apply, 400)
	for _, action := range [][]string{{"wrong"}, {"apply", "apply"}, {"observe"}} {
		apply["action"] = action
		request("POST", path+"/apply", apply, 400)
	}
	if !strings.Contains(body, `<button class="btn btn-primary" name="action" value="apply">`) || strings.Contains(body, `name="apply_consent"`) {
		t.Fatal("application form lacks its active submitter")
	}
	apply.Set("action", "apply")
	request("POST", path+"/apply", apply, 303)
	next, err := s.Get(j.ID)
	if err != nil || next.State != "queued" || next.Approved.Value("ALBUMARTIST") != "Duet <A> & B" {
		t.Fatal("form application did not queue the reviewed credit", err)
	}
	request("POST", path+"/apply", apply, 400)
	db, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE jobs SET body='{' WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	fallback := request("GET", "/releases", nil, 200)
	if !strings.Contains(fallback, "Current releases could not be read") || !strings.Contains(fallback, `href="`+page+`"`) {
		t.Fatal("retained artist request unavailable after membership read failed")
	}
	if _, err = db.Exec(`ALTER TABLE release_itunes_artist_reviews RENAME TO unavailable_reviews`); err != nil {
		t.Fatal(err)
	}
	failed = request("POST", path+"/apply", apply, 500)
	if strings.Contains(failed, "release_itunes_artist_reviews") || !strings.Contains(failed, "Check the server log") {
		t.Fatal("read failure disclosed internal storage details or lost guidance", failed)
	}
}
