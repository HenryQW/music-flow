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
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestTrackCorrectionProtectedOrdinaryForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(input, "track.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", source).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	if err := taglib.WriteTags(source, map[string][]string{"TITLE": {"Saved <title>"}, "ARTIST": {"Credit B", "Credit A"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Album artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}, "COMPOSER": {"Composer"}}, taglib.Clear); err != nil {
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
	if err = s.Approve(j.ID, j.Revision, j.Proposed, "Separate identity note", false, false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	if j.State != "published" {
		t.Fatal(j.Message)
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
	if w := request("GET", "/correct-track?id=1", nil, ""); w.Code != 303 {
		t.Fatal("unprotected correction preview", w.Code)
	}
	if w := request("POST", "/correct-track", nil, ""); w.Code != 401 {
		t.Fatal("unprotected correction action", w.Code)
	}
	w := request("GET", "/login", nil, "")
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}}, "")
	if w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	cookies = w.Result().Cookies()
	w = request("GET", "/jobs", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `href="/outputs?id=1">`+j.Owned[0].Path+`</a>`) {
		t.Fatal("published copy does not link to its owning job's output page", w.Code)
	}
	w = request("GET", "/outputs?id=1", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), j.Source) || !strings.Contains(w.Body.String(), `href="/correct-track?id=1"`) || strings.Contains(w.Body.String(), `action="/outputs/retain"`) {
		t.Fatal("published output does not offer correction through the linked source", w.Code)
	}
	w = request("GET", "/correct-track?id=1", nil, "")
	page := w.Body.String()
	if w.Code != 200 || !strings.Contains(page, "Saved &lt;title&gt;") || strings.Index(page, "Credit B") > strings.Index(page, "Credit A") || !strings.Contains(page, `method="post" action="/correct-track"`) {
		t.Fatal("missing exact saved values or ordinary form", w.Code)
	}
	for _, control := range []string{"correction-select-title", "correction-select-artists"} {
		if !strings.Contains(page, `for="`+control+`"`) || regexp.MustCompile(`id="`+control+`"[^>]*\bchecked\b`).MatchString(page) {
			t.Fatal("missing label or preselected choice/consent", control)
		}
	}
	form := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "TITLE": {"Original <script>title</script>"}, "ARTIST": {"Original B\r\nOriginal A"}, "title": {"yes"}, "artists": {"yes"}, "note": {"Written <script>original credit</script>"}}
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := func() {
		t.Helper()
		got, err := s.Get(j.ID)
		after, historyErr := s.History(j.ID)
		if err != nil || historyErr != nil || !reflect.DeepEqual(got, j) || !reflect.DeepEqual(history, after) {
			t.Fatal("rejected form changed job or History", err, historyErr)
		}
	}
	for _, key := range []string{"csrf", "id", "revision", "TITLE", "ARTIST", "note", "title", "artists"} {
		for _, repeated := range []bool{false, true} {
			if !repeated && (key == "title" || key == "artists") {
				continue
			} // Independent selection is valid.
			bad, _ := url.ParseQuery(form.Encode())
			if repeated {
				bad[key] = append(bad[key], bad.Get(key))
			} else {
				delete(bad, key)
			}
			want := 400
			if key == "csrf" && !repeated {
				want = 403
			}
			w = request("POST", "/correct-track", bad, "")
			if w.Code != want {
				t.Fatal("missing/repeated correction field accepted", key, repeated, w.Code)
			}
			if key != "id" && key != "csrf" && !strings.Contains(w.Body.String(), "Submitted correction — not saved") {
				t.Fatal("rejected inputs lost", key)
			}
			if key == "note" && !strings.Contains(w.Body.String(), `aria-invalid="true"`) {
				t.Fatal("evidence or consent error is not attached to its control", key)
			}
			if repeated && key == "note" && strings.Count(w.Body.String(), "Written &lt;script&gt;original credit&lt;/script&gt;") < 2 {
				t.Fatal("repeated evidence not retained exactly")
			}
			unchanged()
		}
	}
	for key, value := range map[string]string{"csrf": "forged", "revision": "1", "TITLE": "", "ARTIST": "First\n\nLast", "note": strings.Repeat("界", 667), "title": "no", "artists": "no", "ALBUM": "Injected album"} {
		bad, _ := url.ParseQuery(form.Encode())
		bad.Set(key, value)
		want := 400
		if key == "csrf" {
			want = 403
		}
		w = request("POST", "/correct-track", bad, "")
		if w.Code != want {
			t.Fatal("invalid correction input accepted", key, w.Code)
		}
		unchanged()
	}
	for _, trial := range []struct{ key, value, label string }{
		{"TITLE", " Original title", "Title"},
		{"TITLE", "Original title\u2003", "Title"},
		{"ARTIST", "\u00a0First\nLast", "Artists"},
		{"ARTIST", "First\nLast ", "Artists"},
		{"ARTIST", " Only artist", "Artists"},
		{"ARTIST", "Only artist\u00a0", "Artists"},
	} {
		bad, _ := url.ParseQuery(form.Encode())
		bad.Set(trial.key, trial.value)
		w = request("POST", "/correct-track", bad, "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), trial.label+" cannot start or end with whitespace") || !strings.Contains(w.Body.String(), `aria-invalid="true"`) {
			t.Fatal("unsafe correction whitespace needs a field-specific refusal", trial.key, w.Code)
		}
		unchanged()
	}
	bad, _ := url.ParseQuery(form.Encode())
	delete(bad, "title")
	delete(bad, "artists")
	if w = request("POST", "/correct-track", bad, ""); w.Code != 400 {
		t.Fatal("no selected values accepted")
	}
	bad, _ = url.ParseQuery(form.Encode())
	bad.Set("TITLE", j.Approved.Value("TITLE"))
	if w = request("POST", "/correct-track", bad, ""); w.Code != 400 {
		t.Fatal("unchanged selected title accepted")
	}
	bad, _ = url.ParseQuery(form.Encode())
	bad.Set("note", "")
	w = request("POST", "/correct-track", bad, "")
	page = w.Body.String()
	for _, text := range []string{"Original &lt;script&gt;title&lt;/script&gt;", `href="#correction-note"`} {
		if !strings.Contains(page, text) {
			t.Fatal("rejected edit/evidence or error link lost", text)
		}
	}
	if strings.Contains(page, "<script>title") || regexp.MustCompile(`id="correction-(identity|accept)"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("unsafe rejected evidence or restored consent")
	}
	if w = request("POST", "/correct-track?id=1", form, ""); w.Code != 400 {
		t.Fatal("query fields accepted")
	}
	if w = request("POST", "/correct-track", form, "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("cross-origin correction accepted")
	}
	unchanged()
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(source, []byte("Changed source"), 0600); err != nil {
		t.Fatal(err)
	}
	if w = request("POST", "/correct-track", form, ""); w.Code != 400 {
		t.Fatal("changed source accepted")
	}
	unchanged()
	if err = os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	outputBytes, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(output, []byte("External edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if w = request("POST", "/correct-track", form, ""); w.Code != 400 {
		t.Fatal("external output accepted")
	}
	unchanged()
	if err = os.WriteFile(output, outputBytes, 0600); err != nil {
		t.Fatal(err)
	}
	// Title only must ignore unsaved artist edits, with independent consent.
	delete(form, "artists")
	if w = request("POST", "/correct-track", form, ""); w.Code != 303 {
		t.Fatal("title-only correction", w.Code, w.Body.String())
	}
	before := j
	j, _ = s.Get(1)
	if j.State != "queued" || j.ApprovalNote != before.ApprovalNote || !reflect.DeepEqual(j.Approved.Tags["ARTIST"], before.Approved.Tags["ARTIST"]) || j.Profile != 1 || j.TrackCorrections["TITLE"].Note != form.Get("note") {
		t.Fatal("title-only correction changed unselected values or identity")
	}
	data, err := os.ReadFile(output)
	if err != nil || !reflect.DeepEqual(data, outputBytes) {
		t.Fatal("form replaced output before validation", err)
	}
	w = request("POST", "/correct-track", form, "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Written &lt;script&gt;original credit&lt;/script&gt;") || strings.Contains(w.Body.String(), `id="correction-save"`) {
		t.Fatal("stale queued submission lost evidence or offered another correction")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	search := request("GET", "/versions?q=Saved+%3Ctitle%3E", nil, "")
	match := regexp.MustCompile(`href="(/versions\?id=1&amp;version=([0-9]+)&amp;q=[^"]+)">Saved &lt;title&gt; · Job 1</a>`).FindStringSubmatch(search.Body.String())
	if search.Code != 200 || len(match) != 3 {
		t.Fatalf("old title search: %d, no matching version", search.Code)
	}
	versionPage := request("GET", html.UnescapeString(match[1]), nil, "")
	creditURL := "/correct-track?id=1&amp;version=" + match[2]
	if versionPage.Code != 200 || !strings.Contains(versionPage.Body.String(), creditURL) || !strings.Contains(versionPage.Body.String(), `>Return to search results</a>`) || !strings.Contains(versionPage.Body.String(), `&amp;q=Saved%20%3ctitle%3e">Older results</a>`) {
		t.Fatal("historical version does not offer credit correction", versionPage.Code)
	}
	creditPage := request("GET", html.UnescapeString(creditURL), nil, "")
	if creditPage.Code != 200 || !strings.Contains(creditPage.Body.String(), `name="TITLE" value="Saved &lt;title&gt;"`) || !strings.Contains(creditPage.Body.String(), `Original &lt;script&gt;title&lt;/script&gt;`) {
		t.Fatal("historical and current credits must both be visible", creditPage.Code)
	}

	decision := j.TrackCorrections["TITLE"]
	form.Set("revision", strconv.Itoa(j.Revision))
	delete(form, "title")
	form.Set("artists", "yes")
	form.Set("TITLE", "Unselected title must stay unsaved")
	form.Set("note", "Separate artist evidence")
	if w = request("POST", "/correct-track", form, ""); w.Code != 303 {
		t.Fatal("artist-only correction", w.Code, w.Body.String())
	}
	j, _ = s.Get(1)
	if !reflect.DeepEqual(j.Approved.Tags["ARTIST"], []string{"Original B", "Original A"}) || !reflect.DeepEqual(j.TrackCorrections["TITLE"], decision) || j.Approved.Value("TITLE") != decision.Values[0] || j.Approved.Value("COMPOSER") != "Composer" {
		t.Fatal("ordered artist correction lost separate evidence or changed another field")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !reflect.DeepEqual(tags["ARTIST"], []string{"Original B", "Original A"}) || tags["TITLE"][0] != decision.Values[0] {
		t.Fatal("ordinary correction replacement tags differ", err)
	}
	w = request("GET", "/review?id=1", nil, "")
	if !strings.Contains(w.Body.String(), "Saved track correction evidence") || !strings.Contains(w.Body.String(), "Written &lt;script&gt;original credit&lt;/script&gt;") || !strings.Contains(w.Body.String(), decision.SourceHash) || !strings.Contains(w.Body.String(), "Separate artist evidence") {
		t.Fatal("saved independent evidence missing or unescaped")
	}

	// Only the outer field boundaries are trimmed by ordinary Review. Spaces
	// inside a title or between artist values must remain exact, not rejected.
	safe := map[string][]string{"TITLE": {"Safe  original title"}, "ARTIST": {"First\u00a0", " Middle  Artist ", "\u2003Last"}}
	form.Set("revision", strconv.Itoa(j.Revision))
	form.Set("title", "yes")
	for key, values := range safe {
		form.Set(key, strings.Join(values, "\r\n"))
	}
	if w = request("POST", "/correct-track", form, ""); w.Code != 303 {
		t.Fatal("safe internal whitespace rejected", w.Code, w.Body.String())
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(1)
	corrections := j.TrackCorrections
	for _, operation := range []string{"source upgrade", "source link"} {
		if operation == "source upgrade" {
			if err := taglib.WriteTags(source, map[string][]string{"TITLE": {"Changed input title"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j, _ = s.Get(j.ID)
		} else {
			data, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(input, "linked.flac"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			next, err := s.Get(2)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Link(next.ID, next.Revision, j.ID, j.Revision, "Same recording and exact edition"); err != nil {
				t.Fatal(err)
			}
			j, _ = s.Get(next.ID)
		}
		w = request("GET", "/review?id="+strconv.FormatInt(j.ID, 10), nil, "")
		approval := url.Values{"csrf": {token(w)}, "id": {strconv.FormatInt(j.ID, 10)}, "revision": {strconv.Itoa(j.Revision)}, "profile": {strconv.Itoa(j.Profile)}, "note": {"Same recording and exact edition"}, "complete": {"yes"}}
		for _, key := range flow.Core {
			field := regexp.MustCompile(`(?s)<textarea[^>]*name="` + key + `"[^>]*>(.*?)</textarea>`).FindStringSubmatch(w.Body.String())
			if len(field) != 2 {
				t.Fatal("missing ordinary review field", operation, key)
			}
			approval.Set(key, strings.ReplaceAll(html.UnescapeString(field[1]), "\n", "\r\n"))
		}
		if w = request("POST", "/approve", approval, ""); w.Code != 303 {
			t.Fatal("ordinary same-identity approval failed", operation, w.Code, w.Body.String())
		}
		j, _ = s.Get(j.ID)
		for key, values := range safe {
			if !reflect.DeepEqual(j.Approved.Tags[key], values) || j.FieldSources[key] != "manual" {
				t.Fatal("ordinary approval changed corrected values or order", operation, key)
			}
		}
		if !reflect.DeepEqual(j.TrackCorrections, corrections) {
			t.Fatal("ordinary approval changed exact correction evidence", operation)
		}
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatal(err)
		}
		j, _ = s.Get(j.ID)
		if j.State != "published" {
			t.Fatal(operation, j.Message)
		}
	}
}
