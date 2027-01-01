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

func TestWrongMatchForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(input, "track.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", source).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	if err := taglib.WriteTags(source, map[string][]string{"TITLE": {"Track"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}, "COMPOSER": {"Raw <composer>"}, "COMMENT": {"Raw <comment>"}}, taglib.Clear); err != nil {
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
	j, err := s.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Approve(j.ID, j.Revision, j.Proposed, "Initial identity review", false, false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j, err = s.Get(j.ID)
	if err != nil || j.State != "published" {
		t.Fatal(err, j.Message)
	}
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		handler.ServeHTTP(w, r)
		return w
	}
	token := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		m := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatal("missing request token")
		}
		return m[1]
	}
	if w := request("POST", "/wrong-match", nil); w.Code != http.StatusUnauthorized {
		t.Fatal(w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	if w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	cookies = w.Result().Cookies()
	w = request("GET", "/history?id=1", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `href="/wrong-match?id=1"`) {
		t.Fatal("history does not link to wrong-match correction", w.Code)
	}
	w = request("GET", "/wrong-match?id=1", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `action="/wrong-match"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}}
	bad := url.Values{"csrf": form["csrf"], "id": form["id"], "revision": {form.Get("revision"), form.Get("revision")}}
	if w = request("POST", "/wrong-match", bad); w.Code != http.StatusBadRequest {
		t.Fatal("repeated revision", w.Code)
	}
	w = request("POST", "/wrong-match", form)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/review?id=1#identity" {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("GET", "/review?id=1", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "You said that the approved match is wrong") || strings.Contains(w.Body.String(), `action="/approve"`) {
		t.Fatal("disputed identity offered ordinary approval", w.Code)
	}
	for _, value := range []string{"Raw &lt;composer&gt;", "Raw &lt;comment&gt;", "Previous approval evidence (historical"} {
		if !strings.Contains(w.Body.String(), value) {
			t.Fatal("wrong-match comparison lost source or historical evidence", value)
		}
	}
	if strings.Count(w.Body.String(), `id="credits"`) != 1 || strings.Count(w.Body.String(), "Imported tags (") != 1 {
		t.Fatal("wrong-match comparison must show one copy of source details")
	}
	j, err = s.Get(1)
	if err != nil || !j.WrongMatch || j.State != "review" {
		t.Fatal(err, j.State)
	}
}
