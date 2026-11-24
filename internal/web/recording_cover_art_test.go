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

type coverArtWebTransport func(*http.Request) (*http.Response, error)

func (f coverArtWebTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestObservationReadFailures(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	paths := []string{"/review/recordings/cover-art", "/review/recordings/links", "/review/collection", "/review/collection-observation", "/review/itunes-edition"}
	for _, path := range paths {
		if w := f.request("GET", path+"?id=9999", "", ""); w.Code != http.StatusNotFound {
			t.Errorf("%s missing job: %d %s", path, w.Code, w.Body.String())
		}
	}
	f.store.Close()
	for _, path := range paths {
		if w := f.request("GET", path+"?id=1", "", ""); w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "database is closed") {
			t.Errorf("%s unreadable job: %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestCoverArtProtectedForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	calls := 0
	old := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://coverartarchive.org/release/"+mbRelease+"/" {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":24546038908,"approved":true,"front":true,"back":false,"types":["Front"],"comment":"<script>bad</script>","image":"http://invalid.example/image"}]}`, mbRelease)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	defer func() { http.DefaultTransport = old }()
	before, _ := f.store.Get(1)
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/review/recordings/cover-art?id=1", "", ""); w.Code != http.StatusSeeOther {
		t.Fatal("unauthenticated page", w.Code)
	}
	if w := f.request("POST", "/review/recordings/cover-art", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated submission", w.Code)
	}
	f.cookies = cookies
	page := f.request("GET", "/review/recordings/cover-art?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Edition &lt;X&gt;") || strings.Contains(page.Body.String(), `name="consent" value="yes" checked`) {
		t.Fatal("unsafe page", page.Code, page.Body.String())
	}
	values := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "binding", "action"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
		if len(m) != 2 {
			t.Fatal("missing field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	if w := f.request("POST", "/review/recordings/cover-art", values.Encode(), ""); w.Code != 400 {
		t.Fatal("missing consent", w.Code)
	}
	values.Set("consent", "yes")
	invalid, _ := url.ParseQuery(values.Encode())
	invalid.Add("consent", "yes")
	if w := f.request("POST", "/review/recordings/cover-art", invalid.Encode(), ""); w.Code != 400 {
		t.Fatal("repeated consent", w.Code)
	}
	invalid, _ = url.ParseQuery(values.Encode())
	invalid.Set("TITLE", "<script>edit</script>")
	if w := f.request("POST", "/review/recordings/cover-art", invalid.Encode(), ""); w.Code != 400 || strings.Contains(w.Body.String(), "<script>edit</script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;edit&lt;/script&gt;") {
		t.Fatal("unexpected extra field handling", w.Code)
	}
	after, _ := f.store.Get(1)
	if calls != 0 || !reflect.DeepEqual(before, after) {
		t.Fatal("invalid request changed state or contacted provider")
	}
	if w := f.request("POST", "/review/recordings/cover-art", values.Encode(), ""); w.Code != 303 {
		t.Fatal("valid request", w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/recordings/cover-art?id=1", "", "")
	body := page.Body.String()
	if !strings.Contains(body, "Cover Art Archive and Internet Archive") || !strings.Contains(body, "Both services can see your network address") || !strings.Contains(body, "does not retrieve images") {
		t.Fatal("listing consent does not disclose both providers and image scope")
	}
	if calls != 1 || !strings.Contains(body, "&lt;script&gt;bad&lt;/script&gt;") || strings.Contains(body, "<script>bad</script>") || strings.Contains(body, "invalid.example") {
		t.Fatal("unsafe or missing saved observation", calls, body)
	}
	after, _ = f.store.Get(1)
	if after.Approved != nil || after.Selected != nil || after.Release != nil {
		t.Fatal("listing granted authority")
	}
}
