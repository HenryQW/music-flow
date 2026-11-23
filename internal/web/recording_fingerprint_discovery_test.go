package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

type fingerprintSearchTransport func(*http.Request) (*http.Response, error)

func (f fingerprintSearchTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFingerprintRecordingSearchForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.AcoustID = &flow.Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []flow.Match{{Recordings: []string{mbRecording}}}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(raw)); err != nil {
		t.Fatal(err)
	}
	calls := 0
	previous := http.DefaultTransport
	http.DefaultTransport = fingerprintSearchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if got := r.URL.Query().Get("query"); got != `rid:"`+mbRecording+`"` {
			t.Errorf("wrong query %q", got)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"count":1,"offset":0,"recordings":[{"id":"` + mbRecording + `","title":"Saved <match>"}]}`)), Request: r}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if calls != 0 || !strings.Contains(page, `name="recording_fingerprint"`) || !strings.Contains(page, "last scanned source version") {
		t.Fatal("missing explicit action or unexpected request")
	}
	v := classicalApprovalForm(t, page)
	v.Set("recording_fingerprint", j.SourceHash)
	v.Set("TITLE", "")
	v.Set("ARTIST", "")
	bad, _ := url.ParseQuery(v.Encode())
	bad.Set("recording_search", j.SourceHash)
	if w := f.request("POST", "/review/recordings", bad.Encode(), ""); w.Code != 400 || calls != 0 {
		t.Fatal("mixed actions accepted", w.Code)
	}
	if w := f.request("POST", "/review/recordings", v.Encode(), "https://untrusted.invalid"); w.Code != 403 || calls != 0 {
		t.Fatal("origin accepted", w.Code)
	}
	w := f.request("POST", "/review/recordings", v.Encode(), "")
	if w.Code != 200 || calls != 1 || !strings.Contains(w.Body.String(), "Saved &lt;match&gt;") || !strings.Contains(w.Body.String(), "saved fingerprint identifiers") {
		t.Fatal("fingerprint discovery failed", w.Code, calls, w.Body.String())
	}
	got, err := f.store.Get(1)
	if err != nil || got.Approved != nil || got.Pending != nil || got.RecordingSearch == nil || got.RecordingSearch.ResultMethod != "saved fingerprint identifiers" {
		t.Fatal("unexpected saved state", got, err)
	}
}
