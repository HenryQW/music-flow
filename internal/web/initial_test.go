package web

import (
	"database/sql"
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

func TestInitialProtectedOrdinaryForms(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(input, "<song>.flac")
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", "-ac", "2", source).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	tags := map[string][]string{"TITLE": {"<song>"}, "ARTIST": {"B", "A"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"B", "A"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"}, "COMMENT": {"<optional-id>"}}
	if err := taglib.WriteTags(source, tags, taglib.Clear); err != nil {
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
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("login failed")
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	for _, control := range []string{
		`name="complete" value="yes" formaction="/review/initial" formnovalidate>Save for batch</button>`,
		`name="complete" value="yes" formaction="/approve/next">Approve and open next</button>`,
		`name="complete" value="yes" id="approve-button">Approve</button>`,
	} {
		if !strings.Contains(page, control) {
			t.Fatalf("missing explicit completion submitter %q", control)
		}
	}
	if strings.Count(page, `name="complete"`) != 3 || !strings.Contains(page, `<details class="panel"><summary>Search LRCLIB summaries</summary>`) || !strings.Contains(page, `<details class="panel"><summary>Search QQ Music candidates</summary>`) {
		t.Fatal("completion must only come from the chosen submitter; inactive searches must be folded")
	}
	csrf := token.FindStringSubmatch(page)[1]
	form := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "initial_source": {j.SourceHash}, "title_order": {strings.Join(s.Settings().Priority, "|")}, "initial_note": {"Identity <script>private</script>"}, "profile": {"7"}, "complete": {"yes"}, "identifier_note": {"Identifier <evidence>"}, "designation:COMMENT": {"uncertain"}, "relationship_note": {"Unsubmitted <relationship> evidence"}}
	for _, key := range flow.Core {
		form[key] = []string{j.Proposed.Value(key)}
	}
	clone := func() url.Values {
		v := url.Values{}
		for k, values := range form {
			v[k] = append([]string(nil), values...)
		}
		return v
	}
	// A failed individual approval retains only source-bound batch text as editable.
	for _, trial := range []struct {
		name, source, revision string
		editable               bool
	}{
		{"current", j.SourceHash, strconv.Itoa(j.Revision), true},
		{"changed source", "other source", strconv.Itoa(j.Revision), false},
		{"stale revision", j.SourceHash, strconv.Itoa(j.Revision + 1), false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			values := clone()
			values.Set("initial_source", trial.source)
			values.Set("revision", trial.revision)
			values.Set("initial_note", "Batch <unsaved>")
			values.Set("note", "Individual evidence")
			values.Set("TRACKNUMBER", "bad")
			w := request("POST", "/approve", values)
			if w.Code != 400 || !strings.Contains(w.Body.String(), "Batch &lt;unsaved&gt;") || strings.Contains(w.Body.String(), "Batch <unsaved>") {
				t.Fatal("failed approval lost or failed to escape evidence", w.Code)
			}
			returned := classicalApprovalForm(t, w.Body.String())
			if (returned.Get("initial_note") == "Batch <unsaved>") != trial.editable || returned.Get("note") != "Individual evidence" {
				t.Fatal("wrong editable evidence", returned.Get("initial_note"), returned.Get("note"))
			}
		})
	}
	for _, key := range []string{"id", "revision", "initial_source", "initial_note"} {
		values := clone()
		values.Add(key, "duplicate <value>")
		w := request("POST", "/approve", values)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "duplicate &lt;value&gt;") {
			t.Fatal("repeated approval input accepted or lost", key, w.Code)
		}
	}
	// A rejected ordinary form must summarize the submitted fields, even without JavaScript.
	rejected := clone()
	rejected.Set("TITLE", "Edited title")
	rejected.Set("TRACKNUMBER", "bad")
	invalid := request("POST", "/review/initial", rejected)
	if invalid.Code != 400 || !strings.Contains(invalid.Body.String(), "Mixed proposal origins") || !strings.Contains(invalid.Body.String(), ">Edited title</textarea>") {
		t.Fatal("rejected initial form did not summarize submitted fields", invalid.Code)
	}
	history, _ := s.History(j.ID)
	for _, trial := range []struct {
		key    string
		values []string
	}{
		{"id", []string{"invalid"}}, {"id", []string{"999999"}},
		{"complete", nil}, {"complete", []string{"yes", "yes"}}, {"profile", nil}, {"profile", []string{"7", "0"}},
		{"initial_source", []string{"wrong"}}, {"title_order", []string{"wrong"}}, {"TITLE", []string{"One", "Two"}}, {"initial_note", []string{"One", "Two"}},
		{"designation:COMMENT", nil}, {"designation:COMMENT", []string{""}}, {"designation:COMMENT", []string{"uncertain", "verify"}}, {"keep_musicbrainz", []string{"maybe"}}, {"unexpected", []string{"<unsafe>"}},
	} {
		values := clone()
		if trial.values == nil {
			delete(values, trial.key)
		} else {
			values[trial.key] = trial.values
		}
		w := request("POST", "/review/initial", values)
		if w.Code != 400 {
			t.Fatal(trial.key, w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !strings.Contains(body, `href="#initial-submitted"`) || !strings.Contains(body, html.EscapeString(form.Get("relationship_note"))) || strings.Contains(body, "<script>private</script>") {
			t.Fatal("lost or unescaped rejected inputs", trial.key)
		}
		got, _ := s.Get(j.ID)
		events, _ := s.History(j.ID)
		if !reflect.DeepEqual(got, j) || !reflect.DeepEqual(history, events) {
			t.Fatal("rejection saved work", trial.key)
		}
	}
	missing := clone()
	missing.Set("initial_note", "")
	w := request("POST", "/review/initial", missing)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `href="#initial-note"`) || !strings.Contains(w.Body.String(), `href="#initial-complete"`) {
		t.Fatal("batch error links did not lead to batch controls", w.Code)
	}
	w = request("POST", "/review/initial", form)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `value="uncertain" selected`) || !strings.Contains(w.Body.String(), `value="7" selected`) || !strings.Contains(w.Body.String(), html.EscapeString(form.Get("relationship_note"))) {
		t.Fatal("save lost unsubmitted review choices")
	}
	saved, _ := s.Get(j.ID)
	if saved.InitialReview == nil || saved.Approved != nil || saved.State != "review" || saved.Profile != j.Profile || saved.DraftNote != "" {
		t.Fatal("save changed approval or profile")
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	if !strings.Contains(page, `value="7" selected`) || !strings.Contains(page, `value="uncertain" selected`) {
		t.Fatal("saved review inputs lost on reload")
	}
	for _, path := range []string{"/jobs", "/review"} {
		w := request("GET", path, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `href="/initial#initial-member-1">Select for batch`) {
			t.Fatalf("%s lost the saved review's batch action", path)
		}
		if !strings.Contains(w.Body.String(), `href="/review?id=1">Review individually`) {
			t.Fatalf("%s lost the saved track's individual review action", path)
		}
	}
	// A stale tab cannot transfer its edits to the saved revision.
	form.Set("initial_note", "Stale <note>")
	if w = request("POST", "/review/initial", form); w.Code != 400 || !strings.Contains(w.Body.String(), "Stale &lt;note&gt;") {
		t.Fatal("stale request lost evidence")
	}
	got, _ := s.Get(j.ID)
	if !reflect.DeepEqual(saved, got) {
		t.Fatal("stale save changed review")
	}
	selection := url.Values{"csrf": {csrf}, "member": {strconv.FormatInt(j.ID, 10) + ":" + strconv.Itoa(saved.Revision)}}
	if w = request("POST", "/initial/preview", selection); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = request("GET", "/initial", nil).Body.String()
	if strings.Contains(page, "<song>") || !strings.Contains(page, "&lt;song&gt;.flac") || strings.Contains(page, "Identity &lt;script&gt;private&lt;/script&gt;") || !strings.Contains(page, "mono") || !strings.Contains(page, "Current traversal:") {
		t.Fatal("preview lost exact or escaped values")
	}
	for _, text := range []string{"Saved preview: 1 track.", "Current checkboxes do not change the saved preview until you submit them.", "1 track. Saved", `action="/initial/apply"`, "including any details you did not open"} {
		if !strings.Contains(page, text) {
			t.Fatalf("saved preview lost %q", text)
		}
	}
	preview, _ := s.Initial()
	number := strconv.FormatInt(preview.Preview.Number, 10)
	if w.Header().Get("Location") != "/initial?preview="+number+"#initial-preview" {
		t.Fatal("preview redirect missed the exact selection", w.Header().Get("Location"))
	}
	previewURL, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	page = request("GET", previewURL.RequestURI(), nil).Body.String()
	if !strings.Contains(page, `id="initial-preview"`) || !strings.Contains(page, `id="initial-member-1" value="1:`+strconv.Itoa(saved.Revision)+`" checked`) || strings.Index(page, `action="/initial/apply"`) > strings.Index(page, `id="initial-members"`) {
		t.Fatalf("preview lost its target, checked member or reachable approval: target=%t input=%q apply=%d members=%d", strings.Contains(page, `id="initial-preview"`), regexp.MustCompile(`id="initial-member-1"[^>]*`).FindString(page), strings.Index(page, `action="/initial/apply"`), strings.Index(page, `id="initial-members"`))
	}
	page = request("GET", "/initial/member?preview="+number+"&member=0", nil).Body.String()
	if !strings.Contains(page, "Identity &lt;script&gt;private&lt;/script&gt;") || !strings.Contains(page, html.EscapeString(preview.Preview.Members[0].Evidence())) {
		t.Fatal("detail lost exact saved evidence")
	}
	consent := url.Values{"csrf": {csrf}, "preview": {number}}

	consent.Add("preview", number)
	if w = request("POST", "/initial/apply", consent); w.Code != 400 {
		t.Fatal("repeated preview accepted")
	}
	consent["preview"] = []string{number}
	// Keep a second valid current job so mismatched preview IDs are both real.
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(input, "unselected.flac"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	unselected, err := s.Get(2)
	if err != nil || unselected.Source != "unselected.flac" || unselected.State != "review" || unselected.Approved != nil {
		t.Fatal("second current job is not a valid unselected review", err)
	}

	// A corrupt saved preview must not offer consent or change durable state.
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var raw string
	if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil || len(jobs) != 2 {
		t.Fatal("expected both valid current jobs", err)
	}
	snapshotJobs := func() []string {
		rows, err := db.Query("SELECT id, body FROM jobs ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var saved []string
		for rows.Next() {
			var id int64
			var body string
			if err := rows.Scan(&id, &body); err != nil {
				t.Fatal(err)
			}
			saved = append(saved, strconv.FormatInt(id, 10)+"\x00"+body)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	rawJobs := snapshotJobs()
	histories := make(map[int64][]flow.Event, len(jobs))
	for _, current := range jobs {
		histories[current.ID], err = s.History(current.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		name     string
		mutation string
		status   int
	}{
		{"duplicate identical member", "json_insert(body, '$.Members[#]', json_extract(body, '$.Members[0]'))", http.StatusInternalServerError},
		{"different Before and After IDs", "json_set(body, '$.Members[0].After.ID', 2)", http.StatusInternalServerError},
		{"duplicate Members key", `substr(body,1,length(body)-1)||',"Members":[{"Before":{"ID":"not-an-integer"}}]}'`, http.StatusConflict},
		{"case-folded members key", `substr(body,1,length(body)-1)||',"members":[{"Before":{"ID":"not-an-integer"}}]}'`, http.StatusConflict},
		{"Unicode-folded members key", `substr(body,1,length(body)-1)||',"Member\u017f":[{"Before":{"ID":"not-an-integer"}}]}'`, http.StatusConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err = db.Exec("UPDATE initial_previews SET body=" + test.mutation); err != nil {
				t.Fatal(err)
			}
			var corrupt string
			if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&corrupt); err != nil {
				t.Fatal(err)
			}
			if page, err := s.Initial(); err == nil || page.Preview != nil {
				t.Fatal("Initial displayed a corrupt preview", err)
			}
			if err = s.ApplyInitial(preview.Preview.Number, true); err == nil {
				t.Fatal("ApplyInitial accepted a corrupt preview")
			}
			for _, path := range []string{"/initial", "/initial/member?preview=" + number + "&member=0", "/initial/apply"} {
				method := "GET"
				if path == "/initial/apply" {
					method = "POST"
				}
				w := request(method, path, consent)
				status := test.status
				if method == "POST" {
					status = http.StatusBadRequest
					if test.status == http.StatusConflict {
						status = http.StatusConflict
					}
				}
				if w.Code != status || strings.Contains(w.Body.String(), `action="/initial/apply"`) || strings.Contains(w.Body.String(), `id="initial-consent"`) {
					t.Fatal("corrupt saved preview offered consent or applied", method, w.Code)
				}
			}
			gotJobs, err := s.List()
			if err != nil || !reflect.DeepEqual(jobs, gotJobs) || !reflect.DeepEqual(rawJobs, snapshotJobs()) {
				t.Fatal("corrupt preview changed raw jobs", err)
			}
			for _, current := range jobs {
				gotHistory, err := s.History(current.ID)
				if err != nil || !reflect.DeepEqual(histories[current.ID], gotHistory) {
					t.Fatal("corrupt preview changed History", current.ID, err)
				}
			}
			var retained string
			if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&retained); err != nil || retained != corrupt {
				t.Fatal("corrupt preview was consumed or repaired", err)
			}
			if _, err = db.Exec("UPDATE initial_previews SET body=?", raw); err != nil {
				t.Fatal(err)
			}
		})
	}
	if w = request("POST", "/initial/apply", consent); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	location, err := url.Parse(w.Header().Get("Location"))
	wantNotice := "Reviewed initial-library selection " + number + " approved and queued."
	if err != nil || location.Path != "/jobs" || location.Fragment != "" || len(location.Query()) != 1 || location.Query().Get("notice") != wantNotice {
		t.Fatal("apply redirect lost its exact notice", w.Header().Get("Location"), err)
	}
	jobsPage := request("GET", w.Header().Get("Location"), nil)
	if jobsPage.Code != 200 || !strings.Contains(jobsPage.Body.String(), wantNotice) {
		t.Fatal("Jobs did not show the committed selection notice", jobsPage.Code)
	}
	got, _ = s.Get(j.ID)
	if got.State != "queued" || got.Profile != 7 || got.ApprovalNote != saved.InitialReview.Input.Note || got.Approved.Designated["COMMENT"] != "uncertain" {
		t.Fatal("final consent lost reviewed decisions")
	}
	if w = request("POST", "/initial/apply", consent); w.Code != 400 || w.Header().Get("Location") != "" {
		t.Fatal("consent replay accepted or redirected to success")
	}
	page = request("GET", "/review?id=2", nil).Body.String()
	individual := classicalApprovalForm(t, page)
	individual.Set("initial_note", "Only batch evidence")
	individual.Set("profile", "7")
	individual.Set("complete", "yes")
	individual.Set("designation:COMMENT", "uncertain")
	if w = request("POST", "/review/initial", individual); w.Code != 200 {
		t.Fatal("batch preparation", w.Code, w.Body.String())
	}
	unselected, _ = s.Get(2)
	if unselected.DraftNote != "" {
		t.Fatal("batch evidence stored as ordinary draft", unselected.DraftNote)
	}
	// A new review may independently use the same words for both decisions.
	if _, err = db.Exec("UPDATE jobs SET body=json_set(body, '$.DraftNote', ?) WHERE id=?", "Only batch evidence", unselected.ID); err != nil {
		t.Fatal(err)
	}
	page = request("GET", "/review?id=2", nil).Body.String()
	if classicalApprovalForm(t, page).Get("note") != "Only batch evidence" {
		t.Fatal("independent draft was mistaken for legacy batch evidence")
	}
	// Simulate a saved review written by the previous version.
	if _, err = db.Exec("UPDATE jobs SET body=json_remove(json_set(body, '$.DraftNote', ?), '$.InitialReview.SeparateDraftNote') WHERE id=?", "Only batch evidence", unselected.ID); err != nil {
		t.Fatal(err)
	}
	page = request("GET", "/review?id=2", nil).Body.String()
	individual = classicalApprovalForm(t, page)
	if individual.Get("note") != "" || individual.Get("initial_note") != "Only batch evidence" {
		t.Fatal("legacy batch evidence entered individual form")
	}
	individual.Set("profile", "7")
	individual.Set("complete", "yes")
	individual.Set("designation:COMMENT", "uncertain")
	if w = request("POST", "/approve", individual); w.Code != 303 {
		t.Fatal("individual approval refused", w.Code, w.Body.String())
	}
	unselected, _ = s.Get(2)
	if unselected.ApprovalNote != "" {
		t.Fatal("batch evidence became individual approval evidence", unselected.ApprovalNote)
	}
}
