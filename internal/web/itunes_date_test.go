package web

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestITunesDateFormStatesUncertaintyAndEscapes(t *testing.T) {
	tmpl, err := template.New("test").ParseFS(assets, "templates/itunes_date.html")
	if err != nil {
		t.Fatal(err)
	}
	p := Page{Job: flow.Job{ID: 1, Revision: 2}, ITunesDateTimestamp: "2020-02-07T08:00:00Z", ITunesDateDay: "2020-02-07", ITunesDateNote: "<script>note</script>"}
	var out bytes.Buffer
	if err = tmpl.ExecuteTemplate(&out, "itunes-date-review", p); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, want := range []string{"does not define", "not a proven local release date", "2020-02-07T08:00:00Z", "2020-02-07", "&lt;script&gt;note&lt;/script&gt;", `name="consent"`, `name="binding"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(body, "<script>") || strings.Contains(body, `checked`) {
		t.Fatal("unescaped note or preselected consent")
	}
}

func TestITunesDateAuthenticatedReviewAndResolution(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	seedNativeIdentityInspection(t, f, "Digital Media")
	wire := `{"resultCount":4,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Artist","trackCount":3,"releaseDate":"2020-02-07T08:00:00Z"},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Song","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":3,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"Second","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":3,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":32,"collectionId":20,"trackName":"Third","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":3,"trackCount":3,"trackTimeMillis":1000}]}`
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
			t.Fatalf("unexpected provider request %s", r.URL.RequestURI())
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(wire))}, nil
	})
	defer func() { http.DefaultTransport = f.provider }()
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", "20", true); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	if err = f.store.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j, _ = f.store.Get(1)
	if err = f.store.ObserveITunesCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), true); err != nil {
		t.Fatal(err)
	}
	f.job, err = f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code, w.Body.String())
	}
	j, err = f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	links := fmt.Sprintf(`{"id":%q,"relations":[{"target-type":"url","type":"purchase for download","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","ended":false,"begin":null,"end":null,"attributes":[],"url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, mbRelease)
	http.DefaultTransport = titleIdentityWebTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(links))}, nil
	})
	if err = f.store.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	j, token, err := f.store.ITunesEditionReview(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.store.SetITunesEditionDraft(j.ID, j.Revision, token, "Synthetic edition inventory", "All three positions belong to this digital edition.", true); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review/itunes-date?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "2020-02-07T08:00:00Z") || !strings.Contains(page.Body.String(), "2020-02-07") {
		t.Fatal("date page", page.Code, page.Body.String())
	}
	values := url.Values{}
	for _, key := range []string{"csrf", "id", "revision", "binding"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
		if len(m) != 2 {
			t.Fatal("missing field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	values.Set("action", "save")
	values.Set("note", "Independent synthetic label evidence confirms 2020-02-07.")
	if w := f.request("POST", "/review/itunes-date", values.Encode(), ""); w.Code != 400 {
		t.Fatal("missing date consent accepted", w.Code)
	}
	values.Set("consent", "yes")
	if w := f.request("POST", "/review/itunes-date", values.Encode(), ""); w.Code != 303 {
		t.Fatal("date save", w.Code, w.Body.String())
	}
	j, err = f.store.Get(1)
	if err != nil || j.Approved != nil || j.Pending != nil || j.ITunesDateReview() == nil {
		t.Fatal("date save granted processing or lost review", err)
	}
	page = f.request("GET", "/review/itunes-date?id=1", "", "")
	for _, key := range []string{"csrf", "id", "revision", "order"} {
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page.Body.String())
		if len(m) != 2 {
			t.Fatal("missing resolution field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	values.Del("binding")
	values.Del("note")
	values.Set("action", "resolve")
	values.Del("consent")
	if w := f.request("POST", "/review/itunes-date", values.Encode(), ""); w.Code != 400 {
		t.Fatal("missing priority consent accepted", w.Code)
	}
	values.Set("consent", "yes")
	if w := f.request("POST", "/review/itunes-date", values.Encode(), ""); w.Code != 303 {
		t.Fatal("date resolution", w.Code, w.Body.String())
	}
	j, err = f.store.Get(1)
	if err != nil || j.Approved != nil || j.Pending != nil || j.ITunesDateReview() == nil {
		t.Fatal("resolution granted processing or lost review", err)
	}
}

func TestITunesDateRejectsRepeatedFields(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	v := url.Values{"csrf": {f.form(t).Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "action": {"save"}, "binding": {"example"}, "note": {"first", "second"}, "consent": {"yes"}}
	w := f.request("POST", "/review/itunes-date", v.Encode(), "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "unknown, repeated or invalid date review field") {
		t.Fatalf("repeated evidence accepted: %d", w.Code)
	}
}
