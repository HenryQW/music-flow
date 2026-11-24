package web

import (
	"bytes"
	"database/sql"
	"encoding/hex"
	"fmt"
	"html"
	"math"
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

func TestScanRecoveryBoundedPaginationAndAudit(t *testing.T) {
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
	if w := request("GET", "/scan-recovery", nil); w.Code != 303 {
		t.Fatalf("unauthenticated GET %d", w.Code)
	}
	if w := request("GET", "/scan-recovery?after=0", nil); w.Code != 303 {
		t.Fatalf("unauthenticated paged GET %d", w.Code)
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
	if _, err = db.Exec("INSERT INTO scan_intents(id, body) VALUES(-1, 'unsupported text')"); err != nil {
		t.Fatal(err)
	}
	if page := request("GET", "/scan-recovery?id=-1", nil); page.Code != 400 || !strings.Contains(page.Body.String(), "Scans remain held") {
		t.Fatalf("unsupported record: %d %s", page.Code, page.Body.String())
	}
	if _, err = db.Exec("DELETE FROM scan_intents WHERE id=-1"); err != nil {
		t.Fatal(err)
	}
	large := append(bytes.Repeat([]byte{'A'}, 2048), []byte{0, 255, 60, 62}...)
	if _, err = db.Exec("INSERT INTO scan_intents(id, body) VALUES(0, ?)", large); err != nil {
		t.Fatal(err)
	}
	page := request("GET", "/scan-recovery?id=0", nil)
	if page.Code != 200 {
		t.Fatalf("zero preview %d: %s", page.Code, page.Body.String())
	}
	pageProof := field(page, "preview")
	if w := request("GET", "/scan-recovery?proof=forged&offset=2048", nil); w.Code != 400 {
		t.Fatalf("forged page %d", w.Code)
	}
	if w := request("GET", "/scan-recovery?proof="+pageProof+"&offset=1", nil); w.Code != 400 {
		t.Fatalf("invalid page offset %d", w.Code)
	}
	page = request("GET", "/scan-recovery?proof="+pageProof+"&offset=2048", nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), hex.EncodeToString(large[2048:])) {
		t.Fatalf("second evidence page %d: %s", page.Code, page.Body.String())
	}
	if _, err = db.Exec("DELETE FROM scan_intents WHERE id=0"); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery?id=1", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "&lt;script&gt;") {
		t.Fatalf("preview %d %s", w.Code, w.Body.String())
	}
	csrf, proof := field(w, "csrf"), field(w, "preview")
	form := url.Values{"csrf": {csrf}, "preview": {proof}, "accept": {"yes"}}
	if w = request("POST", "/scan-recovery", url.Values{"preview": {proof}, "accept": {"yes"}}); w.Code != 403 {
		t.Fatalf("missing csrf %d", w.Code)
	}
	if w = request("POST", "/scan-recovery", url.Values{"csrf": {csrf}, "preview": {"forged"}, "accept": {"yes"}, "after": {"0"}}); w.Code != 400 || !strings.Contains(w.Body.String(), `href="/scan-recovery?after=0"`) {
		t.Fatalf("forged proof %d %s", w.Code, w.Body.String())
	}
	for _, cursor := range []string{"", "0", "-9223372036854775808", "9223372036854775807"} {
		target := "/scan-recovery"
		values := url.Values{"csrf": {csrf}, "accept": {"yes"}}
		if cursor != "" {
			target += "?after=" + cursor
			values.Set("after", cursor)
		}
		w = request("GET", "/scan-recovery?id=1", nil)
		values.Set("preview", field(w, "preview"))
		changed := []byte(`changed`)
		if _, err = db.Exec("UPDATE scan_intents SET body=? WHERE id=1", changed); err != nil {
			t.Fatal(err)
		}
		w = request("POST", "/scan-recovery", values)
		if w.Code != 400 || !strings.Contains(w.Body.String(), "changed after the page loaded") || !strings.Contains(w.Body.String(), `href="`+target+`"`) {
			t.Fatalf("stale proof cursor %q: %d %s", cursor, w.Code, w.Body.String())
		}
		if w = request("GET", target, nil); w.Code != 200 {
			t.Fatalf("return to cursor %q: %d", cursor, w.Code)
		}
		var stored []byte
		var audits int
		if err = db.QueryRow("SELECT body FROM scan_intents WHERE id=1").Scan(&stored); err != nil || !bytes.Equal(stored, changed) {
			t.Fatalf("stale evidence changed: %q %v", stored, err)
		}
		if err = db.QueryRow("SELECT count(*) FROM scan_intent_acknowledgements WHERE intent=1").Scan(&audits); err != nil || audits != 0 {
			t.Fatalf("stale evidence audited: %d %v", audits, err)
		}
		if _, err = db.Exec("UPDATE scan_intents SET body=? WHERE id=1", raw); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec(`CREATE TRIGGER fail_audit BEFORE INSERT ON scan_intent_acknowledgements BEGIN SELECT RAISE(ABORT, '<script>'); END`); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/scan-recovery?id=1", nil)
	proof = field(w, "preview")
	form.Set("preview", proof)
	w = request("POST", "/scan-recovery", form)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "&lt;script&gt;") || strings.Contains(w.Body.String(), "<script>") {
		t.Fatalf("unescaped audit error: %d %s", w.Code, w.Body.String())
	}
	if _, err = db.Exec(`DROP TRIGGER fail_audit`); err != nil {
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

	// Unsupported early records must not hide later supported records.
	if _, err = db.Exec("INSERT INTO scan_intents(id, body) VALUES(?, zeroblob(8388608))", int64(math.MinInt64)); err != nil {
		t.Fatal(err)
	}
	for id := int64(-202); id < 0; id++ {
		if _, err = db.Exec("INSERT INTO scan_intents(id, body) VALUES(?, 'unsupported')", id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("INSERT INTO scan_intents(id, body) VALUES(0, ?), (?, ?)", large, int64(math.MaxInt64), []byte("last")); err != nil {
		t.Fatal(err)
	}
	for _, cursor := range []string{"", "abc", "9223372036854775808", "0&after=1"} {
		if page = request("GET", "/scan-recovery?after="+cursor, nil); page.Code != 400 {
			t.Fatalf("invalid cursor %q: %d", cursor, page.Code)
		}
	}
	for _, tc := range []struct{ cursor, want string }{
		{"-9223372036854775808", "Intent -202"},
		{"0", "Intent 9223372036854775807"},
	} {
		page = request("GET", "/scan-recovery?after="+tc.cursor, nil)
		if page.Code != 200 || !strings.Contains(page.Body.String(), tc.want) {
			t.Fatalf("cursor %s: %d", tc.cursor, page.Code)
		}
	}
	path := "/scan-recovery"
	var ids []int64
	idPattern := regexp.MustCompile(`<li>Intent (-?[0-9]+)`)
	nextPattern := regexp.MustCompile(`href="(/scan-recovery\?after=-?[0-9]+)">Next intents</a>`)
	for {
		page = request("GET", path, nil)
		if page.Code != 200 {
			t.Fatalf("list %s: %d", path, page.Code)
		}
		for _, match := range idPattern.FindAllStringSubmatch(page.Body.String(), -1) {
			id, err := strconv.ParseInt(match[1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		next := nextPattern.FindStringSubmatch(page.Body.String())
		if len(next) == 0 {
			break
		}
		path = next[1]
	}
	expected := []int64{math.MinInt64}
	for id := int64(-202); id < 0; id++ {
		expected = append(expected, id)
	}
	expected = append(expected, 0, math.MaxInt64)
	if fmt.Sprint(ids) != fmt.Sprint(expected) {
		t.Fatalf("paged identifiers: got %d, want %d", len(ids), len(expected))
	}
	link := regexp.MustCompile(`href="(/scan-recovery\?id=0&amp;after=-?[0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(link) != 2 {
		t.Fatal("missing zero preview link on last page")
	}
	page = request("GET", html.UnescapeString(link[1]), nil)
	if page.Code != 200 {
		t.Fatalf("zero preview after paging: %d", page.Code)
	}
	proof = field(page, "preview")
	byteLink := regexp.MustCompile(`href="(/scan-recovery\?proof=[a-f0-9]+&amp;offset=2048&amp;after=-?[0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(byteLink) != 2 {
		t.Fatal("evidence link lost the identifier page")
	}
	page = request("GET", html.UnescapeString(byteLink[1]), nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), hex.EncodeToString(large[2048:])) {
		t.Fatalf("zero evidence page: %d", page.Code)
	}
	cursorField := regexp.MustCompile(`name="after" value="(-?[0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(cursorField) != 2 {
		t.Error("acknowledgement form lost its list cursor")
	} else {
		for _, invalid := range [][]string{{""}, {"9223372036854775808"}, {"0", "1"}} {
			w = request("POST", "/scan-recovery", url.Values{"csrf": {csrf}, "preview": {proof}, "accept": {"yes"}, "after": invalid})
			if w.Code != 400 {
				t.Fatalf("invalid acknowledgement cursor %q: %d", invalid, w.Code)
			}
		}
		w = request("POST", "/scan-recovery", url.Values{"csrf": {csrf}, "preview": {proof}, "accept": {"yes"}, "after": {cursorField[1]}})
		if w.Code != 303 || w.Header().Get("Location") != "/scan-recovery?after="+cursorField[1] {
			t.Fatalf("zero acknowledgement: %d location %q", w.Code, w.Header().Get("Location"))
		}
	}
	var zeroAudit []byte
	var storageClass string
	if err = db.QueryRow("SELECT typeof(body), body FROM scan_intent_acknowledgements WHERE intent=0").Scan(&storageClass, &zeroAudit); err != nil || storageClass != "blob" || !bytes.Equal(zeroAudit, large) {
		t.Fatalf("zero audit: %s %v", storageClass, err)
	}
	page = request("GET", "/scan-recovery?id=9223372036854775807&after=0", nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), `name="after" value="0"`) {
		t.Fatalf("zero cursor form: %d", page.Code)
	}
	proof = field(page, "preview")
	w = request("POST", "/scan-recovery", url.Values{"csrf": {csrf}, "preview": {proof}, "accept": {"yes"}, "after": {"0"}})
	if w.Code != 303 || w.Header().Get("Location") != "/scan-recovery?after=0" {
		t.Fatalf("zero cursor redirect: %d %q", w.Code, w.Header().Get("Location"))
	}
}
