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
	"sync/atomic"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestRecordingSearchProtectedOrdinaryForm(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprint("different=", different), func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input")
			if err := os.Mkdir(input, 0700); err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(input, "Synthetic.flac")
			if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", src).CombinedOutput(); err != nil {
				t.Fatal(string(b), err)
			}
			tags := map[string][]string{"TITLE": {"Imported"}, "ARTIST": {"甲"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"}, "COMMENT": {"<unverified>"}, "MUSICBRAINZ_TRACKID": {mbRecording}}
			if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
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
			if different {
				if err = s.Approve(j.ID, j.Revision, j.Proposed, "Old manual identity", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal(err)
				}
				tags["TITLE"] = []string{"New source"}
				if err = taglib.WriteTags(src, tags, taglib.Clear); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
				if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Different identity"); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
			}
			var calls atomic.Int32
			var mode atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				want := `recording:"新曲\" OR artist\:\*" AND artist:"甲 \+ Björk"`
				if r.URL.Path != "/ws/2/recording/" || r.URL.Query().Get("query") != want || r.URL.Query().Get("fmt") != "json" || r.URL.Query().Get("limit") != "25" {
					t.Error("unsafe or incorrect query", r.URL)
				}
				switch mode.Load() {
				case 1:
					w.Write([]byte(`{"count":0,"offset":0,"recordings":[]}`))
				case 2:
					w.WriteHeader(403)
				default:
					w.Write([]byte(`{"count":2,"offset":0,"recordings":[{"id":"` + mbRecording + `","title":"Provider <script>recording</script>","length":100,"disambiguation":"<studio>","artist-credit":[{"name":"Credit <artist>"}],"releases":[{"id":"ignored","title":"NOT AN EDITION"}],"url":"http://untrusted.invalid/DO-NOT-FETCH"},{"id":"88888888-8888-4888-8888-888888888888","title":"No credited name","length":0,"artist-credit":[{"artist":{"name":"DO NOT GUESS ARTIST"}}]}]}`))
				}
			}))
			defer provider.Close()
			s.MusicBrainz.Base = provider.URL
			handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
			if err != nil {
				t.Fatal(err)
			}
			var cookies []*http.Cookie
			request := func(method, path string, values url.Values, origin string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
				r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if origin != "" {
					r.Header.Set("Origin", origin)
				}
				for _, c := range cookies {
					r.AddCookie(c)
				}
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				cookies = append(cookies, w.Result().Cookies()...)
				return w
			}
			if w := request("POST", "/review/recordings", nil, ""); w.Code != 401 {
				t.Fatal("unauthenticated search", w.Code)
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			page := request("GET", "/login", nil, "").Body.String()
			if w := request("POST", "/login", url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			page = request("GET", "/review?id=1", nil, "").Body.String()
			ordinary := regexp.MustCompile(`(?s)<form method="post" action="/approve".*?</form>`).FindString(page)
			if strings.Count(ordinary, "<form") != 1 || !strings.Contains(ordinary, `formaction="/review/recordings" formnovalidate`) || !strings.Contains(ordinary, `aria-describedby="recording-search-help recording-search-limits"`) {
				t.Fatal("search not accessible within ordinary form")
			}
			if calls.Load() != 0 {
				t.Fatal("opening Review sent a request")
			}
			form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "recording_search": {j.SourceHash}, "note": {"Unsaved <identity>"}, "profile": {"1"}, "identifier_note": {"Unsaved <identifier>"}, "designation:COMMENT": {"uncertain"}, "instrumental_note": {"Unsaved <instrumental>"}, "relationship_note": {"Unsaved <relationship>"}, "classification_result": {"Uncertain"}, "classification_reference": {"Unsaved <reference>"}, "classification_note": {"Unsaved <reason>"}, "accept": {"yes"}, "complete": {"yes"}, "initial_accept": {"yes"}}
			for _, key := range flow.Core {
				form.Set(key, j.Shown(key))
			}
			for _, tag := range j.IdentifierTags() {
				form.Set("identifier:"+tag.Key, "omit")
			}
			form.Set("TITLE", `新曲" OR artist:*`)
			form.Set("ARTIST", "甲 + Björk")
			clone := func() url.Values { v, _ := url.ParseQuery(form.Encode()); return v }
			before := j
			sourceBefore, _ := os.ReadFile(src)
			for _, trial := range []struct {
				key    string
				values []string
			}{
				{"recording_search", []string{"wrong"}}, {"recording_search", []string{j.SourceHash, j.SourceHash}},
				{"revision", []string{"0"}}, {"revision", []string{"1", "2"}}, {"TITLE", []string{"first", "Repeated <title>"}},
				{"recording_search", []string{"select"}},
				{"identifier_note", []string{"first", "Repeated <evidence>"}}, {"profile", []string{"1", "2"}},
				{"TITLE", []string{strings.Repeat("界", 101)}}, {"note", nil},
			} {
				v := clone()
				v[trial.key] = trial.values
				w := request("POST", "/review/recordings", v, "")
				if w.Code != 400 {
					t.Fatal("bad field accepted", trial.key, w.Code)
				}
				if trial.key == "TITLE" && len(trial.values) == 1 && (!strings.Contains(w.Body.String(), `href="#field-TITLE"`) || !strings.Contains(w.Body.String(), `href="#field-ARTIST"`)) {
					t.Fatal("search input error has no field links")
				}
				if strings.Contains(w.Body.String(), "Repeated <") {
					t.Fatal("unescaped repeated inputs")
				}
				if len(trial.values) > 1 && !strings.Contains(w.Body.String(), "Submitted tag choices") {
					t.Fatal("repeated inputs not retained read-only", trial.key)
				}
				got, _ := s.Get(1)
				if !reflect.DeepEqual(got, before) || calls.Load() != 0 {
					t.Fatal("rejected request changed review or sent request", trial.key)
				}
			}
			for _, query := range []string{"?id=1", "?bad=%zz", "?;"} {
				if w := request("POST", "/review/recordings"+query, clone(), ""); w.Code != 400 || calls.Load() != 0 {
					t.Fatal("mixed or malformed query/body accepted", query, w.Code)
				}
			}
			for _, origin := range []string{"", "https://untrusted.invalid"} {
				v := clone()
				if origin == "" {
					v.Set("csrf", "forged")
				}
				if w := request("POST", "/review/recordings", v, origin); w.Code != 403 {
					t.Fatal("request protection", w.Code)
				}
			}
			v := clone()
			v.Set("TITLE", strings.Repeat("x", 300000))
			if w := request("POST", "/review/recordings", v, ""); w.Code != 400 || calls.Load() != 0 {
				t.Fatal("oversized request accepted", w.Code)
			}
			if err = os.WriteFile(src, []byte("unscanned synthetic change"), 0600); err != nil {
				t.Fatal(err)
			}
			if w := request("POST", "/review/recordings", clone(), ""); w.Code != 400 || calls.Load() != 0 || !strings.Contains(w.Body.String(), "Submitted tag choices") {
				t.Fatal("unscanned source searched", w.Code)
			}
			if err = os.WriteFile(src, sourceBefore, 0600); err != nil {
				t.Fatal(err)
			}
			for _, status := range []int32{0, 1, 2} {
				mode.Store(status)
				w := request("POST", "/review/recordings", clone(), "")
				body := w.Body.String()
				if w.Code != 200 {
					t.Fatal("ordinary search", w.Code, body)
				}
				if !strings.Contains(body, "Provider &lt;script&gt;recording&lt;/script&gt;") || !strings.Contains(body, "Credit &lt;artist&gt;") || strings.Contains(body, "NOT AN EDITION") || strings.Contains(body, "DO NOT GUESS ARTIST") || strings.Contains(body, "DO-NOT-FETCH") || !strings.Contains(body, "https://musicbrainz.org/recording/"+mbRecording) || !strings.Contains(body, "Duration: 0:00.") {
					t.Fatal("unsafe or incomplete evidence display")
				}
				if !strings.Contains(body, "No saved fingerprint recording identifiers are available for comparison with this source.") {
					t.Fatal("missing fingerprint comparison availability")
				}
				if status == 1 && (!strings.Contains(body, "No recordings returned") || !strings.Contains(body, "Retained older results")) {
					t.Fatal("empty attempt concealed old list")
				}
				if status == 2 && (!strings.Contains(body, "Search failed") || !strings.Contains(body, "Retained older results")) {
					t.Fatal("failure concealed old list")
				}
				for _, pending := range []string{`value="uncertain" selected`, "Unsaved &lt;identifier&gt;", "Unsaved &lt;instrumental&gt;", "Unsaved &lt;relationship&gt;", "Unsaved &lt;reason&gt;"} {
					if !strings.Contains(body, pending) {
						t.Fatal("lost pending form input", pending)
					}
				}
				got, _ := s.Get(1)
				if !reflect.DeepEqual(got.Proposed, before.Proposed) || !reflect.DeepEqual(got.Approved, before.Approved) || !reflect.DeepEqual(got.Owned, before.Owned) || !reflect.DeepEqual(got.FieldSources, before.FieldSources) || got.Selected != nil || got.MusicBrainz != nil || got.DraftTitle != nil || got.DraftRelationships != nil || got.DraftInstrumental != nil || got.State != "review" || got.Pending != nil {
					t.Fatal("search approved or changed metadata", got)
				}
				if got.Draft["TITLE"] != form.Get("TITLE") || got.DraftNote != form.Get("note") {
					t.Fatal("review edits not saved unapproved")
				}
				form.Set("revision", strconv.Itoa(got.Revision))
			}
			if calls.Load() != 3 {
				t.Fatal("unexpected requests", calls.Load())
			}
			if !different {
				// Submit the actual ordinary form through the existing independent save.
				// Search must not add hidden controls that another action refuses.
				page = request("GET", "/review?id=1", nil, "").Body.String()
				ordinaryValues := classicalApprovalForm(t, page)
				ordinaryValues.Set("initial_accept", "yes")
				ordinaryValues.Set("complete", "yes")
				if w := request("POST", "/review/initial", ordinaryValues, ""); w.Code != 200 {
					t.Fatal("search broke the ordinary first-approval save", w.Code, w.Body.String())
				}
				got, _ := s.Get(1)
				if got.InitialReview == nil || got.Approved != nil || got.State != "review" {
					t.Fatal("ordinary unapproved save did not remain separate")
				}
			}
			if got, _ := os.ReadFile(src); !reflect.DeepEqual(got, sourceBefore) {
				t.Fatal("source bytes changed")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("search queued work", err)
			}
			// A stale tab keeps every submitted value read-only, even after Skip.
			j, _ = s.Get(1)
			if err = s.Action(j.ID, j.Revision, "skip"); err != nil {
				t.Fatal(err)
			}
			if w := request("POST", "/review/recordings", clone(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Unsaved &lt;identifier&gt;") || strings.Contains(w.Body.String(), `formaction="/review/recordings"`) {
				t.Fatal("stale tab lost inputs or retained action", w.Code)
			}
			j, _ = s.Get(1)
			if j.RecordingSearch != nil || calls.Load() != 3 {
				t.Fatal("skip kept discovery or stale request sent")
			}
		})
	}
}
