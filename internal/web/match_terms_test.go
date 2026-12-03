package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type matchSearchTransport struct {
	t        *testing.T
	provider string
	calls    int
}

func (p *matchSearchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	q := r.URL.Query()
	var response string
	switch p.provider {
	case "itunes":
		if r.URL.Path != "/search" || q.Get("term") != "Query <title> Query artist" {
			p.t.Errorf("iTunes query: %s", r.URL)
		}
		response = `{"resultCount":0,"results":[]}`
	case "recording":
		if r.URL.Path != "/ws/2/recording/" || q.Get("query") != `recording:"Query <title>" AND artist:"Query artist"` {
			p.t.Errorf("MusicBrainz query: %s", r.URL)
		}
		response = `{"count":0,"offset":0,"recordings":[]}`
	case "lrclib":
		if r.URL.Path != "/api/v2/search" || q.Get("track_name") != "Query <title>" || q.Get("artist_name") != "Query artist" {
			p.t.Errorf("LRCLIB query: %s", r.URL)
		}
		response = `[]`
	case "qqmusic":
		if q.Get("w") != "Query <title> Query artist" {
			p.t.Errorf("QQ Music query: %s", r.URL)
		}
		response = `{"code":0,"data":{"song":{"list":[]}}}`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response))}, nil
}

func TestIndependentMatchTerms(t *testing.T) {
	for _, tc := range []struct{ provider, path, action, value string }{
		{"itunes", "/review/lookup", "lookup", "find"},
		{"recording", "/review/recordings", "recording_search", "source"},
		{"lrclib", "/review/lrclib", "lrclib_search", "source"},
		{"qqmusic", "/review/qqmusic", "qqmusic_search", "source"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			f := recordingIdentityWebFixtureWithTransport(t, false)
			provider := &matchSearchTransport{t: t, provider: tc.provider}
			old := http.DefaultTransport
			http.DefaultTransport = provider
			t.Cleanup(func() { http.DefaultTransport = old })
			f.store.QQMusic.Transport = provider
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			form := classicalApprovalForm(t, page)
			form.Set("TITLE", "Review title")
			form.Set("ARTIST", "Review artist")
			form.Set("match_title", "Query <title>")
			form.Set("match_artist", "Query artist")
			form.Set("match_album", "Query album")
			if tc.value == "source" {
				tc.value = f.job.SourceHash
			}
			form.Set(tc.action, tc.value)
			if tc.provider == "itunes" {
				form.Set("store", "US")
				form.Set("by", "artist")
			}
			post := func() *httptest.ResponseRecorder {
				return f.request("POST", tc.path, form.Encode(), "")
			}
			form.Set("recording_identity_save", "other action")
			if w := post(); w.Code != 400 || provider.calls != 0 {
				t.Fatalf("mixed action: status %d calls %d", w.Code, provider.calls)
			}
			form.Del("recording_identity_save")
			form.Add("match_title", "ambiguous")
			if w := post(); w.Code != 400 || provider.calls != 0 {
				t.Fatalf("repeated term: status %d calls %d", w.Code, provider.calls)
			}
			form.Set("match_title", "")
			if w := post(); w.Code != 400 || provider.calls != 0 || classicalApprovalForm(t, w.Body.String()).Get("match_album") != "Query album" {
				t.Fatalf("empty term: %d %s", w.Code, w.Body.String())
			}
			form.Set("match_title", "Query <title>")
			w := post()
			if w.Code != 200 || provider.calls != 1 || classicalApprovalForm(t, w.Body.String()).Get("match_title") != "Query <title>" {
				t.Fatalf("response: %d calls %d: %s", w.Code, provider.calls, w.Body.String())
			}
			j, err := f.store.Get(f.job.ID)
			if err != nil || j.Shown("TITLE") != "Review title" || j.Shown("ARTIST") != "Review artist" || j.Shown("ALBUM") != form.Get("ALBUM") || j.Approved != nil {
				t.Fatalf("draft or approval changed: %v", err)
			}
		})
	}
}

func TestMatchTermsITunesAlbumAndClassicFallback(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	var terms []string
	old := http.DefaultTransport
	http.DefaultTransport = matchRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		terms = append(terms, r.URL.Query().Get("term"))
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"resultCount":0,"results":[]}`))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = old })
	form := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	for _, input := range matchInputs {
		form.Del(input)
	}
	form.Set("lookup", "find")
	form.Set("store", "US")
	form.Set("by", "artist")
	if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("classic request: %d %s", w.Code, w.Body.String())
	}
	form = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	for _, input := range matchInputs {
		form.Del(input)
	}
	form.Set("lookup", "find")
	form.Set("store", "US")
	form.Set("by", "album")
	form.Set("match_album", "Search album")
	if w := f.request("POST", "/review/lookup", form.Encode(), ""); w.Code != 200 {
		t.Fatalf("partial match request: %d %s", w.Code, w.Body.String())
	}
	if len(terms) != 2 || terms[0] != "Imported Artist" || terms[1] != "Imported Search album" {
		t.Fatalf("search terms: %q", terms)
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.Shown("ALBUM") != "Album" || j.Approved != nil {
		t.Fatalf("album draft or approval changed: %v", err)
	}
}

type matchRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn matchRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestSavedAttemptReplay(t *testing.T) {
	p := Page{}
	p.Job.State = "review"
	for _, tc := range []struct {
		saved string
		want  attemptQuery
	}{
		{"iTunes HK: 七里香 / 周杰伦", attemptQuery{"iTunes", "HK", "七里香", "周杰伦"}},
		{"MusicBrainz: A: B / C", attemptQuery{"MusicBrainz", "", "A: B", "C"}},
		{"iTunes GB:  / Artist", attemptQuery{"iTunes", "GB", "", "Artist"}},
	} {
		if got := p.AttemptQuery(tc.saved); got == nil || *got != tc.want {
			t.Errorf("replaying %q: got %+v, want %+v", tc.saved, got, tc.want)
		}
	}
	for _, saved := range []string{"iTunes XX: song / artist", "MusicBrainz skipped a variant: A / B", "MusicBrainz: A / B / C", "MusicBrainz:  / ", "iTunes HK: song / " + strings.Repeat("a", 1024) + "…"} {
		if p.AttemptQuery(saved) != nil {
			t.Errorf("offered replay for incomplete or ambiguous attempt %q", saved)
		}
	}
}
