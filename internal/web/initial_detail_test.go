package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestInitialCompactDetailsAndRequestErrors(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	read := func(query string) string {
		t.Helper()
		var raw string
		if err := db.QueryRow(query).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	payload := []byte("synthetic non-audio source")
	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	selected := map[int64]int{1: 1, 2: 1, 3: 1}
	for i := 1; i <= 4; i++ {
		path := fmt.Sprintf("%d-<source>.flac", i)
		if err := os.WriteFile(filepath.Join(input, path), payload, 0600); err != nil {
			t.Fatal(err)
		}
		m := flow.Metadata{Tags: map[string][]string{"TITLE": {path}, "ARTIST": {"B", "A"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"B", "A"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {strconv.Itoa(i)}, "COMMENT": {strings.Repeat(fmt.Sprintf("Exact <%d> credit\n", i), 2000)}}}
		j := flow.Job{ID: int64(i), Revision: 1, Source: path, SourceHash: hash, State: "review", Proposed: m, Release: &flow.Membership{ID: 1, Note: "Synthetic edition membership"}}
		j.InitialReview = &flow.InitialReview{Revision: 1, Source: path, SourceHash: hash, Order: s.Settings().Priority, Input: flow.ApprovalInput{Metadata: m, Note: fmt.Sprintf("Identity <%d> evidence", i), ImportComplete: true, Profile: 7}}
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", i, path, string(body))
	}
	const draft = `{"Version":1,"Revision":1,"Layout":{"Preview":{}},"Positions":{}}`
	exec("INSERT INTO release_composers(release,body) VALUES(1,?)", draft)
	number, err := s.PreviewInitial(selected)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	build := func(method, path string, form url.Values) *http.Request {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		return r
	}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, build(method, path, form))
		return w
	}
	link := func(number int64, index int) string {
		return fmt.Sprintf("/initial/member?preview=%d&member=%d", number, index)
	}
	if w := request("GET", link(number, 0), nil); w.Code != 303 || strings.Contains(w.Body.String(), "Identity") {
		t.Fatal("detail was not protected", w.Code)
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(w.Body.String())[1]}})
	if w.Code != 303 {
		t.Fatal("login", w.Code)
	}
	cookies = append(cookies, w.Result().Cookies()...)
	w = request("GET", fmt.Sprintf("/initial?preview=%d", number), nil)
	page := w.Body.String()
	csrf := token.FindStringSubmatch(page)[1]
	if w.Code != 200 || strings.Count(page, "/initial/member?preview=") != 3 || strings.Contains(page, "Exact &lt;") || strings.Contains(page, "Identity &lt;") || !strings.Contains(page, "all 3 exact saved reviews in selection "+strconv.FormatInt(number, 10)) || !strings.Contains(page, "Approve exact selection and queue") || regexp.MustCompile(`id="initial-consent"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("summary omitted members, rendered evidence, or lost whole-selection consent")
	}
	for id := 1; id <= 4; id++ {
		input := regexp.MustCompile(fmt.Sprintf(`id="initial-member-%d"[^>]*`, id)).FindString(page)
		if input == "" || strings.Contains(input, " checked") != (id <= 3) {
			t.Fatalf("incorrect frozen selection for member %d: %s", id, input)
		}
	}
	exec("UPDATE jobs SET body=json_set(body,'$.Revision',2) WHERE id=1")
	stale := request("GET", fmt.Sprintf("/initial?preview=%d", number), nil)
	staleInput := regexp.MustCompile(`id="initial-member-1"[^>]*`).FindString(stale.Body.String())
	if stale.Code != 200 || staleInput == "" || strings.Contains(staleInput, " checked") || strings.Contains(stale.Body.String(), `action="/initial/apply"`) {
		t.Fatal("stale revision stayed checked or allowed approval", stale.Code, staleInput)
	}
	refused := request("POST", "/initial/apply", url.Values{"csrf": {csrf}, "preview": {strconv.FormatInt(number, 10)}})
	if refused.Code != 400 || refused.Header().Get("Location") != "" {
		t.Fatal("stale selection redirected to success", refused.Code, refused.Header().Get("Location"))
	}
	exec("UPDATE jobs SET body=json_set(body,'$.Revision',1) WHERE id=1")
	frozen, err := s.Initial()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		change     func()
		restore    func()
	}{
		{"invalid draft", "release composer record changed; preview again", func() { exec("UPDATE release_composers SET body='{broken' WHERE release=1") }, func() { exec("UPDATE release_composers SET body=? WHERE release=1", draft) }},
		{"moved to invalid release", "release membership changed; preview again", func() {
			exec("INSERT INTO release_composers(release,body) VALUES(2,'{broken')")
			exec("UPDATE jobs SET body=json_set(body,'$.Release.ID',2) WHERE id=1")
		}, func() {
			exec("UPDATE jobs SET body=json_set(body,'$.Release.ID',1) WHERE id=1")
			exec("DELETE FROM release_composers WHERE release=2")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.change()
			defer tc.restore()
			jobs := read("SELECT json_group_array(body) FROM (SELECT body FROM jobs ORDER BY id)")
			history := read("SELECT CAST(count(*) AS TEXT) FROM history")
			preview := read("SELECT body FROM initial_previews")
			for _, path := range []string{fmt.Sprintf("/initial?preview=%d", number), link(number, 0)} {
				w := request("GET", path, nil)
				if w.Code != 200 || !strings.Contains(w.Body.String(), tc.want) || strings.Contains(w.Body.String(), `action="/initial/apply"`) {
					t.Errorf("saved preview did not report %q and block processing: %d %s", tc.want, w.Code, w.Body.String())
				}
			}
			w := request("POST", "/initial/apply", url.Values{"csrf": {csrf}, "preview": {strconv.FormatInt(number, 10)}})
			if w.Code != 400 || !strings.Contains(w.Body.String(), tc.want) {
				t.Errorf("apply did not report %q: %d %s", tc.want, w.Code, w.Body.String())
			}
			if read("SELECT json_group_array(body) FROM (SELECT body FROM jobs ORDER BY id)") != jobs || read("SELECT CAST(count(*) AS TEXT) FROM history") != history || read("SELECT body FROM initial_previews") != preview {
				t.Error("refusal changed jobs, history or preview")
			}
		})
	}
	for index, member := range frozen.Preview.Members {
		if !strings.Contains(page, html.EscapeString(link(number, index))) {
			t.Fatal("missing fixed index link", index)
		}
		w = request("GET", link(number, index), nil)
		body := w.Body.String()
		if w.Code != 200 || strings.Count(body, "<article") != 1 || !strings.Contains(body, html.EscapeString(member.Evidence())) || !strings.Contains(body, "Raw evidence may contain old lookup numbers and storefront attempts") || !strings.Contains(body, html.EscapeString(member.After.Approved.Value("COMMENT"))) || !strings.Contains(body, html.EscapeString(member.Before.Source)) || strings.Contains(body, "name=\"consent\"") || !strings.Contains(body, fmt.Sprintf(`href="/initial?preview=%d"`, number)) {
			t.Fatal("detail changed exact frozen values or granted consent", index, w.Code)
		}
	}
	for _, query := range []string{"", "preview=1", "member=0", "preview=1&member=-1", "preview=1&member=3", "preview=1&member=00", "preview=01&member=0", "preview=0&member=0", "preview=1&member=+1", "preview=1&member=999999999999999999999", "preview=1&member=0&member=1", "preview=1&preview=1&member=0", "preview=1&member=0&unknown=yes", "preview=%zz&member=0"} {
		if w := request("GET", "/initial/member?"+query, nil); w.Code != 400 || strings.Contains(w.Body.String(), "<article") {
			t.Fatal("invalid detail link accepted", query, w.Code)
		}
	}
	for _, query := range []string{"preview=", "preview=01", "preview=1&preview=1", "preview=1&unknown=yes", "preview=%zz"} {
		if w := request("GET", "/initial?"+query, nil); w.Code != 400 {
			t.Fatal("invalid summary link accepted", query, w.Code)
		}
	}
	// A frozen title decision can come from either provider. Show its own
	// original-credit evidence outside raw JSON, even when processing is blocked.
	rawPreview := read("SELECT body FROM initial_previews")
	for _, tc := range []struct {
		provider string
		note     string
		choice   flow.ITunesTitleChoice
		mb       *flow.TitleChoice
	}{
		{provider: "iTunes", note: "iTunes original <credit>", choice: flow.ITunesTitleChoice{Note: "iTunes original <credit>"}},
		{provider: "MusicBrainz", note: "MusicBrainz original <credit>", mb: &flow.TitleChoice{Note: "MusicBrainz original <credit>"}},
	} {
		decision := flow.FirstChineseTitle{
			Preview:     flow.ChineseTitlePreview{Original: "繁體名稱", Converted: "繁体名称", LanguageEvidence: "Synthetic language evidence"},
			Resolution:  flow.TitleResolution{Provider: tc.provider},
			Choice:      tc.choice,
			MusicBrainz: tc.mb,
		}
		encoded, err := json.Marshal(decision)
		if err != nil {
			t.Fatal(err)
		}
		exec("UPDATE initial_previews SET body=json_set(body,'$.Members[0].Before.FirstChineseTitle',json(?)) WHERE id=?", string(encoded), number)
		w = request("GET", link(number, 0), nil)
		visible, _, _ := strings.Cut(w.Body.String(), "<details><summary>Exact saved review decisions and evidence</summary>")
		if w.Code != 200 || !strings.Contains(visible, "Original "+tc.provider+" title: 繁體名稱") || !strings.Contains(visible, "Converted title: 繁体名称") || !strings.Contains(visible, html.EscapeString(tc.note)) {
			t.Fatalf("%s title or original credit was not shown from its saved decision: %d", tc.provider, w.Code)
		}
		exec("UPDATE initial_previews SET body=? WHERE id=?", rawPreview, number)
	}
	// The frozen member shows genre conversion evidence without granting processing.
	{
		at := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
		source := frozen.Preview.Members[0].Before.Source
		genre := flow.FirstChineseGenreBridge{
			Source: source, SourceHash: hash, Winner: "MusicBrainz", Original: "搖滾 <original>", Phase: "initial",
			Order: s.Settings().Priority, OriginalRevision: 5, ExpectedRevision: 9, InputRevision: 5, Reservations: 1, AcceptedAt: at,
			Preview: flow.ChineseTitlePreview{Revision: 7, Source: source, SourceHash: hash, Original: "搖滾 <original>", Converted: "摇滚 <converted>", LanguageEvidence: "Chinese <evidence>", At: at,
				ExecutableSHA256: strings.Repeat("a", 64), LibrarySHA256: strings.Repeat("b", 64), MarisaSHA256: strings.Repeat("c", 64),
				ConfigSHA256: "b818534194f27c2d95f01001edb0a5ec49b9050119892cb30a0504bb202cc07c", PhraseSHA256: "edafc46f5c3eca61a754c78e47117e7c73995cacd6c99aadcb8a219d7ae3e53d", CharacterSHA256: "85291e0173e972bbca58c848fb90b3bb41c79674cb61a75645e01bd884ad5927",
				PackageVersions: "libmarisa0=0.2.6-13+b1\nlibopencc-data=1.1.6+ds1-1\nlibopencc1.1=1.1.6+ds1-1\nopencc=1.1.6+ds1-1", ReportedVersion: "Open Chinese Convert (OpenCC) Command Line Tool\nVersion: 1.1.5"},
		}
		encoded, err := json.Marshal(genre)
		if err != nil {
			t.Fatal(err)
		}
		exec("UPDATE initial_previews SET body=json_set(body,'$.Members[0].Before.FirstChineseGenre',json(?)) WHERE id=?", string(encoded), number)
		w = request("GET", link(number, 0), nil)
		visible, _, _ := strings.Cut(w.Body.String(), "<details><summary>Exact saved review decisions and evidence</summary>")
		for _, want := range []string{"Saved genre conversion, not approved for processing", "Winning provider: MusicBrainz", "搖滾 &lt;original&gt;", "摇滚 &lt;converted&gt;", "Chinese &lt;evidence&gt;", "processing require separate consent"} {
			if w.Code != 200 || !strings.Contains(visible, want) {
				t.Fatalf("initial genre evidence missing %q: %d", want, w.Code)
			}
		}
		exec("UPDATE initial_previews SET body=? WHERE id=?", rawPreview, number)
	}
	// A separately retained provider observation is part of the frozen review.
	// Its raw response must remain readable and escaped without granting authority.
	collection := flow.ITunesCollectionObservation{
		Retained: &flow.ITunesCollectionSnapshot{
			Source: "synthetic.flac", SourceHash: hash,
			Wire: []byte(`{"results":[{"trackName":"<script>bad</script>"}]}`),
		},
	}
	collectionJSON, err := json.Marshal(collection)
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE initial_previews SET body=json_set(body,'$.Members[0].Before.CollectionObservation',json(?)) WHERE id=?", string(collectionJSON), number)
	w = request("GET", link(number, 0), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Frozen iTunes collection observation") || !strings.Contains(w.Body.String(), "iTunes collection observation, not edition authority") || !strings.Contains(w.Body.String(), "&lt;script&gt;bad&lt;/script&gt;") || strings.Contains(w.Body.String(), "<script>bad</script>") || !strings.Contains(w.Body.String(), "not edition or processing authority") {
		t.Fatal("frozen collection evidence was not shown safely", w.Code)
	}
	exec("UPDATE initial_previews SET body=? WHERE id=?", rawPreview, number)
	// Show the selected artist value and the winning provider's credit evidence
	// outside raw JSON in the frozen member detail.
	for _, provider := range []string{"iTunes", "MusicBrainz"} {
		note := provider + " original <artist credit>"
		outcome := flow.ArtistOutcome{Source: provider}
		if provider == "iTunes" {
			outcome.ITunes = &flow.ITunesArtistChoice{Note: note}
		} else {
			outcome.MusicBrainz = &flow.TrackArtistChoice{Note: note}
		}
		decision := flow.FirstChineseArtist{
			Preview: flow.ChineseArtistPreview{
				ChineseTitlePreview: flow.ChineseTitlePreview{Original: "繁體藝人", Converted: "繁体艺人", LanguageEvidence: "Synthetic artist language <evidence>"},
				Index:               1, Originals: []string{"First", "繁體藝人", "Third"},
			},
			Resolution: flow.ArtistResolution{Provider: provider, Outcomes: []flow.ArtistOutcome{outcome}},
		}
		encoded, err := json.Marshal(decision)
		if err != nil {
			t.Fatal(err)
		}
		exec("UPDATE initial_previews SET body=json_set(body,'$.Members[0].Before.FirstChineseArtist',json(?)) WHERE id=?", string(encoded), number)
		w = request("GET", link(number, 0), nil)
		visible, _, _ := strings.Cut(w.Body.String(), "<details><summary>Exact saved review decisions and evidence</summary>")
		if w.Code != 200 || !strings.Contains(visible, "Original "+provider+" artist") || !strings.Contains(visible, "繁體藝人") || !strings.Contains(visible, "繁体艺人") || !strings.Contains(visible, html.EscapeString(note)) || !strings.Contains(visible, "Synthetic artist language &lt;evidence&gt;") || !strings.Contains(visible, "First") || !strings.Contains(visible, "Third") {
			t.Fatalf("%s artist conversion or credit was not visible outside raw evidence: %d", provider, w.Code)
		}
		exec("UPDATE initial_previews SET body=? WHERE id=?", rawPreview, number)
	}
	decision := flow.FirstChineseAlbumArtist{Preview: flow.ChineseArtistPreview{ChineseTitlePreview: flow.ChineseTitlePreview{Original: "<original album artist>", Converted: "<converted album artist>", LanguageEvidence: "<written album language>"}, Originals: []string{"First", "<original album artist>"}, Index: 1}, AcceptedAt: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	encoded, err := json.Marshal(decision)
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE initial_previews SET body=json_set(body,'$.Members[0].Before.FirstChineseAlbumArtist',json(?)) WHERE id=?", string(encoded), number)
	w = request("GET", link(number, 0), nil)
	visible, _, _ := strings.Cut(w.Body.String(), "<details><summary>Exact saved review decisions and evidence</summary>")
	for _, want := range []string{"&lt;original album artist&gt;", "&lt;converted album artist&gt;", "&lt;written album language&gt;", "2026-02-03 04:05:06"} {
		if w.Code != 200 || !strings.Contains(visible, want) {
			t.Fatalf("initial detail missing %q: status %d", want, w.Code)
		}
	}
	exec("UPDATE initial_previews SET body=? WHERE id=?", rawPreview, number)
	// The viewed member stays frozen when another selected member changes.
	last := read("SELECT body FROM jobs WHERE id=1")
	exec("UPDATE jobs SET body=json_set(body,'$.Revision',2) WHERE id=1")
	w = request("GET", link(number, 0), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Processing is blocked") || !strings.Contains(w.Body.String(), html.EscapeString(frozen.Preview.Members[0].Evidence())) {
		t.Fatal("out-of-view selected conflict was hidden")
	}
	apply := url.Values{"csrf": {csrf}, "preview": {strconv.FormatInt(number, 10)}}
	if w = request("POST", "/initial/apply", apply); w.Code != 400 || w.Body.Len() > 4096 {
		t.Fatal("out-of-view conflict was applied or re-rendered", w.Code)
	}
	exec("UPDATE jobs SET body=? WHERE id=1", last)
	// Display reads no source bytes. Apply must still read every member.
	source := filepath.Join(input, "1-<source>.flac")
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	if w = request("GET", link(number, 0), nil); w.Code != 200 {
		t.Fatal("detail read source bytes", w.Code)
	}
	if w = request("POST", "/initial/apply", apply); w.Code != 400 || w.Body.Len() > 4096 {
		t.Fatal("missing out-of-view source was applied", w.Code)
	}
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	// An unselected approved peer still participates in final group checks.
	peer := read("SELECT body FROM jobs WHERE id=4")
	exec(`UPDATE jobs SET body=json_set(body,'$.Approved',json_extract(body,'$.Proposed'),'$.Approved.Tags.ALBUMARTIST',json('["Conflicting artist"]')) WHERE id=4`)
	if w = request("POST", "/initial/apply", apply); w.Code != 400 || w.Body.Len() > 4096 {
		t.Fatal("unselected peer conflict was applied", w.Code)
	}
	exec("UPDATE jobs SET body=? WHERE id=4", peer)
	// Errors keep every parsed value, including repeats and unknown fields,
	// but no request token, consent control or full stored preview.
	bad := url.Values{"csrf": {csrf}, "preview": {strconv.FormatInt(number, 10)}, "<unknown>": {"<script>first</script>", "second & last", ""}}
	for _, path := range []string{"/initial/preview", "/initial/apply"} {
		w = request("POST", path, bad)
		body := w.Body.String()
		if w.Code != 400 || len(body) > 4096 || strings.Contains(body, csrf) || strings.Contains(body, "<script>") || strings.Contains(body, "<form") || strings.Contains(body, "Identity &lt;") || !strings.Contains(body, "&lt;unknown&gt;") || !strings.Contains(body, "&lt;script&gt;first&lt;/script&gt;") || !strings.Contains(body, "second &amp; last") || !strings.Contains(body, ">Empty<") || !strings.Contains(body, fmt.Sprintf(`href="/initial?preview=%d"`, number)) {
			t.Fatal("error lost escaped request values or loaded preview", path, w.Code, len(body))
		}
		// A malformed saved preview cannot affect this request-only failure.
		raw := read("SELECT body FROM initial_previews")
		exec("UPDATE initial_previews SET body='not a preview'")
		if got := request("POST", path, bad); got.Code != w.Code || got.Body.String() != body {
			t.Fatal("request-only error depends on stored preview", path)
		}
		exec("UPDATE initial_previews SET body=?", raw)
	}
	for _, value := range [][]string{nil, {"0"}, {"01"}, {"bad"}, {"1", "1"}} {
		bad["preview"] = value
		if w = request("POST", "/initial/apply", bad); strings.Contains(w.Body.String(), `href="/initial?preview=`) {
			t.Fatal("invalid or repeated preview was linked", value)
		}
	}
	// Both a detail and a request-only error hold admission through writing.
	for _, path := range []string{link(number, 0), "/initial/apply"} {
		method := "GET"
		if path == "/initial/apply" {
			method = "POST"
		}
		slow := &initialSlowResponse{ResponseRecorder: httptest.NewRecorder(), entered: make(chan struct{}), resume: make(chan struct{})}
		finished := make(chan struct{})
		go func() { handler.ServeHTTP(slow, build(method, path, bad)); close(finished) }()
		select {
		case <-slow.entered:
		case <-time.After(5 * time.Second):
			close(slow.resume)
			t.Fatal("response did not reach writer")
		}
		for _, other := range []string{"/initial", link(number, 2)} {
			if w = request("GET", other, nil); w.Code != 503 || w.Body.Len() > 256 {
				t.Error("response gate released before writing ended", path, w.Code)
			}
		}
		close(slow.resume)
		<-finished
	}
	// A final write failure must retain every job, History and the preview.
	jobs := read("SELECT json_group_array(body) FROM (SELECT body FROM jobs ORDER BY id)")
	preview := read("SELECT body FROM initial_previews")
	history := read("SELECT CAST(count(*) AS TEXT) FROM history")
	exec(`CREATE TRIGGER refuse_detail_apply BEFORE INSERT ON history WHEN NEW.job=1 AND NEW.state='queued' BEGIN SELECT RAISE(ABORT,'late <write> failure'); END`)
	w = request("POST", "/initial/apply", apply)
	if w.Code != 400 || w.Body.Len() > 4096 || !strings.Contains(w.Body.String(), "late &lt;write&gt; failure") || read("SELECT json_group_array(body) FROM (SELECT body FROM jobs ORDER BY id)") != jobs || read("SELECT body FROM initial_previews") != preview || read("SELECT CAST(count(*) AS TEXT) FROM history") != history {
		t.Fatal("failed apply lost rollback or bounded escaped error", w.Code)
	}
	exec("DROP TRIGGER refuse_detail_apply")
	w = request("POST", "/initial/preview", url.Values{"csrf": {csrf}, "member": {"1:1", "2:1", "3:1"}})
	newNumber, err := strconv.ParseInt(read("SELECT CAST(id AS TEXT) FROM initial_previews"), 10, 64)
	if err != nil || newNumber == number || w.Code != 303 || w.Header().Get("Location") != fmt.Sprintf("/initial?preview=%d#initial-preview", newNumber) {
		t.Fatal("replacement preview did not return its exact selection", w.Code, err)
	}
	for _, path := range []string{link(number, 0), fmt.Sprintf("/initial?preview=%d", number), link(newNumber+1, 0)} {
		if w = request("GET", path, nil); w.Code != 409 || strings.Contains(w.Body.String(), "<article") || strings.Contains(w.Body.String(), "name=\"consent\"") {
			t.Fatal("old or absent link switched selection", path, w.Code)
		}
	}
	w = request("POST", "/initial/apply", apply)
	if w.Code != 400 || !strings.Contains(w.Body.String(), fmt.Sprintf(`href="/initial?preview=%d"`, number)) || strings.Contains(w.Body.String(), fmt.Sprintf(`href="/initial?preview=%d"`, newNumber)) {
		t.Fatal("stale error switched to new selection")
	}
	apply.Set("preview", strconv.FormatInt(newNumber, 10))
	if w = request("POST", "/initial/apply", apply); w.Code != 303 {
		t.Fatal("whole-selection consent refused", w.Code, w.Body.String())
	}
	if read("SELECT CAST(count(*) AS TEXT) FROM jobs WHERE json_extract(body,'$.State')='queued'") != "3" || read("SELECT body FROM jobs WHERE id=4") != peer {
		t.Fatal("whole-selection consent omitted a member or changed unselected peer")
	}
	if w = request("GET", link(newNumber, 2), nil); w.Code != 409 {
		t.Fatal("consumed link accepted", w.Code)
	}
}
