package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func testInstrumentalWithdrawalForm(t *testing.T, s *flow.Store, handler http.Handler, cookies []*http.Cookie, request func(string, string, url.Values) *httptest.ResponseRecorder, j flow.Job, source string, data []byte) {
	t.Helper()
	const endpoint = "/lyrics/policy/withdraw-instrumental"
	path := "/lyrics/policy?id=" + strconv.FormatInt(j.ID, 10)
	w := request("GET", path, nil)
	page := w.Body.String()
	for _, text := range []string{"Private &lt;script&gt;instrumental evidence&lt;/script&gt;", "Old &lt;source&gt;", "Old &lt;version&gt;", "Saved consent time", "Saved &lt;script&gt;lyric&lt;/script&gt;", "still-blocking lyric policy", "fresh policy preview", "Current scanned source hash", `for="lyric-withdraw-accept"`, `action="/lyrics/policy/withdraw-instrumental"`} {
		if w.Code != 200 || !strings.Contains(page, text) {
			t.Fatal("withdrawal scope or escaped evidence missing", text, w.Code)
		}
	}
	if strings.Contains(page, "<script>") || strings.Contains(page, `id="lyric-policy-confirm"`) || regexp.MustCompile(`id="lyric-withdraw-accept"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("unsafe evidence, policy action or preselected withdrawal consent")
	}
	value := func(page, name string) string {
		t.Helper()
		match := regexp.MustCompile(`name="` + name + `" value="([a-f0-9]+)"`).FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatal("missing hidden field", name)
		}
		return match[1]
	}
	form := url.Values{"csrf": {value(page, "csrf")}, "id": {strconv.FormatInt(j.ID, 10)}, "revision": {strconv.Itoa(j.Revision)}, "preview": {value(page, "preview")}, "withdraw_accept": {"yes"}}
	unchanged := func() {
		t.Helper()
		got, e := s.Get(j.ID)
		if e != nil || !reflect.DeepEqual(got, j) {
			t.Fatal("preview or refused withdrawal changed job", e)
		}
	}
	if j.Replaces != 0 {
		if strings.Index(page, `id="lyric-policy-link"`) > strings.Index(page, `id="lyric-withdraw-accept"`) || !strings.Contains(page, "does not mean cancellation is available") || !strings.Contains(page, "withdrawal closes any remaining source-link cancellation window") {
			t.Fatal("missing cancellation warning before consent")
		}
		if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || blocked != nil {
			t.Fatal("preview closed cancellation", blocked, e)
		}
	}
	status := request("GET", "/instrumental?id="+form.Get("id"), nil)
	if !strings.Contains(status.Body.String(), "separate audited instrumental withdrawal") || strings.Contains(status.Body.String(), `id="instrumental-save"`) {
		t.Fatal("ordinary status offered unaudited withdrawal")
	}
	ordinary := url.Values{"csrf": form["csrf"], "id": form["id"], "revision": form["revision"], "action": {"withdraw"}, "accept": {"yes"}}
	if w = request("POST", "/instrumental", ordinary); w.Code != 400 {
		t.Fatal("ordinary status bypassed audit", w.Code)
	}
	if w = request("POST", "/lyrics/policy", url.Values{"csrf": form["csrf"], "id": form["id"], "revision": form["revision"], "preview": form["preview"], "accept": {"yes"}}); w.Code != 400 {
		t.Fatal("policy consent withdrew conflict", w.Code)
	}
	unchanged()
	for _, key := range []string{"csrf", "id", "revision", "preview", "withdraw_accept"} {
		for _, repeated := range []bool{false, true} {
			bad, _ := url.ParseQuery(form.Encode())
			if repeated {
				bad[key] = append(bad[key], bad.Get(key))
			} else {
				delete(bad, key)
			}
			bad.Set("accept", "yes") // Policy consent must not replace withdrawal consent.
			want := 400
			if key == "csrf" && !repeated {
				want = 403
			}
			w = request("POST", endpoint, bad)
			if w.Code != want {
				t.Fatal("withdrawal field boundary", key, repeated, w.Code)
			}
			if key == "withdraw_accept" && (!strings.Contains(w.Body.String(), `href="#lyric-withdraw-accept"`) || !strings.Contains(w.Body.String(), "Private &lt;script&gt;instrumental evidence&lt;/script&gt;")) {
				t.Fatal("missing error control or escaped rejected evidence")
			}
			unchanged()
		}
	}
	for key, wrong := range map[string]string{"csrf": "wrong", "revision": strconv.Itoa(j.Revision - 1), "preview": "wrong", "withdraw_accept": "no"} {
		bad, _ := url.ParseQuery(form.Encode())
		bad.Set(key, wrong)
		want := 400
		if key == "csrf" {
			want = 403
		}
		if w = request("POST", endpoint, bad); w.Code != want {
			t.Fatal("stale or unconsented withdrawal", key, w.Code)
		}
		unchanged()
	}
	forged := httptest.NewRequest("POST", endpoint, strings.NewReader(form.Encode()))
	forged.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	forged.Header.Set("Origin", "https://untrusted.invalid")
	for _, c := range cookies {
		forged.AddCookie(c)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, forged)
	if w.Code != 403 {
		t.Fatal("cross-origin withdrawal accepted", w.Code)
	}
	unchanged()
	if e := os.WriteFile(source, []byte("unscanned"), 0600); e != nil {
		t.Fatal(e)
	}
	w = request("POST", endpoint, form)
	if w.Code != 400 || strings.Contains(w.Body.String(), `id="lyric-withdraw-confirm"`) {
		t.Fatal("changed source remained actionable", w.Code)
	}
	unchanged()
	if e := os.WriteFile(source, data, 0600); e != nil {
		t.Fatal(e)
	}
	if w = request("POST", endpoint, form); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), path) {
		t.Fatal("withdrawal did not return to fresh policy preview", w.Code)
	}
	got, e := s.Get(j.ID)
	want := j
	want.Instrumental, want.LyricRefresh = nil, nil
	want.Revision++
	if e != nil || !reflect.DeepEqual(got, want) || got.LyricPolicyConflict() == "" {
		t.Fatal("withdrawal changed policy, review or queue", e)
	}
	if w = request("POST", endpoint, form); w.Code != 400 {
		t.Fatal("repeated withdrawal accepted")
	}
	if j.Replaces != 0 {
		if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || blocked == nil {
			t.Fatal("withdrawal kept cancellation open", e)
		}
	}
	policy := url.Values{"csrf": form["csrf"], "id": form["id"], "revision": {strconv.Itoa(got.Revision)}, "preview": form["preview"], "accept": {"yes"}}
	if w = request("POST", "/lyrics/policy", policy); w.Code != 400 {
		t.Fatal("old policy preview accepted after withdrawal")
	}
	page = request("GET", path, nil).Body.String()
	if strings.Contains(page, `id="lyric-withdraw-confirm"`) || !strings.Contains(page, `id="lyric-policy-confirm"`) {
		t.Fatal("fresh preview offered wrong action")
	}
	policy.Set("preview", value(page, "preview"))
	if w = request("POST", "/lyrics/policy", policy); w.Code != 303 {
		t.Fatal("separate fresh policy confirmation", w.Code)
	}
	history, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	for _, event := range history {
		if strings.Contains(event.Message, "Private") {
			t.Fatal("History exposed instrumental evidence")
		}
	}
	b, e := os.ReadFile(source)
	if e != nil || string(b) != string(data) {
		t.Fatal("withdrawal changed source", e)
	}
}
