package web

import (
	"database/sql"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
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
	rich := `"Approved":{"Tags":{"TITLE":["<Saved>","Second"],"ARTIST":["A & B","C"],"ALBUM":["<Album>"],"MUSICBRAINZ_TRACKID":["unverified"],"LYRICS:eng:ID":["saved content"]},"Artwork":"YQ=="},"SourceHash":"version","ApprovedSourceHash":"version","ApprovalNote":"written evidence","Selected":{"SourceHash":"version"},"Owned":[{"Path":"library/<copy>.m4a"}],"Release":{"ID":4}`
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
		`"State":"queued"`,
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
		// Reverse decoded identifiers to catch sorting by identifier rather
		// than keeping List's descending database row-key order.
		body = fmt.Sprintf(`{"ID":%d,"Revision":7,"Source":"folder/<track-%d>.flac","Message":"message <%d>","Proposed":{"Tags":{"TITLE":["Imported"],"ARTIST":["Imported artist"],"ALBUM":["Imported album"]}},%s}`, 100-i, i, i, body)
		if _, e := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", i+1, strconv.Itoa(i), body); e != nil {
			t.Fatal(e)
		}
	}
	jobs, e := store.List()
	if e != nil {
		t.Fatal(e)
	}
	p, e := (&Server{store: store}).jobPage("unused")
	if e != nil || len(p.Jobs) != 0 || len(p.JobRows) != len(jobs) || p.Active != 1 || p.Queued != 2 || !p.Polling {
		t.Fatalf("Jobs page retained full records or changed counts/polling: %v", e)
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
	if full.Code != 200 || fragment.Code != 200 || !strings.Contains(full.Body.String(), fragment.Body.String()) || strings.Contains(fragment.Body.String(), "<html") {
		t.Fatal("full and partial Jobs pages differ", full.Code, fragment.Code)
	}
	rowPattern := regexp.MustCompile(`(?s)<li class="item" id="job-(\d+)">(.*?)</li>`)
	rows := rowPattern.FindAllStringSubmatch(fragment.Body.String(), -1)
	if len(rows) != len(jobs) {
		t.Fatalf("got %d visible rows, want %d", len(rows), len(jobs))
	}
	// The original list groups known states first, then unknown states in
	// first-seen order, keeping List order inside each group.
	order := append(slices.Clone(stateOrder), "unknown-b", "unknown-a")
	slices.SortStableFunc(jobs, func(a, b flow.Job) int { return slices.Index(order, a.State) - slices.Index(order, b.State) })
	for i, j := range jobs {
		row := rows[i][2]
		if rows[i][1] != strconv.FormatInt(j.ID, 10) {
			t.Fatalf("row %d: got job %s, want %d", i, rows[i][1], j.ID)
		}
		// The oracle uses the original full Job conditions, not jobRow.
		actions := map[string]bool{
			"review": j.State == "review", "skip": (j.State == "review" || j.State == "failed") && j.Pending == nil,
			"review-again": j.State == "skipped", "cancel": j.State == "queued" && j.Pending == nil,
			"retry":   (j.Approved != nil || j.SkippedSourceHash != "") && (j.State == "failed" || j.State == "held"),
			"archive": j.State == "held" && j.Pending != nil, "outputs": j.State == "held" && len(j.Owned) > 0 && j.Pending == nil,
			"rebuild": j.State == "published", "instrumental": j.State == "published" && j.Pending == nil,
			"lyrics":        j.State == "published" && j.Pending == nil && j.Instrumental == nil,
			"correct-track": j.CanCorrectTrack() == nil, "identifiers": j.Verifiable(), "refresh": j.Refreshable(),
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
		for _, value := range []string{label.Title, label.Artists, label.Album, j.Source, state + ": "} {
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
	// An action error still renders the complete Jobs page with these rows.
	w := request("POST", "/action", url.Values{"csrf": {token.FindStringSubmatch(full.Body.String())[1]}, "id": {"1"}, "revision": {"invalid"}, "action": {"rebuild"}}, false)
	if w.Code != 400 || !reflect.DeepEqual(rowPattern.FindAllStringSubmatch(w.Body.String(), -1), rows) {
		t.Fatal("action-error redisplay lost Jobs rows", w.Code)
	}
	// Corrupt the oldest record: all newer rows are decoded first, but none
	// may escape in a partial successful response. Non-display fields count.
	for _, corrupt := range []string{"{", `{"State":"skipped","Attempt":"invalid"}`, `{"State":"replaced","Retry":{"Due":"invalid"}}`, `{"State":"unknown","Proposed":{"Artwork":"invalid"}}`} {
		if _, e := db.Exec("UPDATE jobs SET body=? WHERE id=1", corrupt); e != nil {
			t.Fatal(e)
		}
		_, want := store.List()
		p, got := (&Server{store: store}).jobPage("unused")
		if want == nil || got == nil || got.Error() != want.Error() || len(p.JobRows) != 0 || len(p.Jobs) != 0 {
			t.Fatalf("full-record error changed or retained partial results: got %v, want %v", got, want)
		}
		for _, partial := range []bool{false, true} {
			w := request("GET", "/jobs", nil, partial)
			if w.Code != 500 || w.Body.String() != "Cannot read jobs.\n" {
				t.Fatalf("malformed unrelated job: status %d, body %q", w.Code, w.Body.String())
			}
		}
	}
	if _, e := db.Exec("DELETE FROM jobs"); e != nil {
		t.Fatal(e)
	}
	for _, partial := range []bool{false, true} {
		w := request("GET", "/jobs", nil, partial)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "No tracks yet") || !strings.Contains(w.Body.String(), "None yet") {
			t.Fatal("empty Jobs page changed", w.Code)
		}
	}
}
