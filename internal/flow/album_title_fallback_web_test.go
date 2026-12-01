package flow_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"github.com/HenryQW/music-flow/internal/web"
)

func TestAlbumTitleFallbackAuthenticatedForms(t *testing.T) {
	s, j, calls := flow.AlbumTitleFallbackWebFixture(t)
	const secret = "synthetic-fallback-form-secret"
	h, err := web.New(s, secret, "http://localhost:8080", web.LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/release/album-title-fallback"
	page := fmt.Sprintf("%s?release=%d", path, j.Release.ID)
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
	login := request("GET", "/login", nil, 200)
	request("POST", "/login", url.Values{"csrf": {field(login, "csrf")}, "password": {secret}}, 303)
	body := request("GET", page, nil, 200)
	if !strings.Contains(body, `<button type="submit" class="btn btn-primary" name="action" value="observe">`) || strings.Contains(body, `name="request_consent"`) {
		t.Fatal("request form lacks its active submitter")
	}
	csrf := field(body, "csrf")
	observe := url.Values{"csrf": {csrf}, "release": {fmt.Sprint(j.Release.ID)}, "snapshot": {field(body, "snapshot")}}
	for _, action := range [][]string{nil, {"wrong"}, {"observe", "observe"}, {"apply"}} {
		if action == nil {
			observe.Del("action")
		} else {
			observe["action"] = action
		}
		request("POST", path+"/observe", observe, 400)
		if *calls != 0 {
			t.Fatal("invalid request submitter contacted provider")
		}
	}
	observe.Set("action", "observe")
	request("POST", path+"/observe", observe, 303)
	body = request("GET", page, nil, 200)
	for _, name := range []string{"title_consent", "nonmixed_consent"} {
		if !strings.Contains(body, `name="`+name+`" value="yes" required`) {
			t.Fatalf("missing independent %s checkbox", name)
		}
	}
	preview := url.Values{"csrf": {csrf}, "release": {fmt.Sprint(j.Release.ID)}, "attempt": {field(body, "attempt")}, "title_note": {"Booklet identifies the original title"}, "nonmixed_note": {"Booklet confirms a single language"}, "title_consent": {"yes"}, "nonmixed_consent": {"yes"}}
	request("POST", path+"/preview", preview, 303)
	body = request("GET", page, nil, 200)
	if !strings.Contains(body, `<button type="submit" class="btn btn-primary" name="action" value="apply">`) || strings.Contains(body, `name="apply_consent"`) {
		t.Fatal("apply form lacks its active submitter")
	}
	apply := url.Values{"csrf": {csrf}, "release": {fmt.Sprint(j.Release.ID)}, "preview": {field(body, "preview")}}
	for _, action := range [][]string{nil, {"wrong"}, {"apply", "apply"}, {"observe"}} {
		if action == nil {
			apply.Del("action")
		} else {
			apply["action"] = action
		}
		request("POST", path+"/apply", apply, 400)
		next, err := s.Get(j.ID)
		if err != nil || next.State != j.State || next.Approved.Value("ALBUM") != j.Approved.Value("ALBUM") {
			t.Fatal("invalid apply submitter changed the job", err)
		}
	}
	apply.Set("action", "apply")
	request("POST", path+"/apply", apply, 303)
	next, err := s.Get(j.ID)
	if err != nil || next.State != "queued" || next.Approved.Value("ALBUM") != "Album <changed>" {
		t.Fatal("form did not apply the reviewed title", err)
	}
}
