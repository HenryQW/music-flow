package web

import (
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestAnonymousWebAccessPreservesWriteAndLidarrProtection(t *testing.T) {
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
	secret := filepath.Join(dir, "lidarr-secret")
	if err := os.WriteFile(secret, []byte(notificationPassword), 0600); err != nil {
		t.Fatal(err)
	}
	lidarr, err := LoadLidarrConfig(secret, "/tmp/library")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewWithAnonymousAccess(store, "", "http://localhost:8080", lidarr, true)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, form url.Values, origin, site string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	page := request("GET", "/settings", nil, "", "")
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if page.Code != 200 || len(match) != 2 || strings.Contains(page.Body.String(), "Sign out") {
		t.Fatalf("anonymous settings: %d", page.Code)
	}
	form := url.Values{"csrf": {match[1]}, "profile": {"1"}, "paused": {"yes"}, "settings_version": {store.Settings().SettingsVersion()}}
	for _, tc := range []struct {
		form         url.Values
		origin, site string
	}{
		{url.Values{"profile": {"1"}}, "", ""},
		{form, "https://outside.invalid", ""},
		{form, "", "cross-site"},
	} {
		w := request("POST", "/settings", tc.form, tc.origin, tc.site)
		if w.Code != 403 || store.Settings().Profile != 0 {
			t.Fatalf("forged write accepted: %d", w.Code)
		}
	}
	if w := request("POST", "/settings", form, "http://localhost:8080", "same-origin"); w.Code != 303 || store.Settings().Profile != 1 {
		t.Fatalf("valid write rejected: %d %s", w.Code, w.Body.String())
	}
	for _, good := range []bool{false, true} {
		r := httptest.NewRequest("POST", "/notifications/lidarr", strings.NewReader(`{"eventType":"Test"}`))
		r.Header.Set("Content-Type", "application/json")
		if good {
			r.SetBasicAuth("lidarr", notificationPassword)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if (!good && w.Code != 401) || (good && w.Code != 204) {
			t.Fatalf("Lidarr credential %v: %d %s", good, w.Code, w.Body.String())
		}
	}
}

func TestAnonymousStartupHold(t *testing.T) {
	h, err := NewStartupStatusWithAnonymousAccess("", "http://localhost:8080", true)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/jobs", nil))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "Startup hold") || strings.Contains(w.Body.String(), "Sign out") {
		t.Fatalf("startup hold: %d %s", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		origin string
		status int
	}{{"", 503}, {"https://outside.invalid", 403}} {
		r := httptest.NewRequest("POST", "/scan", nil)
		r.Header.Set("Origin", tc.origin)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("startup mutation: %d", w.Code)
		}
	}
	if _, err := NewStartupStatus("", "http://localhost:8080"); err == nil {
		t.Fatal("default startup accepted missing credential")
	}
}
