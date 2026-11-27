package web

import (
	"bytes"
	"fmt"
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
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestReleaseReuseProtectedOrdinaryForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		path := filepath.Join(input, fmt.Sprintf("%d.flac", i))
		if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=10", "-ac", "2", path).CombinedOutput(); err != nil {
			t.Fatal(string(b), err)
		}
		tags := map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}, "ALBUM": {"Imported <album>"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {fmt.Sprintf("%d/2", i)}, "COMMENT": {"Reference <123>"}, "URL": {"https://example.invalid/reference"}}
		if i == 2 {
			tags["MUSICBRAINZ_ALBUMID"], tags["MUSICBRAINZ_RELEASETRACKID"], tags["MUSICBRAINZ_TRACKID"] = []string{mbRelease}, []string{mbTrack}, []string{mbRecording}
		}
		if err := taglib.WriteTags(path, tags, taglib.Clear); err != nil {
			t.Fatal(err)
		}
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Get(1)
	m := a.Proposed
	m.Tags["ALBUM"], m.Tags["ALBUMARTIST"] = []string{"Accepted <album>"}, []string{"Credit B", "Credit A"}
	if err = s.Approve(a.ID, a.Revision, m, "Booklet", false, false, false, true, a.Profile); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	a, _ = s.Get(1)
	j, _ := s.Get(2)
	if err = s.Join([]int64{a.ID, j.ID}, map[int64]int{a.ID: a.Revision, j.ID: j.Revision}, true, "Exact <edition>"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/lookup" {
			w.Write([]byte(`{"status":"ok","results":[{"id":"44444444-4444-4444-8444-444444444444","score":0.9,"recordings":[{"id":"` + mbRecording + `"}]}]}`))
		} else {
			w.Write([]byte(`{"id":"` + mbRelease + `","title":"Edition","media":[{"position":1,"track-count":2,"tracks":[{"id":"` + mbTrack + `","title":"Song","position":2,"length":10000,"recording":{"id":"` + mbRecording + `","title":"Song"}}]}]}`))
		}
	}))
	defer provider.Close()
	s.MusicBrainz.Base, s.AcoustID.Base = provider.URL, provider.URL
	if err := s.AcoustID.SetKey("synthetic-test-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(2)
	if err := s.CheckFingerprint(t.Context(), j.ID, j.Revision, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(2)
	savedBrainz, savedFingerprint := *j.MusicBrainz, *j.AcoustID
	original, err := os.ReadFile(filepath.Join(input, j.Source))
	if err != nil {
		t.Fatal(err)
	}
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
	if w := request("POST", "/review/release-values", nil, ""); w.Code != 401 {
		t.Fatal("release action lacked authentication")
	}
	hidden := func(body, name string) string {
		t.Helper()
		v := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(body)
		if len(v) != 2 {
			t.Fatal("missing ordinary field", name)
		}
		return html.UnescapeString(v[1])
	}
	page := request("GET", "/login", nil, "").Body.String()
	if w := request("POST", "/login", url.Values{"csrf": {hidden(page, "csrf")}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	page = request("GET", "/review?id=2", nil, "").Body.String()
	for _, want := range []string{"Imported &lt;album&gt;", "Accepted &lt;album&gt;", "Exact &lt;edition&gt;", "manual", "revision", "Correction history has no historical tag values"} {
		if !strings.Contains(page, want) {
			t.Fatal("missing comparison or honest provenance", want)
		}
	}
	for _, key := range []string{"ALBUM", "ALBUMARTIST"} {
		control := regexp.MustCompile(`<input[^>]*id="release-` + key + `"[^>]*>`).FindString(page)
		if control == "" || strings.Contains(control, "checked") || strings.Contains(control, "required") {
			t.Fatal("missing independent unchecked choice", key)
		}
	}
	form := classicalApprovalForm(t, page)
	if form.Get("classification_source") != j.SourceHash || !strings.Contains(page, `name="release_action" value="select" formaction="/review/release-values"`) {
		t.Fatal("missing rendered classification fields or release save button")
	}
	form.Set("release_action", "select")
	form["release_field"] = []string{"ALBUM", "ALBUMARTIST"}
	form.Set("note", "Identity <evidence>")
	form.Set("profile", "7")
	form.Set("designation:COMMENT", "uncertain")
	form.Set("designation:URL", "verify")
	form.Set("identifier_note", "Reference <script>evidence</script>")
	form.Set("relationship_note", "Unsaved <credits>")
	form.Set("instrumental_note", "Unsaved <instrumental>")
	for _, tag := range j.IdentifierTags() {
		form.Set("identifier:"+tag.Key, "omit")
	}
	form.Set("keep_musicbrainz", "yes")
	form.Set("keep_acoustid", "yes")
	form.Set("TITLE", "Manual <title>")
	for _, tc := range []struct {
		key    string
		values []string
		status int
		origin string
	}{
		{"csrf", []string{"forged"}, 403, ""}, {"csrf", form["csrf"], 403, "https://untrusted.invalid"},
		{"release_field", nil, 400, ""}, {"release_field", []string{"TITLE"}, 400, ""}, {"release_field", []string{"ALBUM", "ALBUM"}, 400, ""},
		{"release_token", []string{"stale"}, 400, ""}, {"release_source", []string{"stale"}, 400, ""}, {"revision", []string{"0"}, 400, ""},
		{"revision", []string{strconv.Itoa(j.Revision), strconv.Itoa(j.Revision)}, 400, ""}, {"ALBUM", []string{"Manual conflict"}, 400, ""}, {"ALBUM", []string{"one", "two"}, 400, ""},
		{"release_unknown", []string{"inject"}, 400, ""}, {"review_unknown", []string{"inject"}, 400, ""},
		{"classification_action", []string{"save"}, 400, ""}, {"classification_note", []string{"one", "two"}, 400, ""},
		{"release_action", []string{"select", "discard"}, 400, ""}, {"release_token", []string{"one", "two"}, 400, ""},
		{"designation:ALBUM", []string{"uncertain"}, 400, ""}, {"identifier_note", []string{"one", "two"}, 400, ""},
		{"keep_musicbrainz", []string{"yes", "yes"}, 400, ""}, {"keep_acoustid", []string{"yes", "yes"}, 400, ""},
		{"note", []string{strings.Repeat("x", 129<<10)}, 400, ""},
	} {
		trial, _ := url.ParseQuery(form.Encode())
		trial[tc.key] = tc.values
		w := request("POST", "/review/release-values", trial, tc.origin)
		if w.Code != tc.status {
			t.Fatal(tc.key, w.Code, w.Body.String())
		}
		got, _ := s.Get(j.ID)
		if !reflect.DeepEqual(got, j) {
			t.Fatal("rejected form changed state", tc.key)
		}
		if tc.key == "release_field" && len(tc.values) == 0 {
			body := w.Body.String()
			group := regexp.MustCompile(`<fieldset[^>]*id="release-fields"[^>]*>`).FindString(body)
			if !strings.Contains(body, `href="#release-fields"`) || !strings.Contains(group, `aria-describedby="release-fields-error"`) || !strings.Contains(group, `aria-invalid="true"`) || !strings.Contains(body, `id="release-fields-error">Choose at least one release field`) {
				t.Error("empty release selection has no linked group error")
			}
		}
		if tc.key == "release_field" && len(tc.values) == 0 {
			if got := evidenceRetention(w.Body.String()); got.Get("keep_musicbrainz") != "yes" || got.Get("keep_acoustid") != "yes" {
				t.Error("rejected release action lost evidence-retention choices")
			}
		}
		if tc.key == "release_source" || tc.key == "revision" || strings.HasPrefix(tc.key, "keep_") {
			body := w.Body.String()
			if len(evidenceRetention(body)) != 0 || !strings.Contains(body, "<dt class=\"path\">keep_musicbrainz</dt>") || !strings.Contains(body, "<dt class=\"path\">keep_acoustid</dt>") {
				t.Error("stale release evidence-retention choices were attached or lost")
			}
		}
		if tc.status == 400 && tc.key != "note" && tc.key != "identifier_note" {
			if !strings.Contains(w.Body.String(), "Reference &lt;script&gt;evidence&lt;/script&gt;") || strings.Contains(w.Body.String(), "<script>evidence</script>") {
				t.Fatal("failed action lost or failed to escape optional evidence", tc.key)
			}
		}
	}
	// A missing profile stays missing after a rejected unapproved action;
	// it must not become the current Settings default on the returned form.
	trial, _ := url.ParseQuery(form.Encode())
	trial.Del("profile")
	trial.Del("release_field")
	w := request("POST", "/review/release-values", trial, "")
	selector := regexp.MustCompile(`(?s)<select[^>]*name="profile"[^>]*>(.*?)</select>`)
	if w.Code != 400 || strings.Contains(selector.FindString(w.Body.String()), " selected") {
		t.Fatal("missing profile replaced by a default", w.Code)
	}
	for _, key := range []string{"keep_musicbrainz", "keep_acoustid"} {
		one, _ := url.ParseQuery(trial.Encode())
		one.Del("keep_musicbrainz")
		one.Del("keep_acoustid")
		one.Set(key, "yes")
		w = request("POST", "/review/release-values", one, "")
		if w.Code != 400 || !reflect.DeepEqual(evidenceRetention(w.Body.String()), url.Values{key: {"yes"}}) {
			t.Fatal("evidence-retention choices are not independent", key)
		}
	}
	w = request("POST", "/review/release-values", form, "")
	if w.Code != 200 {
		t.Fatal("selection", w.Code, w.Body.String())
	}
	j, _ = s.Get(j.ID)
	if j.Approved != nil || j.State != "review" || j.DraftRelease == nil || j.Shown("TITLE") != "Manual <title>" || j.Proposed.Designated != nil || j.Proposed.Verified != nil {
		t.Fatal("selection approved, lost edits or saved optional decisions")
	}
	body := w.Body.String()
	// Follow the returned ordinary fields, including unsaved tag choices and
	// evidence. A redirect or reset here would silently change final approval.
	readReview := func(body string) {
		kept := evidenceRetention(body)
		for _, key := range []string{"keep_musicbrainz", "keep_acoustid"} {
			if kept.Get(key) != "yes" {
				t.Fatal("release action lost evidence-retention choice", key)
			}
			form.Set(key, kept.Get(key))
		}
		if !reflect.DeepEqual(*j.MusicBrainz, savedBrainz) || !reflect.DeepEqual(*j.AcoustID, savedFingerprint) {
			t.Fatal("release action changed or accepted provider checks")
		}
		form.Set("revision", hidden(body, "revision"))
		for _, key := range flow.Core {
			v := regexp.MustCompile(`(?s)<textarea[^>]*name="` + key + `"[^>]*>(.*?)</textarea>`).FindStringSubmatch(body)
			if len(v) != 2 {
				t.Fatal("missing core control", key)
			}
			form.Set(key, html.UnescapeString(v[1]))
		}
	}
	readReview(body)
	for _, key := range []string{"COMMENT", "URL"} {
		control := regexp.MustCompile(`(?s)<select[^>]*name="designation:` + key + `"[^>]*>(.*?)</select>`).FindStringSubmatch(body)
		if len(control) != 2 {
			t.Fatal("lost optional control", key)
		}
		selected := regexp.MustCompile(`<option value="([^"]*)"[^>]*selected`).FindStringSubmatch(control[1])
		if len(selected) != 2 || selected[1] != form.Get("designation:"+key) {
			t.Fatal("reset unsaved designation", key)
		}
	}
	for _, key := range []string{"identifier_note", "relationship_note", "instrumental_note"} {
		v := regexp.MustCompile(`(?s)<textarea[^>]*name="` + key + `"[^>]*>(.*?)</textarea>`).FindStringSubmatch(body)
		if len(v) != 2 || html.UnescapeString(v[1]) != form.Get(key) {
			t.Fatal("lost unsaved evidence", key)
		}
	}
	profile := regexp.MustCompile(`(?s)<select[^>]*name="profile"[^>]*>(.*?)</select>`).FindString(body)
	if !strings.Contains(profile, `value="7" selected`) {
		t.Fatal("lost profile")
	}
	if !strings.Contains(body, `name="release_action" value="discard" formaction="/review/release-values"`) {
		t.Fatal("missing rendered release discard button")
	}
	discard := classicalApprovalForm(t, body)
	discard.Set("release_action", "discard")
	w = request("POST", "/review/release-values", discard, "")
	j, _ = s.Get(j.ID)
	if w.Code != 200 || j.DraftRelease != nil || j.Shown("TITLE") != "Manual <title>" || !strings.Contains(w.Body.String(), "Reference &lt;script&gt;evidence&lt;/script&gt;") {
		t.Fatal("discard lost review edits or evidence", w.Code)
	}
	readReview(w.Body.String())
	form.Set("release_token", hidden(w.Body.String(), "release_token"))
	form.Set("release_action", "select")
	form.Del("profile")
	w = request("POST", "/review/release-values", form, "")
	if w.Code != 200 || strings.Contains(selector.FindString(w.Body.String()), " selected") {
		t.Fatal("new selection supplied a missing profile", w.Code)
	}
	readReview(w.Body.String())
	form.Set("profile", "7")
	j, _ = s.Get(j.ID)
	if w = request("POST", "/approve", form, ""); w.Code != 400 {
		t.Fatal("release consent replaced final approval consent")
	}

	if w = request("POST", "/approve", form, ""); w.Code != 400 {
		t.Fatal("release consent replaced import completion")
	}
	form.Set("complete", "yes")
	if w = request("POST", "/approve", form, ""); w.Code != 303 {
		t.Fatal("separate approval", w.Code, w.Body.String())
	}
	approved, _ := s.Get(j.ID)
	savedBrainz.Accepted, savedFingerprint.Accepted = true, true
	if !reflect.DeepEqual(approved.MusicBrainz, &savedBrainz) || !reflect.DeepEqual(approved.AcoustID, &savedFingerprint) {
		t.Fatal("final approval lost the exact retained provider checks")
	}
	if approved.Approved.Designated["COMMENT"] != "uncertain" || approved.Approved.Designated["URL"] != "identifier" || approved.Approved.Verified["URL"].Evidence != form.Get("identifier_note") || approved.Profile != 7 || approved.FieldSources["ALBUM"] != "release member" {
		t.Fatal("final approval lost retained decisions")
	}
	// A stale tab cannot attach its unsaved decisions to the new approval.
	if w = request("POST", "/review/release-values", form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted tag choices — not restored") || !strings.Contains(w.Body.String(), "Unsaved &lt;credits&gt;") {
		t.Fatal("stale tab lost evidence", w.Code)
	}
	got, _ := s.Get(j.ID)
	if !reflect.DeepEqual(got, approved) {
		t.Fatal("stale form mutated approval")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(j.ID)
	if got.State != "published" {
		t.Fatal(got.State, got.Message)
	}
	for _, owned := range got.Owned {
		if strings.HasSuffix(owned.Path, ".m4a") {
			tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, owned.Path))
			if err != nil || !reflect.DeepEqual(tags["ALBUM"], []string{"Accepted <album>"}) || !reflect.DeepEqual(tags["ALBUMARTIST"], []string{"Credit B", "Credit A"}) || len(tags["COMMENT"]) != 0 || len(tags["URL"]) != 1 {
				t.Fatal("published values or omission differ", tags, err)
			}
		}
	}
	if after, err := os.ReadFile(filepath.Join(input, j.Source)); err != nil || !bytes.Equal(after, original) {
		t.Fatal("source bytes changed", err)
	}
}
