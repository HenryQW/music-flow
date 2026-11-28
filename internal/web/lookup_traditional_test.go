package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestLookupTraditionalChineseProtectedFormAndAttempts(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	var calls atomic.Int32
	var fail atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		q := r.URL.Query()
		if q.Get("country") != "TW" && q.Get("country") != "HK" {
			t.Errorf("unexpected storefront %s", r.URL)
		}
		if r.URL.Path == "/search" {
			if q.Get("term") != "臺灣 台湾 <script>カナ Artist" {
				t.Errorf("search changed literal text: %s", q.Get("term"))
			}
			if q.Get("country") == "TW" {
				fmt.Fprint(w, `{"results":[]}`)
				return
			}
			if fail.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Album Artist","trackCount":3},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Title <provider>","artistName":"Credit <provider>","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":3,"trackTimeMillis":1000}]}`)
	}))
	defer provider.Close()
	previous := http.DefaultTransport
	transport := &http.Transport{}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = previous; transport.CloseIdleConnections() }()
	f.store.Catalogue.Base = provider.URL
	before, _ := f.store.Get(1)
	priority := f.store.Settings().Priority
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, `value="US" selected`) || strings.Contains(page, `value="traditional-chinese" selected`) {
		t.Fatal("new hint changed default")
	}
	for _, want := range []string{"Traditional Chinese search hint: Taiwan (TW), Hong Kong (HK), mainland China (CN)", "Both Chinese choices require your selection.", "They do not alter search text or establish text, recording or edition language or identity."} {
		if !strings.Contains(page, want) {
			t.Fatal("explicit hint or safety warning missing", want)
		}
	}
	form := classicalApprovalForm(t, page)
	form.Set("store", flow.TraditionalChineseStores)
	form.Set("by", "artist")
	form.Set("lookup", "find")
	form.Set("match_title", "臺灣 台湾 <script>カナ")
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 401 {
		t.Fatal("unauthenticated search accepted", w.Code)
	}
	f.cookies = cookies
	csrf := form.Get("csrf")
	form.Set("csrf", "invalid")
	if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 403 {
		t.Fatal("unprotected search accepted", w.Code)
	}
	form.Set("csrf", csrf)
	form.Add("store", "TW")
	if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 400 {
		t.Fatal("ambiguous hint accepted", w.Code)
	}
	form.Set("store", flow.TraditionalChineseStores)
	if got, _ := f.store.Get(1); calls.Load() != 0 || !reflect.DeepEqual(got, before) {
		t.Fatal("rejected form changed review or sent requests")
	}
	response := f.request("POST", "/review/lookup", form.Encode(), "")
	if response.Code != http.StatusOK {
		t.Fatal("lookup", response.Code, response.Body.String())
	}
	page = response.Body.String()
	for _, want := range []string{`value="traditional-chinese" selected`, "TW — empty; HK — candidates returned; CN — not attempted", "iTunes HK storefront · title and artist", "Title &lt;provider&gt;", `id="choose-30"`, "臺灣 台湾 &lt;script&gt;カナ"} {
		if !strings.Contains(page, want) {
			t.Fatal("attempt, identity or escaped text missing", want)
		}
	}
	form = classicalApprovalForm(t, page)
	form.Set("candidate", "30")
	if w := f.request("POST", "/review/select", form.Encode(), ""); w.Code != 303 {
		t.Fatal("selection", w.Code, w.Body.String())
	}
	selected, _ := f.store.Get(1)
	fail.Store(true)
	form = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	form.Set("match_title", "臺灣 台湾 <script>カナ")
	form.Set("lookup", "retry")
	retry := f.request("POST", "/review/lookup", form.Encode(), "")
	if retry.Code != http.StatusOK {
		t.Fatal("failed retry", retry.Code, retry.Body.String())
	}
	page = retry.Body.String()
	for _, want := range []string{"TW — empty; HK — failed; CN — not attempted", "iTunes HK storefront · title and artist", "refused the request (HTTP 403)", "Chosen</span>", `value="traditional-chinese" selected`} {
		if !strings.Contains(page, want) {
			t.Fatal("failed attempt hid retained identity", want)
		}
	}
	got, _ := f.store.Get(1)
	if calls.Load() != 5 || !reflect.DeepEqual(got.Selected, selected.Selected) || !reflect.DeepEqual(got.Lookup.Candidates, selected.Lookup.Candidates) || got.Approved != nil || got.DraftITunesTitle != nil || got.DraftITunesArtist != nil || got.State != "review" || !reflect.DeepEqual(priority, f.store.Settings().Priority) {
		t.Fatal("hint changed evidence, authority or priority")
	}
	if ran, err := f.store.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("hint queued processing", err)
	}
}
