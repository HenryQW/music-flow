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

func TestReleaseLayoutProtectedOrdinaryForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(input, "<first>.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", src).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	tags := map[string][]string{"TITLE": {"Imported"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/3"}, "MUSICBRAINZ_ALBUMID": {mbRelease}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}
	if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	second := filepath.Join(input, "third.flac")
	if err = os.WriteFile(second, raw, 0600); err != nil {
		t.Fatal(err)
	}
	tags["TRACKNUMBER"] = []string{"3/3"}
	tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"33333333-3333-4333-8333-333333333333"}
	if err = taglib.WriteTags(second, tags, taglib.Clear); err != nil {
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
	jobs, _ := s.List()
	var j, other flow.Job
	for _, job := range jobs {
		if job.Source == "<first>.flac" {
			j = job
		} else {
			other = job
		}
	}
	if err = s.Join([]int64{j.ID, other.ID}, map[int64]int{j.ID: j.Revision, other.ID: other.Revision}, true, "Synthetic membership"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	var calls atomic.Int32
	var fail atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if fail.Load() {
			w.WriteHeader(403)
			return
		}
		if strings.Contains(r.URL.Path, "/recording/") {
			if r.URL.Path != "/ws/2/recording/"+mbRecording || r.URL.Query().Get("inc") != "artist-rels work-rels work-level-rels" {
				t.Error("position requested another recording or interface", r.URL)
			}
			w.Write([]byte(`{"id":"` + mbRecording + `","title":"Recording <script>evidence</script>","relations":[]}`))
			return
		}
		w.Write([]byte(`{"id":"` + mbRelease + `","title":"Edition","media":[{"position":1,"track-count":3,"track-offset":0,"tracks":[{"id":"` + mbTrack + `","title":"Original <script>title</script>","position":1,"length":100,"recording":{"id":"` + mbRecording + `","title":"Recording"}},{"id":"44444444-4444-4444-8444-444444444444","position":2,"title":"Second","recording":{"id":"` + mbRecording + `","title":"Same recording"}},{"id":"33333333-3333-4333-8333-333333333333","position":3,"title":"Third","recording":{"id":"` + mbRecording + `","title":"Same recording"}}]}]}`))
	}))
	defer provider.Close()
	s.MusicBrainz.Base = provider.URL
	if err = s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, values url.Values, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	path := fmt.Sprintf("/release/layout?release=%d&track=%d", j.Release.ID, j.ID)
	if w := request("POST", "/review/classical", nil, ""); w.Code != 401 {
		t.Fatal("mapping action lacks authentication", w.Code)
	}
	if w := request("GET", fmt.Sprintf("/review/classical?id=%d", j.ID), nil, ""); w.Code != 303 {
		t.Fatal("mapping page lacks authentication", w.Code)
	}
	if w := request("POST", "/release/composers", nil, ""); w.Code != 401 {
		t.Fatal("composer action lacks authentication", w.Code)
	}
	if w := request("GET", fmt.Sprintf("/release/composers?release=%d&track=%d", j.Release.ID, j.ID), nil, ""); w.Code != 303 {
		t.Fatal("composer page lacks authentication", w.Code)
	}
	if w := request("POST", "/release/layout", nil, ""); w.Code != 401 {
		t.Fatal("action lacks authentication", w.Code)
	}
	if w := request("POST", "/release/layout/position", nil, ""); w.Code != 401 {
		t.Fatal("position action lacks authentication", w.Code)
	}
	if w := request("GET", path, nil, ""); w.Code != 303 {
		t.Fatal("page lacks authentication", w.Code)
	}
	field := func(page, key string) string {
		t.Helper()
		m := regexp.MustCompile(`name="` + key + `" value="([^"]*)"`).FindStringSubmatch(page)
		if len(m) != 2 {
			t.Fatalf("missing field %s", key)
		}
		return m[1]
	}
	page := request("GET", "/login", nil, "").Body.String()
	if w := request("POST", "/login", url.Values{"csrf": {field(page, "csrf")}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	page = request("GET", path, nil, "").Body.String()
	if strings.Contains(page, `action="/release/layout"`) {
		t.Fatal("raw lookup authorized capture")
	}
	if err = s.ReviewTitle(j.ID, j.Revision, nil, "Separate <script>identity</script>", true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	formForPage := func(page string) url.Values {
		v := url.Values{"consent": {"yes"}}
		for _, key := range []string{"csrf", "release", "track", "number", "binding"} {
			v.Set(key, field(page, key))
		}
		return v
	}
	page = request("GET", path, nil, "").Body.String()
	form := formForPage(page)
	if !strings.Contains(page, "&lt;script&gt;identity&lt;/script&gt;") || regexp.MustCompile(`id="layout-consent"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("identity not escaped or consent preselected")
	}
	before, _ := s.List()
	beforeCalls := calls.Load()
	for _, trial := range []struct {
		key    string
		values []string
		code   int
	}{
		{"consent", nil, 400}, {"consent", []string{"no"}, 400}, {"consent", []string{"yes", "yes"}, 400}, {"csrf", []string{"bad"}, 403}, {"csrf", []string{form.Get("csrf"), form.Get("csrf")}, 400}, {"release", []string{"1", "1"}, 400}, {"number", []string{"-1"}, 400}, {"binding", []string{strings.Repeat("0", 64)}, 400}, {"TITLE", []string{"Injected"}, 400}, {"accept", []string{"yes"}, 400}, {"binding", []string{strings.Repeat("x", 129<<10)}, 400},
	} {
		v, _ := url.ParseQuery(form.Encode())
		if trial.values == nil {
			v.Del(trial.key)
		} else {
			v[trial.key] = trial.values
		}
		w := request("POST", "/release/layout", v, "")
		if w.Code != trial.code {
			t.Fatalf("%s: %d %s", trial.key, w.Code, w.Body.String())
		}
	}
	if w := request("POST", "/release/layout?binding=other&consent=yes", form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "no query") {
		t.Fatal("mixed query and body fields accepted", w.Code)
	}
	if w := request("POST", "/release/layout", form, "https://other.invalid"); w.Code != 403 {
		t.Fatal("cross-origin request accepted")
	}
	if calls.Load() != beforeCalls {
		t.Fatal("invalid form sent provider request")
	}
	after, _ := s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("invalid form changed jobs")
	}
	if w := request("POST", "/release/layout", form, ""); w.Code != 303 {
		t.Fatal("capture", w.Code, w.Body.String())
	}
	if w := request("POST", "/release/layout", form, ""); w.Code != 400 {
		t.Fatal("repeated form accepted")
	}
	page = request("GET", path, nil, "").Body.String()
	if !strings.Contains(page, "Original &lt;script&gt;title&lt;/script&gt;") || !strings.Contains(page, "No associated local member observed") || !strings.Contains(page, "Saved unapproved layout") {
		t.Fatal("missing escaped observed layout")
	}
	// Select the second exact catalogue position, with no associated member.
	positionForms := regexp.MustCompile(`(?s)<form method="post" action="/release/layout/position".*?</form>`).FindAllString(page, -1)
	if len(positionForms) != 3 || regexp.MustCompile(`id="position-consent-[^"]*"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("missing independent unchecked position forms")
	}
	positionForm := url.Values{"consent": {"yes"}}
	for _, key := range []string{"csrf", "release", "track", "position", "binding"} {
		positionForm.Set(key, field(positionForms[1], key))
	}
	beforeCalls = calls.Load()
	for _, trial := range []struct {
		key    string
		values []string
		code   int
	}{
		{"consent", nil, 400}, {"consent", []string{"no"}, 400}, {"consent", []string{"yes", "yes"}, 400},
		{"csrf", []string{"bad"}, 403}, {"csrf", []string{positionForm.Get("csrf"), positionForm.Get("csrf")}, 400},
		{"position", []string{"1", "1"}, 400}, {"position", []string{"0"}, 400}, {"position", []string{"-1"}, 400},
		{"position", []string{"1000"}, 400}, {"release", []string{"1", "1"}, 400}, {"track", []string{strconv.FormatInt(other.ID, 10)}, 400},
		{"recording", []string{mbRecording}, 400}, {"number", []string{"1"}, 400}, {"binding", []string{strings.Repeat("0", 64)}, 400},
	} {
		v, _ := url.ParseQuery(positionForm.Encode())
		if trial.values == nil {
			v.Del(trial.key)
		} else {
			v[trial.key] = trial.values
		}
		if w := request("POST", "/release/layout/position", v, ""); w.Code != trial.code {
			t.Fatalf("position field %s: %d %s", trial.key, w.Code, w.Body.String())
		}
	}
	if w := request("POST", "/release/layout/position?consent=yes", positionForm, ""); w.Code != 400 {
		t.Fatal("mixed position query/body accepted")
	}
	if w := request("POST", "/release/layout/position", positionForm, "https://other.invalid"); w.Code != 403 {
		t.Fatal("cross-origin position request accepted")
	}
	if calls.Load() != beforeCalls {
		t.Fatal("rejected position form requested provider")
	}
	if w := request("POST", "/release/layout/position", positionForm, ""); w.Code != 303 {
		t.Fatal("absent position observation", w.Code, w.Body.String())
	}
	if w := request("POST", "/release/layout/position", positionForm, ""); w.Code != 400 || calls.Load() != beforeCalls+1 {
		t.Fatal("repeated position form sent provider request")
	}
	page = request("GET", path, nil, "").Body.String()
	if !strings.Contains(page, "Recording &lt;script&gt;evidence&lt;/script&gt;") || !strings.Contains(page, "Saved UNAPPROVED relationship observation") {
		t.Fatal("position evidence absent or unescaped")
	}
	t.Run("composer protected forms", func(t *testing.T) {
		testReleaseComposerForms(t, s, filepath.Join(dir, "data", "music-flow.sqlite"), j, request, field)
	})
	form = formForPage(page)
	fail.Store(true)
	if w := request("POST", "/release/layout", form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Latest request:") || !strings.Contains(w.Body.String(), "Saved unapproved layout") {
		t.Fatal("provider failure erased evidence or error", w.Code)
	}
	page = request("GET", path, nil, "").Body.String()
	if strings.Contains(page, `action="/release/layout/position"`) || !strings.Contains(page, "Saved UNAPPROVED relationship observation") || !strings.Contains(page, "read-only") {
		t.Fatal("failed layout did not retain read-only position evidence")
	}
	if w := request("POST", "/release/layout/position", positionForm, ""); w.Code != 400 {
		t.Fatal("failed layout allowed earlier position form")
	}
	after, _ = s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("capture changed source approval or jobs")
	}
	if err = s.ReviewTitle(j.ID, j.Revision, nil, "New separate identity", true); err != nil {
		t.Fatal(err)
	}
	page = request("GET", path, nil, "").Body.String()
	if !strings.Contains(page, "Saved layout is stale") {
		t.Fatal("changed identity not visible")
	}
	// Old hidden identity binding cannot request data after a new identity decision.
	form.Set("number", strconv.Itoa(2))
	beforeCalls = calls.Load()
	if w := request("POST", "/release/layout", form, ""); w.Code != 400 || calls.Load() != beforeCalls {
		t.Fatal("stale identity form sent request", w.Code)
	}
	t.Run("classical mapping protected forms", func(t *testing.T) {
		current, err := s.Get(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		testClassicalMappingForms(t, s, filepath.Join(dir, "data", "music-flow.sqlite"), current, request, field)
	})
}
