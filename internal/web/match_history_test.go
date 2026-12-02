package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"html/template"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func matchHistoryFixture(t *testing.T, anonymous bool) http.Handler {
	t.Helper()
	dir := t.TempDir()
	input, data := filepath.Join(dir, "input"), filepath.Join(dir, "data")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(data, input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	job := flow.Job{ID: 1, Revision: 2, State: "review", Source: "Synthetic.flac"}
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", job.ID, job.Source, string(raw)); err != nil {
		t.Fatal(err)
	}
	handler, err := NewWithAnonymousAccess(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{}, anonymous)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestMatchHistoryTemplateEscapesEvidenceAndPages(t *testing.T) {
	templates, err := template.New("match_history.html").Funcs(template.FuncMap{"track": track, "jobURL": jobURL}).ParseFiles("templates/match_history.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := templates.ParseFiles("templates/navigation.html"); err != nil {
		t.Fatal(err)
	}
	if _, err := templates.Parse(`{{define "icon"}}{{end}}`); err != nil {
		t.Fatal(err)
	}
	job := flow.Job{ID: 1, Source: "<script>source</script>"}
	page := matchHistoryPage{Title: "History", Job: job, Before: 30, Next: 10, Entries: []flow.AutoMatchHistoryEntry{{
		ID: 10, SourceHash: "<hash>", Revision: 2, At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Result: flow.AutoMatchResult{Status: "<status>", Summary: "<summary>", Attempts: []string{"<attempt>"}, Candidates: []string{"<candidate>"}},
	}}}
	var output bytes.Buffer
	if err := templates.ExecuteTemplate(&output, "match-history-page", page); err != nil {
		t.Fatal(err)
	}
	body := output.String()
	for _, want := range []string{"&lt;script&gt;source&lt;/script&gt;", "&lt;hash&gt;", "&lt;status&gt;", "&lt;summary&gt;", "&lt;attempt&gt;", "&lt;candidate&gt;", "2026-01-02 03:04:05 UTC", "/match-history?id=1&amp;before=10", "/match-history?id=1\">Newest evidence", "before this feature may be unavailable"} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	if strings.Contains(body, "<script>source</script>") {
		t.Fatal("source was not escaped")
	}
	output.Reset()
	if err := templates.ExecuteTemplate(&output, "match-history-link", job); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `href="/match-history?id=1"`) {
		t.Fatalf("invalid history link: %s", output.String())
	}
}

func TestMatchHistoryRouteValidationAndAuth(t *testing.T) {
	handler := matchHistoryFixture(t, true)
	for _, path := range []string{
		"/match-history", "/match-history?id=0", "/match-history?id=1&id=2",
		"/match-history?id=1&before=0", "/match-history?id=1&before=-1", "/match-history?id=1&before=x",
		"/match-history?id=1&before=2&before=3", "/match-history?id=1&unexpected=x", "/match-history?id=1&before=%zz",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Errorf("%s: got status %d, want 400", path, res.Code)
		}
	}
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/match-history?id=1", nil))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "No match history recorded") {
		t.Fatalf("empty history: status %d body %s", res.Code, res.Body.String())
	}
	res = httptest.NewRecorder()
	protected := matchHistoryFixture(t, false)
	protected.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/match-history?id=1", nil))
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/login" {
		t.Fatalf("unauthenticated request: status %d location %q", res.Code, res.Header().Get("Location"))
	}
	res = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/match-history?id=999", nil)
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("missing job: status %d", res.Code)
	}
}
