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

// evidenceRetention reads only checked ordinary form controls, not submitted
// values displayed as read-only evidence after a stale request.
func evidenceRetention(body string) url.Values {
	values := url.Values{}
	for _, key := range []string{"keep_musicbrainz", "keep_acoustid"} {
		control := regexp.MustCompile(`<input[^>]*name="` + key + `"[^>]*>`).FindString(body)
		if strings.Contains(control, "checked") {
			values.Set(key, "yes")
		}
	}
	return values
}

func TestRelationshipDraftProtectedOrdinaryForm(t *testing.T) {
	for _, identity := range []string{"first", "different"} {
		t.Run(identity, func(t *testing.T) { relationshipDraftForm(t, identity == "different") })
	}
}

func TestChangedSourceShowsUnsupportedHistoricalWork(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	// The earlier conductor choice retained the qualified work as context.
	// That work was never an approved field for either source.
	_, err := f.db.Exec(`UPDATE jobs SET body=json_set(body,
		'$.Approved', json_extract(body,'$.Proposed'), '$.ApprovedSourceHash','previous-version',
		'$.NewIdentity',json_extract(body,'$.SourceHash'), '$.Roles',json(?)) WHERE id=?`,
		`{"CONDUCTOR":{"Note":"Earlier conductor credit","Evidence":{"Work":{"Status":"unsupported","Reason":"Qualified historical performance"},"Works":[{"Type":"performance","Attributes":["partial"],"Work":{"Title":"Earlier <work>"}}]}}}`, f.job.ID)
	if err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "")
	if page.Code != http.StatusOK {
		t.Fatal(page.Code)
	}
	for _, want := range []string{"belong to the earlier approval", "Qualified historical performance", "Earlier &lt;work&gt;", "Qualifiers: partial"} {
		if !strings.Contains(page.Body.String(), want) {
			t.Fatal("missing historical relationship evidence", want)
		}
	}
	if strings.Contains(page.Body.String(), `aria-label="Saved work decision"`) {
		t.Fatal("earlier conductor context was displayed as an approved work")
	}
}

