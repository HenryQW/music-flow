package web

import (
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

func TestMatchTermEndpoint(t *testing.T) {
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
	h, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string, values url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	form := url.Values{"csrf": {"bad"}, "value": {"A (live) B"}, "operation": {"strip-brackets"}}
	if w := request("/review/match-term", form, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	login := httptest.NewRecorder()
	h.ServeHTTP(login, httptest.NewRequest("GET", "/login", nil))
	findToken := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	loginToken := findToken.FindStringSubmatch(login.Body.String())
	if len(loginToken) != 2 {
		t.Fatal("missing login token")
	}
	logged := request("/login", url.Values{"csrf": {loginToken[1]}, "password": {"synthetic-password-for-tests"}}, login.Result().Cookies())
	if logged.Code != http.StatusSeeOther {
		t.Fatalf("login: %d", logged.Code)
	}
	cookies := logged.Result().Cookies()
	page := httptest.NewRecorder()
	get := httptest.NewRequest("GET", "/jobs", nil)
	for _, c := range cookies {
		get.AddCookie(c)
	}
	h.ServeHTTP(page, get)
	token := findToken.FindStringSubmatch(page.Body.String())
	if len(token) != 2 {
		t.Fatal("missing session token")
	}
	if w := request("/review/match-term", form, cookies); w.Code != http.StatusForbidden {
		t.Fatalf("bad csrf: %d", w.Code)
	}
	form.Set("csrf", token[1])
	w := request("/review/match-term", form, cookies)
	if w.Code != 200 || w.Body.String() != "A B" || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("result: %d %q %q", w.Code, w.Body.String(), w.Header().Get("Content-Type"))
	}
	form.Set("value", "(only)")
	if w = request("/review/match-term", form, cookies); w.Code != 200 || w.Body.Len() != 0 {
		t.Fatalf("empty result: %d %q", w.Code, w.Body.String())
	}
	form.Add("value", "other")
	if w = request("/review/match-term", form, cookies); w.Code != 400 {
		t.Fatalf("repeated value: %d", w.Code)
	}
	form.Del("value")
	form.Set("value", "text")
	form.Set("extra", "unexpected")
	if w = request("/review/match-term", form, cookies); w.Code != 400 {
		t.Fatalf("extra field: %d", w.Code)
	}
	form.Del("extra")
	if w = request("/review/match-term?extra=x", form, cookies); w.Code != 400 {
		t.Fatalf("query field: %d", w.Code)
	}
}
