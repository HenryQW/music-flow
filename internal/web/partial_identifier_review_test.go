package web

import (
	"encoding/json"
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

func TestPartialIdentifierReviewProtectedDisplay(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbRelease}
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
	j.Proposed.Tags["DISCNUMBER"] = []string{"1"}
	j.Proposed.Tags["TRACKNUMBER"] = []string{"1/2"}
	j.Duration = 4
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	calls := 0
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		body := fmt.Sprintf(`{"id":%q,"title":"Release <test>","media":[{"position":1,"track-count":2,"track-offset":0,"tracks":[{"id":"00000001-0000-4000-8000-000000000000","position":1,"title":"First <test>","length":1000,"recording":{"id":%q,"title":"Recording"}},{"id":"00000002-0000-4000-8000-000000000000","position":2,"title":"Second","length":7001,"recording":{"id":%q,"title":"Recording"}}]}]}`, mbRelease, mbRecording, mbRecording)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	defer func() { http.DefaultTransport = previous }()
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/review/recordings/identifiers?id=1", "", ""); w.Code != http.StatusSeeOther {
		t.Fatal("unauthenticated page", w.Code)
	}
	if w := f.request("POST", "/review/recordings/identifiers", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated request", w.Code)
	}
	f.cookies = cookies
	if w := f.request("GET", "/review?id=1", "", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/review/recordings/identifiers?id=1") {
		t.Fatal("missing Review entry", w.Code)
	}
	page := f.request("GET", "/review/recordings/identifiers?id=1", "", "")
	if page.Code != 200 || strings.Contains(page.Body.String(), `value="yes" checked`) || !strings.Contains(page.Body.String(), mbRelease) || !strings.Contains(page.Body.String(), mbRecording) {
		t.Fatal("page or consent", page.Code)
	}
	values := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "source"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
		if len(m) != 2 {
			t.Fatal("missing field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	before, _ := f.store.Get(1)
	if w := f.request("POST", "/review/recordings/identifiers", values.Encode(), ""); w.Code != 400 {
		t.Fatal("missing consent", w.Code)
	}
	values.Set("consent", "yes")
	if w := f.request("POST", "/review/recordings/identifiers?id=1", values.Encode(), ""); w.Code != 400 {
		t.Fatal("query mixing", w.Code)
	}
	if w := f.request("POST", "/review/recordings/identifiers", values.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("origin", w.Code)
	}
	values.Add("consent", "yes")
	if w := f.request("POST", "/review/recordings/identifiers", values.Encode(), ""); w.Code != 400 {
		t.Fatal("duplicate consent", w.Code)
	}
	values.Del("consent")
	values.Set("consent", "yes")
	if calls != 0 {
		t.Fatal("refusal sent a request")
	}
	page = f.request("POST", "/review/recordings/identifiers", values.Encode(), "")
	if page.Code != 200 || calls != 1 || !strings.Contains(page.Body.String(), "First &lt;test&gt;") || !strings.Contains(page.Body.String(), "Second") || strings.Contains(page.Body.String(), "First <test>") {
		t.Fatal("missing or unsafe candidates", page.Code, calls, page.Body.String())
	}
	for _, want := range []string{"Imported track: agrees", "Imported track: conflicts", "Saved source duration: agrees", "Saved source duration: conflicts", "1000 milliseconds", "7001 milliseconds"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Fatalf("missing comparison %q", want)
		}
	}
	after, _ := f.store.Get(1)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("candidate request changed saved review")
	}
}
