package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestSettingsReviewRejectsStaleForms(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "input"), 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(filepath.Join(dir, "data"), filepath.Join(dir, "input"), filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, values url.Values, cookies []*http.Cookie, partial bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	field := func(body, name string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body)
		if len(m) < 2 {
			t.Fatalf("missing %s field", name)
		}
		return m[1]
	}
	login := request("GET", "/login", nil, nil, false)
	pre := login.Result().Cookies()
	csrf := field(login.Body.String(), "csrf")
	logged := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrf}}, pre, false)
	if logged.Code != 303 {
		t.Fatal(logged.Code)
	}
	cookies := logged.Result().Cookies()
	page := request("GET", "/settings", nil, cookies, false)
	csrf = field(page.Body.String(), "csrf")
	profileEpoch := field(page.Body.String(), "settings_version")
	orderEpoch := field(page.Body.String(), "priority_version")
	fresh := url.Values{"csrf": {csrf}, "profile": {"1"}, "settings_version": {profileEpoch}}
	if w := request("POST", "/settings", fresh, cookies, false); w.Code != 303 {
		t.Fatal("first profile", w.Code, w.Body.String())
	}
	stale := url.Values{"csrf": {csrf}, "profile": {"0"}, "settings_version": {profileEpoch}}
	if w := request("POST", "/settings", stale, cookies, false); w.Code != 400 || store.Settings().Profile != 1 {
		t.Error("stale profile accepted", w.Code)
	}
	current := request("GET", "/settings", nil, cookies, false)
	freshVersion := field(current.Body.String(), "settings_version")
	if w := request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"0"}, "settings_version": {freshVersion}}, cookies, false); w.Code != 303 {
		t.Fatal("second profile", w.Code)
	}
	if w := request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"1"}, "settings_version": {profileEpoch}}, cookies, false); w.Code != 400 || store.Settings().Profile != 0 {
		t.Fatal("old profile version accepted after values returned", w.Code)
	}
	if w := request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"1"}}, cookies, false); w.Code != 400 {
		t.Fatal("missing version accepted", w.Code)
	}
	original := store.Settings().Priority
	changed := slices.Clone(original)
	slices.Reverse(changed)
	firstOrder := request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": changed, "priority_version": {orderEpoch}}, cookies, true)
	if firstOrder.Code != 200 {
		t.Fatal("first order", firstOrder.Code, firstOrder.Body.String())
	}
	updatedVersion := field(firstOrder.Body.String(), "priority_version")
	if updatedVersion == orderEpoch {
		t.Fatal("partial response kept stale version")
	}
	if w := request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": original, "priority_version": {orderEpoch}}, cookies, true); w.Code != 400 || !slices.Equal(store.Settings().Priority, changed) {
		t.Fatal("stale order accepted", w.Code)
	}
	if w := request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": changed, "move": {changed[0]}, "to": {"2"}, "priority_version": {updatedVersion}}, cookies, false); w.Code != 303 {
		t.Fatal("no-script move refused", w.Code)
	}
	if w := request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": original, "priority_version": {orderEpoch}}, cookies, false); w.Code != 400 {
		t.Fatal("old priority version accepted", w.Code)
	}
}
