package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestLRCLIBTemplateEscapesProviderData(t *testing.T) {
	tmpl, err := template.ParseFS(assets, "templates/lrclib.html")
	if err != nil {
		t.Fatal(err)
	}
	p := Page{Job: flow.Job{SourceHash: "abc", LRCLIBSearch: &flow.LRCLIBSearch{Status: "results", SourceHash: "abc", Results: []flow.LRCLIBResult{{Title: "<script>bad</script>", Artist: "A & B"}}}}}
	var b bytes.Buffer
	if err = tmpl.ExecuteTemplate(&b, "lrclib-search", p); err != nil {
		t.Fatal(err)
	}
	text := b.String()
	if strings.Contains(text, "<script>") || !strings.Contains(text, "&lt;script&gt;bad&lt;/script&gt;") || !strings.Contains(text, "A &amp; B") || !strings.Contains(text, `name="lrclib_consent"`) {
		t.Fatal("unsafe or missing review markup", text)
	}
}

type lrclibWebTransport struct{ calls int }

func (p *lrclibWebTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	if r.URL.String() != "https://lrclib.net/api/v2/search?artist_name=Artist&track_name=Imported" {
		return nil, fmt.Errorf("unexpected request %s", r.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`[{"id":5,"trackName":"<script>bad</script>","artistName":"Artist","albumName":"","duration":1,"instrumental":false,"hasWordSync":false,"hasPlainLyrics":true,"hasSyncedLyrics":false,"hasLyricsfile":true}]`))}, nil
}
func TestLRCLIBConsentDoesNotBlockOtherReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	form := f.form(t)
	form.Set("lrclib_consent", "yes")
	w := f.request("POST", "/review/recordings/identity", form.Encode(), "")
	if w.Code != http.StatusOK {
		t.Fatalf("unrelated search consent blocked identity review: %d", w.Code)
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.LRCLIBSearch != nil || j.RecordingIdentityDraft() == nil {
		t.Fatal("identity review did not save independently of search", err)
	}
}

func TestLRCLIBProtectedReviewForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &lrclibWebTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = provider
	defer func() { http.DefaultTransport = old }()
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	form := classicalApprovalForm(t, page)
	form.Set("lrclib_search", f.job.SourceHash)
	if w := f.request("POST", "/review/lrclib", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("missing consent", w.Code, provider.calls)
	}
	form.Set("lrclib_consent", "yes")
	form.Add("lrclib_consent", "yes")
	if w := f.request("POST", "/review/lrclib", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("repeated consent", w.Code, provider.calls)
	}
	form.Set("lrclib_consent", "yes")
	form.Set("recording_identity_save", "unrelated-action")
	if w := f.request("POST", "/review/lrclib", form.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("mixed action sent a provider request", w.Code, provider.calls)
	}
	form.Del("recording_identity_save")
	form.Set("recording_date_note", "Pending <date evidence>")
	form["conditional_relationship_field"] = []string{"WORK", "COMPOSER"}
	w := f.request("POST", "/review/lrclib", form.Encode(), "")
	if w.Code != 200 || provider.calls != 1 {
		t.Fatal("consented request failed with pending review fields", w.Code, provider.calls, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `<dt class="path">recording_date_note</dt><dd class="value">Pending &lt;date evidence&gt;</dd>`) || !strings.Contains(w.Body.String(), `<dt class="path">conditional_relationship_field</dt><dd class="value">WORK</dd><dd class="value">COMPOSER</dd>`) {
		t.Fatal("pending review fields were lost", w.Body.String())
	}
	if strings.Contains(w.Body.String(), "<script>bad</script>") || !strings.Contains(w.Body.String(), "&lt;script&gt;bad&lt;/script&gt;") {
		t.Fatal("provider data escaped incorrectly")
	}
	j, e := f.store.Get(f.job.ID)
	if e != nil || j.LRCLIBSearch == nil || j.Approved != nil {
		t.Fatal("search altered approval", e)
	}
}
