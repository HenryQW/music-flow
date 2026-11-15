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
	"go.senan.xyz/taglib"
)

func TestGenreCorrectionProtectedOrdinaryPublication(t *testing.T) {
	for _, profile := range []int{0, 1} {
		t.Run(flow.Profiles[profile].Format, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input")
			if err := os.Mkdir(input, 0700); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(input, "track.flac")
			if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.2", "-ac", "2", source).CombinedOutput(); err != nil {
				t.Fatal(string(b), err)
			}
			tags := map[string][]string{"TITLE": {"Saved <title>"}, "ARTIST": {"Credit B", "Credit A"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Album artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}, "COMPOSER": {"Composer"}, "WORK": {"Work"}, "LYRICS": {"Keep lyrics"}, "CUSTOM": {"Keep exact"}}
			if profile == 1 {
				tags["GENRE"] = []string{"Second <genre>", "First; literal", "流行"}
			}
			if err := taglib.WriteTags(source, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j, _ := s.Get(1)
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent recording and edition evidence", false, false, false, true, profile); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
				t.Fatal(err)
			}
			j, _ = s.Get(1)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			original := j
			originalSource, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(s.OutputPath, j.Owned[0].Path)
			originalOutput, err := os.ReadFile(output)
			if err != nil {
				t.Fatal(err)
			}
			handler, err := New(s, "synthetic-password-for-genre", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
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
					t.Fatal("missing request token", w.Code)
				}
				return m[1]
			}
			if w := request("GET", "/correct-genre?id=1", nil, ""); w.Code != 303 {
				t.Fatal("unprotected preview")
			}
			if w := request("POST", "/correct-genre", nil, ""); w.Code != 401 {
				t.Fatal("unprotected action")
			}
			w := request("GET", "/login", nil, "")
			cookies = w.Result().Cookies()
			w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-genre"}}, "")
			if w.Code != 303 {
				t.Fatal("login failed")
			}
			cookies = w.Result().Cookies()
			w = request("GET", "/correct-genre?id=1", nil, "")
			page := w.Body.String()
			if w.Code != 200 || !strings.Contains(page, `method="post" action="/correct-genre"`) || !strings.Contains(page, "complete canonical genre set") || !strings.Contains(page, "no classification") {
				t.Fatal("missing ordinary descriptive correction", w.Code)
			}
			if profile == 1 && (strings.Index(page, "Second &lt;genre&gt;") > strings.Index(page, "First; literal") || !strings.Contains(page, "流行")) {
				t.Fatal("lost exact ordered genre set")
			}
			if profile == 0 && !strings.Contains(page, "No canonical genre values") {
				t.Fatal("missing genre not shown")
			}
			for _, control := range []string{"genre-value", "genre-select", "genre-note", "genre-identity", "genre-accept"} {
				if !strings.Contains(page, `for="`+control+`"`) || regexp.MustCompile(`id="`+control+`"[^>]*\bchecked\b`).MatchString(page) {
					t.Fatal("unlabelled or preselected control", control)
				}
			}
			form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "GENRE": {"Classical; literal / 描述 <script>"}, "genre": {"yes"}, "note": {"My <script>descriptive judgement</script>"}, "same_identity": {"yes"}, "accept": {"yes"}}
			history, err := s.History(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			files := map[string][]byte{source: originalSource}
			for _, owned := range j.Owned {
				path := filepath.Join(s.OutputPath, owned.Path)
				files[path], err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			unchanged := func() {
				t.Helper()
				got, err := s.Get(j.ID)
				h, he := s.History(j.ID)
				if err != nil || he != nil || !reflect.DeepEqual(got, j) || !reflect.DeepEqual(history, h) {
					t.Fatal("refusal changed job, queue state or History", err, he)
				}
				for path, bytes := range files {
					got, err := os.ReadFile(path)
					if err != nil || !reflect.DeepEqual(got, bytes) {
						t.Fatal("refusal changed source or owned output", path, err)
					}
				}
			}
			for _, trial := range []struct {
				name, target string
				status       int
			}{
				{"missing-id", "", 400}, {"malformed-id", "<script>bad-id</script>", 400}, {"nonexistent-id", "999999", 404},
			} {
				t.Run(trial.name, func(t *testing.T) {
					bad, _ := url.ParseQuery(form.Encode())
					if trial.target == "" {
						delete(bad, "id")
					} else {
						bad.Set("id", trial.target)
					}
					bad.Set("GENRE", "<script>genre</script>")
					bad.Set("note", "<script>independent rationale</script>")
					bad["<strong>extra</strong>"] = []string{"<script>first</script>", "<script>second</script>"}
					w := request("POST", "/correct-genre", bad, "")
					body := w.Body.String()
					if w.Code != trial.status {
						t.Fatal("unexpected target refusal status", w.Code)
					}
					for _, value := range []string{"Submitted genre correction: not saved", "&lt;script&gt;genre&lt;/script&gt;", "&lt;script&gt;independent rationale&lt;/script&gt;", "&lt;strong&gt;extra&lt;/strong&gt;", "&lt;script&gt;first&lt;/script&gt;", "&lt;script&gt;second&lt;/script&gt;"} {
						if !strings.Contains(body, value) {
							t.Fatal("unloadable target lost escaped read-only submission", value)
						}
					}
					for _, unsafe := range []string{"<script>", "<strong>extra", "<form", "<input", "<textarea", "<select", "<button", form.Get("csrf")} {
						if strings.Contains(body, unsafe) {
							t.Fatal("unloadable target restored controls, raw markup or token", unsafe)
						}
					}
					get := request("GET", "/correct-genre?id="+url.QueryEscape(trial.target), nil, "")
					if get.Code != trial.status || strings.Contains(get.Body.String(), "Submitted genre correction") {
						t.Fatal("GET target refusal behavior changed", get.Code)
					}
				})
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatal("unloadable target refusal queued work", err)
				}
				unchanged()
			}
			for _, key := range []string{"csrf", "id", "revision", "GENRE", "genre", "note", "same_identity", "accept"} {
				for _, repeated := range []bool{false, true} {
					bad, _ := url.ParseQuery(form.Encode())
					if repeated {
						bad[key] = append(bad[key], bad.Get(key))
					} else {
						delete(bad, key)
					}
					w = request("POST", "/correct-genre", bad, "")
					want := 400
					if key == "csrf" && !repeated {
						want = 403
					}
					if w.Code != want {
						t.Fatal("missing/repeated field accepted", key, repeated, w.Code)
					}
					if key != "csrf" {
						body := w.Body.String()
						if !strings.Contains(body, "Submitted genre correction: not saved") || strings.Contains(body, "<script>descriptive") || regexp.MustCompile(`id="genre-(select|identity|accept)"[^>]*\bchecked\b`).MatchString(body) {
							t.Fatal("lost rejected input, unsafe escaping or restored consent", key)
						}
						if key != "note" && !strings.Contains(body, "My &lt;script&gt;descriptive judgement&lt;/script&gt;") {
							t.Fatal("rejected rationale lost")
						}
					}
					unchanged()
				}
			}
			for key, value := range map[string]string{"TITLE": "Must not authorize title", "ARTIST": "Must not authorize artist", "title": "yes", "artists": "yes", "csrf": "forged", "revision": "0", "GENRE": " padded", "genre": "no", "note": "", "same_identity": "no", "accept": "no"} {
				bad, _ := url.ParseQuery(form.Encode())
				bad.Set(key, value)
				w = request("POST", "/correct-genre", bad, "")
				want := 400
				if key == "csrf" {
					want = 403
				}
				if w.Code != want {
					t.Fatal("unsafe form accepted", key, w.Code)
				}
				unchanged()
			}
			if w = request("POST", "/correct-genre?id=1", form, ""); w.Code != 400 {
				t.Fatal("query accepted")
			}
			if w = request("POST", "/correct-genre?GENRE=forged", form, ""); w.Code != 400 {
				t.Fatal("query injection accepted")
			}
			if w = request("POST", "/correct-genre", form, "https://untrusted.invalid"); w.Code != 403 {
				t.Fatal("cross-origin accepted")
			}
			// The original title/artist endpoint must not consume genre evidence.
			if w = request("POST", "/correct-track", form, ""); w.Code != 400 {
				t.Fatal("genre form authorized title/artist action")
			}
			unchanged()
			for _, path := range []string{source, output} {
				old := originalSource
				if path == output {
					old = originalOutput
				}
				if err := os.WriteFile(path, []byte("Synthetic changed bytes"), 0600); err != nil {
					t.Fatal(err)
				}
				files[path] = []byte("Synthetic changed bytes")
				if w = request("POST", "/correct-genre", form, ""); w.Code != 400 {
					t.Fatal("stale source or output accepted", path)
				}
				unchanged()
				if err := os.WriteFile(path, old, 0600); err != nil {
					t.Fatal(err)
				}
				files[path] = old
			}
			if w = request("POST", "/correct-genre", form, ""); w.Code != 303 {
				t.Fatal("genre correction failed", w.Code, w.Body.String())
			}
			j, _ = s.Get(1)
			if j.State != "queued" || j.TrackCorrections["GENRE"].Note != form.Get("note") || !reflect.DeepEqual(j.TrackCorrections["GENRE"].Before, original.Approved.Tags["GENRE"]) {
				t.Fatal("lost queued exact genre evidence")
			}
			b, err := os.ReadFile(output)
			if err != nil || !reflect.DeepEqual(b, originalOutput) {
				t.Fatal("form changed published bytes before validation", err)
			}
			w = request("POST", "/correct-genre", form, "")
			if w.Code != 400 || strings.Contains(w.Body.String(), `id="genre-save"`) || !strings.Contains(w.Body.String(), "My &lt;script&gt;descriptive judgement&lt;/script&gt;") {
				t.Fatal("stale form lost input or reauthorized queued action")
			}
			if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
				t.Fatal(err)
			}
			j, _ = s.Get(1)
			if j.State != "published" || filepath.Ext(j.Owned[0].Path) != "."+flow.Profiles[profile].Format {
				t.Fatal("native replacement failed", j.Message)
			}
			read, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			for key, values := range j.Approved.Published() {
				if !reflect.DeepEqual(read[key], values) {
					t.Fatal("exact native read-back differs", key, read[key], values)
				}
			}
			b, err = os.ReadFile(source)
			if err != nil || !reflect.DeepEqual(b, originalSource) {
				t.Fatal("modified source", err)
			}
			w = request("GET", "/review?id=1", nil, "")
			if !strings.Contains(w.Body.String(), "Saved manual genre correction evidence") || !strings.Contains(w.Body.String(), "My &lt;script&gt;descriptive judgement&lt;/script&gt;") {
				t.Fatal("Review lost independent escaped genre evidence")
			}
			// A stale published revision must not move old values or consent into
			// the new editable form, even though correction is available again.
			stale, _ := url.ParseQuery(form.Encode())
			stale.Set("GENRE", "Stale unsaved genre")
			w = request("POST", "/correct-genre", stale, "")
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Stale unsaved genre") || strings.Contains(w.Body.String(), `value="Stale unsaved genre"`) || regexp.MustCompile(`id="genre-(select|identity|accept)"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
				t.Fatal("stale input or consent restored")
			}
			// Existing direct title/artist forms still need their own evidence.
			w = request("GET", "/correct-track?id=1", nil, "")
			credit := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "TITLE": {"Independent corrected title"}, "ARTIST": {"Keep ignored edit"}, "title": {"yes"}, "note": {"Independent original credit"}, "same_identity": {"yes"}, "accept": {"yes"}}
			if w = request("POST", "/correct-track", credit, ""); w.Code != 303 {
				t.Fatal("existing title correction broken", w.Code, w.Body.String())
			}
			got, _ := s.Get(1)
			if !reflect.DeepEqual(got.TrackCorrections["GENRE"], j.TrackCorrections["GENRE"]) || got.TrackCorrections["TITLE"].Note != "Independent original credit" || !reflect.DeepEqual(got.Approved.Tags["ARTIST"], original.Approved.Tags["ARTIST"]) {
				t.Fatal("title correction reused genre evidence or lost genre")
			}
		})
	}
}

