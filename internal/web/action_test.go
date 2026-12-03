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

func TestJobActionFormsRequireDisplayedRevision(t *testing.T) {
	for _, action := range []string{"skip", "cancel", "retry", "rebuild", "review"} {
		t.Run(action, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input")
			if e := os.Mkdir(input, 0700); e != nil {
				t.Fatal(e)
			}
			src := filepath.Join(input, "Song.flac")
			if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2",
				"-metadata", "title=Song", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist",
				"-metadata", "disc=1", "-metadata", "track=1", src).CombinedOutput(); e != nil {
				t.Fatal(string(b), e)
			}
			s, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			scan := func() {
				t.Helper()
				if _, e := s.Scan(t.Context()); e != nil {
					t.Fatal(e)
				}
			}
			get := func() flow.Job {
				t.Helper()
				j, e := s.Get(1)
				if e != nil {
					t.Fatal(e)
				}
				return j
			}
			approve := func() {
				t.Helper()
				j := get()
				if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release", j.Approved != nil, false, false, true, j.Profile); e != nil {
					t.Fatal(e)
				}
			}
			process := func() {
				t.Helper()
				if ran, e := s.ProcessOne(t.Context()); !ran || e != nil || get().State != "published" {
					t.Fatal("publication failed", e, get().Message)
				}
			}
			scan()
			j := get()
			if action == "review" {
				if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
					t.Fatal(e)
				}
			} else if action != "skip" {
				approve()
				if action != "cancel" {
					process()
				}
			}
			var output string
			var original []byte
			if action == "retry" {
				output = filepath.Join(s.OutputPath, get().Owned[0].Path)
				original, e = os.ReadFile(output)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(output, []byte("external edit"), 0600); e != nil {
					t.Fatal(e)
				}
				scan()
			}
			handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if e != nil {
				t.Fatal(e)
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
				cookies = append(cookies, w.Result().Cookies()...)
				return w
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			page := request("GET", "/login", nil).Body.String()
			if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}); w.Code != 303 {
				t.Fatal("sign-in failed")
			}
			page = request("GET", "/jobs", nil).Body.String()
			form := url.Values{}
			for _, block := range regexp.MustCompile(`(?s)<form method="post" action="/action">.*?</form>`).FindAllString(page, -1) {
				if strings.Contains(block, `name="action" value="`+action+`"`) {
					for _, input := range regexp.MustCompile(`name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(block, -1) {
						form.Set(input[1], input[2])
					}
				}
			}
			j = get()
			if form.Get("revision") != strconv.Itoa(j.Revision) {
				t.Fatal("action form does not submit the displayed revision")
			}
			// Keep the same actionable state, but change the source or decision.
			switch action {
			case "skip":
				if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"New source"}}, 0); e != nil {
					t.Fatal(e)
				}
				scan()
			case "review", "cancel":
				if action == "cancel" {
					if e := s.Action(j.ID, j.Revision, "cancel"); e != nil {
						t.Fatal(e)
					}
					j = get()
				}
				if e := s.Action(j.ID, j.Revision, "review"); e != nil {
					t.Fatal(e)
				}
				j = get()
				if action == "review" {
					if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
						t.Fatal(e)
					}
				} else {
					approve()
				}
			case "rebuild":
				if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
					t.Fatal(e)
				}
				process()
			case "retry":
				// A missing output creates a new hold; an unchanged hold is inert.
				if e := os.Remove(output); e != nil {
					t.Fatal(e)
				}
				scan()
			}
			before := get()
			history, e := s.History(before.ID)
			if e != nil {
				t.Fatal(e)
			}
			for _, revision := range []string{form.Get("revision"), "", "0", "-1", "invalid", "99999999999999999999999999999"} {
				form.Set("revision", revision)
				if revision == "" {
					form.Del("revision")
				}
				if w := request("POST", "/action", form); w.Code != 400 {
					t.Fatalf("revision %q: status %d", revision, w.Code)
				}
				after, e := s.History(before.ID)
				if e != nil || !reflect.DeepEqual(before, get()) || !reflect.DeepEqual(history, after) {
					t.Fatal("rejected form changed the job or history", e)
				}
			}
			if action == "retry" {
				if e = os.WriteFile(output, original, 0600); e != nil {
					t.Fatal(e)
				}
			}
			form.Set("revision", strconv.Itoa(before.Revision))
			if w := request("POST", "/action", form); w.Code != 303 {
				t.Fatalf("current form refused: %d %s", w.Code, w.Body.String())
			} else {
				location, err := w.Result().Location()
				if err != nil || location.Path != "/jobs" || location.Query().Get("around") != form.Get("id") || location.Fragment != "job-"+form.Get("id") {
					t.Fatalf("unexpected action redirect: %v (%v)", location, err)
				}
				if action == "cancel" && !strings.Contains(location.Query().Get("notice"), "Skipped") {
					t.Fatal("cancel receipt omitted the new state")
				}
			}
		})
	}
}
