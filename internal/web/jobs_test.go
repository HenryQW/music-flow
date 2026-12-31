package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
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

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestJobsCompactRowsKeepFullRecordDisplay(t *testing.T) {
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if e := os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	store, e := flow.Open(data, input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	db, e := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	// These are saved records, not new approvals. Display must retain the old
	// conditions even for states that no current action would create.
	rich := `"Approved":{"Tags":{"TITLE":["<Saved>","Second"],"ARTIST":["A & B","C"],"ALBUM":["<Album>"],"MUSICBRAINZ_TRACKID":["unverified"],"LYRICS:eng:ID":["saved content"]},"ArtworkSHA256":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","ArtworkBytes":1},"SourceHash":"version","ApprovedSourceHash":"version","ApprovalNote":"written evidence","Selected":{"SourceHash":"version"},"Owned":[{"Path":"library/<copy>.m4a"}],"Release":{"ID":4}`
	bodies := []string{
		`"State":"published",` + rich,
		`"State":"published",` + rich + `,"Pending":{}`,
		`"State":"published",` + rich + `,"Instrumental":{}`,
		`"State":"published",` + rich + `,"ApprovedSourceHash":"old"`,
		`"State":"published",` + rich + `,"Owned":null`,
		`"State":"published",` + rich + `,"ApprovalNote":""`,
		`"State":"published","Approved":{}`,
		`"State":"published"`,
		`"State":"review"`,
		`"State":"review","Lookup":{}`,
		`"State":"review",` + rich,
		`"State":"review","Pending":{}`,
		`"State":"failed"`,
		`"State":"failed",` + rich,
		`"State":"failed","SkippedSourceHash":"version"`,
		`"State":"failed",` + rich + `,"Pending":{}`,
		`"State":"held",` + rich,
		`"State":"held",` + rich + `,"Pending":{}`,
		`"State":"held"`,
		`"State":"held","SkippedSourceHash":"version"`,
		`"State":"queued","Profile":6,"Approved":{}`,
		`"State":"queued","Pending":{}`,
		`"State":"active"`,
		`"State":"skipped"`,
		`"State":"replaced",` + rich,
		`"State":"unknown-a"`,
		`"State":"unknown-b"`,
		`"State":"published",` + rich + `,"Selected":null`,
		`"State":"published","Proposed":{}`,
	}
	for i, body := range bodies {
		body = fmt.Sprintf(`{"ID":%d,"Revision":7,"Source":"folder/<track-%d>.flac","Message":"message <%d>","Proposed":{"Tags":{"TITLE":["Imported"],"ARTIST":["Imported artist"],"ALBUM":["Imported album"]}},%s}`, i+1, i, i, body)
		if _, e := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", i+1, strconv.Itoa(i), body); e != nil {
			t.Fatal(e)
		}
	}
	jobs, e := store.List()
	if e != nil {
		t.Fatal(e)
	}
	approved := jobs[len(jobs)-1]
	if !approved.Refreshable() || !approved.Verifiable() || approved.CanCorrectTrack() != nil || approved.LyricPolicyConflict() == "" || len(approved.Approved.Unverified()) == 0 {
		t.Fatal("fixture does not exercise full-record eligibility and warnings")
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, partial bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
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
	login := request("GET", "/login", nil, false)
	if w := request("POST", "/login", url.Values{"csrf": {token.FindStringSubmatch(login.Body.String())[1]}, "password": {"synthetic-password-for-tests"}}, false); w.Code != 303 {
		t.Fatal("sign-in failed", w.Code)
	}
	full := request("GET", "/jobs", nil, false)
	fragment := request("GET", "/jobs", nil, true)
	if full.Code != 200 || fragment.Code != 200 {
		t.Fatal("Jobs page request failed", full.Code, fragment.Code)
	}
	rowPattern := regexp.MustCompile(`(?s)<li[^>]*id="job-(\d+)"[^>]*>(.*?)</li>`)
	rows := rowPattern.FindAllStringSubmatch(fragment.Body.String(), -1)
	if len(rows) != len(jobs) {
		t.Fatalf("got %d visible rows, want %d", len(rows), len(jobs))
	}
	context := request("GET", "/jobs?around=1", nil, true)
	if context.Code != 200 || len(rowPattern.FindAllStringSubmatch(context.Body.String(), -1)) != len(jobs) {
		t.Fatal("approval context did not keep the whole small queue", context.Code)
	}
	byID := make(map[string]string, len(rows))
	for _, row := range rows {
		if _, exists := byID[row[1]]; exists {
			t.Fatalf("duplicate job %s", row[1])
		}
		byID[row[1]] = row[2]
	}
	for _, j := range jobs {
		row, ok := byID[strconv.FormatInt(j.ID, 10)]
		if !ok {
			t.Fatalf("job %d is missing", j.ID)
		}
		if got, want := strings.Contains(row, "Format of this song: "+profileSummary(6)), j.State == "queued" && j.Profile == 6; got != want {
			t.Fatalf("job %d queued profile visibility = %t, want %t", j.ID, got, want)
		}
		// The oracle uses the original full Job conditions, not jobRow.
		actions := map[string]bool{
			"review": j.State == "review", "skip": (j.State == "review" || j.State == "failed") && j.Pending == nil,
			"review-again": j.State == "skipped", "cancel": j.State == "queued" && j.Pending == nil,
			"retry":   (j.Approved != nil || j.SkippedSourceHash != "") && (j.State == "failed" || j.State == "held"),
			"archive": j.State == "held" && j.Pending != nil, "outputs": j.State == "held" && j.Pending == nil,
			"rebuild": j.State == "published", "instrumental": j.State == "published" && j.Pending == nil,
			"lyrics":        j.State == "published" && j.Pending == nil && j.Instrumental == nil,
			"correct-track": j.CanCorrectTrack() == nil, "identifiers": j.Verifiable(), "refresh": j.Refreshable() || j.PublishedCoverArtRefreshable(),
			"lyric-policy": j.LyricPolicyConflict() != "", "history": true, "release": j.Release != nil,
		}
		for action, want := range actions {
			if got := strings.Contains(row, fmt.Sprintf(`id="job-%d-%s"`, j.ID, action)); got != want {
				t.Fatalf("job %d action %s: got %t, want %t", j.ID, action, got, want)
			}
		}
		label := track(j)
		state := stateLabels[j.State]
		if state == "" {
			state = j.State
		}
		for _, value := range []string{label.Title, label.Artists, label.Album, j.Source, state} {
			if !strings.Contains(row, html.EscapeString(value)) {
				t.Fatalf("job %d lost display value %q", j.ID, value)
			}
		}
		showMessage := j.State == "failed" || j.State == "held" || j.State == "active" || j.State == "replaced" || (j.State == "review" && (j.Approved != nil || j.Lookup != nil))
		if strings.Contains(row, html.EscapeString(j.Message)) != showMessage || strings.Contains(row, "Verified instrumental") != (j.Instrumental != nil) {
			t.Fatalf("job %d message or instrumental label changed", j.ID)
		}
		if j.Approved != nil {
			for _, warning := range j.Approved.Unverified() {
				if !strings.Contains(row, html.EscapeString(warning)) {
					t.Fatalf("job %d lost warning %q", j.ID, warning)
				}
			}
		}
		for _, f := range j.Owned {
			if !strings.Contains(row, html.EscapeString(f.Path)) {
				t.Fatalf("job %d lost output %q", j.ID, f.Path)
			}
		}
		if strings.Contains(row, `action="/action"`) && !strings.Contains(row, `name="revision" value="7"`) {
			t.Fatalf("job %d lost its action revision", j.ID)
		}
	}
	// An action error still returns every job, without requiring a visual order.
	w := request("POST", "/action", url.Values{"csrf": {token.FindStringSubmatch(full.Body.String())[1]}, "id": {"1"}, "revision": {"invalid"}, "action": {"rebuild"}}, false)
	errorRows := rowPattern.FindAllStringSubmatch(w.Body.String(), -1)
	if w.Code != 400 || len(errorRows) != len(jobs) {
		t.Fatal("action-error redisplay lost Jobs rows", w.Code)
	}
	for _, row := range errorRows {
		if _, ok := byID[row[1]]; !ok {
			t.Fatalf("action-error redisplay added or duplicated job %s", row[1])
		}
		delete(byID, row[1])
	}
	// A capacity hold must expose the saved failure and remove actions that
	// could operate on a pending publication journal.
	heldBody := `{"ID":101,"Revision":1,"Source":"held.flac","State":"active","Approved":{"Tags":{"TITLE":["Held"]}},"Pending":{},"RetiredEditionReuse":{}}`
	if _, e := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", 101, "held.flac", heldBody); e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256([]byte(heldBody))
	if _, e := db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", 101, fmt.Sprintf("%x", digest), "publish failed: <sample>"); e != nil {
		t.Fatal(e)
	}
	held := request("GET", "/jobs", nil, true)
	var heldRow string
	for _, row := range rowPattern.FindAllStringSubmatch(held.Body.String(), -1) {
		if row[1] == "101" {
			heldRow = row[2]
		}
	}
	if held.Code != 200 || !strings.Contains(heldRow, `href="/jobs/capacity-hold?id=101"`) || !strings.Contains(heldRow, "publish failed: &lt;sample&gt;") || !strings.Contains(heldRow, "may already have changed output") || strings.Contains(heldRow, `id="job-101-archive"`) || strings.Contains(heldRow, `id="job-101-retry"`) {
		t.Fatal("capacity hold did not offer review with the escaped reason, or offered a journal action")
	}
	unreadable := `{"ID":101,"State":"active","AcceptedEditionReuse":"future-format"}`
	digest = sha256.Sum256([]byte(unreadable))
	if _, e := db.Exec("UPDATE jobs SET body=? WHERE id=101", unreadable); e != nil {
		t.Fatal(e)
	}
	if _, e := db.Exec("UPDATE edition_capacity_holds SET body_hash=?,cause=? WHERE job=101", fmt.Sprintf("%x", digest), "cannot decode saved edition evidence"); e != nil {
		t.Fatal(e)
	}
	held = request("GET", "/jobs", nil, true)
	if held.Code != 200 || !strings.Contains(held.Body.String(), `id="job-101"`) || !strings.Contains(held.Body.String(), "cannot decode saved edition evidence") || strings.Contains(held.Body.String(), `id="job-101-retry"`) {
		t.Fatal("unreadable edition hold did not identify the saved job safely")
	}
	if _, e := db.Exec("UPDATE jobs SET body=? WHERE id=101", heldBody); e != nil {
		t.Fatal(e)
	}
	digest = sha256.Sum256([]byte(heldBody))
	if _, e := db.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=101", fmt.Sprintf("%x", digest)); e != nil {
		t.Fatal(e)
	}
	// Corrupt the oldest record. The page names it without an action and keeps
	// all other rows. Non-display fields count.
	for _, corrupt := range []string{"{", `{"State":"skipped","Attempt":"invalid"}`, `{"State":"replaced","Retry":{"Due":"invalid"}}`} {
		if _, e := db.Exec("UPDATE jobs SET body=? WHERE id=1", corrupt); e != nil {
			t.Fatal(e)
		}
		if _, e := store.List(); e == nil {
			t.Fatal("the complete read hides a damaged record")
		}
		for _, partial := range []bool{false, true} {
			w := request("GET", "/jobs?reports=2", nil, partial)
			rows := rowPattern.FindAllStringSubmatch(w.Body.String(), -1)
			if w.Code != 200 || len(rows) != len(jobs)+1 {
				t.Fatalf("damaged record: status %d, %d rows, want %d", w.Code, len(rows), len(jobs)+1)
			}
			for _, row := range rows {
				if damaged := strings.Contains(row[2], "cannot read the saved record"); damaged != (row[1] == "1") || damaged && regexp.MustCompile(`id="job-1-(?:history|outputs|retry|archive|skip|review)"`).MatchString(row[2]) {
					t.Fatalf("job %s: damaged %t, or it has an action", row[1], damaged)
				}
			}
		}
	}
	// A failed read of the oldest row: all newer rows are read first, but none
	// may escape in a partial successful response.
	if _, e := db.Exec(`ALTER TABLE jobs RENAME TO saved_jobs;
CREATE VIEW jobs AS SELECT id, source, CASE WHEN id=1 THEN NULL ELSE body END AS body FROM saved_jobs`); e != nil {
		t.Fatal(e)
	}
	if p, e := (&Server{store: store}).jobPage("unused", 0); e == nil || len(p.JobRows) != 0 || len(p.Jobs) != 0 {
		t.Fatalf("a failed read retained partial results: %v", e)
	}
	for _, partial := range []bool{false, true} {
		w := request("GET", "/jobs?reports=2", nil, partial)
		body := w.Body.String()
		if w.Code != 500 || !strings.Contains(body, "Cannot read jobs.") || !strings.Contains(body, "ownership is unknown") || len(rowPattern.FindAllStringSubmatch(body, -1)) != 0 {
			t.Fatalf("failed read: status %d, body %q", w.Code, body)
		}
		if partial && !strings.Contains(body, `hx-get="/jobs?reports=2"`) {
			t.Fatalf("error retry lost report page: %s", body)
		}
	}
}

