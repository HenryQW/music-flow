package web

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestTracklistReviewIndependentEscapedAndStale(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	body := `{"resultCount":3,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Credit","trackCount":2},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Song","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":2,"trackTimeMillis":0},{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"<script>alert(1)</script>","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":2}]}`
	previous := http.DefaultTransport
	calls := 0
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		calls++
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
			t.Fatal("missing field", key)
		}
		values.Set(key, html.UnescapeString(m[1]))
	}
	values.Set("consent", "yes")
	if w := f.request("POST", "/review/collection-observation", values.Encode(), ""); w.Code != 303 {
		t.Fatal("observation", w.Code, w.Body.String())
	}
	var before, after string
	if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&before); err != nil {
		t.Fatal(err)
	}
	callsBefore := calls
	w := f.request("GET", "/review/tracklists?id=1", "", "")
	if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after || calls != callsBefore {
		t.Fatal("reading the comparison changed saved evidence or contacted a provider")
	}
	page = w.Body.String()
	for _, want := range []string{"These independent lists are not paired", "&lt;script&gt;alert(1)&lt;/script&gt;", "Position &lt;1&gt;", "Unknown", "<td>0</td>", "complete real-world inventory"} {
		if w.Code != 200 || !strings.Contains(page, want) {
			t.Fatalf("missing %q: %d %s", want, w.Code, page)
		}
	}
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Fatal("provider title was not escaped")
	}
	if err := os.WriteFile(filepath.Join(f.store.InputPath, f.job.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	w = f.request("GET", "/review/tracklists?id=1", "", "")
	if w.Code != 400 || strings.Contains(w.Body.String(), "Position &lt;1&gt;") {
		t.Fatal("changed source displayed as current", w.Code)
	}
}
