package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestHistoricInstrumentalReviewForm(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	const discard = "/review/instrumental/discard"
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(page, "instrumental_note") || strings.Contains(page, discard) || strings.Contains(page, `formaction="/review/instrumental"`) {
		t.Fatal("new review offered an instrumental draft action")
	}
	if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(body, '$.DraftInstrumental', json_object('Source',source,'SourceHash','old','Note','Private <historic> evidence')) WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	before, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	match := regexp.MustCompile(`(?s)<form method="post" action="/review/instrumental/discard">(.*?)</form>`).FindStringSubmatch(page)
	if len(match) != 2 || !strings.Contains(page, "Private &lt;historic&gt; evidence") {
		t.Fatal("missing discard form or escaped evidence")
	}
	form := url.Values{}
	for _, pair := range regexp.MustCompile(`name="([^"]+)" value="([^"]+)"`).FindAllStringSubmatch(match[1], -1) {
		form.Add(pair[1], pair[2])
	}
	if w := f.request("POST", "/review/instrumental", form.Encode(), ""); w.Code != 404 && w.Code != 405 {
		t.Fatal("retired draft route responded", w.Code)
	}
	for _, trial := range []struct {
		key, value string
		status     int
	}{
		{"action", "save", 400}, {"csrf", "forged", 403}, {"source", "old", 400}, {"revision", "1", 400}, {"TITLE", "other edits", 400},
	} {
		bad, _ := url.ParseQuery(form.Encode())
		bad.Set(trial.key, trial.value)
		if w := f.request("POST", discard, bad.Encode(), ""); w.Code != trial.status {
			t.Fatal(trial.key, w.Code)
		}
	}
	got, err := f.store.Get(1)
	if err != nil || !reflect.DeepEqual(got, before) {
		t.Fatal("rejected form changed stored review", err)
	}
	if w := f.request("POST", discard, form.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal("discard failed", w.Code, w.Body.String())
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(page, discard) || strings.Contains(page, "Private &lt;historic&gt; evidence") || !strings.Contains(page, `action="/approve"`) {
		t.Fatal("review unavailable or discard still offered")
	}
}

func TestPublishedInstrumentalForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2",
		"-metadata", "title=Synthetic <track>", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist", "-metadata", "track=1", "-metadata", "disc=1", filepath.Join(input, "Song.flac")).CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	s, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j, e := s.Get(1)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Verified synthetic identity", true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publication", err)
	}
	j, e = s.Get(1)
	if e != nil || j.State != "published" {
		t.Fatal("publication", e, j.Message)
	}
	handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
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
	w := request("GET", "/login", nil, "")
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}}, "")
	if w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	cookies = w.Result().Cookies()
	w = request("GET", "/instrumental?id=1", nil, "")
	page := w.Body.String()
	if w.Code != 200 || !strings.Contains(page, "Unknown — not verified instrumental") || !strings.Contains(page, `method="post" action="/instrumental"`) || !strings.Contains(page, `for="instrumental-note"`) || !strings.Contains(page, "Verify instrumental status") {
		t.Fatal("instrumental evidence or verify button missing")
	}
	form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"verify"}, "note": {"Checked <script>private evidence</script>"}}
	for _, reason := range []string{"evidence", "stale", "forged", "origin"} {
		t.Run(reason, func(t *testing.T) {
			f := url.Values{}
			for k, v := range form {
				f[k] = append([]string(nil), v...)
			}

			origin, want, control := "", 400, ""
			switch reason {
			case "evidence":
				f.Del("note")
				control = "instrumental-note"
			case "stale":
				f.Set("revision", strconv.Itoa(j.Revision-1))
			case "forged":
				f.Set("csrf", "forged")
				want = 403
			case "origin":
				origin, want = "https://untrusted.invalid", 403
			}
			w := request("POST", "/instrumental", f, origin)
			if w.Code != want {
				t.Fatal("unsafe form accepted", w.Code)
			}
			if control != "" && (!strings.Contains(w.Body.String(), `href="#`+control+`"`) || !strings.Contains(w.Body.String(), `aria-invalid="true"`)) {
				t.Fatal("error not linked to its control")
			}
			if got, e := s.Get(j.ID); e != nil || !reflect.DeepEqual(got, j) {
				t.Fatal("rejected form changed track", e)
			}
		})
	}

	w = request("POST", "/instrumental", form, "")
	if w.Code != 303 || strings.Contains(w.Header().Get("Location"), "private") {
		t.Fatal("verification or private notice", w.Code)
	}
	j, _ = s.Get(1)
	if j.Instrumental == nil || j.Instrumental.Note != form.Get("note") || j.State != "published" {
		t.Fatal("verification not saved")
	}
	for _, path := range []string{"/instrumental?id=1", "/review?id=1"} {
		page = request("GET", path, nil, "").Body.String()
		if !strings.Contains(page, "Verified instrumental") || !strings.Contains(page, "&lt;script&gt;private evidence&lt;/script&gt;") || strings.Contains(page, "<script>private") {
			t.Fatal("saved status or escaped evidence missing", path)
		}
	}
	page = request("GET", "/jobs", nil, "").Body.String()
	if !strings.Contains(page, "Verified instrumental") || !strings.Contains(page, `href="/instrumental?id=1"`) || strings.Contains(page, "private evidence") || strings.Contains(page, `href="/lyrics?id=1"`) {
		t.Fatal("Jobs status, link, privacy or lyric conflict")
	}
	page = request("GET", "/lyrics?id=1", nil, "").Body.String()
	if !strings.Contains(page, "instrumental verification before choosing or applying") || strings.Contains(page, `id="apply-lyrics"`) {
		t.Fatal("lyric conflict not shown")
	}
	page = request("GET", "/history?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Instrumental status explicitly verified") || strings.Contains(page, "private evidence") {
		t.Fatal("History event or evidence privacy")
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("action", "withdraw")

	if w = request("POST", "/instrumental", form, ""); w.Code != 303 {
		t.Fatal("withdrawal", w.Code)
	}
	if j, _ = s.Get(1); j.Instrumental != nil || j.State != "published" {
		t.Fatal("withdrawal changed work or kept decision")
	}
}