func TestJobsCursorKeepsOlderTracksReachable(t *testing.T) {
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Sparse keys ensure the cursor comes from the database order.
	if _, err = db.Exec(`WITH RECURSIVE ids(id) AS (VALUES(2) UNION ALL SELECT id+2 FROM ids WHERE id<204)
INSERT INTO jobs(id,source,body) SELECT id, id||'.flac', json_object('ID',id,'Revision',1,'State','review') FROM ids`); err != nil {
		t.Fatal(err)
	}
	handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values, partial bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if partial {
			r.Header.Set("HX-Request", "true")
			r.Header.Set("HX-Request-Type", "partial")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	login := request("GET", "/login", nil, false)
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(login.Body.String())[1]
	form := url.Values{"csrf": {csrf}, "password": {"synthetic-password-for-tests"}}
	if w := request("POST", "/login", form, false); w.Code != http.StatusSeeOther {
		t.Fatal("sign-in failed", w.Code)
	}
	check := func(path string, count int, highest int64) string {
		t.Helper()
		w := request("GET", path, nil, false)
		body := w.Body.String()
		rows := regexp.MustCompile(`<li[^>]* id="job-(\d+)"`).FindAllStringSubmatch(body, -1)
		if w.Code != http.StatusOK || len(rows) != count {
			t.Fatalf("%s: status %d, rows %d, want %d", path, w.Code, len(rows), count)
		}
		for i, row := range rows {
			if want := strconv.FormatInt(highest-int64(i)*2, 10); row[1] != want {
				t.Fatalf("%s: row %d has job %s, want %s", path, i, row[1], want)
			}
		}
		return body
	}
	first := check("/jobs", 100, 204)
	if !strings.Contains(first, `href="/jobs?reports=1&amp;at=4#jobs-title"`) {
		t.Fatal("first page has no link to the next row key")
	}
	if _, err = db.Exec(`INSERT INTO jobs(id,source,body) VALUES(206,'206.flac','{"ID":206,"State":"review"}')`); err != nil {
		t.Fatal(err)
	}
	older := check("/jobs?reports=1&at=4", 2, 4)
	if !strings.Contains(older, `href="/jobs?reports=1#jobs-title">Newest songs`) || strings.Contains(older, "Older songs</a>") {
		t.Fatal("last page has incorrect navigation")
	}
	if !strings.Contains(older, `name="at" value="4"`) {
		t.Fatal("action form lost its page cursor")
	}
	csrf = regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(older)[1]
	w := request("POST", "/action", url.Values{"csrf": {csrf}, "at": {"4"}, "id": {"2"}, "revision": {"invalid"}}, false)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `id="job-4"`) || strings.Contains(w.Body.String(), `id="job-206"`) {
		t.Fatal("failed action did not reopen its Jobs page", w.Code)
	}
	link := request("GET", "/history?id=2", nil, false)
	if link.Code != http.StatusOK || !strings.Contains(link.Body.String(), `href="/jobs?at=2#job-2"`) {
		t.Fatal("History lost the direct link to an older job", link.Code)
	}
	check("/jobs?at=2", 1, 2)
	poll := request("GET", "/jobs/status?generation=18446744073709551615&reports=2&at=4", nil, true)
	if poll.Code != http.StatusOK || !strings.Contains(poll.Body.String(), `hx-get="/jobs?reports=2&amp;at=4" hx-trigger="load"`) {
		t.Fatal("status refresh lost a page cursor", poll.Code)
	}
	for _, path := range []string{"/jobs?at=%zz", "/jobs?at=4&at=2", "/jobs/status?generation=1&at=%zz"} {
		if w := request("GET", path, nil, true); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want bad request", path, w.Code)
		}
	}

	// Approval context includes newer and older groups without changing direct cursor links.
	if _, err = db.Exec(`UPDATE jobs SET body=json_set(body,'$.State','queued') WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	context := request("GET", "/jobs?around=2", nil, false)
	body := context.Body.String()
	if context.Code != http.StatusOK || !strings.Contains(body, `id="job-2"`) || !strings.Contains(body, `id="job-4"`) || !strings.Contains(body, `id="job-102"`) || strings.Contains(body, `id="job-104"`) || !strings.Contains(body, `&amp;at=102`) {
		t.Fatal("approval context lost target, surrounding groups, or stable cursor", context.Code)
	}
	if n := strings.Count(body, "Skip discards unapproved genre observations."); n == 0 || n != strings.Count(body, `-skip"`) {
		t.Fatal("each Skip must have its warning, and no other action")
	}
	if _, err = db.Exec(`UPDATE jobs SET body=json_set(body,'$.State','review') WHERE id=4`); err != nil {
		t.Fatal(err)
	}
	check("/jobs?around=100", 100, 206)
	for _, path := range []string{"/jobs?around=2&around=4", "/jobs?around=2&at=4", "/jobs?around=0"} {
		if w := request("GET", path, nil, false); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want bad request", path, w.Code)
		}
	}

	if _, err = db.Exec(`UPDATE jobs SET body='{' WHERE id=6`); err != nil {
		t.Fatal(err)
	}
	check("/jobs", 100, 206)
	check("/jobs?reports=2&at=6", 3, 6) // The page names a damaged record.

	// A NULL projection catches reading the body into a string.
	if _, err = db.Exec(`ALTER TABLE jobs RENAME TO saved_jobs;
CREATE VIEW jobs AS SELECT id, source, CASE WHEN id=6 THEN NULL ELSE body END AS body FROM saved_jobs`); err != nil {
		t.Fatal(err)
	}
	bad := request("GET", "/jobs?reports=2&at=6", nil, true)
	if bad.Code != http.StatusInternalServerError || !strings.Contains(bad.Body.String(), `hx-get="/jobs?reports=2&amp;at=6"`) {
		t.Fatal("failed refresh lost a page cursor", bad.Code)
	}
	if first = check("/jobs", 100, 206); !strings.Contains(first, `href="/jobs?reports=1&amp;at=6#jobs-title"`) {
		t.Fatal("first page lost the lookahead key")
	}
}

