package web

import (
	"fmt"
	"io"
	"net/http"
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
