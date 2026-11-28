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

func TestLookupJapaneseProtectedFormAndNumericEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	var calls atomic.Int32
	var fail atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/search" {
			q := r.URL.Query()
			if q.Get("term") != "カナ 漢字 臺灣 台湾 <script>café Artist" || q.Get("country") != "JP" && q.Get("country") != "US" {
				t.Errorf("unexpected text or storefront: %s", r.URL)
			}
			if q.Get("country") == "JP" {
				fmt.Fprint(w, `{"results":[]}`)
				return
			}
			if fail.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		fmt.Fprint(w, collectionReselectBody)
	}))
	defer provider.Close()
	previous := http.DefaultTransport
	transport := &http.Transport{}
	http.DefaultTransport = transport
	defer func() { http.DefaultTransport = previous; transport.CloseIdleConnections() }()
	f.store.Catalogue.Base = provider.URL
	priority := f.store.Settings().Priority
	before, _ := f.store.Get(1)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, want := range []string{`value="US" selected`, "Japanese search hint: Japan (JP), United States (US), United Kingdom (GB)", "The Japanese search hint requires your selection.", "They do not alter search text or establish text, recording or edition language or identity."} {
		if !strings.Contains(page, want) {
			t.Fatal("default, explicit order or safety warning missing", want)
		}
	}
	if strings.Contains(page, `value="japanese" selected`) {
		t.Fatal("Japanese hint changed default")
	}
	form := classicalApprovalForm(t, page)
	form.Set("store", flow.JapaneseStores)
	form.Set("by", "artist")
	form.Set("lookup", "find")
	form.Set("match_title", "カナ 漢字 臺灣 台湾 <script>café")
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
	form.Add("store", "JP")
	if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 400 {
		t.Fatal("ambiguous hint accepted", w.Code)
	}
	if got, _ := f.store.Get(1); calls.Load() != 0 || !reflect.DeepEqual(got, before) {
		t.Fatal("rejected form changed review or sent requests")
	}
	// The separate numeric page still requires an individual storefront.
	numeric := collectionWebForm(t, f)
	numeric.Set("store", flow.JapaneseStores)
	if w := f.request("POST", "/review/collection", numeric.Encode(), ""); w.Code != 400 || calls.Load() != 0 {
		t.Fatal("guided hint widened numeric storefront input", w.Code)
	}
	numeric.Set("store", "HK")
	if w := f.request("POST", "/review/collection", numeric.Encode(), ""); w.Code != 303 {
		t.Fatal("numeric setup", w.Code, w.Body.String())
	}
	choose := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	choose.Set("candidate", "30")
	if w := f.request("POST", "/review/select", choose.Encode(), ""); w.Code != 303 {
		t.Fatal("numeric selection", w.Code, w.Body.String())
	}
	j, _ := f.store.Get(1)
	order := strings.Join(priority, "|")
	if err := f.store.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent title", true); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	if err := f.store.ReviewITunesArtist(j.ID, j.Revision, map[string]string{flow.ArtistOrderField: order}, "Independent artist", true); err != nil {
		t.Fatal(err)
	}
	selected, _ := f.store.Get(1)
	form = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	form.Set("store", flow.JapaneseStores)
	form.Set("by", "artist")
	form.Set("lookup", "find")
	form.Set("match_title", "カナ 漢字 臺灣 台湾 <script>café")
	form.Set("match_artist", "Artist")
	response := f.request("POST", "/review/lookup", form.Encode(), "")
	if response.Code != http.StatusOK {
		t.Fatal("guided search", response.Code, response.Body.String())
	}
	page = response.Body.String()
	for _, want := range []string{`value="japanese" selected`, "JP — empty; US — candidates returned; GB — not attempted", "iTunes US storefront · title and artist", `id="choose-30"`, "Latest numeric collection attempt 1: HK storefront, collection 20", "カナ 漢字 臺灣 台湾 &lt;script&gt;café"} {
		if !strings.Contains(page, want) {
			t.Fatal("attempt, retained numeric identity or escaped text missing", want)
		}
	}
	fail.Store(true)
	form = classicalApprovalForm(t, page)
	form.Set("lookup", "retry")
	retry := f.request("POST", "/review/lookup", form.Encode(), "")
	if retry.Code != http.StatusOK {
		t.Fatal("failed retry", retry.Code, retry.Body.String())
	}
	page = retry.Body.String()
	for _, want := range []string{"JP — empty; US — failed; GB — not attempted", "iTunes US storefront · title and artist", "refused the request (HTTP 403)", "Latest numeric collection attempt 1: HK storefront, collection 20", `value="japanese" selected`} {
		if !strings.Contains(page, want) {
			t.Fatal("failure hid attempts or retained provenance", want)
		}
	}
	got, _ := f.store.Get(1)
	if calls.Load() != 5 || !reflect.DeepEqual(got.Selected, selected.Selected) || !reflect.DeepEqual(got.DraftITunesTitle, selected.DraftITunesTitle) || !reflect.DeepEqual(got.DraftITunesArtist, selected.DraftITunesArtist) || !reflect.DeepEqual(got.Lookup.Collection, selected.Lookup.Collection) || got.Approved != nil || got.State != "review" || !reflect.DeepEqual(priority, f.store.Settings().Priority) {
		t.Fatal("hint changed numeric evidence, field decisions, processing authority or priority")
	}
}
