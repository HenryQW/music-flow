package web

import (
	"html"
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

func TestTitleReviewOrdinaryForm(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "Title priority"} {
		t.Run(provider, func(t *testing.T) { titleReviewOrdinaryForm(t, provider) })
	}
}

func titleReviewOrdinaryForm(t *testing.T, refreshProvider string) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(input, "Song.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", src).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	tags := map[string][]string{"TITLE": {"Imported title"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"},
		"MUSICBRAINZ_ALBUMID": {mbRelease}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}
	if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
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
	var padded, failed, refreshed, itunesFailure atomic.Bool
	padded.Store(true)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" || r.URL.Path == "/lookup" {
			if itunesFailure.Load() {
				w.WriteHeader(403)
				return
			}
			w.Write([]byte(`{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Artist","trackCount":1},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Store title","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000}]}`))
			return
		}
		if failed.Load() {
			w.WriteHeader(404)
			return
		}
		if r.URL.Path == "/ws/2/recording/"+mbRecording {
			w.Write([]byte(`{"id":"` + mbRecording + `","title":"Recording <title>","relations":[{"type":"performance","type-id":"a3005666-a872-32c3-ad06-98af558e99b0","direction":"forward","target-type":"work","attributes":[],"work":{"id":"44444444-4444-4444-8444-444444444444","title":"Work <title>","relations":[{"type":"composer","type-id":"d59d99ea-23d4-4a80-b066-edca32ee158f","direction":"backward","target-type":"artist","target-credit":"Composer <credit>","attributes":[],"artist":{"id":"55555555-5555-4555-8555-555555555555","name":"Canonical composer"}}]}},{"type":"conductor","type-id":"234670ce-5f22-4fd0-921b-ef1662695c5d","direction":"backward","target-type":"artist","target-credit":"Conductor <credit>","attributes":[],"artist":{"id":"66666666-6666-4666-8666-666666666666","name":"Canonical conductor"}}]}`))
			return
		}
		title := "Original <title>"
		if refreshed.Load() {
			title = "Refreshed <title>"
		}
		if padded.Load() {
			title = " " + title + " "
		}
		w.Write([]byte(`{"id":"` + mbRelease + `","title":"Edition","media":[{"position":1,"track-count":1,"tracks":[{"id":"` + mbTrack + `","position":1,"title":"` + title + `","length":1000,"recording":{"id":"` + mbRecording + `","title":"Recording title"}}]}]}`))
	}))
	defer provider.Close()
	s.MusicBrainz.Base, s.Catalogue.Base = provider.URL, provider.URL
	j, _ := s.Get(1)
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil, "").Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}, ""); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "surrounding whitespace") || strings.Contains(page, `formaction="/review/title"`) {
		t.Fatal("title changed by form normalization was offered")
	}
	form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "title_note": {"Booklet <edition> and listening"}, "confirm_title": {"yes"}, "note": {"Identity evidence"}}
	form.Set(flow.TitleOrderField, strings.Join(s.Settings().Priority, "|"))
	for _, k := range flow.Core {
		form.Set(k, j.Shown(k))
	}
	w := request("POST", "/review/title", form, "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "surrounding whitespace") {
		t.Fatal("title with surrounding spaces was selected")
	}
	if !strings.Contains(w.Body.String(), ">Booklet &lt;edition&gt; and listening</textarea>") || strings.Contains(w.Body.String(), `id="confirm-title"`) || strings.Contains(w.Body.String(), `formaction="/review/title"`) {
		t.Fatal("blocked title lost escaped evidence or kept an action or consent")
	}
	// Input validation can fail before the blocked title check. Its summary
	// must link only to controls that remain on this rejected form.
	for _, key := range []string{"title_note", "confirm_title"} {
		trial, _ := url.ParseQuery(form.Encode())
		trial.Set(key, "")
		w := request("POST", "/review/title", trial, "")
		body := w.Body.String()
		if w.Code != 400 || strings.Contains(body, `href="#confirm-title"`) || strings.Contains(body, `id="confirm-title"`) || strings.Contains(body, `formaction="/review/title"`) {
			t.Fatal("blocked title kept a confirmation link, consent or action")
		}
		if !strings.Contains(body, "aria-describedby=\"title-help error-title-note\" readonly") || !strings.Contains(body, ">"+html.EscapeString(trial.Get("title_note"))+"</textarea>") {
			t.Fatal("blocked title lost its submitted evidence")
		}
		if key == "title_note" && !strings.Contains(body, `href="#title-note"`) {
			t.Fatal("blocked evidence error lost its available field link")
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("blocked title input failure saved state")
		}
	}
	if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
		t.Fatal("refused padded title changed the review or approval")
	}
	// A later exact title can be reviewed without changing form normalization.
	padded.Store(false)
	form.Set("musicbrainz", "retry")
	if w := request("POST", "/review/musicbrainz", form, ""); w.Code != 303 {
		t.Fatalf("check: %d %s", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	page = request("GET", "/review?id=1", nil, "").Body.String()
	for _, want := range []string{`formaction="/review/title"`, "Original &lt;title&gt;", `for="title-note"`, `for="confirm-title"`, "never verifies outgoing identifier tags"} {
		if !strings.Contains(page, want) {
			t.Fatalf("title review missing %q", want)
		}
	}
	controls := regexp.MustCompile(`<(?:textarea|input)\b[^>]*\bid="(title-note|confirm-title)"[^>]*>`)
	for _, tc := range []struct {
		key, value, origin, invalid, message string
		status                               int
	}{
		{"confirm_title", "", "", "confirm-title", "Title confirmation is required", 400},
		{"title_note", "", "", "title-note", "Title evidence is required", 400},
		{"title_note", " \t\n", "", "title-note", "Title evidence is required", 400},
		{"title_note", strings.Repeat("x", 2001), "", "title-note", "Title evidence must be no more than 2000 characters", 400},
		{"revision", strconv.Itoa(j.Revision - 1), "", "", "Review changed", 400},
		{"DISCNUMBER", "2", "", "field-DISCNUMBER", "Proposed disc must agree", 400},
		{"TRACKNUMBER", "2", "", "field-TRACKNUMBER", "Proposed track must agree", 400},
		{"csrf", "forged", "", "", "", 403}, {"csrf", form.Get("csrf"), "https://untrusted.invalid", "", "", 403},
	} {
		trial, _ := url.ParseQuery(form.Encode())
		trial.Set(tc.key, tc.value)
		trial.Set("TITLE", "Manual <title>")
		w := request("POST", "/review/title", trial, tc.origin)
		if w.Code != tc.status {
			t.Fatalf("%s: %d", tc.key, w.Code)
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("refused form changed the review")
		}
		if tc.status != 400 {
			continue
		}
		body := w.Body.String()
		for _, want := range []string{tc.message, ">" + html.EscapeString(trial.Get("title_note")) + "</textarea>", ">Manual &lt;title&gt;</textarea>", ">Identity evidence</textarea>"} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s: refusal lost message or escaped input %q", tc.key, want)
			}
		}
		if tc.key == "DISCNUMBER" || tc.key == "TRACKNUMBER" {
			control := regexp.MustCompile(`<textarea\b[^>]*\bid="` + tc.invalid + `"[^>]*>`).FindString(body)
			if !strings.Contains(control, `aria-invalid="true"`) || !strings.Contains(control, "error-"+tc.key) || !strings.Contains(body, `href="#`+tc.invalid+`"`) || !strings.Contains(body, `id="error-`+tc.key+`">`+tc.message) {
				t.Fatal("position conflict lacks its core-field error and summary link", tc.key)
			}
		}
		found := controls.FindAllStringSubmatch(body, -1)
		if len(found) != 2 {
			t.Fatal("refusal lost title controls")
		}
		for _, control := range found {
			tag, target := control[0], control[1]
			invalid := target == tc.invalid
			if strings.Contains(tag, `aria-invalid="true"`) != invalid || strings.Contains(body, `href="#`+target+`"`) != invalid {
				t.Fatalf("%s: error linked to or marked the wrong control: %s", tc.key, target)
			}
			if invalid && (!strings.Contains(tag, `aria-describedby="title-help error-`+target+`"`) || !strings.Contains(body, `id="error-`+target+`">`+tc.message)) {
				t.Fatalf("%s: control has no error description", tc.key)
			}
			if target == "confirm-title" && strings.Contains(tag, "checked") != (tc.invalid == "title-note") {
				t.Fatalf("%s: confirmation was lost or kept after the review changed", tc.key)
			}
		}
	}
	// A missing note must not carry old consent onto a newly loaded title.
	stale, _ := url.ParseQuery(form.Encode())
	stale.Set("title_note", "")
	refreshed.Store(true)
	if w := request("POST", "/review/musicbrainz", form, ""); w.Code != 303 {
		t.Fatalf("new title check: %d", w.Code)
	}
	j, _ = s.Get(1)
	w = request("POST", "/review/title", stale, "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Refreshed &lt;title&gt;") || !strings.Contains(w.Body.String(), `href="#title-note"`) {
		t.Fatal("stale evidence error did not show the current title and evidence error")
	}
	currentControls := controls.FindAllStringSubmatch(w.Body.String(), -1)
	if len(currentControls) != 2 || !strings.Contains(w.Body.String(), `formaction="/review/title"`) {
		t.Fatal("current eligible title cannot receive renewed evidence and consent")
	}
	for _, control := range currentControls {
		if control[1] == "confirm-title" && strings.Contains(control[0], "checked") {
			t.Fatal("stale consent was transferred to a new title after an evidence error")
		}
	}
	if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
		t.Fatal("stale evidence error saved state")
	}
	refreshed.Store(false)
	form.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/review/musicbrainz", form, ""); w.Code != 303 {
		t.Fatalf("restore title check: %d", w.Code)
	}
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/review/title", form, ""); w.Code != 303 {
		t.Fatalf("title review: %d %s", w.Code, w.Body.String())
	}
	if w := request("POST", "/review/title", form, ""); w.Code != 400 {
		t.Fatal("repeated title review accepted")
	}
	j, _ = s.Get(1)
	if j.Shown("TITLE") != "Original <title>" || j.Approved != nil || j.State != "review" || j.DraftTitle == nil {
		t.Fatal("review did not select only an unapproved title")
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Booklet &lt;edition&gt; and listening") || strings.Contains(page, `value="verify" checked`) {
		t.Fatal("title evidence lost or identifier verification selected")
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("TITLE", j.Shown("TITLE"))
	form.Set("complete", "yes")
	form.Set("profile", "0")
	form.Set("accept", "yes")
	for _, k := range []string{"MUSICBRAINZ_ALBUMID", "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ_TRACKID"} {
		form.Set("identifier:"+k, "omit")
	}
	choice := j.DraftTitle
	// Submit untouched fields through the ordinary forms after a failed check
	// and a conflicting padded title. Neither may turn the title into an edit.
	for _, failure := range []bool{true, false} {
		failed.Store(failure)
		padded.Store(!failure)
		if w := request("POST", "/review/musicbrainz", form, ""); w.Code != 303 {
			t.Fatalf("later check: %d %s", w.Code, w.Body.String())
		}
		j, _ = s.Get(1)
		form.Set("revision", strconv.Itoa(j.Revision))
		if _, manual := j.Draft["TITLE"]; manual || j.Shown("TITLE") != "Original <title>" || !reflect.DeepEqual(j.DraftTitle, choice) {
			t.Fatal("untouched title became a manual edit or lost its reviewed provenance")
		}
		if w := request("POST", "/approve", form, ""); w.Code != 400 {
			t.Fatal("approval bypassed a failed or conflicting title check")
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("refused approval changed the value or provenance")
		}
	}
	padded.Store(false)
	if w := request("POST", "/review/musicbrainz", form, ""); w.Code != 303 {
		t.Fatalf("restored check: %d %s", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	if refreshProvider == "Title priority" {
		if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, flow.Query{Store: "JP", By: "artist"}); err != nil {
			t.Fatal(err)
		}
		j, _ = s.Get(1)
		if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
			t.Fatal(err)
		}
		j, _ = s.Get(1)
		order := s.Settings().Priority
		order[0], order[1] = order[1], order[0]
		if err := s.SetPriority(order); err != nil {
			t.Fatal(err)
		}
		form.Set(flow.TitleOrderField, strings.Join(order, "|"))
		if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, strings.Join(order, "|"), "Original <script>credit</script> and same performance", true); err != nil {
			t.Fatal(err)
		}
		j, _ = s.Get(1)
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/approve", form, ""); w.Code != 303 {
		t.Fatalf("approval: %d %s", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	if j.State != "queued" || !reflect.DeepEqual(j.Title, choice) || j.Approved.Value("TITLE") != "Original <title>" || j.FieldSources["TITLE"] != "MusicBrainz" || len(j.Approved.Verified) != 0 {
		t.Fatal("approval lost title provenance or verified identifiers")
	}
	w = request("POST", "/review/title", form, "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted title evidence — not saved") || !strings.Contains(w.Body.String(), "Booklet &lt;edition&gt; and listening") || strings.Contains(w.Body.String(), `formaction="/review/title"`) || strings.Contains(w.Body.String(), `href="#title-note"`) || strings.Contains(w.Body.String(), `href="#confirm-title"`) {
		t.Fatal("unavailable review lost evidence or kept title actions or broken links")
	}
	if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
		t.Fatal("unavailable review request changed the approval")
	}
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	page = request("GET", "/jobs", nil, "").Body.String()
	if !strings.Contains(page, `id="job-1-refresh"`) {
		t.Fatal("published MusicBrainz title has no refresh link")
	}
	page = request("GET", "/refresh?id=1", nil, "").Body.String()
	if !strings.Contains(page, `name="provider" value="MusicBrainz"`) || (refreshProvider != "Title priority" && strings.Contains(page, `name="provider" value="iTunes"`)) || !strings.Contains(page, "complete provider priority") {
		t.Fatal("provider actions or scope incorrect")
	}
	refreshed.Store(true)
	if refreshProvider == "Title priority" {
		order := s.Settings().Priority
		order[0], order[1] = order[1], order[0]
		if err := s.SetPriority(order); err != nil {
			t.Fatal(err)
		}
		itunesFailure.Store(true)
	}
	refresh := url.Values{"csrf": {form.Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "provider": {refreshProvider}, flow.TitleOrderField: {strings.Join(s.Settings().Priority, "|")}}
	if refreshProvider == "Title priority" {
		bad, _ := url.ParseQuery(refresh.Encode())
		bad.Set(flow.TitleOrderField, "old order")
		if w := request("POST", "/refresh", bad, ""); w.Code != 400 {
			t.Fatal("stale displayed order accepted")
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(j, got) {
			t.Fatal("stale displayed order changed state")
		}
	}
	if w := request("POST", "/refresh", refresh, ""); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	page = request("GET", "/refresh?id=1", nil, "").Body.String()
	for _, want := range []string{"Refreshed &lt;title&gt;", "Original &lt;title&gt;", "Booklet &lt;edition&gt; and listening", `for="apply-TITLE"`, `for="note"`, `for="accept"`, `method="post" action="/refresh/apply"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("refresh missing %q", want)
		}
	}
	if strings.Contains(page, `value="TITLE" type="checkbox" checked`) || strings.Contains(page, `id="apply-ARTIST"`) {
		t.Fatal("refresh preselected title or offered another field")
	}
	refresh.Set("revision", strconv.Itoa(j.Revision))
	refresh.Set("preview", strconv.Itoa(j.Refresh.Number))
	refresh.Set("field", "TITLE")
	refresh.Set("note", "New booklet <credit>")
	refresh.Set("accept", "yes")
	for _, tc := range []struct {
		key, value, origin, target string
		status                     int
	}{
		{"field", "", "", "preview-title", 400},
		{"note", " ", "", "note", 400},
		{"note", strings.Repeat("x", 2001), "", "note", 400},
		{"accept", "", "", "accept", 400},
		{"revision", strconv.Itoa(j.Revision - 1), "", "", 400},
		{"preview", strconv.Itoa(j.Refresh.Number + 1), "", "", 400},
		{"provider", "iTunes", "", "", 400},
		{"provider", "", "", "", 400},
		{"csrf", "forged", "", "", 403},
		{"csrf", refresh.Get("csrf"), "https://untrusted.invalid", "", 403},
	} {
		trial, _ := url.ParseQuery(refresh.Encode())
		trial.Set(tc.key, tc.value)
		if tc.key == "field" {
			trial.Del("field")
		}
		w := request("POST", "/refresh/apply", trial, tc.origin)
		if w.Code != tc.status {
			t.Fatalf("refresh %s: %d %s", tc.key, w.Code, w.Body.String())
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("refused refresh changed approval")
		}
		if tc.target != "" && !strings.Contains(w.Body.String(), `href="#`+tc.target+`"`) {
			t.Fatal("refresh error lacks control link", tc.target)
		}
		if tc.status == 400 && tc.key != "note" && !strings.Contains(w.Body.String(), "New booklet &lt;credit&gt;") {
			t.Fatal("refresh lost escaped evidence")
		}
		if tc.key == "provider" && strings.Contains(w.Body.String(), `value="TITLE" type="checkbox" checked`) {
			t.Fatal("provider switching retained old choices")
		}
	}
	for _, key := range []string{"provider", "revision", "preview", "id", "note", "accept", "field"} {
		bad, _ := url.ParseQuery(refresh.Encode())
		bad.Add(key, bad.Get(key))
		if w := request("POST", "/refresh/apply", bad, ""); w.Code != 400 {
			t.Fatal("repeated refresh field accepted", key)
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("repeated field changed state")
		}
	}
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 303 {
		t.Fatalf("apply: %d %s", w.Code, w.Body.String())
	}
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted refresh evidence — not saved") || !strings.Contains(w.Body.String(), "New booklet &lt;credit&gt;") || strings.Contains(w.Body.String(), `href="#accept"`) {
		t.Fatal("repeated refresh accepted or lost escaped evidence")
	}
	j, _ = s.Get(1)
	if j.State != "queued" || j.Approved.Value("TITLE") != "Refreshed <title>" || j.Title.Note != "New booklet <credit>" || len(j.Approved.Verified) != 0 {
		t.Fatal("refresh did not queue only the title")
	}
	// The relationship action is a separate ordinary form, not a title refresh.
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	if refreshProvider == "Title priority" {
		if j.State != "published" || j.RefreshedTitleResolution == nil || j.RefreshedTitleResolution.Provider != "MusicBrainz" {
			t.Fatal("fallback was not applied and published")
		}
		failure := j.RefreshedTitleResolution.Outcomes[0].Failure
		page = request("GET", "/refresh?id=1", nil, "").Body.String()
		saved := regexp.MustCompile(`(?s)<summary>Last approved title priority refresh</summary>(.*?)</details>`).FindString(page)
		if failure == "" || !strings.Contains(saved, "iTunes: failed; ineligible") || !strings.Contains(saved, "Attempt failure: "+html.EscapeString(failure)) || !strings.Contains(saved, "Original &lt;script&gt;credit&lt;/script&gt;") || strings.Contains(saved, "<script>") {
			t.Fatal("published fallback hid its higher-priority failure or lost escaping", saved)
		}
	}
	refresh = url.Values{"csrf": {form.Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "provider": {"MusicBrainz relationships"}}
	page = request("GET", "/refresh?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Preview MusicBrainz relationships") {
		t.Fatal("relationship action missing")
	}
	for _, path := range []string{"/refresh", "/refresh/apply"} {
		r := httptest.NewRequest("POST", path, strings.NewReader(refresh.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 303 && w.Code != 401 && w.Code != 403 {
			t.Fatal("unauthorized relationship mutation", w.Code)
		}
	}
	if w := request("POST", "/refresh", refresh, ""); w.Code != 303 {
		t.Fatal("relationship preview", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	page = request("GET", "/refresh?id=1", nil, "").Body.String()
	for _, want := range []string{"Work &lt;title&gt;", "Composer &lt;credit&gt;", "Conductor &lt;credit&gt;", "Canonical composer", "backward to artist", `for="apply-COMPOSER"`, `for="apply-CONDUCTOR"`, `for="apply-WORK"`, "44444444-4444-4444-8444-444444444444", "choosing Work does not write or verify it", mbRecording} {
		if !strings.Contains(page, want) {
			t.Fatal("missing relationship evidence or choice", want)
		}
	}
	if strings.Contains(page, `type="checkbox" checked`) || strings.Contains(page, `id="apply-TITLE"`) {
		t.Fatal("role preselected or title offered")
	}
	refresh.Set("revision", strconv.Itoa(j.Revision))
	refresh.Set("preview", strconv.Itoa(j.Refresh.Number))
	refresh.Set("field", "WORK")
	refresh.Set("note", "Work <booklet>")
	refresh.Set("accept", "yes")
	for _, tc := range []struct {
		key, value, origin string
		status             int
	}{
		{"note", "", "", 400}, {"accept", "", "", 400}, {"field", "ARTIST", "", 400},
		{"provider", "MusicBrainz", "", 400}, {"provider", "iTunes", "", 400},
		{"revision", strconv.Itoa(j.Revision - 1), "", 400}, {"preview", strconv.Itoa(j.Refresh.Number + 1), "", 400},
		{"csrf", "forged", "", 403}, {"csrf", refresh.Get("csrf"), "https://untrusted.invalid", 403},
	} {
		trial, _ := url.ParseQuery(refresh.Encode())
		trial.Set(tc.key, tc.value)
		w := request("POST", "/refresh/apply", trial, tc.origin)
		if w.Code != tc.status {
			t.Fatal("relationship refusal", tc.key, w.Code)
		}
		if got, _ := s.Get(1); !reflect.DeepEqual(got, j) {
			t.Fatal("invalid role request saved state")
		}
		if tc.key == "note" && !strings.Contains(w.Body.String(), `href="#note"`) {
			t.Fatal("missing evidence error link")
		}
		if tc.key == "accept" && (!strings.Contains(w.Body.String(), `href="#accept"`) || !strings.Contains(w.Body.String(), "Work &lt;booklet&gt;")) {
			t.Fatal("missing consent link or escaped note")
		}
		if tc.key == "provider" && strings.Contains(w.Body.String(), `type="checkbox" checked`) {
			t.Fatal("cross-provider choices retained")
		}
	}
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 303 {
		t.Fatal("role approval", w.Code, w.Body.String())
	}
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 400 {
		t.Fatal("repeated role approval")
	}
	j, _ = s.Get(1)
	if j.State != "queued" || j.Approved.Value("WORK") != "Work <title>" || j.Work == nil || j.Work.Note != "Work <booklet>" || j.Approved.Value("CONDUCTOR") != "" || j.Approved.Value("COMPOSER") != "" || len(j.Roles) != 0 || len(j.Approved.Verified) != 0 {
		t.Fatal("independent work choice lost or approved roles or identifiers")
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Work &lt;booklet&gt;") || !strings.Contains(page, "Only WORK was selected") || !strings.Contains(page, "Work &lt;title&gt;") {
		t.Fatal("durable escaped work evidence missing")
	}
	work := j.Work
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	refresh.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/refresh", refresh, ""); w.Code != 303 {
		t.Fatal("later role preview", w.Code)
	}
	j, _ = s.Get(1)
	refresh.Set("revision", strconv.Itoa(j.Revision))
	refresh.Set("preview", strconv.Itoa(j.Refresh.Number))
	refresh.Set("field", "CONDUCTOR")
	refresh.Set("note", "Role <booklet>")
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 303 {
		t.Fatal("independent role approval", w.Code)
	}
	j, _ = s.Get(1)
	if j.Approved.Value("CONDUCTOR") != "Conductor <credit>" || len(j.Roles) != 1 || j.Roles["CONDUCTOR"].Note != "Role <booklet>" || !reflect.DeepEqual(j.Work, work) {
		t.Fatal("role approval changed independent work decision")
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Role &lt;booklet&gt;") || !strings.Contains(page, "Only CONDUCTOR was selected") || !strings.Contains(page, "Only WORK was selected") {
		t.Fatal("separate relationship evidence missing")
	}
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	// A second genuine approval keeps a manual title and only the separately
	// reviewed MusicBrainz outcome as relationship authority.
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "Manual.flac"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(2)
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(2)
	manual := url.Values{"csrf": {form.Get("csrf")}, "id": {"2"}, "revision": {strconv.Itoa(j.Revision)}, flow.TitleOrderField: {strings.Join(s.Settings().Priority, "|")}, "title_note": {"Independent <identity>"}, "confirm_title": {"yes"}, "note": {"Same exact edition and performance"}, "accept": {"yes"}, "complete": {"yes"}, "profile": {"0"}}
	for _, key := range flow.Core {
		manual.Set(key, j.Shown(key))
	}
	manual.Set("TITLE", "Manual <title>")
	for _, tag := range j.IdentifierTags() {
		manual.Set("identifier:"+tag.Key, "omit")
	}
	if w := request("POST", "/review/title", manual, ""); w.Code != 303 {
		t.Fatal("separate identity review", w.Code, w.Body.String())
	}
	j, _ = s.Get(2)
	manual.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/approve", manual, ""); w.Code != 303 {
		t.Fatal("manual title approval", w.Code, w.Body.String())
	}
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(2)
	resolution := j.TitleResolution
	page = request("GET", "/refresh?id=2", nil, "").Body.String()
	for _, want := range []string{"Manual &lt;title&gt;", "Saved MusicBrainz relationship identity", "Independent &lt;identity&gt;", mbRelease, mbTrack, mbRecording, "MusicBrainz title refresh is unavailable", "does not select the title or approve any returned role"} {
		if !strings.Contains(page, want) {
			t.Fatal("independent identity display missing", want)
		}
	}
	if j.Title != nil || strings.Contains(page, `id="refresh-title-button"`) {
		t.Fatal("relationship authority granted title refresh")
	}
	refresh = url.Values{"csrf": {form.Get("csrf")}, "id": {"2"}, "revision": {strconv.Itoa(j.Revision)}, "provider": {"MusicBrainz relationships"}}
	if w := request("POST", "/refresh", refresh, ""); w.Code != 303 {
		t.Fatal("manual-title relationship preview", w.Code)
	}
	j, _ = s.Get(2)
	page = request("GET", "/refresh?id=2", nil, "").Body.String()
	if !strings.Contains(page, `for="apply-WORK"`) || strings.Contains(page, `type="checkbox" checked`) || strings.Contains(page, `id="apply-TITLE"`) {
		t.Fatal("relationship preview selected fields or offered title")
	}
	refresh.Set("revision", strconv.Itoa(j.Revision))
	refresh.Set("preview", strconv.Itoa(j.Refresh.Number))
	refresh.Set("field", "WORK")
	refresh.Set("note", "Separate <work> evidence")
	refresh.Set("accept", "yes")
	for _, tc := range []struct {
		key, value, origin string
		status             int
	}{
		{"note", "", "", 400}, {"accept", "", "", 400}, {"field", "TITLE", "", 400},
		{"provider", "MusicBrainz", "", 400}, {"csrf", "forged", "", 403},
		{"csrf", refresh.Get("csrf"), "https://untrusted.invalid", 403},
	} {
		bad, _ := url.ParseQuery(refresh.Encode())
		bad.Set(tc.key, tc.value)
		w := request("POST", "/refresh/apply", bad, tc.origin)
		if w.Code != tc.status {
			t.Fatal("unprotected independent relationship choice", tc.key, w.Code)
		}
		if got, _ := s.Get(2); !reflect.DeepEqual(got, j) {
			t.Fatal("refused relationship request changed approval")
		}
		if tc.key == "accept" && (!strings.Contains(w.Body.String(), "Separate &lt;work&gt; evidence") || !strings.Contains(w.Body.String(), `href="#accept"`)) {
			t.Fatal("separate consent error lost escaped evidence or control link")
		}
	}
	if w := request("POST", "/refresh/apply", refresh, ""); w.Code != 303 {
		t.Fatal("manual-title relationship approval", w.Code, w.Body.String())
	}
	j, _ = s.Get(2)
	if j.Approved.Value("TITLE") != "Manual <title>" || !reflect.DeepEqual(j.TitleResolution, resolution) || j.Approved.Value("WORK") != "Work <title>" || j.Title != nil || len(j.Roles) != 0 {
		t.Fatal("relationship approval changed manual title authority or approved roles")
	}
}