func TestPagesWorkBesideUnusableRecord(t *testing.T) {
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	open := func() *flow.Store {
		store, err := flow.Open(data, input, filepath.Join(dir, "output"))
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	open().Close()
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'bad.flac','{"ID":1,"State":"queued","Attempt":"invalid"}'),(2,'good.flac','{"ID":2,"Source":"good.flac","State":"review"}'),(3,'other.flac','{"ID":7,"Source":"other.flac","State":"review"}')`)
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(input, "refused.flac"), []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	store := open()
	defer store.Close()
	if _, err = store.Scan(t.Context()); err == nil {
		t.Fatal("the scan accepted a file without audio")
	}
	handler, err := NewWithAnonymousAccess(store, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	for page, wanted := range map[string][]string{
		"/jobs":                    {"bad.flac", "good.flac", `href="/jobs/capacity-hold?id=1"`, "See what to do about song", "Files that the scan refused", `<span class="path">refused.flac</span>`, "expected one audio stream"},
		"/jobs/capacity-hold?id=1": {"bad.flac", "This record cannot be released", "empty data folder"},
		"/review":                  {"good.flac"},
		"/review?id=2":             {"good.flac"},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", page, nil))
		for _, want := range wanted {
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s answers %d without %q", page, w.Code, want)
			}
		}
		if strings.Contains(w.Body.String(), `name="rationale"`) {
			t.Errorf("%s offers a release that is always refused", page)
		}
		if page == "/review" && strings.Contains(w.Body.String(), "other.flac") {
			t.Error("Review shows a held record, whose link can open another job")
		}
	}
}

// An action in a filtered list keeps the filter, and says when the track left it.
func TestJobActionKeepsTheFilter(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	// Matching off: the song waits for a person, not for the search.
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	const filter = "/jobs?state=review&q=Imported+%26"
	f.job.Proposed.Tags["ALBUM"] = []string{"Imported & Co"}
	raw, _ := json.Marshal(f.job)
	if _, err := f.db.Exec("UPDATE jobs SET body=?", string(raw)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", filter, "", "").Body.String()
	if !strings.Contains(page, `<input type="hidden" name="state" value="review"><input type="hidden" name="q" value="Imported &amp;"><input type="hidden" name="id" value="1">`) {
		t.Fatal("the action form has no filter")
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)[1]
	values := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {"wrong"}, "action": {"skip"}, "state": {"review"}, "q": {"Imported &"}}
	if w := f.request("POST", "/action", values.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), `value="Imported &amp;"`) {
		t.Fatal("a refused action drops the filter", w.Code)
	}
	values.Set("revision", strconv.Itoa(f.job.Revision))
	w := f.request("POST", "/action", values.Encode(), "")
	target, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != 303 || target.Path != "/jobs" || target.Query().Get("state") != "review" || target.Query().Get("q") != "Imported &" || !strings.Contains(target.Query().Get("notice"), "no longer in this list") {
		t.Fatal(w.Code, target, err)
	}
	if body := f.request("GET", target.RequestURI(), "", "").Body.String(); !strings.Contains(body, "no longer in this list") || strings.Contains(body, `id="job-1"`) {
		t.Fatal("the list is not the filtered one")
	}
	values.Set("state", "invented")
	if w := f.request("POST", "/action", values.Encode(), ""); w.Code != 400 {
		t.Fatal("unknown filter", w.Code)
	}
}

func TestJobsFilteredActionReceipt(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	csrf := f.form(t).Get("csrf")
	for _, step := range []struct{ action, state, q, want string }{
		{"skip", "", "Imported", "Song skipped."},
		{"review", "", "Imported", "Song returned to Review."},
		{"cancel", "queued", "", "Queued work cancelled."},
	} {
		j, err := f.store.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		if step.action == "cancel" {
			j.State, j.Approved, j.ApprovedSourceHash = "queued", &j.Proposed, j.SourceHash
			saveArrivalWebJob(t, f, j, false)
		}
		form := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {step.action}, "state": {step.state}, "q": {step.q}}
		w := f.request("POST", "/action", form.Encode(), "")
		target, err := url.Parse(w.Header().Get("Location"))
		if w.Code != 303 || err != nil || target.Query().Get("q") != step.q || target.Query().Get("state") != step.state {
			t.Fatal(step.action, w.Code, target)
		}
		body := f.request("GET", target.RequestURI(), "", "").Body.String()
		if step.action == "cancel" {
			if !strings.Contains(body, "Imported") || !strings.Contains(body, step.want) || strings.Contains(body, `id="job-1"`) {
				t.Error("cancel does not name the track that left the list")
			}
		} else if i := strings.Index(body, `id="job-1"`); i < 0 || strings.Index(body, step.want) < i {
			t.Error("no receipt at the search result after", step.action)
		}
	}
}

// Each song shows one next action. It never is an approval or a loss, and every
// other action stays behind Details and actions.
func TestSongShowsOneNextAction(t *testing.T) {
	m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Invented song"}}}
	job := func(state string, edit func(*flow.Job)) flow.Job {
		j := flow.Job{ID: 7, State: state, Source: "a.flac", SourceHash: "h", Proposed: m}
		if edit != nil {
			edit(&j)
		}
		return j
	}
	approved := func(j *flow.Job) { j.Approved, j.ApprovedSourceHash = &m, "h" }
	pending := func(j *flow.Job) { approved(j); j.Pending = &flow.Journal{} }
	for _, tc := range []struct {
		name          string
		job           flow.Job
		state, reason string
		match, want   string
	}{
		{"searching", job("review", nil), flow.StateSearching, "", "pending", ""},
		{"ready", job("review", nil), "review", flow.ReasonReady, "matched", "review"},
		{"differs", job("review", nil), "review", flow.ReasonDiffers, "matched", "review"},
		{"by hand", job("review", nil), "review", flow.ReasonManual, "exhausted", "review"},
		{"stopped", job("review", nil), "review", flow.ReasonStopped, "interrupted", "review"},
		{"active", job("active", approved), "active", "", "", ""},
		{"queued", job("queued", approved), "queued", "", "", "cancel"},
		{"queued with a journal", job("queued", pending), "queued", "", "", ""},
		{"published", job("published", approved), "published", "", "", ""},
		{"failed", job("failed", approved), "failed", "", "", "retry"},
		{"failed without an approval", job("failed", nil), "failed", "", "", ""},
		{"held", job("held", approved), "held", "", "", "outputs"},
		{"held with a journal", job("held", pending), "held", "", "", "retry"},
		{"too large", job("held", func(j *flow.Job) { approved(j); j.CapacityHold = true }), "held", "", "", "capacity-hold"},
		{"skipped", job("skipped", nil), "skipped", "", "", "return"},
		{"replaced", job("replaced", approved), "replaced", "", "", ""},
	} {
		row := compactJob(tc.job, 0)
		row.State, row.Reason, row.MatchState = tc.state, tc.reason, tc.match
		v := newSongView(Page{}, row)
		got := ""
		if v.Next != nil {
			got = v.Next.Action
		}
		if got != tc.want {
			t.Errorf("%s: next action %q, want %q", tc.name, got, tc.want)
		}
		all := row.actions()
		if n := len(v.More) + min(1, len(got)); n != len(all) {
			t.Errorf("%s: the row has %d of %d actions", tc.name, n, len(all))
		}
		if row.Why() == "" && !row.ShowMessage {
			t.Errorf("%s: no reason", tc.name)
		}
	}
}

// The latest problem of the scan stands one time: in the list of refused files,
// or in the status when the page does not have that list.
func TestScanProblemStandsOneTime(t *testing.T) {
	p := Page{Refusals: []flow.ScanRefusal{{Path: "a \"b\".flac", Reason: "too short"}}}
	p.JobsProgress.Discovery.Problem = `"a \"b\".flac": too short`
	if !p.ProblemListed() {
		t.Error("the listed problem stands two times")
	}
	other, filtered := p, p
	other.JobsProgress.Discovery.Problem = `"c.flac": too short`
	filtered.JobFilter.State = "failed"
	if other.ProblemListed() || filtered.ProblemListed() {
		t.Error("a problem without a list is hidden")
	}
}
