package web

import (
	"database/sql"
	"encoding/json"
	"fmt"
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

func TestJournalRecoveryConfirmation(t *testing.T) {
	for _, policy := range []bool{false, true} {
		t.Run(fmt.Sprintf("lyric-policy=%v", policy), func(t *testing.T) {
			dir := t.TempDir()
			input, output, data := filepath.Join(dir, "input"), filepath.Join(dir, "output"), filepath.Join(dir, "data")
			if e := os.Mkdir(input, 0700); e != nil {
				t.Fatal(e)
			}
			source := filepath.Join(input, "track <sample>.m4a")
			if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", "-metadata", "title=Song <sample>", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist", "-metadata", "track=1", "-metadata", "disc=1", "-metadata", "musicbrainz_trackid=dddddddd-dddd-4ddd-8ddd-dddddddddddd", source).CombinedOutput(); e != nil {
				t.Fatal(string(b), e)
			}
			if e := taglib.WriteTags(source, map[string][]string{"TITLE": {"Song <sample>"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}, "MUSICBRAINZ_TRACKID": {"dddddddd-dddd-4ddd-8ddd-dddddddddddd"}}, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			s, e := flow.Open(data, input, output)
			if e != nil {
				t.Fatal(e)
			}
			defer func() { s.Close() }()
			if _, e = s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j, e := s.Get(1)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			if e = s.SetSettings(0, true); e != nil {
				t.Fatal(e)
			}
			j, e = s.Get(1)
			if e != nil {
				t.Fatal(e)
			}
			bytes, e := os.ReadFile(source)
			if e != nil {
				t.Fatal(e)
			}
			stage := filepath.Join(output, ".staging/held/audio.m4a")
			if e = os.MkdirAll(filepath.Dir(stage), 0700); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(stage, bytes, 0600); e != nil {
				t.Fatal(e)
			}
			j.State = "held"
			if policy {
				j.Approved.Tags["USLT:<raw>"] = []string{"", "Saved <script>lyric</script>", "", "last"}
				j.Approved.Designated = map[string]string{"USLT:<raw>": "identifier"}
				j.Approved.Verified = map[string]flow.Verification{
					"USLT:<raw>":          {Values: []string{"old value"}, Evidence: "Old <script>evidence</script>", Check: "Old <check>"},
					"SYLT:absent":         {Values: []string{"Decision-only <value>"}, Evidence: "Absent tag evidence"},
					"MUSICBRAINZ_TRACKID": {Values: j.Approved.Tags["MUSICBRAINZ_TRACKID"], Evidence: "Synthetic identifier evidence"},
				}
			}
			j.Pending = &flow.Journal{Directory: ".staging/held", New: []flow.NewFile{{Path: "library/track <sample>.m4a", Stage: ".staging/held/audio.m4a", Hash: j.SourceHash}}}
			// Seed an interrupted older journal, which normal preparation now omits.
			s.Close()
			db, e := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
			if e != nil {
				t.Fatal(e)
			}
			body, e := json.Marshal(j)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); e != nil {
				t.Fatal(e)
			}
			if e = db.Close(); e != nil {
				t.Fatal(e)
			}
			s, e = flow.Open(data, input, output)
			if e != nil {
				t.Fatal(e)
			}
			handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if e != nil {
				t.Fatal(e)
			}
			var cookies []*http.Cookie
			request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				for _, cookie := range cookies {
					r.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				return w
			}
			token := func(w *httptest.ResponseRecorder) string {
				t.Helper()
				m := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
				if len(m) != 2 {
					t.Fatal("missing request token", w.Body.String())
				}
				return m[1]
			}
			if w := request("POST", "/lyrics/policy", nil); w.Code != 401 {
				t.Fatal("unprotected policy action", w.Code)
			}
			if w := request("GET", "/lyrics/policy?id=1", nil); w.Code != 303 {
				t.Fatal("unprotected policy preview", w.Code)
			}
			w := request("GET", "/login", nil)
			cookies = w.Result().Cookies()
			w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
			if w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			cookies = w.Result().Cookies()
			if policy {
				w = request("GET", "/lyrics/policy?id=1", nil)
				if w.Code != 200 || !strings.Contains(w.Body.String(), "active publication journal blocks") || strings.Contains(w.Body.String(), `id="lyric-policy-confirm"`) {
					t.Fatal("pending policy form was actionable", w.Code)
				}
			}
			w = request("GET", "/journal/archive?id=1", nil)
			if w.Code != 200 || !strings.Contains(w.Body.String(), "track &lt;sample&gt;.m4a") || !strings.Contains(w.Body.String(), "not historical proof") || !strings.Contains(w.Body.String(), "Archive journal and keep Held") || (!policy && !strings.Contains(w.Body.String(), "MUSICBRAINZ_TRACKID")) || (policy && !strings.Contains(w.Body.String(), "saved approval has a lyric policy conflict")) {
				t.Fatal("preview", w.Code, w.Body.String())
			}
			form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}}
			unchanged := func() {
				t.Helper()
				got, e := s.Get(j.ID)
				if e != nil || !reflect.DeepEqual(got, j) {
					t.Fatal("refusal changed job", e)
				}
				gotBytes, e := os.ReadFile(stage)
				if e != nil || string(gotBytes) != string(bytes) {
					t.Fatal("refusal changed stage", e)
				}
			}
			if w = request("POST", "/journal/archive", form); w.Code != 400 || !strings.Contains(w.Body.String(), "Confirm the archive effect") {
				t.Fatal("missing consent accepted", w.Code)
			}
			unchanged()
			form.Set("accept", "yes")
			forged := httptest.NewRequest("POST", "/journal/archive", strings.NewReader(form.Encode()))
			forged.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			forged.Header.Set("Origin", "https://untrusted.invalid")
			for _, cookie := range cookies {
				forged.AddCookie(cookie)
			}
			w = httptest.NewRecorder()
			handler.ServeHTTP(w, forged)
			if w.Code != 403 {
				t.Fatal("cross-origin archive accepted", w.Code)
			}
			unchanged()
			form.Set("revision", strconv.Itoa(j.Revision-1))
			if w = request("POST", "/journal/archive", form); w.Code != 400 {
				t.Fatal("stale request accepted", w.Code)
			}
			unchanged()
			form.Set("revision", strconv.Itoa(j.Revision))
			if e = os.WriteFile(source, []byte("changed source"), 0600); e != nil {
				t.Fatal(e)
			}
			if w = request("POST", "/journal/archive", form); w.Code != 400 || strings.Contains(w.Body.String(), `id="archive-button"`) || !strings.Contains(w.Body.String(), "Approved source changed") {
				t.Fatal("changed-source refusal", w.Code, w.Body.String())
			}
			unchanged()
			if e = os.WriteFile(source, bytes, 0600); e != nil {
				t.Fatal(e)
			}
			if w = request("POST", "/journal/archive", form); w.Code != 303 {
				t.Fatal("archive", w.Code, w.Body.String())
			}
			got, e := s.Get(j.ID)
			if e != nil || got.State != "held" || got.Pending != nil || !reflect.DeepEqual(got.Approved, j.Approved) {
				t.Fatal("archive effect", e)
			}
			if w = request("POST", "/journal/archive", form); w.Code != 400 {
				t.Fatal("repeat accepted", w.Code)
			}
			if w = request("GET", "/journal/archive?id=1", nil); w.Code != 200 || strings.Contains(w.Body.String(), `id="archive-button"`) {
				t.Fatal("confirmation offered without journal", w.Code)
			}
			gotBytes, e := os.ReadFile(stage)
			if e != nil || string(gotBytes) != string(bytes) {
				t.Fatal("archive changed stage", e)
			}
			if policy {
				testLyricPolicyForm(t, s, handler, cookies, request, got, source, stage, bytes)
			}
		})
	}
}

