package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAutoMatchSettingsAndReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	track := f.job
	track.RecordingSearch = nil
	saveArrivalWebJob(t, f, track, false)
	form := url.Values{"csrf": {f.form(t).Get("csrf")}, "mode": {"start"}, "revision": {"0"}}
	const route = "/settings/auto-match"
	settings := f.request("GET", "/settings", "", "")
	if settings.Code != 200 || !strings.Contains(settings.Body.String(), "Stop automatic matching") || !strings.Contains(settings.Body.String(), "audio fingerprint") {
		t.Fatal("missing default-on matching in Settings", settings.Code)
	}
	if w := f.request("GET", "/review", "", ""); w.Code != 200 || strings.Contains(w.Body.String(), `href="/review?id=1"`) {
		t.Fatal("default matching did not defer manual review", w.Code)
	}
	if w := f.request("GET", "/jobs", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "View matching progress") {
		t.Fatal("jobs did not show default matching progress", w.Code)
	}
	form.Add("mode", "stop")
	if w := f.request("POST", route, form.Encode(), ""); w.Code != http.StatusBadRequest {
		t.Fatal("ambiguous matching policy accepted", w.Code)
	}
	form.Set("mode", "start")
	if w := f.request("POST", route, form.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal("cannot start matching", w.Code)
	}
	if w := f.request("GET", "/review", "", ""); w.Code != 200 || strings.Contains(w.Body.String(), `href="/review?id=1"`) {
		t.Fatal("asked for manual matching before a search", w.Code)
	}
	if w := f.request("GET", "/review?id=1", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Waiting for automatic matching") {
		t.Fatal("missing pending search status", w.Code)
	}
	form.Set("revision", "1")
	form.Set("mode", "stop")
	if w := f.request("POST", route, form.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal("cannot stop matching", w.Code)
	}
	if w := f.request("GET", "/review", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `href="/review?id=1"`) {
		t.Fatal("manual review did not resume", w.Code)
	}
	if w := f.request("GET", "/jobs", "", ""); w.Code != 200 || strings.Contains(w.Body.String(), "View matching progress") {
		t.Fatal("jobs retained matching progress after stop", w.Code)
	}
	form.Set("revision", "0")
	form.Set("mode", "start")
	if w := f.request("POST", route, form.Encode(), ""); w.Code != http.StatusConflict {
		t.Fatal("stale form restarted matching", w.Code)
	}
	if enabled, _, err := f.store.AutoMatchPolicy(); err != nil || enabled {
		t.Fatal("provider consent changed", err)
	}
}
