package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The Jobs hold notice offers recovery only through a signed-in, same-origin
// POST with explicit consent. A refusal leaves the saved marker unchanged.
func TestProviderCooldownRecoveryForm(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	if _, err := f.db.Exec("INSERT INTO qq_music_cooldown(id,until) VALUES(1,'pending')"); err != nil {
		t.Fatal(err)
	}
	marker := func() string {
		var saved string
		if err := f.db.QueryRow("SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&saved); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	page := f.request("GET", "/jobs", "", "").Body.String()
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)
	if len(csrf) != 2 || !strings.Contains(page, `action="/providers/cooldown/recover"`) || !strings.Contains(page, `name="observed" value="pending"`) {
		t.Fatal("recovery form missing", page)
	}
	form := url.Values{"csrf": {csrf[1]}, "provider": {"qq-music"}, "observed": {"pending"}, "consent": {"yes"}}
	noConsent := url.Values{"csrf": form["csrf"], "provider": form["provider"], "observed": form["observed"]}
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("POST", "/providers/cooldown/recover", form.Encode(), ""); w.Code != http.StatusUnauthorized || marker() != "pending" {
		t.Fatal("unauthenticated recovery", w.Code, marker())
	}
	f.cookies = cookies
	if w := f.request("POST", "/providers/cooldown/recover", form.Encode(), "https://attacker.invalid"); w.Code != http.StatusForbidden || marker() != "pending" {
		t.Fatal("cross-origin recovery", w.Code, marker())
	}
	if w := f.request("POST", "/providers/cooldown/recover", noConsent.Encode(), ""); w.Code != http.StatusBadRequest || marker() != "pending" {
		t.Fatal("recovery without consent", w.Code, marker())
	}
	w := f.request("POST", "/providers/cooldown/recover", form.Encode(), "http://localhost:8080")
	until, err := time.Parse(time.RFC3339Nano, marker())
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/jobs?notice=") || err != nil || time.Until(until) < 59*time.Minute {
		t.Fatal("recovery not saved", w.Code, marker())
	}
	if page := f.request("GET", "/jobs", "", "").Body.String(); strings.Contains(page, "Provider requests need investigation") {
		t.Fatal("recovered hold still shown")
	}
}
