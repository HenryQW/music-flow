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

func TestOperatorSettingsActions(t *testing.T) {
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
	h, err := NewWithAnonymousAccess(store, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	page := request("GET", "/settings", nil)
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatal("missing request token")
	}
	csrf := match[1]
	post := func(path string, form url.Values) *httptest.ResponseRecorder {
		form.Set("csrf", csrf)
		return request("POST", path, form)
	}
	body := page.Body.String()
	for _, want := range []string{`action="/settings/profile"`, `action="/settings/worker"`, `name="worker" value="pause"`, `name="consent" value="yes">Enable automatic approval`, `href="/automation"`, flow.AutomationActiveConsent} {
		if !strings.Contains(body, want) {
			t.Fatalf("settings lacks %q", want)
		}
	}
	if strings.Contains(body, `type="checkbox" name="consent"`) {
		t.Fatal("duplicate consent control remains")
	}
	priority := slices.Clone(store.Settings().Priority)
	initial := store.Settings().SettingsVersion()
	if w := post("/settings/worker", url.Values{"worker": {"pause"}, "settings_version": {initial}}); w.Code != 303 || !store.Settings().Paused {
		t.Fatalf("pause: %d", w.Code)
	}
	if w := post("/settings/profile", url.Values{"profile": {"1"}, "settings_version": {initial}}); w.Code != 400 || store.Settings().Profile != 0 || !store.Settings().Paused {
		t.Fatalf("stale profile changed settings: %d", w.Code)
	}
	version := store.Settings().SettingsVersion()
	if w := post("/settings/profile", url.Values{"profile": {"1"}, "settings_version": {version}}); w.Code != 303 || store.Settings().Profile != 1 || !store.Settings().Paused {
		t.Fatalf("profile: %d", w.Code)
	}
	if w := post("/settings/worker", url.Values{"worker": {"resume"}, "settings_version": {version}}); w.Code != 400 || !store.Settings().Paused {
		t.Fatalf("stale resume accepted: %d", w.Code)
	}
	jobs := request("GET", "/jobs", nil)
	if !strings.Contains(jobs.Body.String(), `name="worker" value="resume">Resume worker`) {
		t.Fatal("paused Jobs lacks resume")
	}
	for _, form := range []url.Values{
		{"settings_version": {store.Settings().SettingsVersion()}},
		{"worker": {"resume", "pause"}, "settings_version": {store.Settings().SettingsVersion()}},
		{"worker": {"resume"}, "settings_version": {store.Settings().SettingsVersion(), store.Settings().SettingsVersion()}},
	} {
		if w := post("/settings/worker", form); w.Code != 400 || !store.Settings().Paused {
			t.Fatalf("invalid worker action accepted: %d", w.Code)
		}
	}
	if w := post("/settings/worker", url.Values{"worker": {"resume"}, "settings_version": {store.Settings().SettingsVersion()}, "return": {"jobs"}}); w.Code != 303 || w.Header().Get("Location") != "/jobs" || store.Settings().Paused || store.Settings().Profile != 1 || !slices.Equal(priority, store.Settings().Priority) {
		t.Fatalf("resume lost settings: %d", w.Code)
	}
}

func TestOperatorAutomaticApprovalSubmitter(t *testing.T) {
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
	h, err := NewWithAnonymousAccess(store, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	get := httptest.NewRecorder()
	h.ServeHTTP(get, httptest.NewRequest("GET", "/settings", nil))
	field := func(name string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(get.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing %s", name)
		}
		return m[1]
	}
	csrf, revision, rules := field("csrf"), field("automation_revision"), field("automation_rules")
	post := func(form url.Values) int {
		form.Set("csrf", csrf)
		r := httptest.NewRequest("POST", "/settings/automation", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, form := range []url.Values{
		{"mode": {"active"}, "automation_revision": {revision}, "automation_rules": {rules}},
		{"mode": {"active"}, "automation_revision": {revision}, "automation_rules": {rules}, "consent": {"yes", "yes"}},
		{"mode": {"active"}, "automation_revision": {revision, revision}, "automation_rules": {rules}, "consent": {"yes"}},
		{"mode": {"active"}, "automation_revision": {revision}, "automation_rules": {rules, rules}, "consent": {"yes"}},
	} {
		if code := post(form); code != 400 {
			t.Fatalf("invalid consent or revision accepted: %d", code)
		}
	}
	form := url.Values{"mode": {"active"}, "automation_revision": {revision}, "automation_rules": {rules}, "consent": {"yes"}}
	if code := post(form); code != 303 {
		t.Fatalf("explicit active consent rejected: %d", code)
	}
	if code := post(form); code != 400 {
		t.Fatalf("stale policy accepted: %d", code)
	}
	if policy, err := store.AutomationPolicy(); err != nil || !policy.Active() {
		t.Fatalf("active policy missing: %+v %v", policy, err)
	}
}