func testLyricPolicyForm(t *testing.T, s *flow.Store, handler http.Handler, cookies []*http.Cookie, request func(string, string, url.Values) *httptest.ResponseRecorder, j flow.Job, source, stage string, bytes []byte) {
	t.Helper()
	policyPath := "/lyrics/policy?id=" + strconv.FormatInt(j.ID, 10)
	w := request("GET", policyPath, nil)
	page := w.Body.String()
	for _, text := range []string{"USLT:&lt;raw&gt;", "Saved &lt;script&gt;lyric&lt;/script&gt;", "Old &lt;script&gt;evidence&lt;/script&gt;", "Old &lt;check&gt;", "Empty value", "last", "Stale: values differ", "Decision only: no saved tag", "Decision-only &lt;value&gt;", "Saved canonical lyrics", "Saved sidecar", "previously omitted may appear", `for="lyric-policy-accept"`, `name="preview"`} {
		if w.Code != 200 || !strings.Contains(page, text) {
			t.Fatalf("policy preview lacks %q: %d", text, w.Code)
		}
	}
	if strings.Contains(page, "<script>") || regexp.MustCompile(`id="lyric-policy-accept"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("unsafe evidence or preselected consent")
	}
	value := func(name string) string {
		t.Helper()
		match := regexp.MustCompile(`name="` + name + `" value="([a-f0-9]+)"`).FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatal("missing hidden field", name)
		}
		return match[1]
	}
	form := url.Values{"csrf": {value("csrf")}, "id": {strconv.FormatInt(j.ID, 10)}, "revision": {strconv.Itoa(j.Revision)}, "preview": {value("preview")}, "accept": {"yes"}}
	if j.SourceChanged() {
		for _, text := range []string{"Earlier saved approval only", "Current scanned source hash", "current source remains unapproved", "completed-import consent", j.SourceHash} {
			if !strings.Contains(page, text) {
				t.Fatal("source review scope missing", text)
			}
		}
	}
	if j.Replaces != 0 {
		if !strings.Contains(page, "closes any remaining source-link cancellation window") || !strings.Contains(page, fmt.Sprintf(`/link/cancel?id=%d`, j.ID)) || !strings.Contains(page, "does not mean cancellation is available") || strings.Index(page, `id="lyric-policy-link"`) > strings.Index(page, `id="lyric-policy-accept"`) {
			t.Fatal("link consequence missing before consent")
		}
		if _, _, blocked, e := s.LinkCancellation(j.ID); blocked != nil || e != nil {
			t.Fatal("web preview closed cancellation", blocked, e)
		}
	}
	unchanged := func() {
		t.Helper()
		got, e := s.Get(j.ID)
		if e != nil || !reflect.DeepEqual(got, j) {
			t.Fatal("rejected policy form changed job", e)
		}
		b, e := os.ReadFile(stage)
		if e != nil || string(b) != string(bytes) {
			t.Fatal("policy action changed archive", e)
		}
	}
	for _, trial := range []struct {
		key    string
		values []string
		code   int
	}{
		{"accept", nil, 400}, {"accept", []string{"yes", "yes"}, 400}, {"revision", []string{strconv.Itoa(j.Revision - 1)}, 400},
		{"preview", nil, 400}, {"preview", []string{"wrong"}, 400}, {"preview", []string{value("preview"), value("preview")}, 400},
		{"id", []string{"1", "1"}, 400}, {"csrf", []string{"wrong"}, 403},
	} {
		bad, _ := url.ParseQuery(form.Encode())
		bad[trial.key] = trial.values
		w = request("POST", "/lyrics/policy", bad)
		if w.Code != trial.code {
			t.Fatal("policy form boundary", trial.key, w.Code)
		}
		if trial.key == "accept" && (!strings.Contains(w.Body.String(), `href="#lyric-policy-accept"`) || !strings.Contains(w.Body.String(), "Old &lt;script&gt;evidence&lt;/script&gt;")) {
			t.Fatal("rejected form lost escaped evidence or consent error control")
		}
		unchanged()
	}
	forged := httptest.NewRequest("POST", "/lyrics/policy", strings.NewReader(form.Encode()))
	forged.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	forged.Header.Set("Origin", "https://untrusted.invalid")
	for _, c := range cookies {
		forged.AddCookie(c)
	}
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, forged)
	if w.Code != 403 {
		t.Fatal("cross-origin policy accepted", w.Code)
	}
	unchanged()
	if e := os.WriteFile(source, []byte("source changed after preview"), 0600); e != nil {
		t.Fatal(e)
	}
	w = request("POST", "/lyrics/policy", form)
	if w.Code != 400 || strings.Contains(w.Body.String(), `id="lyric-policy-confirm"`) || !strings.Contains(w.Body.String(), "source changed") {
		t.Fatal("source refusal remained actionable", w.Code)
	}
	unchanged()
	if e := os.WriteFile(source, bytes, 0600); e != nil {
		t.Fatal(e)
	}
	if w = request("POST", "/lyrics/policy", form); w.Code != 303 {
		t.Fatal("policy confirmation", w.Code, w.Body.String())
	}
	got, e := s.Get(j.ID)
	if e != nil || got.State != j.State || got.Pending != nil || !got.Approved.LyricContentProtected || !reflect.DeepEqual(got.Approved.Tags, j.Approved.Tags) || got.Approved.Verified["USLT:<raw>"].Evidence != "" || got.Approved.Verified["MUSICBRAINZ_TRACKID"].Evidence == "" || got.ApprovedSourceHash != j.ApprovedSourceHash || got.NewIdentity != j.NewIdentity || !reflect.DeepEqual(got.Proposed, j.Proposed) || !reflect.DeepEqual(got.Draft, j.Draft) || !reflect.DeepEqual(got.LinkPrior, j.LinkPrior) {
		t.Fatal("policy confirmation effect", e)
	}
	if w = request("POST", "/lyrics/policy", form); w.Code != 400 {
		t.Fatal("repeat policy confirmation accepted", w.Code)
	}
	if w = request("GET", policyPath, nil); strings.Contains(w.Body.String(), `id="lyric-policy-confirm"`) {
		t.Fatal("policy action offered without a conflict")
	}
	if j.Replaces != 0 {
		if _, _, blocked, e := s.LinkCancellation(j.ID); blocked == nil || e != nil {
			t.Fatal("web confirmation left cancellation open", e)
		}
	}
	for _, path := range []string{source, stage} {
		b, e := os.ReadFile(path)
		if e != nil || string(b) != string(bytes) {
			t.Fatal("policy confirmation changed files", path, e)
		}
	}
}
