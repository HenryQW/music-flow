package web

import (
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func collectionWebForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	w := f.request("GET", "/review/collection?id=1", "", "")
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	fields := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "binding"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatal("missing field", key)
		}
		fields.Set(key, html.UnescapeString(m[1]))
	}
	fields.Set("store", "HK")
	fields.Set("collection", "20")
	fields.Set("action", "find")
	fields.Set("consent", "yes")
	return fields
}
func TestCollectionDiscoveryProtectedSeparateForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
			t.Errorf("unexpected endpoint %s", r.URL)
		}
		fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album <provider>","artistName":"Credit","trackCount":2},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Title <provider>","artistName":"Artist <provider>","collectionName":"Album <provider>","discNumber":1,"trackNumber":1}]}`)
	}))
	defer provider.Close()
	transport := &http.Transport{}
	http.DefaultTransport = transport
	defer transport.CloseIdleConnections()
	f.store.Catalogue.Base = provider.URL
	original, _ := f.store.Get(1)
	history, _ := f.store.History(1)
	sourcePath := filepath.Join(f.store.InputPath, original.Source)
	source, _ := os.ReadFile(sourcePath)
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/review/collection?id=1", "", ""); w.Code != 303 {
		t.Fatal("unauthenticated page", w.Code)
	}
	if w := f.request("POST", "/review/collection", "", ""); w.Code != 401 {
		t.Fatal("unauthenticated action", w.Code)
	}
	f.cookies = cookies
	valid := collectionWebForm(t, f)
	for _, key := range []string{"csrf", "id", "revision", "binding", "store", "collection", "action", "consent"} {
		v := url.Values{}
		for k, e := range valid {
			v[k] = append([]string{}, e...)
		}
		v.Del(key)
		want := 400
		if key == "csrf" {
			want = 403
		}
		if w := f.request("POST", "/review/collection", v.Encode(), ""); w.Code != want {
			t.Fatalf("missing %s: %d", key, w.Code)
		}
		v[key] = []string{valid.Get(key), valid.Get(key)}
		if w := f.request("POST", "/review/collection", v.Encode(), ""); w.Code != 400 {
			t.Fatalf("repeated %s: %d", key, w.Code)
		}
	}
	for _, tc := range []struct{ key, value string }{
		{"collection", "020"}, {"collection", "9223372036854775808"}, {"collection", "<script>not a URL</script>"}, {"store", "simplified-chinese"}, {"action", "approve"}, {"TITLE", "Must not edit"}, {"candidate", "30"}, {"accept", "yes"}, {"confirm_itunes_title", "yes"}, {"note", "Not saved"},
	} {
		v := url.Values{}
		for k, e := range valid {
			v[k] = append([]string{}, e...)
		}
		v.Set(tc.key, tc.value)
		w := f.request("POST", "/review/collection", v.Encode(), "")
		if w.Code != 400 || strings.Contains(w.Body.String(), `action="/review/collection"`) || strings.Contains(w.Body.String(), `name="consent"`) || strings.Contains(w.Body.String(), "<script>not a URL</script>") {
			t.Fatal("rejection restored controls or did not escape", tc, w.Code)
		}
		if !strings.Contains(w.Body.String(), html.EscapeString(tc.value)) {
			t.Fatal("rejected value hidden", tc)
		}
	}
	for _, path := range []string{"/review/collection?id=1", "/review/collection?candidate=30", "/review/collection?csrf=forged"} {
		if w := f.request("POST", path, valid.Encode(), ""); w.Code != 400 {
			t.Fatal("mixed fields accepted", w.Code)
		}
	}
	for _, raw := range []string{"collection=%zz", "collection=" + strings.Repeat("x", 4097)} {
		if w := f.request("POST", "/review/collection", raw, ""); w.Code != 400 {
			t.Fatal("invalid body accepted", w.Code)
		}
	}
	if w := f.request("POST", "/review/collection", valid.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("foreign origin accepted")
	}
	if calls.Load() != 0 {
		t.Fatal("invalid request reached provider")
	}
	unchanged, _ := f.store.Get(1)
	afterHistory, _ := f.store.History(1)
	if !reflect.DeepEqual(unchanged, original) || !reflect.DeepEqual(history, afterHistory) {
		t.Fatal("invalid form changed saved state")
	}
	// Injecting numeric-action fields into an ordinary whole-review form is refused.
	ordinary := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	ordinary.Set("collection", "20")
	if w := f.request("POST", "/approve", ordinary.Encode(), ""); w.Code != 400 {
		t.Fatal("main review allowlist widened", w.Code)
	}
	if w := f.request("POST", "/review/collection", valid.Encode(), ""); w.Code != 303 {
		t.Fatal("valid discovery", w.Code, w.Body.String())
	}
	current, _ := f.store.Get(1)
	if calls.Load() != 1 || current.Selected != nil || current.Approved != nil || !reflect.DeepEqual(current.RecordingSearch, original.RecordingSearch) {
		t.Fatal("discovery granted authority or changed unrelated observations")
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "numeric collection 20; not title search") || !strings.Contains(page, "incomplete observed listing") || !strings.Contains(page, "Title &lt;provider&gt;") || strings.Contains(page, "title and  ·") {
		t.Fatal("origin or incomplete state hidden")
	}
	// Old collection forms cannot operate on the newer review.
	if w := f.request("POST", "/review/collection", valid.Encode(), ""); w.Code != 400 {
		t.Fatal("stale form accepted")
	}
	selectedForm := classicalApprovalForm(t, page)
	selectedForm.Set("candidate", "30")
	if w := f.request("POST", "/review/select", selectedForm.Encode(), ""); w.Code != 303 {
		t.Fatal("separate native selection failed", w.Code, w.Body.String())
	}
	current, _ = f.store.Get(1)
	if current.Selected == nil || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil {
		t.Fatal("selection supplied separate consents")
	}
	if calls.Load() != 1 {
		t.Fatal("guarded native cache not reused")
	}
	after, _ := os.ReadFile(sourcePath)
	if string(after) != string(source) {
		t.Fatal("source bytes changed")
	}
}