func TestGenreCorrectionEncodedBody(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(input, "track.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", source).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	if err := taglib.WriteTags(source, map[string][]string{"TITLE": {"Title"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"}}, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent synthetic identity evidence", false, false, false, true, 0); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
		t.Fatal(err)
	}
	j, err = s.Get(1)
	if err != nil || j.State != "published" {
		t.Fatal(err, j.Message)
	}
	handler, err := New(s, "synthetic-password-for-body", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if fresh := w.Result().Cookies(); len(fresh) > 0 {
			cookies = fresh
		}
		return w
	}
	field := func(page, key string) string {
		t.Helper()
		match := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatal("missing rendered field", key)
		}
		return match[1]
	}
	login := request("GET", "/login", "")
	if w := request("POST", "/login", url.Values{"csrf": {field(login.Body.String(), "csrf")}, "password": {"synthetic-password-for-body"}}.Encode()); w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	w := request("GET", "/correct-genre?id=1", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `method="post" action="/correct-genre"`) {
		t.Fatal("no rendered genre form", w.Code)
	}
	genre, note := strings.Repeat("流", 16000), strings.Repeat("理", 666)+"ok"
	form := url.Values{"csrf": {field(w.Body.String(), "csrf")}, "id": {field(w.Body.String(), "id")}, "revision": {field(w.Body.String(), "revision")}, "GENRE": {genre}, "note": {note}, "genre": {"yes"}, "same_identity": {"yes"}, "accept": {"yes"}}
	before, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	paths := []string{source}
	for _, owned := range j.Owned {
		paths = append(paths, filepath.Join(s.OutputPath, owned.Path))
	}
	for _, path := range paths {
		files[path], err = os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
	}
	unchanged := func() {
		t.Helper()
		after, err := s.List()
		h, he := s.History(j.ID)
		if err != nil || he != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(history, h) {
			t.Fatal("request changed jobs, queue state or History", err, he)
		}
		for path, bytes := range files {
			got, err := os.ReadFile(path)
			if err != nil || !reflect.DeepEqual(got, bytes) {
				t.Fatal("request changed source or output", path, err)
			}
		}
	}
	for _, trial := range []string{"encoded-body", "decoded-genre", "decoded-note"} {
		t.Run(trial, func(t *testing.T) {
			bad := form.Encode()
			switch trial {
			case "encoded-body":
				bad += "&padding=" + strings.Repeat("x", 206705)
			case "decoded-genre":
				v, _ := url.ParseQuery(bad)
				v.Set("GENRE", strings.Repeat("x", 65537))
				bad = v.Encode()
			case "decoded-note":
				v, _ := url.ParseQuery(bad)
				v.Set("note", strings.Repeat("x", 2001))
				bad = v.Encode()
			}
			w := request("POST", "/correct-genre", bad)
			if w.Code != 400 {
				t.Fatal("oversized request accepted", w.Code)
			}
			if trial == "encoded-body" && !strings.Contains(w.Body.String(), "Form is too large or invalid.") {
				t.Fatal("encoded body bypassed its bound")
			}
			unchanged()
		})
	}
	if w := request("POST", "/correct-genre", form.Encode()); w.Code != 303 {
		t.Fatalf("valid 48000-byte genre and 2000-byte rationale did not reach correction: status=%d body=%s", w.Code, w.Body.String())
	}
	got, err := s.Get(j.ID)
	if err != nil || got.State != "queued" || got.Approved.Value("GENRE") != genre || got.TrackCorrections["GENRE"].Note != note {
		t.Fatal("lost exact queued genre or rationale", err)
	}
	for path, bytes := range files {
		got, err := os.ReadFile(path)
		if err != nil || !reflect.DeepEqual(got, bytes) {
			t.Fatal("queue changed source or published output", path, err)
		}
	}
}
