package web

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestRecordingGenreProtectedFormAndDisplay(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), ""); w.Code != 200 {
		t.Fatalf("identity draft: %d %s", w.Code, w.Body.String())
	}
	calls := 0
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/ws/2/recording/"+mbRecording || r.URL.RawQuery != "inc=genres&fmt=json" {
			t.Errorf("unexpected provider request %s", r.URL)
		}
		body := fmt.Sprintf(`{"id":%q,"genres":[{"id":"12345678-1234-4234-8234-123456789abc","name":"rock <script>","count":2}]}`, mbRecording)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	defer func() { http.DefaultTransport = previous }()
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/review/recordings/genres?id=1", "", ""); w.Code != http.StatusSeeOther {
		t.Fatal("unauthenticated page", w.Code)
	}
	if w := f.request("POST", "/review/recordings/genres", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated request", w.Code)
	}
	f.cookies = cookies
	page := f.request("GET", "/review/recordings/genres?id=1", "", "")
	text := page.Body.String()
	if page.Code != 200 || !strings.Contains(text, "Attribution-NonCommercial-ShareAlike 3.0") || !strings.Contains(text, "https://musicbrainz.org/doc/About/Data_License") || strings.Contains(text, `name="consent" value="yes" checked`) || !strings.Contains(text, "approval retires") {
		t.Fatal("missing licence, lifecycle or unchecked consent", page.Code, text)
	}
	values := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "binding", "action"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(text)
		if len(m) != 2 {
			t.Fatal("missing field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	values.Set("consent", "yes")
	before, _ := f.store.Get(1)
	for _, v := range []url.Values{
		{"csrf": {values.Get("csrf")}, "id": {"1"}, "revision": {values.Get("revision")}, "binding": {values.Get("binding")}, "action": {"observe"}},
		{"csrf": {values.Get("csrf")}, "id": {"1"}, "revision": {values.Get("revision")}, "binding": {values.Get("binding")}, "action": {"observe"}, "consent": {"yes", "yes"}},
		{"csrf": {values.Get("csrf")}, "id": {"1"}, "revision": {values.Get("revision")}, "binding": {values.Get("binding")}, "action": {"observe"}, "consent": {"yes"}, "unexpected": {"value"}},
	} {
		if w := f.request("POST", "/review/recordings/genres", v.Encode(), ""); w.Code != 400 {
			t.Fatal("invalid request accepted", w.Code)
		}
	}
	if w := f.request("POST", "/review/recordings/genres?id=1", values.Encode(), ""); w.Code != 400 {
		t.Fatal("query/body mixing", w.Code)
	}
	if w := f.request("POST", "/review/recordings/genres", values.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("foreign origin", w.Code)
	}
	after, _ := f.store.Get(1)
	if calls != 0 || !reflect.DeepEqual(before, after) {
		t.Fatal("invalid request sent or saved")
	}
	if w := f.request("POST", "/review/recordings/genres", values.Encode(), ""); w.Code != 303 {
		t.Fatal("valid request", w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/recordings/genres?id=1", "", "")
	text = page.Body.String()
	if calls != 1 || !strings.Contains(text, "Attempt 1: observed") || !strings.Contains(text, "rock &lt;script&gt;") || strings.Contains(text, "rock <script>") || !strings.Contains(text, "Last nonempty observation") {
		t.Fatal("unsafe or missing observation", calls, text)
	}
	form := func(action string) url.Values {
		t.Helper()
		for _, block := range regexp.MustCompile(`(?s)<form method="post".*?</form>`).FindAllString(text, -1) {
			if !strings.Contains(block, `name="action" value="`+action+`"`) {
				continue
			}
			v := url.Values{}
			for _, m := range regexp.MustCompile(`name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(block, -1) {
				v.Add(m[1], html.UnescapeString(m[2]))
			}
			v.Del("consent")
			return v
		}
		t.Fatal("missing form", action)
		return nil
	}
	choice := form("choose")
	choice.Set("index", "0")
	choice.Set("note", "Independent listening confirms the observed genre.")
	if w := f.request("POST", "/review/recordings/genres", choice.Encode(), ""); w.Code != 400 {
		t.Fatal("genre choice without consent", w.Code)
	}
	choice.Set("consent", "yes")
	choice.Set("index", "1")
	if w := f.request("POST", "/review/recordings/genres", choice.Encode(), ""); w.Code != 400 {
		t.Fatal("unobserved genre accepted", w.Code)
	}
	choice.Set("index", "0")
	if w := f.request("POST", "/review/recordings/genres", choice.Encode(), ""); w.Code != 303 {
		t.Fatal("genre choice failed", w.Code, w.Body.String())
	}
	j, err := f.store.Get(1)
	if err != nil || j.DraftRecordingGenre == nil || j.DraftRecordingGenre.Genre.Name != "rock <script>" || j.Approved != nil {
		t.Fatal("choice changed approval or lost exact value", err)
	}
	page = f.request("GET", "/review/recordings/genres?id=1", "", "")
	text = page.Body.String()
	if page.Code != 200 || !strings.Contains(text, "Current source priority") || !strings.Contains(text, "rock &lt;script&gt;") || strings.Contains(text, `name="consent" value="yes" checked`) {
		t.Fatal("missing priority, escaping or separate consent", text)
	}
	resolution := form("resolve")
	if w := f.request("POST", "/review/recordings/genres", resolution.Encode(), ""); w.Code != 400 {
		t.Fatal("priority without consent", w.Code)
	}
	resolution.Set("consent", "yes")
	if w := f.request("POST", "/review/recordings/genres", resolution.Encode(), ""); w.Code != 303 {
		t.Fatal("priority review failed", w.Code, w.Body.String())
	}
	j, err = f.store.Get(1)
	if err != nil || j.DraftGenreResolution == nil || j.Approved != nil {
		t.Fatal("priority review granted approval", err)
	}
}

func TestRecordingGenreReadFailures(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("GET", "/review/recordings/genres?id=9999", "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("missing job: %d %s", w.Code, w.Body.String())
	}
	f.store.Close()
	if w := f.request("GET", "/review/recordings/genres?id=1", "", ""); w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "database is closed") {
		t.Fatalf("unreadable job: %d %s", w.Code, w.Body.String())
	}
}