func relationshipDraftForm(t *testing.T, different bool) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(input, "Song.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=10", "-ac", "2", src).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	tags := map[string][]string{"TITLE": {"Imported title"}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/1"},
		"MUSICBRAINZ_ALBUMID": {mbRelease}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}, "WORK": {"Imported <work>"}, "COMPOSER": {"Imported <composer>"}, "CONDUCTOR": {"Imported <conductor>"}}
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
	if different {
		j, _ := s.Get(1)
		if err := s.Approve(j.ID, j.Revision, j.Proposed, "Earlier recording", false, false, false, true, j.Profile); err != nil {
			t.Fatal(err)
		}
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatal("earlier publication", err)
		}
		tags["MUSICBRAINZ_TRACKID"] = []string{"88888888-8888-4888-8888-888888888888"}
		if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		j, _ = s.Get(1)
		if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different <recording>"); err != nil {
			t.Fatal(err)
		}
	}
	recording := tags["MUSICBRAINZ_TRACKID"][0]
	initial, _ := s.Get(1)
	var calls, providerAction atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/lookup" {
			w.Write([]byte(`{"status":"ok","results":[{"id":"44444444-4444-4444-8444-444444444444","score":0.9,"recordings":[{"id":"` + recording + `"}]}]}`))
			return
		}
		calls.Add(1)
		if action := providerAction.Load(); action != 0 {
			if action == 2 {
				current, err := s.Get(1)
				if err == nil {
					err = s.SaveDraft(current.ID, current.Revision, map[string]string{"ALBUM": "Concurrent album", flow.NoteField: "Concurrent note"})
				}
				if err != nil {
					t.Error(err)
				}
			}
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.Contains(r.URL.Path, "/recording/") {
			w.Write([]byte(`{"id":"` + recording + `","title":"Recording <title>","relations":[{"type":"performance","type-id":"a3005666-a872-32c3-ad06-98af558e99b0","direction":"forward","target-type":"work","attributes":[],"work":{"id":"44444444-4444-4444-8444-444444444444","title":"Work <title>","relations":[{"type":"composer","type-id":"d59d99ea-23d4-4a80-b066-edca32ee158f","direction":"backward","target-type":"artist","target-credit":"Composer <credit>","attributes":[],"artist":{"id":"55555555-5555-4555-8555-555555555555","name":"Composer"}}]}},{"type":"conductor","type-id":"234670ce-5f22-4fd0-921b-ef1662695c5d","direction":"backward","target-type":"artist","target-credit":"Conductor <credit>","attributes":[],"artist":{"id":"66666666-6666-4666-8666-666666666666","name":"Conductor"}}]}`))
		} else {
			w.Write([]byte(`{"id":"` + mbRelease + `","title":"Edition","media":[{"position":1,"track-count":1,"tracks":[{"id":"` + mbTrack + `","title":"Original <title>","position":1,"length":10000,"recording":{"id":"` + recording + `","title":"Recording title"}}]}]}`))
		}
	}))
	defer provider.Close()
	s.MusicBrainz.Base, s.AcoustID.Base = provider.URL, provider.URL
	if err := s.AcoustID.SetKey("synthetic-test-key"); err != nil {
		t.Fatal(err)
	}
	j, _ := s.Get(1)
	if err := s.CheckFingerprint(t.Context(), j.ID, j.Revision, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, false); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	savedBrainz, savedFingerprint := *j.MusicBrainz, *j.AcoustID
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
	if w := request("POST", "/review/relationships", nil, ""); w.Code != 401 {
		t.Fatal("unprotected relationship action")
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil, "").Body.String()
	if w := request("POST", "/login", url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "password": {"synthetic-password-for-tests"}}, ""); w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if strings.Contains(page, `formaction="/review/relationships"`) {
		t.Fatal("lookup alone offered relationship authority")
	}
	if different && (!strings.Contains(page, "earlier approval") || strings.Contains(page, `name="release_source"`) || !strings.Contains(page, `name="instrumental_source"`)) {
		t.Fatal("different-identity scope is missing or extended release reuse")
	}
	form := url.Values{"csrf": {token.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "relationship_source": {j.SourceHash}, "relationship_action": {"preview"}, "note": {"Identity <note>"}, "title_note": {"Exact edition <identity> and original title"}, flow.TitleOrderField: {strings.Join(s.Settings().Priority, "|")}}
	for _, key := range flow.Core {
		form.Set(key, j.Shown(key))
	}
	for _, tag := range j.IdentifierTags() {
		form.Set("identifier:"+tag.Key, "omit")
	}
	for _, tag := range j.OptionalTags() {
		if tag.Blocked == "" {
			form.Set("designation:"+tag.Key, "keep")
		}
	}
	form.Set("identifier_note", "")
	form.Set("keep_musicbrainz", "yes")
	form.Set("keep_acoustid", "yes")
	form.Set("TITLE", "Manual <title>")
	if w := request("POST", "/review/title", form, ""); w.Code != 303 {
		t.Fatal("review title", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	form.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/review/relationships", form, ""); w.Code != 200 {
		t.Fatal("preview", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	page = request("GET", "/review?id=1", nil, "").Body.String()
	for _, want := range []string{"Imported &lt;composer&gt;", "Imported &lt;conductor&gt;", "Imported &lt;work&gt;", "Composer &lt;credit&gt;", "Conductor &lt;credit&gt;", "Work &lt;title&gt;", "Exact edition &lt;identity&gt;", `name="relationship_preview"`, `for="relationship-note"`} {
		if !strings.Contains(page, want) {
			t.Fatal("missing escaped comparison or ordinary control", want)
		}
	}
	for _, key := range []string{"COMPOSER", "CONDUCTOR", "WORK"} {
		control := regexp.MustCompile(`<input[^>]*id="relationship-` + key + `"[^>]*>`).FindString(page)
		if control == "" || strings.Contains(control, "checked") || strings.Contains(control, "required") {
			t.Fatal("missing or preselected relationship choice", key)
		}
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("relationship_preview", strconv.Itoa(j.RelationshipPreview.Revision))
	form.Set("relationship_action", "select")
	form.Set("relationship_note", "Booklet <script>alert(1)</script>")

	form.Set("relationship_field", "WORK")
	for _, tc := range []struct {
		key, value, origin string
		repeated           bool
		status             int
	}{
		{"csrf", "forged", "", false, 403}, {"csrf", form.Get("csrf"), "https://untrusted.invalid", false, 403},
		{"relationship_note", "", "", false, 400}, {"relationship_note", "duplicate", "", true, 400},
		{"relationship_field", "ARTIST", "", false, 400}, {"relationship_field", "WORK", "", true, 400},
		{"designation:WORK", "uncertain", "", false, 400}, {"designation:WORK", "identifier", "", false, 400}, {"designation:WORK", "verify", "", false, 400},
		{"relationship_preview", "0", "", false, 400}, {"relationship_source", "old", "", false, 400}, {"revision", "0", "", false, 400},
		{"revision", form.Get("revision"), "", true, 400}, {"TITLE", "Other", "", true, 400},
	} {
		trial, _ := url.ParseQuery(form.Encode())
		if tc.repeated {
			trial.Add(tc.key, tc.value)
		} else {
			trial.Set(tc.key, tc.value)
		}
		w := request("POST", "/review/relationships", trial, tc.origin)
		if w.Code != tc.status {
			t.Fatal(tc, w.Code, w.Body.String())
		}
		got, _ := s.Get(1)
		if !reflect.DeepEqual(got, j) || calls.Load() != 3 {
			t.Fatal("rejected selection changed state or asked provider")
		}
		if tc.status == 400 {
			body := w.Body.String()
			if strings.Contains(body, "<script>alert(1)</script>") || !strings.Contains(body, ">Manual &lt;title&gt;</textarea>") {
				t.Fatal("rejection lost escaped edits")
			}
			if tc.key == "relationship_note" && !strings.Contains(body, `href="#relationship-note"`) {
				t.Fatal("evidence error has no link")
			}
			work := regexp.MustCompile(`<input[^>]*id="relationship-WORK"[^>]*>`).FindString(body)
			if tc.key == "relationship_note" && !strings.Contains(work, "checked") {
				t.Fatal("current rejected selection lost its independent choice")
			}
			if tc.key == "revision" && tc.value == "0" && strings.Contains(work, "checked") {
				t.Fatal("stale selection moved to a new revision")
			}
		}
	}
	// Follow the returned ordinary controls, rather than resubmitting the old
	// request. Otherwise a reset select can hide the contradictory retry bug.
	readTagInputs := func(body string, values url.Values) {
		t.Helper()
		for _, match := range regexp.MustCompile(`(?s)<select[^>]*name="(designation:[^"]+)"[^>]*>(.*?)</select>`).FindAllStringSubmatch(body, -1) {
			choice := regexp.MustCompile(`<option value="([^"]*)"[^>]*selected`).FindStringSubmatch(match[2])
			if len(choice) != 2 {
				t.Fatal("optional control has no explicit choice", match[1])
			}
			values.Set(html.UnescapeString(match[1]), html.UnescapeString(choice[1]))
		}
		for _, match := range regexp.MustCompile(`<input[^>]*name="(identifier:[^"]+)"[^>]*value="([^"]*)"[^>]*checked`).FindAllStringSubmatch(body, -1) {
			values.Set(html.UnescapeString(match[1]), html.UnescapeString(match[2]))
		}
		note := regexp.MustCompile(`(?s)<textarea[^>]*name="identifier_note"[^>]*>(.*?)</textarea>`).FindStringSubmatch(body)
		if len(note) != 2 {
			t.Fatal("missing identifier evidence control")
		}
		values.Set("identifier_note", html.UnescapeString(note[1]))
		kept := evidenceRetention(body)
		for _, key := range []string{"keep_musicbrainz", "keep_acoustid"} {
			values.Del(key)
			if kept.Get(key) == "yes" {
				values.Set(key, "yes")
			}
		}
	}
	trial, _ := url.ParseQuery(form.Encode())
	trial.Set("designation:WORK", "uncertain")
	trial.Set("designation:COMPOSER", "identifier")
	trial.Set("designation:CONDUCTOR", "verify")
	trial.Set("profile", "7")
	trial.Set("identifier:MUSICBRAINZ_TRACKID", "verify")
	trial.Set("identifier_note", "Identifier <script>evidence</script>")
	assertTagInputs := func(body string, want url.Values) {
		t.Helper()
		got := url.Values{}
		readTagInputs(body, got)
		for _, key := range []string{"designation:WORK", "designation:COMPOSER", "designation:CONDUCTOR", "identifier:MUSICBRAINZ_TRACKID", "identifier_note", "keep_musicbrainz", "keep_acoustid"} {
			if got.Get(key) != want.Get(key) {
				t.Fatal("lost submitted tag input", key, got.Get(key), want.Get(key))
			}
		}
		if strings.Contains(body, "<script>evidence</script>") {
			t.Fatal("identifier evidence not escaped")
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		w := request("POST", "/review/relationships", trial, "")
		if w.Code != 400 {
			t.Fatal("contradictory retry selected WORK", w.Code)
		}
		assertTagInputs(w.Body.String(), trial)
		readTagInputs(w.Body.String(), trial)
		got, _ := s.Get(1)
		if !reflect.DeepEqual(j, got) {
			t.Fatal("contradictory retry changed state")
		}
	}
	// An explicit change to WORK resolves its conflict. The unrelated composer
	// designation and recording verification remain unsaved on every success.
	trial.Set("designation:WORK", "keep")
	for _, action := range []string{"select", "discard", "preview"} {
		trial.Set("relationship_action", action)
		w := request("POST", "/review/relationships", trial, "")
		if w.Code != 200 || w.Header().Get("Location") != "" {
			t.Fatal("relationship action lost its returned form", action, w.Code, w.Body.String())
		}
		assertTagInputs(w.Body.String(), trial)
		readTagInputs(w.Body.String(), trial)
		j, _ = s.Get(1)
		if !reflect.DeepEqual(j.Approved, initial.Approved) || len(j.Proposed.Designated) != 0 || len(j.Proposed.Verified) != 0 || !reflect.DeepEqual(j.Proposed.Tags, tags) || !reflect.DeepEqual(j.MusicBrainz, &savedBrainz) || !reflect.DeepEqual(j.AcoustID, &savedFingerprint) {
			t.Fatal("form retention saved tag decisions or accepted provider checks")
		}
		revision := regexp.MustCompile(`name="revision" value="([0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(revision) != 2 || revision[1] != strconv.Itoa(j.Revision) || !strings.Contains(w.Body.String(), `<form method="post" action="/approve"`) || !strings.Contains(w.Body.String(), `<option value="7" selected>`) {
			t.Fatal("success lost the ordinary form, current revision or output choice", action)
		}
		trial.Set("revision", revision[1])
		if j.RelationshipPreview != nil {
			trial.Set("relationship_preview", strconv.Itoa(j.RelationshipPreview.Revision))
		}
	}
	// A failed provider request saves its failure and advances the review. Only
	// that action's own revision can retain inputs; a concurrent edit cannot.
	for _, action := range []int32{1, 2} {
		providerAction.Store(action)
		trial.Set("ALBUM", "Submitted <album>")
		w := request("POST", "/review/relationships", trial, "")
		providerAction.Store(0)
		if w.Code != 400 {
			t.Fatal("provider failure accepted", w.Code)
		}
		j, _ = s.Get(1)
		if action == 1 {
			assertTagInputs(w.Body.String(), trial)
			if !strings.Contains(w.Body.String(), `name="revision" value="`+strconv.Itoa(j.Revision)+`"`) || !strings.Contains(w.Body.String(), ">Submitted &lt;album&gt;</textarea>") {
				t.Fatal("failed preview lost current revision or edits")
			}
		} else {
			body := w.Body.String()
			if !strings.Contains(body, "Submitted &lt;album&gt;") || !strings.Contains(body, ">Concurrent album</textarea>") || strings.Contains(body, ">Submitted &lt;album&gt;</textarea>") || !strings.Contains(body, "Identifier &lt;script&gt;evidence&lt;/script&gt;") {
				t.Fatal("late preview attached or lost stale inputs")
			}
			got := url.Values{}
			readTagInputs(body, got)
			if len(evidenceRetention(body)) != 0 || !strings.Contains(body, "<dt class=\"path\">keep_musicbrainz</dt>") || !strings.Contains(body, "<dt class=\"path\">keep_acoustid</dt>") {
				t.Fatal("late preview attached or lost evidence-retention choices")
			}
			if got.Get("identifier_note") != "" || got.Get("designation:COMPOSER") != "keep" {
				t.Fatal("late preview attached tag inputs to a concurrent review")
			}
		}
		if !reflect.DeepEqual(j.Approved, initial.Approved) || len(j.Proposed.Designated) != 0 || len(j.Proposed.Verified) != 0 {
			t.Fatal("failed preview saved tag decisions")
		}
		trial.Set("revision", strconv.Itoa(j.Revision))
	}
	if w := request("POST", "/review/relationships", trial, ""); w.Code != 200 {
		t.Fatal("fresh preview after failures", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	trial.Set("revision", strconv.Itoa(j.Revision))
	trial.Set("relationship_preview", strconv.Itoa(j.RelationshipPreview.Revision))
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("relationship_preview", strconv.Itoa(j.RelationshipPreview.Revision))
	// A changed or malformed request stays visible only as unbound text. It
	// must not fill the newer form's controls or regain a relationship choice.
	bytes, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"revision", "source-version", "source-bytes", "repeated-note", "repeated-designation", "repeated-identifier", "invalid-designation", "forged-tag"} {
		stale, _ := url.ParseQuery(trial.Encode())
		stale.Set("relationship_action", "select")
		stale.Set("ALBUM", "Unsaved <old album>")
		stale.Set("relationship_note", "Unsaved <old credits>")
		switch change {
		case "revision":
			stale.Set("revision", strconv.Itoa(j.Revision-1))
		case "source-version":
			stale.Set("relationship_source", "older")
		case "source-bytes":
			if err := os.WriteFile(src, []byte("unscanned synthetic change"), 0600); err != nil {
				t.Fatal(err)
			}
		case "repeated-note":
			stale.Add("identifier_note", "Second <evidence>")
		case "repeated-designation":
			stale.Add("designation:COMPOSER", "uncertain")
		case "repeated-identifier":
			stale.Add("identifier:MUSICBRAINZ_TRACKID", "omit")
		case "invalid-designation":
			stale.Set("designation:COMPOSER", "<invalid>")
		case "forged-tag":
			stale.Set("designation:<forged>", "uncertain")
		}
		w := request("POST", "/review/relationships", stale, "")
		if change == "source-bytes" {
			if err := os.WriteFile(src, bytes, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted tag choices — not restored") || !strings.Contains(w.Body.String(), "Identifier &lt;script&gt;evidence&lt;/script&gt;") {
			t.Fatal("lost unbound input", change, w.Code)
		}
		if change == "revision" || change == "source-version" || change == "source-bytes" {
			body := w.Body.String()
			if !strings.Contains(body, "Unsaved &lt;old album&gt;") || !strings.Contains(body, "Unsaved &lt;old credits&gt;") || strings.Contains(body, ">Unsaved &lt;old album&gt;</textarea>") || strings.Contains(body, ">Unsaved &lt;old credits&gt;</textarea>") {
				t.Fatal("stale edits were lost or attached to current controls", change)
			}
		}
		gotInputs := url.Values{}
		readTagInputs(w.Body.String(), gotInputs)
		if len(evidenceRetention(w.Body.String())) != 0 || !strings.Contains(w.Body.String(), "<dt class=\"path\">keep_musicbrainz</dt>") || !strings.Contains(w.Body.String(), "<dt class=\"path\">keep_acoustid</dt>") {
			t.Fatal("unbound evidence-retention choices were attached or lost", change)
		}
		if gotInputs.Get("identifier_note") != "" || gotInputs.Get("identifier:MUSICBRAINZ_TRACKID") == "verify" || gotInputs.Get("designation:COMPOSER") != "keep" {
			t.Fatal("unbound inputs populated current controls", change)
		}
		work := regexp.MustCompile(`<input[^>]*id="relationship-WORK"[^>]*>`).FindString(w.Body.String())
		if strings.Contains(work, "checked") {
			t.Fatal("stale relationship choice revived", change)
		}
		got, _ := s.Get(1)
		if !reflect.DeepEqual(got, j) {
			t.Fatal("stale or malformed input mutated state", change)
		}
	}
	form.Set("WORK", "Injected work")
	form.Set("COMPOSER", "Injected composer")
	w := request("POST", "/review/relationships", form, "")
	if w.Code != 200 {
		t.Fatal("selection", w.Code, w.Body.String())
	}
	readTagInputs(w.Body.String(), form)
	if form.Get("keep_musicbrainz") != "yes" || form.Get("keep_acoustid") != "yes" {
		t.Fatal("selection lost evidence-retention choices before approval")
	}
	j, _ = s.Get(1)
	if j.DraftRelationships == nil || !reflect.DeepEqual(j.DraftRelationships.Keys, []string{"WORK"}) || !reflect.DeepEqual(j.Approved, initial.Approved) || !reflect.DeepEqual(j.Proposed.Tags, tags) {
		t.Fatal("selection changed tags or approved")
	}
	page = request("GET", "/review?id=1", nil, "").Body.String()
	if !strings.Contains(page, "Saved selections — UNAPPROVED") || !strings.Contains(page, "Booklet &lt;script&gt;alert(1)&lt;/script&gt;") || strings.Contains(page, `value="verify" checked`) {
		t.Fatal("saved evidence unescaped or identifier verified")
	}
	// Approval ignores optional submitted values and applies only the exact saved WORK.
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("profile", "0")

	if w := request("POST", "/approve", form, ""); w.Code != 400 {
		t.Fatal("evidence retention replaced completed-import consent")
	}
	form.Set("complete", "yes")
	for _, tag := range j.IdentifierTags() {
		form.Set("identifier:"+tag.Key, "omit")
	}
	if w := request("POST", "/approve", form, ""); w.Code != 303 {
		t.Fatal("approval", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	savedBrainz.Accepted, savedFingerprint.Accepted = true, true
	if !reflect.DeepEqual(j.MusicBrainz, &savedBrainz) || !reflect.DeepEqual(j.AcoustID, &savedFingerprint) {
		t.Fatal("final approval lost the exact retained provider checks")
	}
	if j.FieldSources["TITLE"] != "manual" || j.Approved.Value("WORK") != "Work <title>" || j.Approved.Value("COMPOSER") != "Imported <composer>" || j.Work == nil || len(j.Roles) != 0 || len(j.Approved.Verified) != 0 {
		t.Fatal("approval widened selections")
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	if w := request("POST", "/review/relationships", form, ""); w.Code != 400 || !strings.Contains(w.Body.String(), "Submitted relationship evidence — not saved") || !strings.Contains(w.Body.String(), "Booklet &lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatal("late selection lost escaped evidence", w.Code)
	}
}
