package web

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestScanRecoveryPreviewAuthorizationAndAudit(t *testing.T) {
	base := t.TempDir()
	data, input, output := filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	raw := []byte(`{"bad":"<script>","unknown":true}`)
	if _, err = db.Exec("INSERT INTO scan_intents(body) VALUES(?)", raw); err != nil {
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
	field := func(w *httptest.ResponseRecorder, name string) string {
		t.Helper()
		m := regexp.MustCompile(`name="` + name + `" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing %s in %s", name, w.Body.String())
		}
		return m[1]
	}
	secured := handler
	handler, err = NewWithAnonymousAccess(store, "", "http://localhost:8080", LidarrConfig{}, true)
	if err != nil {
		t.Fatal(err)
	}
	preview := request("GET", "/scan-recovery?id=1", nil)
	if preview.Code != 200 || field(preview, "preview") == "" {
		t.Fatalf("preview without sign-in: %d", preview.Code)
	}
	handler = secured
	if w := request("GET", "/scan-recovery", nil); w.Code != 303 {
		t.Fatalf("unauthenticated GET %d", w.Code)
	}
	if w := request("POST", "/scan-recovery", nil); w.Code != 401 {
		t.Fatalf("unauthenticated POST %d", w.Code)
	}
	w := request("GET", "/login", nil)
	cookies = w.Result().Cookies()
	loginCSRF := field(w, "csrf")
	w = request("POST", "/login", url.Values{"csrf": {loginCSRF}, "password": {"synthetic-password-for-tests"}})
	if w.Code != 303 {
		t.Fatalf("login %d", w.Code)
	}
	cookies = w.Result().Cookies()
	w = request("GET", "/scan-recovery?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;script&gt;") {
		t.Fatalf("preview %d %s", w.Code, w.Body.String())
	}
	// Browsers send Origin: null for forms under no-referrer, which the
	// cross-origin guard correctly rejects. Same-origin keeps forms usable.
	if got := w.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("preview referrer policy = %q", got)
	}
	csrf, proof := field(w, "csrf"), field(w, "preview")
	form := url.Values{"csrf": {csrf}, "preview": {proof}}
	if w = request("POST", "/scan-recovery", url.Values{"preview": {proof}}); w.Code != 403 {
		t.Fatalf("missing csrf %d", w.Code)
	}
	if w = request("POST", "/scan-recovery", url.Values{"csrf": {csrf}, "preview": {"forged"}}); w.Code != 400 {
		t.Fatalf("forged proof %d", w.Code)
	}
	if _, err = db.Exec("UPDATE scan_intents SET body=? WHERE id=1", []byte(`changed`)); err != nil {
		t.Fatal(err)
	}
	if w = request("POST", "/scan-recovery", form); w.Code != 400 {
		t.Fatalf("stale proof %d", w.Code)
	}
	if got := w.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("refusal referrer policy = %q", got)
	}
	if _, err = db.Exec("UPDATE scan_intents SET body=? WHERE id=1", raw); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery?id=1", nil)
	proof = field(w, "preview")
	form.Set("preview", proof)
	if w = request("POST", "/scan-recovery", form); w.Code != 303 {
		t.Fatalf("acknowledge %d %s", w.Code, w.Body.String())
	}
	var audited []byte
	if err = db.QueryRow("SELECT body FROM scan_intent_acknowledgements WHERE intent=1").Scan(&audited); err != nil || string(audited) != string(raw) {
		t.Fatalf("audit %q %v", audited, err)
	}
	if _, err = db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", "/synthetic", `{broken`); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery?report=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "{broken") {
		t.Fatalf("report preview %d %s", w.Code, w.Body.String())
	}
	form.Set("preview", field(w, "preview"))
	if w = request("POST", "/scan-recovery", form); w.Code != 303 {
		t.Fatalf("report acknowledgement %d %s", w.Code, w.Body.String())
	}
	if err = db.QueryRow("SELECT body FROM lidarr_report_acknowledgements WHERE report=1").Scan(&audited); err != nil || string(audited) != `{broken` {
		t.Fatalf("report audit %q %v", audited, err)
	}
	if _, err = db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(0,'/signed-zero','{bad'),(-1,'/signed-negative','{bad')"); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery", nil)
	if !strings.Contains(w.Body.String(), "report=0") || !strings.Contains(w.Body.String(), "report=-1") {
		t.Fatalf("signed identifiers missing: %s", w.Body.String())
	}
	for _, id := range []string{"0", "-1"} {
		w = request("GET", "/scan-recovery?report="+id, nil)
		if w.Code != 200 {
			t.Fatalf("report %s preview: %d", id, w.Code)
		}
		form.Set("preview", field(w, "preview"))
		if w = request("POST", "/scan-recovery", form); w.Code != 303 {
			t.Fatalf("report %s acknowledgement: %d %s", id, w.Code, w.Body.String())
		}
	}
	if _, err = db.Exec("INSERT INTO scan_intents(body) VALUES(?)", []byte(strings.Repeat("x", 65537))); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery?id=2", nil)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Scans remain held") || strings.Contains(w.Body.String(), "Acknowledge evidence") {
		t.Fatalf("oversized intent was not visibly held: %d %s", w.Code, w.Body.String())
	}
	if _, err = db.Exec("UPDATE scan_intents SET body=? WHERE id=2", []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE scan_intents RENAME TO synthetic_unavailable_intents"); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/scan", url.Values{"csrf": {csrf}})
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "cannot check private scan intents") {
		t.Fatalf("scan admission error: %d", w.Code)
	}
	if _, err = db.Exec("ALTER TABLE synthetic_unavailable_intents RENAME TO scan_intents"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE jobs RENAME TO synthetic_unavailable_jobs"); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/scan", url.Values{"csrf": {csrf}})
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Cannot read jobs.") || !strings.Contains(w.Body.String(), "Private staging check") {
		t.Fatalf("scan error with unavailable songs: %d", w.Code)
	}
	if _, err = db.Exec("ALTER TABLE synthetic_unavailable_jobs RENAME TO jobs"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("ALTER TABLE lidarr_hints RENAME TO synthetic_unavailable_reports"); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/scan", url.Values{"csrf": {csrf}})
	if w.Code < 400 || !strings.Contains(w.Body.String(), "Scan stopped after") || !strings.Contains(w.Body.String(), `id="map-title"`) {
		t.Fatalf("scan error with unavailable reports: %d", w.Code)
	}
	w = request("GET", "/scan-recovery?id=2", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Held reports could not be read") || !strings.Contains(w.Body.String(), "Evidence for intent 2") {
		t.Fatalf("report error blocked intent recovery: %d %s", w.Code, w.Body.String())
	}
}
