package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestChineseTitlePreviewApproval(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(input, "track.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=0.1", "-ac", "2", source).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	if err := taglib.WriteTags(source, map[string][]string{"TITLE": {"繁體中文"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}}, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ := s.Get(1)
	if err = s.Approve(j.ID, j.Revision, j.Proposed, "Evidence of exact recording and edition", false, false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	h, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	token := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		v := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(v) != 2 {
			t.Fatal("missing csrf")
		}
		return v[1]
	}
	if w := request("GET", "/convert-title?id=1", nil); w.Code != 303 {
		t.Fatal("unauthenticated page", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	w = request("GET", "/convert-title?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "繁體中文") || strings.Contains(w.Body.String(), "Save conversion and queue") {
		t.Fatal("missing initial page", w.Code)
	}
	form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"preview"}, "evidence": {"Booklet &lt;Chinese&gt;"}}
	if w = request("POST", "/convert-title", form); w.Code != 400 {
		t.Fatal("missing language confirmation accepted", w.Code)
	}
	before, _ := s.Get(1)
	if before.Revision <= j.Revision || before.ChineseTitlePreview != nil || before.ChineseTitleRequest != nil {
		t.Fatal("refused preview did not close its reservation")
	}
	j = before
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("chinese", "yes")
	w = request("POST", "/convert-title", form)
	if w.Code != 303 {
		t.Fatal("preview failed", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	if j.ChineseTitlePreview == nil || j.Approved.Value("TITLE") != "繁體中文" || j.State != "published" {
		t.Fatal("preview changed approval")
	}
	w = request("GET", "/convert-title?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "繁体中文") || !strings.Contains(w.Body.String(), "Booklet &amp;lt;Chinese&amp;gt;") {
		t.Fatal("preview missing or unescaped", w.Code)
	}
	failed := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"preview"}, "evidence": {"Changed evidence"}}
	if rejected := request("POST", "/convert-title", failed); rejected.Code != 400 || strings.Contains(rejected.Body.String(), "Save conversion and queue") {
		t.Fatal("failed preview exposed older approval control")
	}
	accept := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"apply"}, "same_identity": {"yes"}, "accept": {"yes"}}
	if stale := request("POST", "/convert-title", accept); stale.Code != 400 {
		t.Fatal("failed replacement kept old preview actionable")
	}
	j, _ = s.Get(1)
	if j.ChineseTitlePreview != nil {
		t.Fatal("failed replacement did not retire old preview")
	}
	w = request("GET", "/convert-title?id=1", nil)
	form.Set("csrf", token(w))
	form.Set("revision", strconv.Itoa(j.Revision))
	if w = request("POST", "/convert-title", form); w.Code != 303 {
		t.Fatal("new preview failed", w.Code)
	}
	j, _ = s.Get(1)
	w = request("GET", "/convert-title?id=1", nil)
	accept.Set("csrf", token(w))
	accept.Set("revision", strconv.Itoa(j.Revision))
	accept.Del("accept")
	if w = request("POST", "/convert-title", accept); w.Code != 400 {
		t.Fatal("missing replacement consent accepted", w.Code)
	}
	accept.Set("accept", "yes")
	w = request("POST", "/convert-title", accept)
	if w.Code != 303 {
		t.Fatal("accept failed", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	if j.State != "queued" || j.Approved.Value("TITLE") != "繁体中文" || j.TrackCorrections["TITLE"].Conversion == nil {
		t.Fatal("missing converted correction")
	}
}
