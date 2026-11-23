package web

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRecordingReleaseLinksProtectedForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/ws/2/release/"+mbRelease || r.URL.Query().Get("inc") != "url-rels" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		fmt.Fprintf(w, `{"id":%q,"future":"<img src=x onerror=alert(1)>","relations":[{"target-type":"url","type":"streaming <script>","url":{"resource":"https://music.apple.com/gb/album/1636365498"}}]}`, mbRelease)
	}))
	defer provider.Close()
	transport := &http.Transport{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = transport
	defer func() {
		http.DefaultTransport = oldTransport
		transport.CloseIdleConnections()
	}()
	f.store.MusicBrainz.Base = provider.URL
	before, _ := f.store.Get(1)
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/review/recordings/links?id=1", "", ""); w.Code != http.StatusSeeOther {
		t.Fatal("unauthenticated page", w.Code)
	}
	if w := f.request("POST", "/review/recordings/links", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated submission", w.Code)
	}
	f.cookies = cookies
	page := f.request("GET", "/review/recordings/links?id=1", "", "")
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
	values.Set("consent", "yes")
	for _, key := range []string{"csrf", "id", "revision", "binding", "action", "consent"} {
		for _, duplicate := range []bool{false, true} {
			v, _ := url.ParseQuery(values.Encode())
			if duplicate {
				v.Add(key, values.Get(key))
			} else {
				v.Del(key)
			}
			want := 400
			if key == "csrf" && !duplicate {
				want = 403
			}
			if w := f.request("POST", "/review/recordings/links", v.Encode(), ""); w.Code != want {
				t.Fatalf("invalid %s duplicate=%v: %d", key, duplicate, w.Code)
			}
		}
	}
	v, _ := url.ParseQuery(values.Encode())
	v.Set("TITLE", "<script>edit</script>")
	w := f.request("POST", "/review/recordings/links", v.Encode(), "")
	if w.Code != 400 || strings.Contains(w.Body.String(), "<script>edit</script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;edit&lt;/script&gt;") {
		t.Fatal("unexpected extra field handling", w.Code)
	}
	if w = f.request("POST", "/review/recordings/links?id=1", values.Encode(), ""); w.Code != 400 {
		t.Fatal("query and body accepted", w.Code)
	}
	if w = f.request("POST", "/review/recordings/links", values.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("foreign origin accepted", w.Code)
	}
	after, _ := f.store.Get(1)
	if calls.Load() != 0 || !reflect.DeepEqual(before, after) {
		t.Fatal("invalid request changed state or contacted provider")
	}
	if w = f.request("POST", "/review/recordings/links", values.Encode(), ""); w.Code != 303 {
		t.Fatal("valid request", w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/recordings/links?id=1", "", "")
	body := page.Body.String()
	if calls.Load() != 1 || !strings.Contains(body, "Exact native response") || !strings.Contains(body, "&lt;img src=x onerror=alert(1)&gt;") || strings.Contains(body, "<img src=x onerror=alert(1)>") || !strings.Contains(body, "streaming &lt;script&gt;") || strings.Contains(body, "streaming <script>") || !strings.Contains(body, "1636365498") || strings.Contains(body, `href="https://music.apple.com/`) {
		t.Fatal("unsafe or missing saved observation", calls.Load(), body)
	}
}
