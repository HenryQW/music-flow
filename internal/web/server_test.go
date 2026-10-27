package web

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestUnauthorizedMutationsAndSession(t *testing.T) {
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "input"), 0700); e != nil {
		t.Fatal(e)
	}
	store, e := flow.Open(filepath.Join(dir, "data"), filepath.Join(dir, "input"), filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080")
	if e != nil {
		t.Fatal(e)
	}
	request := func(method, path string, form url.Values, cookies []*http.Cookie, origin string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for _, path := range []string{"/scan", "/approve", "/review/lookup", "/review/select", "/action", "/settings", "/settings/priority", "/logout"} {
		w := request("POST", path, url.Values{"profile": {"1"}, "complete": {"yes"}}, nil, "")
		if w.Code != 401 {
			t.Fatalf("unauthorized %s: %d", path, w.Code)
		}
	}
	if w := request("GET", "/history?id=1", nil, nil, ""); w.Code != 303 {
		t.Fatalf("unauthenticated history: %d", w.Code)
	}
	w := request("GET", "/login", nil, nil, "")
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	match := csrfPattern.FindStringSubmatch(w.Body.String())
	if len(match) != 2 {
		t.Fatal("sign-in form has no request token")
	}
	preauth := w.Result().Cookies()
	w = request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {"forged"}}, preauth, "")
	if w.Code != 403 {
		t.Fatal("login request forgery accepted")
	}
	w = request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {match[1]}}, preauth, "")
	if w.Code != 303 {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body.String())
	}
	cookies := w.Result().Cookies()
	w = request("GET", "/settings", nil, cookies, "")
	match = csrfPattern.FindStringSubmatch(w.Body.String())
	if len(match) != 2 {
		t.Fatalf("authenticated settings: %s", w.Body.String())
	}
	csrf := match[1]
	for _, path := range []string{"/scan", "/approve", "/review/lookup", "/review/select", "/action", "/settings", "/settings/priority", "/logout"} {
		w = request("POST", path, url.Values{"profile": {"1"}, "complete": {"yes"}}, cookies, "")
		if w.Code != 403 {
			t.Fatalf("missing token %s: %d", path, w.Code)
		}
	}
	w = request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"1"}}, cookies, "https://untrusted.invalid")
	if w.Code != 403 || store.Settings().Profile != 0 {
		t.Fatal("cross-origin mutation accepted")
	}
	w = request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"1"}, "paused": {"yes"}}, cookies, "http://localhost:8080")
	if w.Code != 303 || store.Settings().Profile != 1 || !store.Settings().Paused {
		t.Fatal("authorized settings not saved")
	}
	// The order must name every configured source once; rejection keeps the saved order.
	saved := store.Settings().Priority
	reversed := slices.Clone(saved)
	slices.Reverse(reversed)
	for _, order := range [][]string{saved[1:], append(slices.Clone(saved[1:]), saved[1]), append(slices.Clone(saved[1:]), "Injected source")} {
		w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": order}, cookies, "")
		if w.Code != 400 || !slices.Equal(store.Settings().Priority, saved) {
			t.Fatalf("invalid order %v: %d", order, w.Code)
		}
	}
	// The form used without JavaScript moves one listed source to a position from 1 to 6.
	for _, move := range [][2]string{{saved[0], "0"}, {saved[0], "7"}, {saved[0], "first"}, {"Injected source", "1"}} {
		w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": saved, "move": {move[0]}, "to": {move[1]}}, cookies, "")
		if w.Code != 400 || !slices.Equal(store.Settings().Priority, saved) {
			t.Fatalf("invalid move %v: %d", move, w.Code)
		}
	}
	w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": saved, "move": {saved[5]}, "to": {"2"}}, cookies, "")
	moved := []string{saved[0], saved[5], saved[1], saved[2], saved[3], saved[4]}
	if w.Code != 303 || !slices.Equal(store.Settings().Priority, moved) {
		t.Fatalf("move to position not saved: %d %v", w.Code, store.Settings().Priority)
	}
	w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": reversed, "move": {""}, "to": {"1"}}, cookies, "")
	if w.Code != 303 || !slices.Equal(store.Settings().Priority, reversed) || store.Settings().Profile != 1 || !store.Settings().Paused {
		t.Fatal("valid order not saved, or other settings changed")
	}
	w = request("POST", "/logout", url.Values{"csrf": {csrf}}, cookies, "")
	if w.Code != 303 {
		t.Fatal("logout failed")
	}
	w = request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"0"}}, cookies, "")
	if w.Code != 401 || store.Settings().Profile != 1 {
		t.Fatal("revoked session mutated settings")
	}
	jobs, e := store.List()
	if e != nil || len(jobs) != 0 {
		t.Fatal("unauthorized requests created jobs")
	}
}

