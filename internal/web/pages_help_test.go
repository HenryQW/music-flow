package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (f *recordingIdentityWeb) browse(method, path string, form url.Values, referer string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost:8080"+path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	r.Header.Set("Referer", referer)
	for _, cookie := range f.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

// A refusal must keep the menu and offer a way back. Scripts still get plain text.
func TestRefusalIsAPageWithAWayBack(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for i, id := range []int64{1, 2} {
		j := f.job
		j.ID, j.Source, j.Release = id, []string{"Synthetic.flac", "Second.flac"}[i], &flow.Membership{ID: id, Note: "Separate release"}
		saveArrivalWebJob(t, f, j, id == 2)
	}
	const two = "/release?track=1&track=2"
	for referer, back := range map[string]string{
		"http://localhost:8080/releases?page=1": `href="/releases?page=1"`,
		"http://localhost:8080" + two:           `href="/jobs"`,
		"https://example.org/away":              `href="/jobs"`,
	} {
		w := f.browse("GET", two, nil, referer)
		body := w.Body.String()
		if w.Code != http.StatusBadRequest || !strings.Contains(body, "belong to releases 1 and 2") || !strings.Contains(body, `<a class="btn btn-secondary" `+back+`>Back</a>`) || !strings.Contains(body, `href="/settings"`) {
			t.Fatalf("%s: %d %.400s", referer, w.Code, body)
		}
	}
	// A form that answered at its own address has no page there.
	csrf := f.form(t).Get("csrf")
	refused := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {"999"}}
	if w := f.browse("POST", "/review/lookup", refused, "http://localhost:8080/review/lookup"); w.Code < 400 || !strings.Contains(w.Body.String(), `href="/review?id=1">Back</a>`) {
		t.Fatalf("back to a form address: %d %.600s", w.Code, w.Body.String())
	}
	refused.Set("csrf", "old")
	if w := f.browse("POST", "/review/lookup", refused, "http://localhost:8080/review?id=1"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Form expired") || !strings.Contains(w.Body.String(), `href="/review?id=1">Back</a>`) {
		t.Fatalf("expired form: %d %.600s", w.Code, w.Body.String())
	}
	// The whole review form is sent, so the same size must pass as for the other buttons.
	large := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {"999"}, "note": {strings.Repeat("字", 18000)}}
	if w := f.browse("POST", "/review/itunes-fields", large, ""); strings.Contains(w.Body.String(), "too large") {
		t.Fatalf("a large form: %d", w.Code)
	}
	if w := f.request("GET", two, "", ""); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("a script got a page: %d", w.Code)
	}
	if w := f.browse("GET", "/review?id=99", nil, ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "does not exist") {
		t.Fatalf("missing track: %d", w.Code)
	}
}

func TestJobsFilterStaysInEachLink(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.ID, j.Source, j.State = 2, "Second.flac", "skipped"
	saveArrivalWebJob(t, f, j, true)
	body := f.request("GET", "/jobs?state=skipped&q=second", "", "").Body.String()
	for _, want := range []string{`id="job-2"`, `href="/jobs?reports=1&amp;state=skipped&amp;q=second#jobs-title">Refresh tracks`, `&amp;reports=1&amp;state=skipped&amp;q=second" hx-trigger`, `All <span class="count">2</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, `id="job-1"`) {
		t.Error("the filter shows a track in another state")
	}
	if w := f.request("GET", "/jobs?around=1&state=skipped", "", ""); !strings.Contains(w.Body.String(), `id="job-1"`) {
		t.Error("the track of the last action is hidden")
	}
	if w := f.request("GET", "/jobs?state=other", "", ""); w.Code != http.StatusBadRequest {
		t.Error("unknown state", w.Code)
	}
}
