package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// The dry-run starts only from the authenticated settings form with the exact
// consent and the revision the page showed.
func TestAutomationPolicyForm(t *testing.T) {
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
	request := func(method, path string, values url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
	if w := request("POST", "/settings/automation", url.Values{"mode": {"dry-run"}, "automation_revision": {"0"}, "consent": {"yes"}}, nil); w.Code == 303 {
		t.Fatal("unauthenticated change accepted")
	}
	login := request("GET", "/login", nil, nil)
	csrf := field(login.Body.String(), "csrf")
	logged := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrf}}, login.Result().Cookies())
	if logged.Code != 303 {
		t.Fatal(logged.Code)
	}
	cookies := logged.Result().Cookies()
	page := request("GET", "/settings", nil, cookies)
	body := page.Body.String()
	csrf = field(body, "csrf")
	if !strings.Contains(body, "Start dry-run") || !strings.Contains(body, flow.AutomationDryRunConsent) {
		t.Fatal("settings page lacks the dry-run form and its consent text")
	}
	revision := field(body, "automation_revision")
	rules := field(body, "automation_rules")
	post := func(v url.Values) *httptest.ResponseRecorder {
		v.Set("csrf", csrf)
		if !v.Has("automation_rules") {
			v.Set("automation_rules", rules)
		}
		return request("POST", "/settings/automation", v, cookies)
	}
	if w := post(url.Values{"mode": {"dry-run"}, "automation_revision": {revision}}); w.Code != 400 || !strings.Contains(w.Body.String(), "confirm the dry-run") {
		t.Fatal("dry-run without consent", w.Code)
	}
	if w := post(url.Values{"mode": {"active"}, "automation_revision": {revision}, "consent": {"yes"}}); w.Code != 400 {
		t.Fatal("active mode accepted", w.Code)
	}
	if w := post(url.Values{"mode": {"dry-run", "off"}, "automation_revision": {revision}, "consent": {"yes"}}); w.Code != 400 {
		t.Fatal("ambiguous mode accepted", w.Code)
	}
	if w := post(url.Values{"mode": {"dry-run"}, "automation_revision": {revision}, "consent": {"yes"}, "automation_rules": {"0"}}); w.Code != 400 || !strings.Contains(w.Body.String(), "rules changed") {
		t.Fatal("form shown under other rules accepted", w.Code)
	}
	if p, _ := store.AutomationPolicy(); p.Revision != 0 {
		t.Fatal("refused form saved a policy")
	}
	if w := post(url.Values{"mode": {"dry-run"}, "automation_revision": {revision}, "consent": {"yes"}}); w.Code != 303 {
		t.Fatal("dry-run start", w.Code, w.Body.String())
	}
	if w := post(url.Values{"mode": {"off"}, "automation_revision": {revision}}); w.Code != 400 || !strings.Contains(w.Body.String(), "reload") {
		t.Fatal("stale form accepted", w.Code)
	}
	if p, _ := store.AutomationPolicy(); !p.DryRun() {
		t.Fatal("dry-run not saved")
	}
	if body := request("GET", "/settings", nil, cookies).Body.String(); !strings.Contains(body, "Turn dry-run off") {
		t.Fatal("settings page does not show the running dry-run")
	}
	if w := request("GET", "/automation", nil, nil); w.Code == 200 {
		t.Fatal("unauthenticated dry-run results shown")
	}
	if body := request("GET", "/automation", nil, cookies).Body.String(); !strings.Contains(body, "No dry-run result is recorded.") {
		t.Fatal("dry-run results page", body)
	}
	// A recorded result shows each rule with its reason; the file name is
	// escaped. An untagged file sends no provider request.
	source := filepath.Join(dir, "input", "<script>synthetic.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", source).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	if _, err := store.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, err := store.EvaluateAutomation(context.Background()); n != 1 {
		t.Fatalf("evaluated %d: %v", n, err)
	}
	body = request("GET", "/automation", nil, cookies).Body.String()
	for _, want := range []string{"Would wait for review", "<strong>Fail</strong>: Embedded identifiers", "Fail</strong>: Lidarr queue", "&lt;script&gt;synthetic.flac"} {
		if !strings.Contains(body, want) {
			t.Fatalf("dry-run results page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script>synthetic") {
		t.Fatal("file name not escaped")
	}
}