// Lookup and candidate choice are ordinary form posts that redirect back to the
// review. The typed note and the latest search controls must survive them, and
// a candidate is chosen only for its own storefront and release.
func TestReviewFormKeepsNoteQueryAndCandidateIdentity(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.MkdirAll(filepath.Join(input, "Artist"), 0700); e != nil {
		t.Fatal(e)
	}
	src := filepath.Join(input, "Artist", "Song.flac")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2",
		"-metadata", "title=Song", "-metadata", "artist=Artist", src).CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	var fail atomic.Bool
	song := func(store string, collection int) map[string]any {
		return map[string]any{"wrapperType": "track", "kind": "song", "trackId": 100, "collectionId": collection, "trackName": "Song", "artistName": "Artist",
			"collectionName": store + " Album", "discNumber": 1, "discCount": 1, "trackNumber": 2, "trackCount": 9, "trackTimeMillis": 1000}
	}
	collections := map[string]map[string]any{"10": song("HK", 10), "20": song("TW", 20)}
	itunes := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		q := r.URL.Query()
		var results []any
		if r.URL.Path == "/search" {
			results = []any{song(q.Get("country"), map[string]int{"HK": 10, "TW": 20}[q.Get("country")])}
		} else if c := collections[q.Get("id")]; c != nil {
			results = []any{map[string]any{"wrapperType": "collection", "collectionId": c["collectionId"], "artistName": "Album Artist", "collectionName": c["collectionName"], "trackCount": 9}, c}
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer itunes.Close()
	store, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	store.Catalogue = flow.NewITunes(itunes.URL)
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080")
	if e != nil {
		t.Fatal(e)
	}
	var cookies []*http.Cookie
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == "POST" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if c := w.Result().Cookies(); len(c) > 0 {
			cookies = append(cookies, c...)
		}
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrfPattern.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	csrf := csrfPattern.FindStringSubmatch(request("GET", "/jobs", nil).Body.String())[1]
	if w := request("POST", "/scan", url.Values{"csrf": {csrf}, "complete": {"yes"}}); w.Code != 303 {
		t.Fatalf("scan: %d", w.Code)
	}
	// submit posts the review form as a browser does: every field as shown, the
	// note, both search controls and the pressed button.
	field := regexp.MustCompile(`(?s)<textarea[^>]* name="([A-Z]+|note)"[^>]*>(.*?)</textarea>`)
	submit := func(action, button, value, note, storefront, by string, edit map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		page := request("GET", "/review?id=1", nil).Body.String()
		form := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]},
			"note": {note}, "store": {storefront}, "by": {by}, button: {value}}
		for _, m := range field.FindAllStringSubmatch(page, -1) {
			if m[1] != "note" {
				form.Set(m[1], html.UnescapeString(m[2]))
			}
		}
		for k, v := range edit {
			form.Set(k, v)
		}
		return request("POST", action, form)
	}
	review := func() string { return request("GET", "/review?id=1", nil).Body.String() }
	expect := func(page, want, why string) {
		t.Helper()
		if !strings.Contains(page, want) {
			t.Fatalf("%s: page lacks %q", why, want)
		}
	}
	if w := submit("/review/lookup", "lookup", "find", "Checked the sleeve", "HK", "artist", nil); w.Code != 303 {
		t.Fatalf("find metadata: %d %s", w.Code, w.Body.String())
	}
	page = review()
	expect(page, ">Checked the sleeve</textarea>", "note lost after Find metadata")
	expect(page, `id="choose-100"`, "candidate missing")
	if w := submit("/review/select", "candidate", "100", "Checked the sleeve and booklet", "HK", "artist", nil); w.Code != 303 {
		t.Fatalf("use this: %d", w.Code)
	}
	page = review()
	expect(page, ">Checked the sleeve and booklet</textarea>", "note lost after Use this")
	expect(page, "Chosen</span>", "selection not shown")
	// A failed attempt in another storefront and mode keeps those controls and
	// the note; the kept candidates still name the storefront that returned them.
	fail.Store(true)
	if w := submit("/review/lookup", "lookup", "retry", "Third note", "TW", "album", nil); w.Code != 303 {
		t.Fatalf("failed retry: %d", w.Code)
	}
	fail.Store(false)
	page = review()
	expect(page, ">Third note</textarea>", "note lost after a failed lookup")
	expect(page, `value="TW" selected`, "attempted storefront replaced by the earlier one")
	expect(page, `value="album" selected`, "attempted search field replaced by the earlier one")
	expect(page, "iTunes HK storefront · title and artist", "kept candidates lost their provenance")
	expect(page, "unavailable (HTTP 503)", "failure not shown")
	// The same track ID in another storefront and release is a different candidate.
	if w := submit("/review/lookup", "lookup", "retry", "Third note", "TW", "artist", nil); w.Code != 303 {
		t.Fatalf("TW lookup: %d", w.Code)
	}
	page = review()
	expect(page, "iTunes TW storefront", "TW results missing")
	expect(page, `id="choose-100"`, "a candidate from another storefront and release cannot be chosen")
	if w := submit("/review/select", "candidate", "100", "Third note", "TW", "artist", nil); w.Code != 303 {
		t.Fatalf("choose TW: %d", w.Code)
	}
	expect(review(), "TW storefront</span><span>track 100</span><span>release 20</span>", "TW candidate not chosen")
	// A rejected request shows what was submitted.
	w := submit("/review/lookup", "lookup", "retry", "Rejected note", "JP", "album", map[string]string{"ALBUM": ""})
	if w.Code != 400 {
		t.Fatalf("empty album search: %d", w.Code)
	}
	expect(w.Body.String(), ">Rejected note</textarea>", "rejected request lost the note")
	expect(w.Body.String(), `value="JP" selected`, "rejected request lost the storefront")
	if h := request("GET", "/history?id=1", nil).Body.String(); strings.Contains(h, "Checked the sleeve") || strings.Contains(h, "Third note") || strings.Contains(h, "Song Artist") {
		t.Fatal("history recorded the note or the search text")
	}
}
