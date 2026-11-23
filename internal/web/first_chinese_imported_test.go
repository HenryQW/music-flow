package web

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestImportedFirstTitleAuthenticatedForm(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	j := flow.Job{ID: 1, Revision: 1, State: "review", Source: "sample.flac", DraftResolution: &flow.TitleResolution{Provider: "imported", Value: "<original>"}, FirstChinesePreview: &flow.FirstChineseTitle{Imported: &flow.ImportedTitleCredit{Evidence: "<credit>", At: time.Now().UTC()}, Preview: flow.ChineseTitlePreview{Original: "<original>", Converted: "<converted>", LanguageEvidence: "<language>"}}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
			t.Fatal("missing csrf token")
		}
		return m[1]
	}
	if w := request("GET", "/review/convert-title?id=1", nil); w.Code != 303 {
		t.Fatal("form is not authenticated", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	cookies = w.Result().Cookies()
	w = request("GET", "/review/convert-title?id=1", nil)
	page := w.Body.String()
	for _, want := range []string{"&lt;credit&gt;", "&lt;language&gt;", "&lt;original&gt;", "&lt;converted&gt;", `name="credit_evidence"`, `name="credit_consent"`, `name="chinese"`, `name="accept"`} {
		if w.Code != 200 || !strings.Contains(page, want) {
			t.Fatalf("form missing %s status %d", want, w.Code)
		}
	}
	for _, name := range []string{"credit_consent", "chinese", "accept"} {
		re := regexp.MustCompile(`<input[^>]*name="` + name + `"[^>]*>`)
		control := re.FindString(page)
		if control == "" || strings.Contains(control, "checked") {
			t.Fatalf("consent not initially clear: %s", control)
		}
	}
	for _, field := range []string{"credit_evidence", "credit_consent"} {
		values := url.Values{"csrf": {token(w)}, "id": {"1"}, "revision": {"1"}, "action": {"preview"}, "evidence": {"language"}, "chinese": {"yes"}, "credit_evidence": {"credit"}, "credit_consent": {"yes"}}
		values[field] = append(values[field], values[field][0])
		rejected := request("POST", "/review/convert-title", values)
		if rejected.Code != 400 {
			t.Fatalf("duplicate %s accepted", field)
		}
	}
}
