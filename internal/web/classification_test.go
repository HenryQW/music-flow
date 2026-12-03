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

func TestClassificationProtectedOrdinaryForm(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprint("different=", different), func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "input")
			if err := os.Mkdir(input, 0700); err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(input, "Song.flac")
			if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", src).CombinedOutput(); err != nil {
				t.Fatal(string(b), err)
			}
			tags := map[string][]string{"TITLE": {"Imported title"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"},
				"MUSICBRAINZ_ALBUMID": {mbRelease}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}, "GENRE": {"Classical"}, "COMPOSER": {"Same name"}, "COMMENT": {"<unverified>"}}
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
				if err = s.Approve(j.ID, j.Revision, j.Proposed, "Old identity", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal("old publication", err)
				}
				tags["MUSICBRAINZ_TRACKID"] = []string{"88888888-8888-4888-8888-888888888888"}
				if err = taglib.WriteTags(src, tags, taglib.Clear); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
				if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
					t.Fatal(err)
				}
				j, _ = s.Get(1)
			}
			var calls atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Write([]byte(`{"id":"` + mbRelease + `","title":"Edition","media":[{"position":1,"track-count":1,"tracks":[{"id":"` + mbTrack + `","title":"Original <title>","position":1,"length":100,"recording":{"id":"` + tags["MUSICBRAINZ_TRACKID"][0] + `","title":"Recording"}}]}]}`))
			}))
			defer provider.Close()
			s.MusicBrainz.Base = provider.URL
			if err = s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
				t.Fatal(err)
			}
			j, _ = s.Get(1)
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
			if w := request("POST", "/review/classification", nil, ""); w.Code != 401 {
				t.Fatal("unprotected action", w.Code)
			}
			token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
			page := request("GET", "/login", nil, "").Body.String()
			if w := request("POST", "/login", url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
				t.Fatal("login", w.Code)
			}
			page = request("GET", "/review?id=1", nil, "").Body.String()
			if strings.Contains(page, `formaction="/review/classification"`) {
				t.Fatal("unreviewed catalogue check supplied authority")
			}
			if j.TitleProblem() != "" || !strings.Contains(page, `<a href="#title-review">Review the release-track title</a>`) {
				t.Fatal("missing available title-review remedy")
			}
			form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "classification_source": {j.SourceHash}, "classification_action": {"save"}, "classification_result": {"Uncertain"}, "classification_reference": {"Catalogue <script>reference</script>"}, "classification_note": {"Separate <reasoning>"}, "note": {"Unsaved <identity>"}, "profile": {"1"}, "identifier_note": {"Unsaved <identifier>"}, "designation:COMMENT": {"uncertain"}, "relationship_note": {"Unsaved <relationship>"}, "title_note": {"Reviewed <identity>"}, "complete": {"yes"}, "keep_musicbrainz": {"yes"}}
			for _, key := range flow.Core {
				form.Set(key, j.Shown(key))
			}
			for _, tag := range j.IdentifierTags() {
				form.Set("identifier:"+tag.Key, "omit")
			}
			form.Set("TITLE", "Unsaved <title>")
			form.Set("title_order", strings.Join(s.Settings().Priority, "|"))
			clone := func() url.Values { v, _ := url.ParseQuery(form.Encode()); return v }
			if w := request("POST", "/review/classification", form, ""); w.Code != 400 {
				t.Fatal("title checkbox counted as saved identity", w.Code)
			}
			if w := request("POST", "/review/title", form, ""); w.Code != 303 {
				t.Fatal("separate identity review", w.Code, w.Body.String())
			}
			j, _ = s.Get(1)
			form.Set("revision", strconv.Itoa(j.Revision))
			form.Set("TITLE", "Still unsaved <title>")
			form["relationship_field"] = []string{"WORK", "COMPOSER"}
			page = request("GET", "/review?id=1", nil, "").Body.String()
			ordinary := regexp.MustCompile(`(?s)<form method="post" action="/approve".*?</form>`).FindString(page)
			if strings.Count(ordinary, "<form") != 1 || !strings.Contains(ordinary, `formaction="/review/classification"`) || strings.Contains(ordinary, `name="classification_accept"`) {
				t.Fatal("classification is not an independent unchecked ordinary action")
			}
			beforeCalls := calls.Load()
			if different { // Older shared forms carried these fields into every action.
				for _, key := range []string{"accept", "classification_accept", "confirm_itunes_artist", "lrclib_consent"} {
					form.Set(key, "yes")
				}
			}
			for _, trial := range []struct {
				key     string
				values  []string
				control string
			}{
				{"classification_result", []string{""}, "classification-result"}, {"classification_result", []string{"Classical", "Uncertain"}, "classification-result"},
				{"classification_reference", []string{" "}, "classification-reference"}, {"classification_reference", []string{"one", "<two>"}, "classification-reference"},
				{"classification_note", []string{strings.Repeat("界", 667)}, "classification-note"}, {"classification_note", nil, "classification-note"},
				{"classification_source", []string{"wrong"}, ""}, {"classification_source", []string{j.SourceHash, j.SourceHash}, ""},
				{"revision", []string{"0"}, ""}, {"revision", []string{"1", "1"}, ""}, {"TITLE", []string{"one", "<two>"}, ""},
				{"classification_action", []string{"save", "discard"}, ""}, {"identifier_note", []string{"one", "two"}, ""},
				{"title_note", []string{"one", "Second <title note>"}, ""}, {"profile", []string{"1", "2"}, ""},
			} {
				v := clone()
				v[trial.key] = trial.values
				w := request("POST", "/review/classification", v, "")
				body := w.Body.String()
				if w.Code != 400 {
					t.Fatal("bad field accepted", trial.key, w.Code)
				}
				if trial.control != "" && (!strings.Contains(body, `href="#`+trial.control+`"`) || !strings.Contains(body, `aria-invalid="true"`)) {
					t.Fatal("error has no control link", trial.key)
				}
				if trial.key == "classification_source" && (!strings.Contains(body, "Submitted classification reasoning — not saved") || strings.Contains(body, `value="uncertain" selected`)) {
					t.Fatal("stale form attached inputs to current controls")
				}
				if trial.key == "title_note" && !strings.Contains(body, "Second &lt;title note&gt;") {
					t.Fatal("repeated evidence was lost")
				}
				if strings.Contains(body, "<script>reference") {
					t.Fatal("unescaped evidence")
				}
				if got, _ := s.Get(1); !reflect.DeepEqual(j, got) {
					t.Fatal("rejected request changed review", trial.key)
				}
			}
			for _, origin := range []string{"", "https://untrusted.invalid"} {
				v := clone()
				if origin == "" {
					v.Set("csrf", "forged")
				}
				if w := request("POST", "/review/classification", v, origin); w.Code != 403 {
					t.Fatal("request protection failed", w.Code)
				}
			}
			original, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(src, []byte("unscanned synthetic change"), 0600); err != nil {
				t.Fatal(err)
			}
			if w := request("POST", "/review/classification", form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted classification reasoning — not saved") {
				t.Fatal("unscanned source accepted or evidence lost")
			}
			if err = os.WriteFile(src, original, 0600); err != nil {
				t.Fatal(err)
			}
			history, _ := s.History(1)
			w := request("POST", "/review/classification", form, "")
			if w.Code != 200 {
				t.Fatal("save", w.Code, w.Body.String())
			}
			body := w.Body.String()
			for _, text := range []string{"Still unsaved &lt;title&gt;", "Unsaved &lt;identity&gt;", "Unsaved &lt;relationship&gt;", "Unsaved &lt;identifier&gt;", "Catalogue &lt;script&gt;reference&lt;/script&gt;", `value="uncertain" selected`, `value="Uncertain" selected`, "explicitly discard", "relationship_field", "WORK", "COMPOSER"} {
				if !strings.Contains(body, text) {
					t.Fatal("saved response lost inputs or limits", text)
				}
			}
			got, _ := s.Get(1)
			want := j
			want.Revision, want.DraftClassification = got.Revision, got.DraftClassification
			if got.DraftClassification == nil || !reflect.DeepEqual(got, want) {
				t.Fatal("draft changed metadata, edits, evidence, approval or output")
			}
			after, _ := s.History(1)
			if len(after) != len(history)+1 || strings.Contains(after[len(after)-1].Message, "<reasoning>") {
				t.Fatal("missing atomic generic History")
			}
			if w = request("POST", "/review/classification", form, ""); w.Code != 400 {
				t.Fatal("replay accepted")
			}
			j = got
			form.Set("revision", strconv.Itoa(j.Revision))
			if w = request("POST", "/review/classification", form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "discard") {
				t.Fatal("replacement silently erased evidence")
			}
			for _, path := range []string{"/approve", "/review/initial"} {
				if different && path == "/review/initial" {
					continue
				}
				v := clone()
				v.Del("classification_action")
				v.Set("initial_source", j.SourceHash)
				if path == "/review/initial" {
					v.Set("initial_note", "Separate initial identity evidence")
				}
				for _, tag := range j.OptionalTags() {
					if tag.Blocked == "" {
						v.Set("designation:"+tag.Key, "keep")
					}
				}
				w = request("POST", path, v, "")
				if w.Code != 400 || !strings.Contains(w.Body.String(), "explicitly discard") {
					t.Fatal("final approval did not block draft", path, w.Code, w.Body.String())
				}
			}
			form.Set("classification_action", "discard")

			if w = request("POST", "/review/classification", form, ""); w.Code != 200 {
				t.Fatal("discard failed", w.Code)
			}
			got, _ = s.Get(1)
			want = j
			want.Revision, want.DraftClassification = got.Revision, nil
			if !reflect.DeepEqual(want, got) {
				t.Fatal("discard changed other review or approval")
			}
			j = got
			form.Set("revision", strconv.Itoa(j.Revision))
			form.Set("classification_action", "save")
			if err = s.Action(j.ID, j.Revision, "skip"); err != nil {
				t.Fatal(err)
			}
			w = request("POST", "/review/classification", form, "")
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted classification reasoning — not saved") || !strings.Contains(w.Body.String(), "Separate &lt;reasoning&gt;") || strings.Contains(w.Body.String(), `formaction="/review/classification"`) {
				t.Fatal("stale skipped form lost evidence or offered authority")
			}
			j, _ = s.Get(1)
			if err = s.Action(j.ID, j.Revision, "review"); err != nil {
				t.Fatal(err)
			}
			j, _ = s.Get(1)
			form.Set("revision", strconv.Itoa(j.Revision))
			m := flow.Metadata{Tags: map[string][]string{}}
			for _, key := range flow.Core {
				m.Tags[key] = strings.Split(j.Shown(key), "\n")
			}
			if !different {
				if w = request("POST", "/review/title", form, ""); w.Code != 303 {
					t.Fatal("identity review after Skip", w.Code)
				}
				// Review offers acceptance only where the server would allow it.
				form.Set("classification_result", "Classical")
				for _, action := range []string{"save", "discard"} {
					j, _ = s.Get(1)
					form.Set("revision", strconv.Itoa(j.Revision))
					form.Set("classification_action", action)
					if w = request("POST", "/review/classification", form, ""); w.Code != 200 {
						t.Fatal(action, w.Code)
					}
					if action == "save" && (!strings.Contains(w.Body.String(), "Acceptance unavailable: Classical classification needs") || strings.Contains(w.Body.String(), `value="accept"`)) {
						t.Fatal("Classical acceptance offered without a possible mapping")
					}
				}
				form.Set("classification_result", "Non-classical")
				for _, action := range []string{"save", "accept"} {
					j, _ = s.Get(1)
					form.Set("revision", strconv.Itoa(j.Revision))
					form.Set("classification_action", action)
					if w = request("POST", "/review/classification", form, ""); w.Code != 200 {
						t.Fatal(action, w.Code)
					}
				}
				j, _ = s.Get(1)
				form.Set("revision", strconv.Itoa(j.Revision))
				form.Del("classification_action")
				for _, tag := range j.OptionalTags() {
					if tag.Blocked == "" {
						form.Set("designation:"+tag.Key, "keep")
					}
				}
				stale := clone()
				stale.Set("classification_source", "earlier source")
				if w = request("POST", "/approve", stale, ""); w.Code != 400 {
					t.Fatal("accepted classification promoted from stale form", w.Code)
				}
				if w = request("POST", "/approve", form, ""); w.Code != 303 {
					t.Fatal("individual classification approval", w.Code, regexp.MustCompile(`(?s)role="alert".{0,400}`).FindString(w.Body.String()))
				}
				got, _ = s.Get(1)
				if c := got.Classification; c == nil || c.Result != "Non-classical" || c.Reference != form.Get("classification_reference") || c.AcceptedAt.IsZero() {
					t.Fatal("missing approved classification", c)
				}
				page = request("GET", "/review?id=1", nil, "").Body.String()
				if !strings.Contains(page, `id="classification-accepted"`) || !strings.Contains(page, "Catalogue &lt;script&gt;reference&lt;/script&gt;") {
					t.Fatal("approval hid the accepted evidence")
				}
			} else if err = s.Approve(j.ID, j.Revision, m, "Separate final approval", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			w = request("POST", "/review/classification", form, "")
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted classification reasoning — not saved") || strings.Contains(w.Body.String(), `formaction="/review/classification"`) {
				t.Fatal("stale approved form lost evidence or offered authority")
			}
			if calls.Load() != beforeCalls {
				t.Fatal("draft action called provider")
			}
			if b, err := os.ReadFile(src); err != nil || !reflect.DeepEqual(b, original) {
				t.Fatal("source bytes changed", err)
			}
		})
	}
}
