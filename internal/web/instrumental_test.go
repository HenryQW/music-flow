package web

import (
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

func TestInstrumentalOrdinaryForms(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprintf("different=%t", different), func(t *testing.T) {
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
			if e = taglib.WriteTags(filepath.Join(input, "Song.flac"), map[string][]string{"COMMENT": {"Unverified <reference>"}}, 0); e != nil {
				t.Fatal(e)
			}
			if _, e = s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j, e := s.Get(1)
			if e != nil {
				t.Fatal(e)
			}
			if different {
				if e = s.Approve(j.ID, j.Revision, j.Proposed, "Earlier identity", false, false, false, true, j.Profile); e != nil {
					t.Fatal(e)
				}
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal("earlier publication", err)
				}
				j, _ = s.Get(1)
				if e = s.SetInstrumental(j.ID, j.Revision, true, "Earlier <instrumental> evidence", true); e != nil {
					t.Fatal(e)
				}
				if e = taglib.WriteTags(filepath.Join(input, j.Source), map[string][]string{"TITLE": {"Different <recording>"}}, 0); e != nil {
					t.Fatal(e)
				}
				if _, e = s.Scan(t.Context()); e != nil {
					t.Fatal(e)
				}
				j, _ = s.Get(1)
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
			if w := request("POST", "/review/instrumental", nil, ""); w.Code != 401 {
				t.Fatal("unprotected instrumental draft action", w.Code)
			}
			w := request("GET", "/login", nil, "")
			cookies = w.Result().Cookies()
			w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}}, "")
			if w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			cookies = w.Result().Cookies()
			w = request("GET", "/review?id=1", nil, "")
			if different {
				if strings.Contains(w.Body.String(), `formaction="/review/instrumental"`) {
					t.Fatal("unreviewed changed source offers an instrumental draft")
				}
				if e = s.DecideIdentity(j.ID, j.Revision, true, nil, "Reviewed different <identity>"); e != nil {
					t.Fatal(e)
				}
				j, _ = s.Get(1)
				w = request("GET", "/review?id=1", nil, "")
				if !strings.Contains(w.Body.String(), "Earlier &lt;instrumental&gt; evidence") || !strings.Contains(w.Body.String(), "not new-source evidence") || !strings.Contains(w.Body.String(), j.ApprovedSourceHash) {
					t.Fatal("earlier approved evidence not distinct from new identity")
				}
			}
			priorApproval, priorInstrumental := j.Approved, j.Instrumental
			page := w.Body.String()
			if !strings.Contains(page, `formaction="/review/instrumental"`) || !strings.Contains(page, `for="instrumental-draft-note"`) || !strings.Contains(page, `for="instrumental-draft-accept"`) || regexp.MustCompile(`id="instrumental-draft-accept"[^>]*\b(checked|required)\b`).MatchString(page) {
				t.Fatal("draft controls missing, required or preselected")
			}
			// The action must be in the ordinary approval form, not a nested form.
			approvalForm := regexp.MustCompile(`(?s)<form method="post" action="/approve".*?</form>`).FindString(page)
			if strings.Count(approvalForm, "<form") != 1 || !strings.Contains(approvalForm, `formaction="/review/instrumental"`) {
				t.Fatal("draft action is not in the ordinary review form")
			}
			draft := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "instrumental_source": {j.SourceHash}, "instrumental_action": {"save"}, "instrumental_accept": {"yes"}, "instrumental_note": {"Checked <script>draft private evidence</script>"}, "note": {"Separate <identity> evidence"}, "profile": {"1"}, "designation:COMMENT": {"uncertain"}, "identifier_note": {"Unsaved <identifier> evidence"}}
			for _, k := range flow.Core {
				draft.Set(k, j.Shown(k))
			}
			draft.Set("TITLE", "Edited <title>")
			for _, trial := range []struct {
				key     string
				values  []string
				control string
			}{
				{"instrumental_accept", nil, "instrumental-draft-accept"},
				{"instrumental_accept", []string{"yes", "yes"}, "instrumental-draft-accept"},
				{"instrumental_note", nil, "instrumental-draft-note"},
				{"instrumental_note", []string{"one", "two"}, "instrumental-draft-note"},
				{"instrumental_note", []string{strings.Repeat("界", 667)}, "instrumental-draft-note"},
				{"instrumental_source", nil, ""}, {"instrumental_source", []string{"wrong"}, ""},
				{"revision", nil, ""}, {"revision", []string{"1", "1"}, ""},
				{"id", []string{"1", "2"}, ""}, {"instrumental_action", nil, ""},
				{"instrumental_action", []string{"save", "discard"}, ""},
				{"TITLE", nil, ""}, {"ARTIST", []string{"a", "b"}, ""},
				{"TITLE", []string{"Invalid\x00title"}, ""}, {"note", nil, ""},
			} {
				f, _ := url.ParseQuery(draft.Encode())
				f[trial.key] = trial.values
				w = request("POST", "/review/instrumental", f, "")
				if w.Code != 400 {
					t.Fatal("invalid draft form accepted", trial.key, w.Code)
				}
				if trial.control != "" && (!strings.Contains(w.Body.String(), `href="#`+trial.control+`"`) || !strings.Contains(w.Body.String(), `aria-invalid="true"`)) {
					t.Fatal("draft error not linked to its field", trial.key)
				}
				if trial.key == "instrumental_accept" && (!strings.Contains(w.Body.String(), `value="uncertain" selected`) || !strings.Contains(w.Body.String(), "Unsaved &lt;identifier&gt; evidence") || !strings.Contains(w.Body.String(), "&lt;script&gt;draft private evidence&lt;/script&gt;") || !strings.Contains(w.Body.String(), "Separate &lt;identity&gt; evidence") || !strings.Contains(w.Body.String(), "Edited &lt;title&gt;") || strings.Contains(w.Body.String(), "<script>draft")) {
					t.Fatal("rejected edits or separate evidence lost or unescaped")
				}
				if trial.key == "instrumental_source" && (!strings.Contains(w.Body.String(), "Submitted instrumental evidence — not saved") || !strings.Contains(w.Body.String(), "Submitted tag choices — not restored") || strings.Contains(w.Body.String(), `value="uncertain" selected`)) {
					t.Fatal("stale source moved unsaved inputs to the current review")
				}
				if got, err := s.Get(j.ID); err != nil || !reflect.DeepEqual(got, j) {
					t.Fatal("rejected draft changed track", err)
				}
			}
			for _, origin := range []string{"", "https://untrusted.invalid"} {
				f, _ := url.ParseQuery(draft.Encode())
				if origin == "" {
					f.Set("csrf", "forged")
				}
				if w = request("POST", "/review/instrumental", f, origin); w.Code != 403 {
					t.Fatal("unprotected draft form", w.Code)
				}
			}
			original, err := os.ReadFile(filepath.Join(input, j.Source))
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(input, j.Source), []byte("Unscanned synthetic source change"), 0600); err != nil {
				t.Fatal(err)
			}
			w = request("POST", "/review/instrumental", draft, "")
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted tag choices — not restored") || strings.Contains(w.Body.String(), `value="uncertain" selected`) {
				t.Fatal("changed source accepted or moved inputs to a newer review")
			}
			if got, err := s.Get(j.ID); err != nil || !reflect.DeepEqual(got, j) {
				t.Fatal("failed source check changed the review", err)
			}
			if err = os.WriteFile(filepath.Join(input, j.Source), original, 0600); err != nil {
				t.Fatal(err)
			}
			staleDraft := func() {
				t.Helper()
				f, _ := url.ParseQuery(draft.Encode())
				f.Set("instrumental_accept", "yes")
				f.Set("instrumental_note", "Unsaved <script>stale evidence</script>")
				history, err := s.History(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				w := request("POST", "/review/instrumental", f, "")
				page := w.Body.String()
				if w.Code != 400 || !strings.Contains(page, "Submitted instrumental evidence — not saved") || !strings.Contains(page, "Unsaved &lt;script&gt;stale evidence&lt;/script&gt;") || strings.Contains(page, "<script>stale") || strings.Contains(page, `formaction="/review/instrumental"`) {
					t.Fatal("stale draft lost escaped unsaved evidence or rendered draft controls", w.Code)
				}
				got, err := s.Get(j.ID)
				after, historyErr := s.History(j.ID)
				if err != nil || historyErr != nil || !reflect.DeepEqual(got, j) || !reflect.DeepEqual(history, after) {
					t.Fatal("stale ordinary form changed job or History", err, historyErr)
				}
			}
			// Another tab skips the track after this ordinary review form was loaded.
			if e = s.Action(j.ID, j.Revision, "skip"); e != nil {
				t.Fatal(e)
			}
			j, _ = s.Get(1)
			staleDraft()
			if e = s.Action(j.ID, j.Revision, "review"); e != nil {
				t.Fatal(e)
			}
			j, _ = s.Get(1)
			draft.Set("revision", strconv.Itoa(j.Revision))
			if w = request("POST", "/review/instrumental", draft, ""); w.Code != 200 || strings.Contains(w.Header().Get("Location"), "private") {
				t.Fatal("draft failed or exposed evidence in redirect", w.Code, w.Body.String())
			}
			for _, want := range []string{`value="uncertain" selected`, `value="1" selected`, "Unsaved &lt;identifier&gt; evidence"} {
				if !strings.Contains(w.Body.String(), want) {
					t.Fatal("draft action lost unsaved form input", want)
				}
			}
			j, _ = s.Get(1)
			if j.DraftInstrumental == nil || !reflect.DeepEqual(j.Instrumental, priorInstrumental) || !reflect.DeepEqual(j.Approved, priorApproval) || j.State != "review" || j.Profile != 0 || j.Shown("TITLE") != draft.Get("TITLE") || j.DraftNote != draft.Get("note") {
				t.Fatal("draft changed approval/profile or lost edits")
			}
			for _, path := range []string{"/jobs", "/history?id=1"} {
				if strings.Contains(request("GET", path, nil, "").Body.String(), "draft private evidence") {
					t.Fatal("draft evidence exposed", path)
				}
			}
			page = request("GET", "/review?id=1", nil, "").Body.String()
			if !strings.Contains(page, "Unapproved instrumental draft") || !strings.Contains(page, "&lt;script&gt;draft private evidence&lt;/script&gt;") || regexp.MustCompile(`id="instrumental-draft-accept"[^>]*\bchecked\b`).MatchString(page) {
				t.Fatal("saved draft not distinct or consent preselected")
			}
			draft.Set("revision", strconv.Itoa(j.Revision))
			draft.Set("instrumental_note", "Rejected <script>replacement</script>")
			if w = request("POST", "/review/instrumental", draft, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Rejected &lt;script&gt;replacement&lt;/script&gt;") {
				t.Fatal("repeat save accepted or rejected evidence lost")
			}
			draft.Set("instrumental_action", "discard")
			draft.Set("TITLE", "Discard keeps <edit>")
			draft.Del("instrumental_accept")
			if w = request("POST", "/review/instrumental", draft, ""); w.Code != 400 || !strings.Contains(w.Body.String(), `href="#instrumental-draft-accept"`) {
				t.Fatal("discard did not require separate consent")
			}
			draft.Set("instrumental_accept", "yes")
			draft.Del("profile")
			if w = request("POST", "/review/instrumental", draft, ""); w.Code != 200 {
				t.Fatal("discard failed", w.Code)
			}
			profileSelect := regexp.MustCompile(`(?s)<select[^>]*name="profile".*?</select>`).FindString(w.Body.String())
			if profileSelect == "" || strings.Contains(profileSelect, "selected") {
				t.Fatal("draft action supplied an unsubmitted profile")
			}
			draft.Set("profile", "1")
			j, _ = s.Get(1)
			if j.DraftInstrumental != nil || j.Shown("TITLE") != draft.Get("TITLE") || j.State != "review" {
				t.Fatal("discard lost edits or changed state")
			}
			draft.Set("revision", strconv.Itoa(j.Revision))
			draft.Set("instrumental_action", "save")
			if w = request("POST", "/review/instrumental", draft, ""); w.Code != 200 {
				t.Fatal("replacement after explicit discard failed", w.Code)
			}
			j, _ = s.Get(1)
			decision := j.DraftInstrumental
			draft.Set("revision", strconv.Itoa(j.Revision))
			draft.Del("instrumental_accept") // Draft consent does not replace final approval.
			if w = request("POST", "/approve", draft, ""); w.Code != 400 {
				t.Fatal("draft bypassed explicit approval")
			}
			draft.Set("accept", "yes")
			draft.Set("complete", "yes")
			if w = request("POST", "/approve", draft, ""); w.Code != 303 {
				t.Fatal("draft promotion failed", w.Code, w.Body.String())
			}
			j, _ = s.Get(1)
			if j.DraftInstrumental != nil || !reflect.DeepEqual(j.Instrumental, decision) || j.Profile != 1 || j.Approved.Designated["COMMENT"] != "uncertain" {
				t.Fatal("approval did not promote exact draft or save chosen profile")
			}
			staleDraft() // The other tab now has an approved track, not draft controls.
			if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
				t.Fatal("publication", err)
			}
			j, _ = s.Get(1)
			if j.State != "published" {
				t.Fatal("publication", j.Message)
			}
			// Continue the existing published-status checks from Unknown.
			if e = s.SetInstrumental(j.ID, j.Revision, false, "", true); e != nil {
				t.Fatal(e)
			}
			j, _ = s.Get(1)
			w = request("GET", "/instrumental?id=1", nil, "")
			page = w.Body.String()
			if w.Code != 200 || !strings.Contains(page, "Unknown — not verified instrumental") || !strings.Contains(page, `method="post" action="/instrumental"`) || !strings.Contains(page, `for="instrumental-note"`) || !strings.Contains(page, `for="instrumental-accept"`) || regexp.MustCompile(`id="instrumental-accept"[^>]*\bchecked\b`).MatchString(page) {
				t.Fatal("ordinary evidence and consent form missing or preselected")
			}
			form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"verify"}, "note": {"Checked <script>private evidence</script>"}}
			for _, reason := range []string{"consent", "evidence", "stale", "forged", "origin"} {
				t.Run(reason, func(t *testing.T) {
					f := url.Values{}
					for k, v := range form {
						f[k] = append([]string(nil), v...)
					}
					f.Set("accept", "yes")
					origin, want, control := "", 400, ""
					switch reason {
					case "consent":
						f.Del("accept")
						control = "instrumental-accept"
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
					if reason == "consent" && (!strings.Contains(w.Body.String(), "&lt;script&gt;private evidence&lt;/script&gt;") || strings.Contains(w.Body.String(), "<script>private")) {
						t.Fatal("rejected evidence lost or unescaped")
					}
					if got, e := s.Get(j.ID); e != nil || !reflect.DeepEqual(got, j) {
						t.Fatal("rejected form changed track", e)
					}
				})
			}
			form.Set("accept", "yes")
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
			form.Del("accept")
			if w = request("POST", "/instrumental", form, ""); w.Code != 400 {
				t.Fatal("withdrawal without consent", w.Code)
			}
			form.Set("accept", "yes")
			if w = request("POST", "/instrumental", form, ""); w.Code != 303 {
				t.Fatal("withdrawal", w.Code)
			}
			if j, _ = s.Get(1); j.Instrumental != nil || j.State != "published" {
				t.Fatal("withdrawal changed work or kept decision")
			}
		})
	}
}
