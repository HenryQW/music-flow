package web

import (
	"bytes"
	"database/sql"
	"fmt"
	"html"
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

func TestScanRecoveryReportCursor(t *testing.T) {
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
	raw := []byte{'{', 0, 255, '<'}
	for id := -99; id <= 1; id++ {
		if _, err := db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(?,?,?)", id, fmt.Sprintf("/synthetic/%d", id), raw); err != nil {
			t.Fatal(err)
		}
	}
	handler, err := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
	field := func(w *httptest.ResponseRecorder, name string) string {
		t.Helper()
		m := regexp.MustCompile(`name="` + name + `" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing %s", name)
		}
		return m[1]
	}
	link := func(w *httptest.ResponseRecorder, label string) string {
		t.Helper()
		m := regexp.MustCompile(`href="([^"]+)">` + label + `</a>`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatalf("missing %s link", label)
		}
		return html.UnescapeString(m[1])
	}
	w := request("GET", "/scan-recovery", nil, "")
	if w.Code != 303 {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	w = request("GET", "/login", nil, "")
	cookies = w.Result().Cookies()
	w = request("POST", "/login", url.Values{"csrf": {field(w, "csrf")}, "password": {"synthetic-password-for-tests"}}, "")
	if w.Code != 303 {
		t.Fatalf("login: %d", w.Code)
	}
	cookies = w.Result().Cookies()
	w = request("GET", "/scan-recovery?after=-5", nil, "")
	pageTwo := link(w, "Next report page")
	if pageTwo != "/scan-recovery?reports-after=0&after=-5" {
		t.Fatalf("next report page: %s", pageTwo)
	}
	w = request("GET", pageTwo, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Report 1:") {
		t.Fatalf("second report page: %d", w.Code)
	}
	evidence := link(w, "Review evidence")
	if evidence != "/scan-recovery?report=1&after=-5&reports-after=0" {
		t.Fatalf("evidence link: %s", evidence)
	}
	w = request("GET", evidence, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="after" value="-5"`) || !strings.Contains(w.Body.String(), `name="reports-after" value="0"`) {
		t.Fatalf("preview lost cursors: %d", w.Code)
	}
	csrf, proof := field(w, "csrf"), field(w, "preview")
	form := url.Values{"csrf": {csrf}, "preview": {proof}, "accept": {"yes"}, "after": {"-5"}, "reports-after": {"0"}}
	for _, key := range []string{"after", "reports-after"} {
		for _, invalid := range [][]string{{""}, {"0", "1"}, {"abc"}, {"9223372036854775808"}, {"-9223372036854775809"}} {
			bad := url.Values{}
			for k, v := range form {
				bad[k] = v
			}
			bad[key] = invalid
			if w = request("POST", "/scan-recovery", bad, ""); w.Code != 400 {
				t.Fatalf("invalid POST %s %q: %d", key, invalid, w.Code)
			}
			if w = request("GET", "/scan-recovery?"+url.Values{key: invalid}.Encode(), nil, ""); w.Code != 400 {
				t.Fatalf("invalid GET %s %q: %d", key, invalid, w.Code)
			}
		}
	}
	for _, key := range []string{"after", "reports-after"} {
		if w = request("POST", "/scan-recovery?"+key+"=0", form, ""); w.Code != 400 {
			t.Fatalf("duplicate query and form %s: %d", key, w.Code)
		}
		if w = request("GET", "/scan-recovery?report=0&"+key+"=", nil, ""); w.Code != 400 {
			t.Fatalf("invalid cursor while opening report %s: %d", key, w.Code)
		}
	}
	for _, path := range []string{
		"/scan-recovery?report=1&reports-after=0&reports-after=%zz",
		"/scan-recovery?report=0&after=0&after=%zz",
	} {
		if w = request("GET", path, nil, ""); w.Code != 400 {
			t.Fatalf("malformed query %s: %d", path, w.Code)
		}
	}
	if w = request("POST", "/scan-recovery?reports-after=%zz", form, ""); w.Code != 400 {
		t.Fatalf("malformed POST query: %d", w.Code)
	}
	if w = request("POST", "/scan-recovery", form, "http://evil.example"); w.Code != 403 {
		t.Fatalf("cross origin: %d", w.Code)
	}
	if _, err := db.Exec("UPDATE lidarr_hints SET body=? WHERE id=1", []byte("changed")); err != nil {
		t.Fatal(err)
	}
	w = request("POST", "/scan-recovery", form, "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), "report changed after preview") || link(w, "Return to scan recovery") != "/scan-recovery?after=-5&reports-after=0" {
		t.Fatalf("stale return: %d %s", w.Code, w.Body.String())
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM lidarr_report_acknowledgements WHERE report=1").Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale audit: %d %v", count, err)
	}
	if _, err := db.Exec("UPDATE lidarr_hints SET body=? WHERE id=1", raw); err != nil {
		t.Fatal(err)
	}
	w = request("GET", evidence, nil, "")
	form.Set("preview", field(w, "preview"))
	w = request("POST", "/scan-recovery", form, "")
	if w.Code != 303 || w.Header().Get("Location") != "/scan-recovery?after=-5&reports-after=0" {
		t.Fatalf("redirect: %d %s", w.Code, w.Header().Get("Location"))
	}
	var audited []byte
	if err := db.QueryRow("SELECT body FROM lidarr_report_acknowledgements WHERE report=1").Scan(&audited); err != nil || !bytes.Equal(audited, raw) {
		t.Fatalf("audit: %q %v", audited, err)
	}
	for _, cursor := range []string{"-9223372036854775808", "9223372036854775807"} {
		w = request("GET", "/scan-recovery?after="+cursor+"&reports-after="+cursor, nil, "")
		if w.Code != 200 {
			t.Fatalf("boundary %s: %d", cursor, w.Code)
		}
		badProof := url.Values{"csrf": {csrf}, "preview": {"forged"}, "after": {cursor}, "reports-after": {cursor}}
		w = request("POST", "/scan-recovery", badProof, "")
		if w.Code != 400 || link(w, "Return to scan recovery") != "/scan-recovery?after="+cursor+"&reports-after="+cursor {
			t.Fatalf("boundary return %s: %d", cursor, w.Code)
		}
	}
	intent := bytes.Repeat([]byte("x"), 2050)
	if _, err := db.Exec("INSERT INTO scan_intents(id,body) VALUES(1,?)", intent); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery?after=0&reports-after=0", nil, "")
	intentLink := link(w, "Review evidence")
	if intentLink != "/scan-recovery?id=1&after=0&reports-after=0" {
		t.Fatalf("intent link: %s", intentLink)
	}
	w = request("GET", intentLink, nil, "")
	proof = field(w, "preview")
	byteLink := link(w, "Next bytes")
	if !strings.Contains(byteLink, "&after=0&reports-after=0") {
		t.Fatalf("intent evidence link: %s", byteLink)
	}
	w = request("GET", byteLink, nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="after" value="0"`) || !strings.Contains(w.Body.String(), `name="reports-after" value="0"`) {
		t.Fatalf("intent form lost cursors: %d", w.Code)
	}
	w = request("POST", "/scan-recovery", url.Values{"csrf": {csrf}, "preview": {proof}, "accept": {"yes"}, "after": {"0"}, "reports-after": {"0"}}, "")
	if w.Code != 303 || w.Header().Get("Location") != "/scan-recovery?after=0&reports-after=0" {
		t.Fatalf("intent redirect: %d %s", w.Code, w.Header().Get("Location"))
	}
	if err := db.QueryRow("SELECT body FROM scan_intent_acknowledgements WHERE intent=1").Scan(&audited); err != nil || !bytes.Equal(audited, intent) {
		t.Fatalf("intent audit: %v", err)
	}
}
