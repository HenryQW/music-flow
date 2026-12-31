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

// The top of Settings says what is set now, before any explanation, and which
// settings send data or approve songs. Each way to change a setting is there.
func TestSettingsShowPresentValuesFirst(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	page := func() (top, all string) {
		all = f.request("GET", "/settings", "", "").Body.String()
		top, _, _ = strings.Cut(all, `<ol class="rail">`)
		return top, all
	}
	check := func(when string, want ...string) {
		t.Helper()
		top, _ := page()
		top = regexp.MustCompile(`<[^>]*>`).ReplaceAllString(top, "")
		for _, text := range want {
			if !strings.Contains(top, text) {
				t.Errorf("%s: the top of Settings does not say %q", when, text)
			}
		}
	}
	check("at first", "Automatic matching: OnCan send data to other services", "Automatic approval: OffCan approve songs without youCan send data to other services", "Worker: Running")
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SetAutomationPolicy(flow.AutomationDryRun, 0, true); err != nil {
		t.Fatal(err)
	}
	check("test", "Automatic matching: Off", "Automatic approval: Test only")
	if _, err := f.store.SetAutomationPolicy(flow.AutomationActive, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetPausedReviewed(true, f.store.Settings().SettingsVersion()); err != nil {
		t.Fatal(err)
	}
	check("on", "Automatic approval: On", "The app approves songs that pass each check", "Worker: Paused")
	_, all := page()
	for _, want := range []string{`action="/settings/profile"`, `action="/settings/worker"`, `action="/settings/priority"`, `action="/settings/auto-match"`, `action="/settings/automation"`, `href="/automation"`,
		`id="processing-title"`, `id="priority-title"`, `id="auto-match-title"`, `id="automation-title"`, `id="storage-title"`, `id="integrations-title"`} {
		if !strings.Contains(all, want) {
			t.Errorf("Settings lost %s", want)
		}
	}
	for _, link := range regexp.MustCompile(`href="#([^"]+)"`).FindAllStringSubmatch(all, -1) {
		if !strings.Contains(all, `id="`+link[1]+`"`) {
			t.Errorf("no target for #%s", link[1])
		}
	}
}
