package web

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func TestITunesCollectionObservationSeparateConsentAndEscapedEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	var calls atomic.Int32
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
			t.Errorf("unexpected request %s", r.URL.RequestURI())
		}
		body := `{"resultCount":2,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Credit","trackCount":1,"unknown":"<script>alert(1)</script>"},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Song","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1}]}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	if w := f.request("POST", "/review/collection", collectionWebForm(t, f).Encode(), ""); w.Code != 303 {
		t.Fatal("discovery", w.Code, w.Body.String())
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	selection := classicalApprovalForm(t, page)
	selection.Set("candidate", "30")
	if w := f.request("POST", "/review/select", selection.Encode(), ""); w.Code != 303 {
		t.Fatal("selection", w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/collection-observation?id=1", "", "").Body.String()
	values := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "binding"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page)
		if len(m) != 2 {
			t.Fatal("missing field", key, page)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	if strings.Contains(page, `name="consent" value="yes" checked`) {
		t.Fatal("consent was preselected")
	}
	if w := f.request("POST", "/review/collection-observation", values.Encode(), ""); w.Code != 400 || strings.Contains(w.Body.String(), `action="/review/collection-observation"`) {
		t.Fatal("missing consent accepted or form restored", w.Code)
	}
	values.Set("consent", "yes")
	bad := url.Values{}
	for key, v := range values {
		bad[key] = append([]string(nil), v...)
	}
	bad.Add("id", "1")
	if w := f.request("POST", "/review/collection-observation", bad.Encode(), ""); w.Code != 400 {
		t.Fatal("duplicate form field accepted", w.Code)
	}
	if w := f.request("POST", "/review/collection-observation?id=1", values.Encode(), ""); w.Code != 400 {
		t.Fatal("mixed form fields accepted", w.Code)
	}
	if calls.Load() != 1 {
		t.Fatal("invalid form dispatched")
	}
	if w := f.request("POST", "/review/collection-observation", values.Encode(), ""); w.Code != 303 {
		t.Fatal("observation", w.Code, w.Body.String())
	}
	page = f.request("GET", "/review/collection-observation?id=1", "", "").Body.String()
	if calls.Load() != 2 || !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") || strings.Contains(page, "<script>alert(1)</script>") || !strings.Contains(page, "completeness is not established") {
		t.Fatal("escaped raw evidence or uncertainty missing", page)
	}
	job, err := f.store.Get(1)
	if err != nil || job.Approved != nil || job.CollectionObservation == nil || job.CollectionObservation.Retained == nil {
		t.Fatal("observation changed authority", err)
	}
}
