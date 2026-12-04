package web

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

type lrclibWebTransport struct{ calls int }

func (p *lrclibWebTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	if r.URL.String() != "https://lrclib.net/api/v2/search?artist_name=Artist&track_name=Imported" {
		return nil, fmt.Errorf("unexpected request %s", r.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`[{"id":5,"trackName":"<script>bad</script>","artistName":"Artist","albumName":"","duration":1,"instrumental":false,"hasWordSync":false,"hasPlainLyrics":true,"hasSyncedLyrics":false,"hasLyricsfile":true}]`))}, nil
}
func TestLRCLIBProtectedReviewForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &lrclibWebTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = provider
	defer func() { http.DefaultTransport = old }()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(page, "lrclib_consent") {
		t.Fatal("LRCLIB search still asks for a consent box")
	}
	form := classicalApprovalForm(t, page)
	form.Set("lrclib_search", f.job.SourceHash)
	form.Add("lrclib_search", f.job.SourceHash)
	if w := f.request("POST", "/review/lrclib", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("repeated search field", w.Code, provider.calls)
	}
	form.Set("lrclib_search", f.job.SourceHash)
	form.Set("recording_identity_save", "unrelated-action")
	if w := f.request("POST", "/review/lrclib", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("mixed action sent a provider request", w.Code, provider.calls)
	}
	form.Del("recording_identity_save")
	form.Set("recording_date_note", "Pending <date evidence>")
	form["conditional_relationship_field"] = []string{"WORK", "COMPOSER"}
	w := f.request("POST", "/review/lrclib", form.Encode(), "")
	if w.Code != 200 || provider.calls != 1 {
		t.Fatal("search failed with pending review fields", w.Code, provider.calls, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `<dt class="path">recording_date_note</dt><dd class="value">Pending &lt;date evidence&gt;</dd>`) || !strings.Contains(w.Body.String(), `<dt class="path">conditional_relationship_field</dt><dd class="value">WORK</dd><dd class="value">COMPOSER</dd>`) {
		t.Fatal("pending review fields were lost", w.Body.String())
	}
	if strings.Contains(w.Body.String(), `<details class="panel"><summary>Search LRCLIB summaries</summary>`) {
		t.Fatal("active LRCLIB results were folded")
	}
	if strings.Contains(w.Body.String(), "<script>bad</script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;bad&lt;/script&gt;") {
		t.Fatal("provider data escaped incorrectly")
	}
	j, e := f.store.Get(f.job.ID)
	if e != nil || j.LRCLIBSearch == nil || j.Approved != nil {
		t.Fatal("search altered approval", e)
	}
}

func TestLRCLIBOldSharedFormDoesNotApproveOtherActions(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &lrclibWebTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = provider
	defer func() { http.DefaultTransport = old }()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	form := classicalApprovalForm(t, page)
	form.Set("lrclib_search", f.job.SourceHash)
	for _, key := range []string{"accept", "classification_accept", "confirm_itunes_artist", "lrclib_consent", "complete"} {
		form.Set(key, "yes")
	}
	form.Add("classification_accept", "yes")
	if w := f.request("POST", "/review/lrclib", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("repeated retired field was accepted", w.Code, provider.calls)
	}
	form.Set("classification_accept", "yes")
	w := f.request("POST", "/review/lrclib", form.Encode(), "")
	if w.Code != 200 || provider.calls != 1 {
		t.Fatal("old search form failed", w.Code, provider.calls)
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.LRCLIBSearch == nil || j.Approved != nil || j.DraftClassification != nil || j.DraftITunesArtist != nil {
		t.Fatal("search granted unrelated authority", err)
	}
}

type selectedLyricsWebTransport struct{ calls int }

func (p *selectedLyricsWebTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	var body string
	switch r.URL.Path {
	case "/api/v2/search":
		body = `[{"id":5,"trackName":"Imported","artistName":"Artist","albumName":"Album","duration":1,"instrumental":false,"hasWordSync":false,"hasPlainLyrics":true,"hasSyncedLyrics":false,"hasLyricsfile":true}]`
	case "/api/get/5":
		body = `{"id":5,"name":"Imported","trackName":"Imported","artistName":"Artist","albumName":"Album","duration":1,"instrumental":false,"hasWordSync":false,"plainLyrics":"Synthetic <verse>","syncedLyrics":null,"lyricsfile":"fixture"}`
	default:
		return nil, fmt.Errorf("unexpected URL %s", r.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestLRCLIBSelectedWebRightsAndIdentity(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	p := &selectedLyricsWebTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = p
	defer func() { http.DefaultTransport = old }()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	search := classicalApprovalForm(t, page)
	search.Set("lrclib_search", f.job.SourceHash)
	if w := f.request("POST", "/review/lrclib", search.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Basis for rights for this record") {
		t.Fatal("missing rights form")
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	v := url.Values{"csrf": {search.Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "source": {j.SourceHash}, "action": {"retrieve"}, "record": {"5"}, "basis": {"Synthetic licence"}}
	if w := f.request("POST", "/review/lrclib/lyrics", v.Encode(), ""); w.Code != 400 || p.calls != 1 {
		t.Fatal("missing rights accepted", w.Code, p.calls)
	}
	v.Set("rights", "yes")
	v.Add("record", "5")
	if w := f.request("POST", "/review/lrclib/lyrics", v.Encode(), ""); w.Code != 400 || p.calls != 1 {
		t.Fatal("repeated field accepted", w.Code, p.calls)
	}
	v.Set("record", "5")
	if w := f.request("POST", "/review/lrclib/lyrics", v.Encode(), ""); w.Code != 303 || p.calls != 2 {
		t.Fatal("retrieval failed", w.Code, p.calls, w.Body.String())
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Synthetic &lt;verse&gt;") || strings.Contains(page, "Synthetic <verse>") {
		t.Fatal("lyrics not escaped")
	}
	j, err = f.store.Get(f.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	v = url.Values{"csrf": {search.Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "source": {j.SourceHash}, "action": {"choose"}, "type": {".txt"}, "identity": {"Synthetic listening evidence"}, "matches": {"yes"}, "replace": {"yes"}}
	if w := f.request("POST", "/review/lrclib/lyrics", v.Encode(), ""); w.Code != 303 {
		t.Fatal("choice failed", w.Code, w.Body.String())
	}
	j, err = f.store.Get(f.job.ID)
	if err != nil || j.ChosenLyrics == nil || j.ChosenLyrics.LRCLIB == nil || j.Approved != nil {
		t.Fatal("choice was not an unapproved draft", err)
	}
}
