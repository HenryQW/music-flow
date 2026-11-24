package web

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

type variantProvider struct {
	calls int
	term  string
	mode  string
}

func (p *variantProvider) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	p.term = r.URL.Query().Get("term")
	status, body := 200, `{"results":[{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Song","artistName":"Artist","collectionName":"Album","trackTimeMillis":1000}]}`
	if p.mode == "empty" {
		body = `{"results":[]}`
	}
	if p.mode == "failed" {
		status, body = 503, "unavailable"
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func variantConsent(t *testing.T, page string) url.Values {
	t.Helper()
	form := regexp.MustCompile(`(?s)<form method="post" action="/review/search-variant/search">.*?</form>`).FindString(page)
	if form == "" {
		t.Fatal("missing consent form")
	}
	v := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`).FindAllStringSubmatch(form, -1) {
		v.Add(html.UnescapeString(m[1]), html.UnescapeString(m[2]))
	}
	return v
}

func variantPreviewForm(t *testing.T, f *recordingIdentityWeb) url.Values {
	t.Helper()
	v := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	v.Set("TITLE", "繁體中文")
	v.Set("ARTIST", "周杰倫")
	v.Set("note", "Draft note")
	v.Set("store", "HK")
	v.Set("by", "artist")
	v.Set("variant_direction", "t2s")
	v.Set("variant_title", "yes")
	v.Set("variant_title_chinese", "yes")
	v.Set("variant_title_evidence", "Booklet identifies title as Chinese")
	v.Set("variant_artist", "yes")
	v.Set("variant_artist_chinese", "yes")
	v.Set("variant_artist_evidence", "Booklet identifies artist as Chinese")
	return v
}

func TestSearchVariantWarnsAboutSavedFirstConversions(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	j.FirstChineseTitle = &flow.FirstChineseTitle{Preview: flow.ChineseTitlePreview{Original: "繁體中文", Converted: "繁體中文"}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body = ? WHERE id = ?", string(body), j.ID); err != nil {
		t.Fatal(err)
	}
	form := variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatal("preview", w.Code, w.Body.String())
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "may need to discard and review saved conversions again") {
		t.Fatal("search preview did not explain that a saved conversion can require another review")
	}
}

func TestSearchVariantWebConsentAndProvenance(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	before, _ := f.store.Get(1)
	form := variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	preview, _ := f.store.Get(1)
	if provider.calls != 0 || preview.SearchVariantPreview == nil || preview.Draft != nil || !reflect.DeepEqual(before.Proposed, preview.Proposed) || !reflect.DeepEqual(before.Approved, preview.Approved) || !reflect.DeepEqual(before.Selected, preview.Selected) {
		t.Fatal("preview requested provider or changed review authority")
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, text := range []string{"繁體中文", "繁体中文", "周杰倫", "周杰伦", "Storefront: HK", "Booklet identifies title as Chinese", "Booklet identifies artist as Chinese", "Draft note"} {
		if !strings.Contains(page, text) {
			t.Fatalf("preview missing %q", text)
		}
	}
	consent := variantConsent(t, page)
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("search without consent", w.Code, provider.calls)
	}
	consent.Set("consent", "yes")
	for _, key := range []string{"TITLE", "store", "revision", "csrf"} {
		bad := cloneValues(consent)
		bad.Add(key, bad.Get(key))
		if w := f.request("POST", "/review/search-variant/search", bad.Encode(), ""); w.Code < 400 || provider.calls != 0 {
			t.Fatal("duplicate accepted", key, w.Code)
		}
	}
	for _, key := range []string{"TITLE", "store", "revision"} {
		bad := cloneValues(consent)
		bad.Set(key, "999")
		if w := f.request("POST", "/review/search-variant/search", bad.Encode(), ""); w.Code != 400 || provider.calls != 0 {
			t.Fatal("tampered field accepted", key, w.Code)
		}
	}
	if w := f.request("POST", "/review/search-variant/search?store=TW", consent.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("query override accepted")
	}
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 303 {
		t.Fatalf("search: %d %s", w.Code, w.Body.String())
	}
	after, _ := f.store.Get(1)
	if provider.calls != 1 || provider.term != "繁体中文 周杰伦" || after.Lookup == nil || after.Lookup.Variant == nil || after.Approved != nil || after.Selected != nil || !reflect.DeepEqual(before.Proposed, after.Proposed) {
		t.Fatalf("search changed authority or terms: %d %q", provider.calls, provider.term)
	}
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 400 || provider.calls != 1 {
		t.Fatal("stale consent accepted")
	}
	for _, mode := range []string{"failed", "empty"} {
		provider.mode = mode
		ordinary := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
		ordinary.Set("store", "TW")
		ordinary.Set("by", "artist")
		ordinary.Set("lookup", "retry")
		if w := f.request("POST", "/review/lookup", ordinary.Encode(), ""); w.Code != 303 {
			t.Fatal("ordinary retry", w.Code, w.Body.String())
		}
		page = f.request("GET", "/review?id=1", "", "").Body.String()
		for _, text := range []string{fmt.Sprintf("; %s", mode), "This attempt used ordinary search terms.", "This result used a converted search preview"} {
			if !strings.Contains(page, text) {
				t.Fatalf("%s missing %q", mode, text)
			}
		}
	}
}

func TestSearchVariantWebReverseDirection(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = oldTransport })

	form := variantPreviewForm(t, f)
	form.Del("variant_direction")
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != http.StatusBadRequest || provider.calls != 0 {
		t.Fatal("missing direction accepted or contacted provider", w.Code)
	}
	form = variantPreviewForm(t, f)
	form.Set("variant_direction", "s2t")
	form.Set("TITLE", "简体中文")
	form.Set("ARTIST", "周杰伦")
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal("reverse preview", w.Code, w.Body.String())
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, text := range []string{"Traditional Chinese to Simplified Chinese", "Simplified Chinese to Traditional Chinese", "Conversion direction: Simplified to Traditional.", "简体中文", "簡體中文", "周杰伦", "周杰倫"} {
		if !strings.Contains(page, text) {
			t.Fatalf("reverse preview missing %q", text)
		}
	}
	consent := variantConsent(t, page)
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != http.StatusBadRequest || provider.calls != 0 {
		t.Fatal("reverse search accepted without consent", w.Code)
	}
	consent.Set("consent", "yes")
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != http.StatusSeeOther || provider.term != "簡體中文 周杰倫" {
		t.Fatal("reverse search", w.Code, provider.term)
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	for _, text := range []string{"This attempt used the previewed conversion. Direction: Simplified to Traditional.", "This result used a converted search preview. Direction: Simplified to Traditional;"} {
		if !strings.Contains(page, text) {
			t.Fatalf("reverse result missing %q", text)
		}
	}
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, values := range v {
		out[k] = append([]string(nil), values...)
	}
	return out
}

func TestSearchVariantWebRefusesAmbiguousAndChangedSource(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	form := variantPreviewForm(t, f)
	for _, key := range []string{"variant_direction", "variant_title", "variant_title_chinese", "variant_title_evidence", "TITLE", "store", "profile"} {
		bad := cloneValues(form)
		bad.Add(key, bad.Get(key))
		if w := f.request("POST", "/review/search-variant/preview", bad.Encode(), ""); w.Code != 400 {
			t.Fatal("ambiguous preview", key, w.Code)
		}
	}
	bad := cloneValues(form)
	bad.Set("lookup", "retry")
	if w := f.request("POST", "/review/search-variant/preview", bad.Encode(), ""); w.Code != 400 {
		t.Fatal("mixed action accepted", w.Code)
	}
	bad = cloneValues(form)
	bad.Del("variant_artist_chinese")
	if w := f.request("POST", "/review/search-variant/preview", bad.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("unconfirmed field accepted")
	}
	// A rejected conversion reserves a revision, so reload the form.
	form = variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	consent := variantConsent(t, f.request("GET", "/review?id=1", "", "").Body.String())
	consent.Set("consent", "yes")
	if err := os.WriteFile(filepath.Join(f.store.InputPath, "Synthetic.flac"), []byte("changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 400 || provider.calls != 0 {
		t.Fatal("changed source accepted", w.Code, provider.calls)
	}
}

func TestSearchVariantAlbumEmptyKeepsOrdinaryResult(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	ordinary := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	ordinary.Set("store", "HK")
	ordinary.Set("by", "album")
	ordinary.Set("lookup", "retry")
	if w := f.request("POST", "/review/lookup", ordinary.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	form := variantPreviewForm(t, f)
	for _, key := range []string{"variant_title", "variant_title_chinese", "variant_title_evidence", "variant_artist", "variant_artist_chinese", "variant_artist_evidence"} {
		form.Del(key)
	}
	form.Set("ALBUM", "繁體專輯")
	form.Set("store", "simplified-chinese")
	form.Set("by", "album")
	form.Set("variant_album", "yes")
	form.Set("variant_album_chinese", "yes")
	form.Set("variant_album_evidence", "Album booklet states Chinese")
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, text := range []string{"Selected field: ALBUM", "繁體專輯", "繁体专辑", "mainland China (CN), Hong Kong (HK), then Taiwan (TW)"} {
		if !strings.Contains(page, text) {
			t.Fatal("missing album preview", text)
		}
	}
	consent := variantConsent(t, page)
	consent.Set("consent", "yes")
	provider.mode = "empty"
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if provider.calls != 4 || provider.term != "繁體中文 繁体专辑" {
		t.Fatal("wrong album query", provider.term)
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	for _, text := range []string{"; empty", "This attempt used the previewed conversion.", "This result did not use a converted search preview."} {
		if !strings.Contains(page, text) {
			t.Fatal("incorrect retained result attribution", text)
		}
	}
}

func TestSearchVariantPreservesSourceAndPriorApproval(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	approved := f.job.Proposed
	f.job.Approved = &approved
	f.job.ApprovedSourceHash = "older synthetic source"
	f.job.NewIdentity = f.job.SourceHash
	raw, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body = ? WHERE id = 1", string(raw)); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(f.store.InputPath, f.job.Source)
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	form := variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	consent := variantConsent(t, f.request("GET", "/review?id=1", "", "").Body.String())
	consent.Set("consent", "yes")
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	after, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	job, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(&approved, job.Approved) || job.ApprovedSourceHash != f.job.ApprovedSourceHash || job.NewIdentity != f.job.NewIdentity {
		t.Fatal("source or prior approval changed")
	}
}

func TestSearchVariantPreviewShowsExactProviderTerms(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	oldTransport := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	form := variantPreviewForm(t, f)
	form.Set("TITLE", "繁體  中文")
	form.Set("ARTIST", "周  杰倫")
	if w := f.request("POST", "/review/search-variant/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	section := regexp.MustCompile(`(?s)<section class="panel" id="search-variant-preview".*?</section>`).FindString(page)
	if !strings.Contains(section, `<dt>Search title</dt><dd class="value">繁体 中文</dd>`) || !strings.Contains(section, `<dt>Search artist</dt><dd class="value">周 杰伦</dd>`) {
		t.Fatal("preview does not show the normalized provider terms")
	}
	consent := variantConsent(t, section)
	consent.Set("consent", "yes")
	if w := f.request("POST", "/review/search-variant/search", consent.Encode(), ""); w.Code != 303 || provider.term != "繁体 中文 周 杰伦" {
		t.Fatalf("provider terms: status %d, term %q", w.Code, provider.term)
	}
}

func TestSearchVariantRejectedReplacementDoesNotOfferOldPreview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	first := variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", first.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal("first preview", w.Code)
	}
	for _, tc := range []struct {
		name string
		edit func(url.Values)
	}{
		{"invalid value", func(v url.Values) { v.Set("variant_title", "no") }},
		{"ambiguous storefront", func(v url.Values) { v.Add("store", "US") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replacement := variantPreviewForm(t, f)
			tc.edit(replacement)
			w := f.request("POST", "/review/search-variant/preview", replacement.Encode(), "")
			if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), `action="/review/search-variant/search"`) || !strings.Contains(w.Body.String(), "earlier preview may remain active") {
				t.Fatalf("rejected replacement did not hide and explain the earlier preview: %d", w.Code)
			}
			j, err := f.store.Get(1)
			if err != nil || j.SearchVariantPreview == nil {
				t.Fatal("the warning must reflect the retained preview", err)
			}
		})
	}
}

func TestSearchVariantWarnsBeforeUnsavedReviewInputsAreLost(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "Other unsaved review inputs are not retained.") {
		t.Fatal("search preview did not warn that other unsaved review inputs are not retained")
	}
}

func TestSearchVariantRejectedBeforeHandlerWarnsPreviewMayRemain(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	first := variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", first.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal("first preview", w.Code)
	}
	current := variantPreviewForm(t, f)
	badCSRF := cloneValues(current)
	badCSRF.Set("csrf", "invalid")
	for _, tc := range []struct {
		name, path, body, origin string
		status                   int
	}{
		{"origin", "/review/search-variant/preview", current.Encode(), "http://untrusted.example", http.StatusForbidden},
		{"form", "/review/search-variant/preview?bad=%zz", current.Encode(), "", http.StatusBadRequest},
		{"csrf", "/review/search-variant/preview", badCSRF.Encode(), "", http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := f.request("POST", tc.path, tc.body, tc.origin)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), "earlier preview may remain active") {
				t.Fatalf("refusal must explain that the earlier preview may remain: %d %q", w.Code, w.Body.String())
			}
		})
	}
	f.cookies = nil
	w := f.request("POST", "/review/search-variant/preview", current.Encode(), "")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "earlier preview may remain active") {
		t.Fatalf("expired session must explain that the earlier preview may remain: %d %q", w.Code, w.Body.String())
	}
	j, err := f.store.Get(1)
	if err != nil || j.SearchVariantPreview == nil {
		t.Fatal("refusal changed the retained preview", err)
	}
}

func TestSearchVariantRefusalDoesNotHideSavedInitialChoices(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	input := flow.ApprovalInput{Metadata: j.Proposed, Note: "Saved identity evidence", IdentifierNote: "Saved identifier evidence", ImportComplete: true, Profile: 7}
	if err := f.store.PrepareInitial(j.ID, j.Revision, j.SourceHash, f.store.Settings().Priority, input, true); err != nil {
		t.Fatal("prepare initial review", err)
	}
	before, err := f.store.Get(j.ID)
	if err != nil || before.InitialReview == nil {
		t.Fatal("missing saved review", err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(page, "A complete first-approval review is saved") || !strings.Contains(page, "Saved identifier evidence") || strings.Contains(page, `formaction="/review/search-variant/preview"`) {
		t.Fatal("saved review was not shown with search preview unavailable")
	}
	v := variantPreviewForm(t, f)
	v.Set("variant_title", "no")
	w := f.request("POST", "/review/search-variant/preview", v.Encode(), "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "saved complete review") || strings.Contains(w.Body.String(), `name="initial_accept"`) {
		t.Fatalf("refusal must make the saved choices clear and avoid an editable form: %d", w.Code)
	}
	after, err := f.store.Get(j.ID)
	if err != nil || !reflect.DeepEqual(before.InitialReview, after.InitialReview) {
		t.Fatal("refusal changed saved choices", err)
	}
}

func TestSearchVariantStaleConsentDoesNotHideSavedInitialChoices(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := &variantProvider{}
	previous := http.DefaultTransport
	http.DefaultTransport = provider
	t.Cleanup(func() { http.DefaultTransport = previous })
	v := variantPreviewForm(t, f)
	if w := f.request("POST", "/review/search-variant/preview", v.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	consent := variantConsent(t, f.request("GET", "/review?id=1", "", "").Body.String())
	consent.Set("consent", "yes")
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	input := flow.ApprovalInput{Metadata: j.Proposed, Note: "Saved identity evidence", IdentifierNote: "Saved identifier evidence", ImportComplete: true, Profile: 7}
	if err := f.store.PrepareInitial(j.ID, j.Revision, j.SourceHash, f.store.Settings().Priority, input, true); err != nil {
		t.Fatal("prepare initial review", err)
	}
	before, err := f.store.Get(j.ID)
	if err != nil || before.InitialReview == nil {
		t.Fatal("missing saved review", err)
	}
	w := f.request("POST", "/review/search-variant/search", consent.Encode(), "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "saved complete review") || strings.Contains(w.Body.String(), `name="initial_accept"`) {
		t.Fatalf("stale consent must not hide saved choices: %d", w.Code)
	}
	after, err := f.store.Get(j.ID)
	if err != nil || !reflect.DeepEqual(before, after) || provider.calls != 0 {
		t.Fatal("stale consent changed saved choices or contacted provider", err)
	}
}
