package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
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
		"http://localhost:8080/releases?page=1": `href="/releases?page=1&amp;track=1&amp;track=2"`,
		"http://localhost:8080" + two:           `href="/releases?track=1&amp;track=2"`,
		"https://example.org/away":              `href="/releases?track=1&amp;track=2"`,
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
	for _, want := range []string{`id="job-2"`, `href="/jobs?reports=1&amp;state=skipped&amp;q=second#jobs-title">Refresh the list`, `&amp;reports=1&amp;state=skipped&amp;q=second" hx-trigger`, `All <span class="count">2</span>`} {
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

// An address without a page needs a way back too. The sign-in stays in front.
func TestUnknownAddressIsAPage(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for _, path := range []string{"/no-such-page", "/review/lookup"} { // The second one only takes a form.
		w := f.browse("GET", path, nil, "http://localhost:8080/also-missing")
		if body := w.Body.String(); w.Code != http.StatusNotFound || !strings.Contains(body, "does not exist") || !strings.Contains(body, `href="/jobs">Back</a>`) || !strings.Contains(body, `href="/settings"`) {
			t.Fatalf("%s: %d %.300s", path, w.Code, body)
		}
	}
	if w := f.request("GET", "/no-such-page", "", ""); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "<html") {
		t.Fatalf("script: %d", w.Code)
	}
	f.cookies = nil
	if w := f.browse("GET", "/no-such-page", nil, ""); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
		t.Fatalf("signed out: %d %s", w.Code, w.Header().Get("Location"))
	}
}

// Jobs must lead to the repair of lyrics that an earlier version read as plain.
func TestJobsLeadToTimedLyrics(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	approved := j.Proposed
	approved.Tags = map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Alpha"}, "LYRICS": {"[ver:v1.0]\n[00:01.00]one <b>", "[00:02.00]two"}}
	j.State, j.Approved, j.ApprovedSourceHash, j.RecordingSearch = "published", &approved, j.SourceHash, nil
	saveArrivalWebJob(t, f, j, false)
	page := func(path string) string { return f.request("GET", path, "", "").Body.String() }
	for path, want := range map[string]string{
		"/jobs":              `id="job-1-timed-lyrics"`,
		"/jobs?lyrics=timed": `<input type="hidden" name="lyrics" value="timed">`,
		"/lyrics?id=1":       `<span class="path">` + strings.TrimSuffix(j.Source, ".flac") + `.lrc</span>`,
	} {
		if body := page(path); !strings.Contains(body, want) {
			t.Errorf("%s has no %s", path, want)
		}
	}
	if body := page("/lyrics?id=1"); !strings.Contains(body, "[ver:v1.0]\n[00:01.00]one &lt;b&gt;\n[00:02.00]two</pre>") {
		t.Error("the page does not show the approved text")
	}
	file := f.request("GET", "/lyrics/timed?id=1", "", "")
	if disposition := file.Header().Get("Content-Disposition"); file.Code != 200 || file.Body.String() != "[ver:v1.0]\n[00:01.00]one <b>\n[00:02.00]two\n" || !strings.HasPrefix(disposition, "attachment") || !strings.Contains(disposition, ".lrc") {
		t.Errorf("download: %d %q %q", file.Code, disposition, file.Body.String())
	}
	if body := page("/lyrics?id=1"); !strings.Contains(body, `href="/lyrics/timed?id=1"`) || strings.Index(body, `id="timed-lyrics-download"`) > strings.Index(body, "A matching filename is not evidence") {
		t.Error("the page has no download at its start")
	}
	if w := f.request("GET", "/lyrics/timed?id=99", "", ""); w.Code != http.StatusNotFound {
		t.Error("download of a missing track", w.Code)
	}
	// The message of an action stands at its track, where the link leads.
	if body := page("/jobs?at=1&notice=Synthetic+message"); strings.Count(body, "Synthetic message") != 1 || strings.Index(body, "Synthetic message") < strings.Index(body, `id="job-1"`) {
		t.Error("the message is not at the track")
	}
	if body := page("/jobs?at=1&state=published&notice=Synthetic+message"); strings.Index(body, "Synthetic message") > strings.Index(body, `id="job-1"`) {
		t.Error("a filtered page gives the message to its first track")
	}
	// A search keeps the filter, and so does the link that clears the search.
	if body := page("/jobs?lyrics=timed&q=synthetic"); strings.Count(body, `name="lyrics" value="timed"`) < 2 || !strings.Contains(body, `href="/jobs?reports=1&amp;lyrics=timed#jobs-title">Clear the search`) {
		t.Error("the search loses the lyrics filter")
	}
	j.Approved.TimedLyrics = true
	saveArrivalWebJob(t, f, j, false)
	if body := page("/jobs"); strings.Contains(body, "job-1-timed-lyrics") {
		t.Error("timed lyrics are offered again")
	}
	if w := f.request("GET", "/lyrics/timed?id=1", "", ""); w.Code != http.StatusNotFound {
		t.Error("download of timed lyrics as plain ones", w.Code)
	}
	if w := f.request("GET", "/jobs?lyrics=other", "", ""); w.Code != http.StatusBadRequest {
		t.Error("unknown lyrics filter", w.Code)
	}
}

// Settings and the results page must give one text for the same saved mode.
func TestStoppedIntakeModeIsTheSameOnBothPages(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.store.SetAutomationPolicy(flow.AutomationDryRun, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE automation_policy SET rules=rules-1"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/settings", "/automation"} {
		if body := f.request("GET", path, "", "").Body.String(); !strings.Contains(body, "Dry-run stopped: the rules changed") {
			t.Errorf("%s hides that the dry-run stopped", path)
		}
	}
}

// Without a filter, the page goes to the row of an action. The row must say what
// the action did, because it is in another group then.
func TestJobsSayWhatAnActionDid(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	csrf := f.form(t).Get("csrf")
	act := func(action, want string) {
		t.Helper()
		j, err := f.store.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		w := f.request("POST", "/action", url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {action}}.Encode(), "")
		target, err := url.Parse(w.Header().Get("Location"))
		if err != nil || w.Code != http.StatusSeeOther || target.Fragment != "job-1" {
			t.Fatal(action, w.Code, target, err, w.Body.String())
		}
		body := f.request("GET", target.RequestURI(), "", "").Body.String()
		if strings.Count(body, want) != 1 || strings.Index(body, want) < strings.Index(body, `id="job-1"`) {
			t.Errorf("%s: the row does not say %q", action, want)
		}
	}
	act("skip", "Song skipped. Return to review takes the skip back.")
	act("review", "Song returned to Review.")
	for action, state := range map[string]string{"skip": "review", "rebuild": "published", "retry": "failed", "cancel": "queued"} {
		if actionNotice(action, state) == "" {
			t.Errorf("no message after %s", action)
		}
	}
	// The check of a skipped source queues nothing.
	if got := actionNotice("retry", "skipped"); strings.Contains(got, "queued again") {
		t.Error(got)
	}
}

// The answer to a choice without a track stands before the long explanations.
func TestReleaseAnswerStandsFirst(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	body := f.request("GET", "/release", "", "").Body.String()
	if i, k := strings.Index(body, `<div class="callout" role="status">`), strings.Index(body, "Associate only tracks that you confirmed"); i < 0 || k < i {
		t.Errorf("the answer is at %d, the explanation at %d", i, k)
	}
}
