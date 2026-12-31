package web

import (
	"context"
	"database/sql"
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
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
	"go.senan.xyz/taglib"
)

func TestUnauthorizedMutationsAndSession(t *testing.T) {
	const password = "synthetic-password-for-tests"
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "input"), 0700); e != nil {
		t.Fatal(e)
	}
	store, e := flow.Open(filepath.Join(dir, "data"), filepath.Join(dir, "input"), filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	handler, e := New(store, password, "http://localhost:8080", LidarrConfig{})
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
	for _, path := range []string{"/scan", "/approve", "/review/initial", "/initial/preview", "/initial/apply", "/identifiers", "/review/lookup", "/review/select", "/review/musicbrainz", "/review/title", "/review/acoustid", "/review/identity", "/review/lyrics", "/action", "/outputs/retain", "/journal/archive", "/link", "/link/cancel", "/release", "/release/leave", "/release/correct", "/release/correct/apply", "/lyrics", "/lyrics/apply", "/instrumental", "/refresh", "/refresh/apply", "/settings", "/settings/priority", "/logout"} {
		w := request("POST", path, url.Values{"profile": {"1"}, "complete": {"yes"}}, nil, "")
		if w.Code != 401 {
			t.Fatalf("unauthorized %s: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/initial", "/history?id=1", "/identifiers?id=1", "/outputs?id=1", "/journal/archive?id=1", "/link?id=1&target=2", "/link/cancel?id=1", "/releases", "/release?track=1", "/release/leave?id=1", "/release/correct?release=1", "/lyrics?id=1", "/instrumental?id=1", "/refresh?id=1"} {
		if w := request("GET", path, nil, nil, ""); w.Code != 303 {
			t.Fatalf("unauthenticated %s: %d", path, w.Code)
		}
	}
	poll := httptest.NewRequest(http.MethodGet, "/jobs", nil)
	poll.Header.Set("HX-Request", "true")
	poll.Header.Set("HX-Request-Type", "partial")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, poll)
	if response.Code != http.StatusUnauthorized || response.Header().Get("HX-Redirect") != "/login" || response.Body.Len() != 0 {
		t.Fatal("expired Jobs poll did not request top-level sign-in", response.Code)
	}
	w := request("GET", "/login", nil, nil, "")
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	match := csrfPattern.FindStringSubmatch(w.Body.String())
	if len(match) != 2 {
		t.Fatal("sign-in form has no request token")
	}
	preauth := w.Result().Cookies()
	w = request("POST", "/login", url.Values{"password": {password}, "csrf": {"forged"}}, preauth, "")
	if w.Code != 403 {
		t.Fatal("login request forgery accepted")
	}
	for _, tc := range []struct {
		name   string
		query  url.Values
		form   url.Values
		status int
	}{
		{"query password", url.Values{"password": {password}}, url.Values{"csrf": {match[1]}}, 401},
		{"wrong body password", url.Values{"password": {password}}, url.Values{"csrf": {match[1]}, "password": {"wrong"}}, 401},
		{"duplicate password", nil, url.Values{"csrf": {match[1]}, "password": {password, password}}, 401},
		{"query token", url.Values{"csrf": {match[1]}}, url.Values{"password": {password}}, 403},
		{"duplicate token", nil, url.Values{"csrf": {match[1], match[1]}, "password": {password}}, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := url.URL{Path: "/login", RawQuery: tc.query.Encode()}
			w := request("POST", u.String(), tc.form, preauth, "")
			if w.Code != tc.status || len(w.Result().Cookies()) != 0 || strings.Contains(w.Body.String(), password) {
				t.Fatalf("invalid credentials produced status %d or exposed credentials or cookies", w.Code)
			}
		})
	}
	w = request("POST", "/login", url.Values{"password": {password}, "csrf": {match[1]}}, preauth, "")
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
	for _, path := range []string{"/scan", "/approve", "/review/initial", "/initial/preview", "/initial/apply", "/identifiers", "/review/lookup", "/review/select", "/review/musicbrainz", "/review/title", "/review/acoustid", "/review/identity", "/review/lyrics", "/action", "/outputs/retain", "/journal/archive", "/link", "/link/cancel", "/release", "/release/leave", "/release/correct", "/release/correct/apply", "/lyrics", "/lyrics/apply", "/instrumental", "/refresh", "/refresh/apply", "/settings", "/settings/priority", "/logout"} {
		w = request("POST", path, url.Values{"profile": {"1"}, "complete": {"yes"}}, cookies, "")
		if w.Code != 403 {
			t.Fatalf("missing token %s: %d", path, w.Code)
		}
	}
	w = request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"1"}}, cookies, "https://untrusted.invalid")
	if w.Code != 403 || store.Settings().Profile != 0 {
		t.Fatal("cross-origin mutation accepted")
	}
	w = request("POST", "/settings", url.Values{"csrf": {csrf}, "profile": {"1"}, "paused": {"yes"}, "settings_version": {store.Settings().SettingsVersion()}}, cookies, "http://localhost:8080")
	if w.Code != 303 || store.Settings().Profile != 1 || !store.Settings().Paused {
		t.Fatal("authorized settings not saved")
	}
	// The order must name every configured source once; rejection keeps the saved order.
	saved := store.Settings().Priority
	reversed := slices.Clone(saved)
	slices.Reverse(reversed)
	for _, order := range [][]string{saved[1:], append(slices.Clone(saved[1:]), saved[1]), append(slices.Clone(saved[1:]), "Injected source")} {
		w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": order, "priority_version": {store.Settings().PriorityVersion()}}, cookies, "")
		if w.Code != 400 || !slices.Equal(store.Settings().Priority, saved) {
			t.Fatalf("invalid order %v: %d", order, w.Code)
		}
	}
	// The form used without JavaScript moves one listed source to a position from 1 to 6.
	for _, move := range [][2]string{{saved[0], "0"}, {saved[0], "7"}, {saved[0], "first"}, {"Injected source", "1"}} {
		w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": saved, "move": {move[0]}, "to": {move[1]}, "priority_version": {store.Settings().PriorityVersion()}}, cookies, "")
		if w.Code != 400 || !slices.Equal(store.Settings().Priority, saved) {
			t.Fatalf("invalid move %v: %d", move, w.Code)
		}
	}
	w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": saved, "move": {saved[5]}, "to": {"2"}, "priority_version": {store.Settings().PriorityVersion()}}, cookies, "")
	moved := []string{saved[0], saved[5], saved[1], saved[2], saved[3], saved[4]}
	if w.Code != 303 || !slices.Equal(store.Settings().Priority, moved) {
		t.Fatalf("move to position not saved: %d %v", w.Code, store.Settings().Priority)
	}
	w = request("POST", "/settings/priority", url.Values{"csrf": {csrf}, "order": reversed, "move": {""}, "to": {"1"}, "priority_version": {store.Settings().PriorityVersion()}}, cookies, "")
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
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=10", "-ac", "2",
		"-metadata", "title=Song", "-metadata", "artist=Artist", "-metadata", "album_artist=Album Artist", "-metadata", "disc=1/1", "-metadata", "track=2/9", "-metadata", "MUSICBRAINZ_ALBUMID="+mbRelease,
		"-metadata", "MUSICBRAINZ_RELEASETRACKID="+mbTrack, "-metadata", "MUSICBRAINZ_TRACKID="+mbRecording, src).CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	musicbrainz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		credit := []any{map[string]any{"name": "Composer"}}
		json.NewEncoder(w).Encode(map[string]any{"id": mbRelease, "title": "Release", "artist-credit": credit, "media": []any{map[string]any{"position": 1, "track-count": 9,
			"tracks": []any{map[string]any{"id": mbTrack, "position": 2, "title": "Song", "length": 10000, "artist-credit": credit, "recording": map[string]any{"id": mbRecording, "title": "Song"}}}}}})
	}))
	defer musicbrainz.Close()
	acoustid := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"ok","results":[{"id":"44444444-4444-4444-8444-444444444444","score":0.9,"recordings":[{"id":"` + mbRecording + `"}]}]}`))
	}))
	defer acoustid.Close()
	var fail, renamed atomic.Bool
	song := func(store string, collection int) map[string]any {
		title, artist := "Song", "Artist"
		if renamed.Load() {
			title, artist = "Song (Remaster)", "Reviewed Artist"
		}
		return map[string]any{"wrapperType": "track", "kind": "song", "trackId": 100, "collectionId": collection, "trackName": title, "artistName": artist,
			"collectionName": store + " Album", "discNumber": 1, "discCount": 1, "trackNumber": 2, "trackCount": 9, "trackTimeMillis": 10000}
	}
	itunes := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			w.WriteHeader(503)
			return
		}
		collections := map[string]map[string]any{"10": song("HK", 10), "20": song("TW", 20)}
		q := r.URL.Query()
		results := []any{}
		if r.URL.Path == "/search" {
			if q.Get("country") != "CN" {
				results = []any{song(q.Get("country"), map[string]int{"HK": 10, "TW": 20}[q.Get("country")])}
			}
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
	store.Catalogue.Base, store.MusicBrainz.Base, store.AcoustID.Base = itunes.URL, musicbrainz.URL, acoustid.URL
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
	discoveryPage := request("GET", "/", nil).Body.String()
	if !strings.Contains(discoveryPage, "Scan: not started") || !strings.Contains(discoveryPage, "Confirm that the import has finished before approval") {
		t.Fatal("Overview does not show discovery and import state")
	}
	csrf := csrfPattern.FindStringSubmatch(discoveryPage)[1]
	// Discovery needs no completed-import claim; approval needs its own.
	if w := request("POST", "/scan", url.Values{"csrf": {csrf}}); w.Code != 303 {
		t.Fatalf("scan: %d", w.Code)
	}
	if page := request("GET", "/jobs", nil).Body.String(); !strings.Contains(page, "Scan: complete") {
		t.Fatal("completed traversal not shown")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := store.Scan(cancelled); e == nil {
		t.Fatal("cancelled scan succeeded")
	}
	if page := request("GET", "/jobs", nil).Body.String(); !strings.Contains(page, "Scan: partial") {
		t.Fatal("partial traversal not shown")
	}
	bad := filepath.Join(store.InputPath, "bad<script>.flac")
	if e := os.WriteFile(bad, []byte("invalid synthetic audio"), 0600); e != nil {
		t.Fatal(e)
	}
	if w := request("POST", "/scan", url.Values{"csrf": {csrf}}); w.Code != 303 {
		t.Fatalf("finished scan with a refused file: %d", w.Code)
	}
	if page := request("GET", "/jobs", nil).Body.String(); !strings.Contains(page, "Scan: complete") || !strings.Contains(page, "1 refused") || !strings.Contains(page, "bad&lt;script&gt;.flac") || strings.Contains(page, "bad<script>.flac") {
		t.Fatal("scan error or escaped source path not shown")
	}
	if e := os.Remove(bad); e != nil {
		t.Fatal(e)
	}
	// submit posts the review form as a browser does: every field as shown, the
	// note, both search controls and the pressed button.
	field := regexp.MustCompile(`(?s)<textarea[^>]* name="([A-Z]+|note)"[^>]*>(.*?)</textarea>`)
	submit := func(action, button, value, note, storefront, by string, edit map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		page := request("GET", "/review?id=1", nil).Body.String()
		form := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]},
			"note": {note}, "store": {storefront}, "by": {by}, "complete": {"yes"}, "profile": {"0"}}
		if button != "" {
			form.Set(button, value)
		}
		for _, m := range field.FindAllStringSubmatch(page, -1) {
			if m[1] != "note" {
				form.Set(m[1], html.UnescapeString(m[2]))
			}
		}
		if m := regexp.MustCompile(`name="artist_order" value="([^"]+)"`).FindStringSubmatch(page); len(m) == 2 {
			form.Set(flow.ArtistOrderField, html.UnescapeString(m[1]))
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
	before, _ := store.Get(1)
	if w := submit("/review/lookup", "lookup", "invalid", "Checked the sleeve", "HK", "artist", nil); w.Code != 400 {
		t.Fatal("invalid lookup action was accepted")
	}
	page = review()
	form := url.Values{"csrf": {csrf}, "id": {"1", "1"}, "revision": {strconv.Itoa(before.Revision)}, "note": {"note"}, "store": {"HK"}, "by": {"artist"}, "lookup": {"find"}}
	for _, m := range field.FindAllStringSubmatch(page, -1) {
		if m[1] != "note" {
			form.Set(m[1], html.UnescapeString(m[2]))
		}
	}
	if w := request("POST", "/review/lookup", form); w.Code != 400 {
		t.Fatal("repeated lookup identifier was accepted")
	}
	if after, _ := store.Get(1); after.Revision != before.Revision {
		t.Fatal("invalid lookup changed the review")
	}
	if w := submit("/review/lookup", "lookup", "find", "Checked the sleeve", "HK", "artist", nil); w.Code != 303 {
		t.Fatalf("find metadata: %d %s", w.Code, w.Body.String())
	}
	page = review()
	expect(page, ">Checked the sleeve</textarea>", "note lost after Find metadata")
	expect(page, `id="choose-100"`, "candidate missing")
	current, _ := store.Get(1)
	form.Set("id", "1")
	form.Set("revision", strconv.Itoa(current.Revision))
	form["candidate"] = []string{"100", "200"}
	if w := request("POST", "/review/select", form); w.Code != 400 {
		t.Fatal("repeated candidate was accepted")
	}
	if after, _ := store.Get(1); after.Revision != current.Revision || after.Selected != nil {
		t.Fatal("ambiguous candidate changed the review")
	}
	if w := submit("/review/select", "candidate", "100", "Checked the sleeve and booklet", "HK", "artist", nil); w.Code != 303 {
		t.Fatalf("use this: %d", w.Code)
	}
	page = review()
	expect(page, ">Checked the sleeve and booklet</textarea>", "note lost after Use this")
	expect(page, "Chosen</span>", "selection not shown")
	for _, key := range []string{"ALBUM", "ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"} {
		label := regexp.MustCompile(`(?s)id="origin-` + key + `"[^>]*>(.*?)</p>`).FindStringSubmatch(page)
		if len(label) != 2 || (key != "ALBUM" && !strings.Contains(label[1], ">From the file</span>")) || strings.Contains(label[1], ">iTunes</span>") {
			t.Fatal("candidate claimed edition provenance or hid evidence", key, label)
		}
	}
	expect(page, "Exact file, proposed and iTunes values", "storefront evidence missing")
	if j, _ := store.Get(1); j.Shown("ALBUM") != "" || j.Shown("ALBUMARTIST") != "Album Artist" || j.Shown("DISCNUMBER") != "1/1" || j.Shown("TRACKNUMBER") != "2/9" {
		t.Fatal("candidate changed imported edition fields")
	}
	if w := submit("/approve", "", "", "Checked edition", "HK", "artist", nil); w.Code != 400 {
		t.Fatal("missing album approved")
	}
	// An explicit correction equal to the candidate remains manual, including
	// after another storefront's candidate is chosen.
	if w := submit("/review/select", "candidate", "100", "Checked edition", "HK", "artist", map[string]string{"ALBUM": "HK Album"}); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = review()
	label := regexp.MustCompile(`(?s)id="origin-ALBUM"[^>]*>(.*?)</p>`).FindStringSubmatch(page)
	if len(label) != 2 || !strings.Contains(label[1], ">By hand</span>") {
		t.Fatal("equal candidate correction not shown as manual")
	}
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
	if w := submit("/review/lookup", "lookup", "find", "Third note", "simplified-chinese", "artist", nil); w.Code != 303 {
		t.Fatalf("guided lookup: %d %s", w.Code, w.Body.String())
	}
	page = review()
	expect(page, `value="simplified-chinese" selected`, "guided search choice lost")
	expect(page, "CN — empty; HK — candidates returned; TW — not attempted", "guided search outcomes missing")
	expect(page, "iTunes HK storefront · title and artist", "guided candidates lost their storefront")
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
	expect(review(), "TW storefront · track 100 · collection 20", "TW candidate not chosen")
	if j, _ := store.Get(1); j.Shown("ALBUM") != "HK Album" || j.Shown("ALBUMARTIST") != "Album Artist" || j.Shown("DISCNUMBER") != "1/1" || j.Shown("TRACKNUMBER") != "2/9" {
		t.Fatal("candidate switch changed edition fields")
	}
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
	// Without a key the fingerprint lookup shows its setup state and sends
	// nothing; with one, the page warns before sending and never shows the key.
	expect(review(), "AcoustID is not set up", "missing key not shown in review")
	expect(request("GET", "/settings", nil).Body.String(), `Not set up</span>`, "missing key not shown in settings")
	w = submit("/review/acoustid", "acoustid", "send", "Fourth note", "TW", "artist", nil)
	if w.Code != 400 {
		t.Fatalf("lookup without a key: %d", w.Code)
	}
	expect(w.Body.String(), ">Fourth note</textarea>", "rejected lookup lost the note")
	const key = "synthetic-key-0123"
	if e := store.AcoustID.SetKey(key); e != nil {
		t.Fatal(e)
	}
	expect(review(), "this server's IP address, the application key", "privacy warning not shown before sending")
	if w := submit("/review/acoustid", "acoustid", "send", "Fourth note", "TW", "artist", nil); w.Code != 303 {
		t.Fatalf("AcoustID lookup: %d %s", w.Code, w.Body.String())
	}
	page = review()
	expect(page, "recording "+mbRecording+` <span class="tag">Imported identifier</span>`, "AcoustID evidence not shown")
	expect(page, "Chosen</span>", "the fingerprint lookup replaced the chosen candidate")
	if strings.Contains(page, key) || strings.Contains(request("GET", "/settings", nil).Body.String(), key) || strings.Contains(request("GET", "/history?id=1", nil).Body.String(), key) {
		t.Fatal("a page shows the AcoustID key")
	}
	// The MusicBrainz check is shown beside the chosen candidate and saved only
	// when the approval asks for it.
	if w := submit("/review/musicbrainz", "musicbrainz", "check", "Fourth note", "TW", "artist", nil); w.Code != 303 {
		t.Fatalf("MusicBrainz check: %d %s", w.Code, w.Body.String())
	}
	page = review()
	expect(page, "Song, credited to Composer", "MusicBrainz evidence not shown")
	expect(page, "Chosen</span>", "the check replaced the chosen candidate")
	if strings.Contains(page, "Conflicts</span>") {
		t.Fatal("agreeing evidence shown as a conflict")
	}
	// Each identifier needs its own decision. Agreeing checks preselect no
	// verification, and verifying needs written evidence.
	expect(page, "links the imported release track to this recording. AcoustID returned this recording among 1", "identifier evidence not shown")
	if strings.Contains(page, `value="verify" checked`) {
		t.Fatal("a verification was preselected")
	}
	keep := map[string]string{"keep_musicbrainz": "yes", "keep_acoustid": "yes"}
	w = submit("/approve", "", "", "Fourth note", "TW", "artist", keep)
	if w.Code != 400 {
		t.Fatalf("approval without identifier decisions: %d", w.Code)
	}
	expect(w.Body.String(), "Choose to verify or omit each identifier: MUSICBRAINZ_ALBUMID, MUSICBRAINZ_RELEASETRACKID, MUSICBRAINZ_TRACKID", "missing decisions not explained")
	keep["identifier:MUSICBRAINZ_ALBUMID"], keep["identifier:MUSICBRAINZ_RELEASETRACKID"], keep["identifier:MUSICBRAINZ_TRACKID"] = "omit", "omit", "verify"
	w = submit("/approve", "", "", "Fourth note", "TW", "artist", keep)
	if w.Code != 400 || strings.Contains(w.Body.String(), `name="identifier:MUSICBRAINZ_ALBUMID" value="verify" checked`) {
		t.Fatalf("verification without evidence: %d", w.Code)
	}
	expect(w.Body.String(), "Record the identifier evidence before verifying MUSICBRAINZ_TRACKID (MusicBrainz recording)", "missing evidence not explained")
	expect(w.Body.String(), `name="identifier:MUSICBRAINZ_TRACKID" value="verify" checked`, "rejected request lost the decision")
	if strings.Contains(page, `name="confirm_itunes_artist"`) || !strings.Contains(page, "Record documented original track-artist credits and evidence of the same recording/performance") {
		t.Fatal("artist review control or evidence explanation is wrong")
	}
	legacyArtist := map[string]string{"itunes_artist_note": "", "confirm_itunes_artist": "yes", "accept": "yes", "classification_accept": "yes", "lrclib_consent": "yes"}
	if w := submit("/review/itunes-artist", "", "", "Fourth note", "TW", "artist", legacyArtist); w.Code != 400 {
		t.Fatalf("artist review accepted missing evidence: %d", w.Code)
	}
	legacyArtist["itunes_artist_note"] = "Original track-artist credit and same performance"
	if w := submit("/review/itunes-artist", "", "", "Fourth note", "TW", "artist", legacyArtist); w.Code != 303 {
		t.Fatalf("old artist review: %d %s", w.Code, w.Body.String())
	}
	if w := submit("/review/itunes-artist", "itunes_artist_note", "Original track-artist credit and same performance", "Fourth note", "TW", "artist", map[string]string{"itunes_artist_note": "Original track-artist credit and same performance"}); w.Code != 303 {
		t.Fatalf("artist review: %d %s", w.Code, w.Body.String())
	}
	keep["identifier_note"] = "Release page lists this recording"
	if w := submit("/approve", "", "", "Fourth note", "TW", "artist", keep); w.Code != 303 {
		t.Fatalf("approval: %d %s", w.Code, w.Body.String())
	}
	if j, e := store.Get(1); e != nil || j.MusicBrainz == nil || !j.MusicBrainz.Accepted || j.AcoustID == nil || !j.AcoustID.Accepted {
		t.Fatal("MusicBrainz or AcoustID evidence was not saved with the approval")
	}
	// A published track approved with a candidate offers a refresh; its preview
	// is an ordinary form that needs a chosen value, evidence and consent.
	if _, e := store.ProcessOne(t.Context()); e != nil {
		t.Fatal(e)
	}
	j, _ := store.Get(1)
	if j.FieldSources["ALBUM"] != "manual" || j.FieldSources["ALBUMARTIST"] != "imported" || j.FieldSources["DISCNUMBER"] != "imported" || j.FieldSources["TRACKNUMBER"] != "imported" {
		t.Fatal("wrong edition provenance", j.FieldSources)
	}
	if got, e := taglib.ReadTags(filepath.Join(dir, "output", j.Owned[0].Path)); e != nil || got["MUSICBRAINZ_TRACKID"][0] != mbRecording || got["MUSICBRAINZ_ALBUMID"] != nil || got["MUSICBRAINZ_RELEASETRACKID"] != nil {
		t.Fatalf("published identifiers: %v %v", got, e)
	}
	jobsPage := request("GET", "/jobs", nil).Body.String()
	expect(jobsPage, `id="job-1-refresh"`, "refresh not offered")
	expect(jobsPage, "omitted from new listening copies: MUSICBRAINZ_ALBUMID, MUSICBRAINZ_RELEASETRACKID", "omitted identifiers not reported")
	// The identifier page of a published track carries the saved verification.
	page = request("GET", "/identifiers?id=1", nil).Body.String()
	expect(page, "Verified in the saved approval: Release page lists this recording", "saved verification not shown")
	idForm := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]},
		"identifier:MUSICBRAINZ_ALBUMID": {"verify"}, "identifier:MUSICBRAINZ_RELEASETRACKID": {"omit"}, "identifier:MUSICBRAINZ_TRACKID": {"verify"}}
	if w := request("POST", "/identifiers", idForm); w.Code != 400 || !strings.Contains(w.Body.String(), "Record the identifier evidence before verifying MUSICBRAINZ_ALBUMID") {
		t.Fatalf("identifier page accepted a verification without evidence: %d", w.Code)
	}
	idForm.Set("identifier_note", "Release page")
	if w := request("POST", "/identifiers", idForm); w.Code != 303 {
		t.Fatalf("identifier decisions: %d %s", w.Code, w.Body.String())
	}
	if j, _ := store.Get(1); len(j.Approved.Verified) != 2 || j.Approved.Verified["MUSICBRAINZ_TRACKID"].Evidence != "Release page lists this recording" || j.State != "published" {
		t.Fatalf("identifier decisions: %v %s", j.Approved.Verified, j.State)
	}
	renamed.Store(true)
	page = request("GET", "/refresh?id=1", nil).Body.String()
	revision := regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]
	if w := request("POST", "/refresh", url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {revision}, "provider": {"iTunes"}}); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	page = request("GET", "/refresh?id=1", nil).Body.String()
	expect(page, `action="/refresh/artist"`, "changed artist not offered separately")
	expect(page, "Original track-artist credit and same performance", "saved artist evidence not shown")
	if strings.Contains(page, `id="apply-TITLE"`) || strings.Contains(page, `id="apply-ALBUM"`) {
		t.Fatal("unchanged or release-shared field offered")
	}
	expect(page, `role="status">Preview 1: 1 value offered.</p>`, "preview count not a polite status")
	applyForm := func(page string) url.Values {
		return url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindAllStringSubmatch(page, -1)[1][1]},
			"preview": {regexp.MustCompile(`name="preview" value="(\d+)"`).FindStringSubmatch(page)[1]}, "provider": {"iTunes"}, "itunes_artist_note": {"Sleeve credit and same performance"}}
	}
	// A choice made on an earlier preview is refused and not preselected on the new one.
	stale := applyForm(page)
	if w := request("POST", "/refresh", url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {stale.Get("revision")}, "provider": {"iTunes"}}); w.Code != 303 {
		t.Fatalf("second preview: %d", w.Code)
	}
	w = request("POST", "/refresh/artist", stale)
	if w.Code != 400 || strings.Contains(w.Body.String(), `value="ARTIST" type="checkbox" checked`) {
		t.Fatalf("stale preview applied or its choice preselected: %d", w.Code)
	}
	expect(w.Body.String(), `name="preview" value="2"`, "new preview not shown")
	page = request("GET", "/refresh?id=1", nil).Body.String()
	apply := applyForm(page)
	if w = request("POST", "/refresh/artist", apply); w.Code != 303 {
		t.Fatalf("apply: %d %s", w.Code, w.Body.String())
	}
	if j, _ := store.Get(1); j.State != "queued" || j.Approved.Value("ARTIST") != "Reviewed Artist" || j.Approved.Value("TITLE") != "Song" || j.Approved.Value("ALBUM") != "HK Album" {
		t.Fatalf("refresh not applied: %s %v", j.State, j.Approved.Tags)
	}
	events, e := store.History(1)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range events {
		if strings.Contains(v.Message, "Remaster") || strings.Contains(v.Message, "Sleeve credit") {
			t.Fatal("history recorded a refreshed value or the evidence")
		}
	}
}

const (
	mbRelease   = "987f3e2d-22a6-4a4f-b840-c80c26b8b91a"
	mbTrack     = "22222222-2222-4222-8222-222222222222"
	mbRecording = "11111111-1111-4111-8111-111111111111"
)

// Retaining changed output is an ordinary form that needs explicit consent and
// sends back the state shown on the page.
func TestReviewLinkTargetOptionsAndReadErrors(t *testing.T) {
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
	bodies := []string{
		`{"ID":1,"Source":"new.flac","State":"review","SourceHash":"new","Proposed":{"Tags":{"TITLE":["New review"]}}}`,
		`{"ID":2,"Source":"old/<approved>.flac","State":"published","Approved":{"Tags":{"TITLE":["<Saved>","A & B"]}},"Proposed":{"Tags":{"TITLE":["Not approved"]}}}`,
		`{"ID":3,"Source":"old/<fallback>.part.flac","State":"published","Approved":{}}`,
		`{"ID":4,"Source":"old/proposed.flac","State":"published","Proposed":{"Tags":{"TITLE":["<Imported>","Second"]}},"Draft":{"TITLE":"Do not use draft"}}`,
		`{"ID":5,"Source":"old/empty-approved.flac","State":"published","Approved":{},"Proposed":{"Tags":{"TITLE":["Do not use proposed"]}}}`,
		`{"ID":6,"Source":"pending.flac","State":"published","Approved":{},"Pending":{}}`,
		`{"ID":7,"Source":"skipped.flac","State":"skipped"}`,
		// A record with the identifier of another song is damaged. A link to it
		// would open the other song.
		`{"ID":1,"Source":"self.flac","State":"published","Approved":{}}`,
		`{"ID":9,"Source":"other.flac","State":"review","Proposed":{"Tags":{"TITLE":["Other review"]}}}`,
	}
	for i, body := range bodies {
		if _, e := db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", i+1, strconv.Itoa(i+1), body); e != nil {
			t.Fatal(e)
		}
	}
	setBody := func(id int, body string) {
		t.Helper()
		if _, e := db.Exec("UPDATE jobs SET body=? WHERE id=?", body, id); e != nil {
			t.Fatal(e)
		}
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	page := request("GET", "/login", nil).Body.String()
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page)
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed", w.Code)
	}
	targetPattern := regexp.MustCompile(`href="/link\?id=1&amp;target=(\d+)"`)
	const choose = `href="/link/choose?id=1"`
	targets := func() (status int, page string, list []string) {
		w := request("GET", "/link/choose?id=1", nil)
		for _, m := range targetPattern.FindAllStringSubmatch(w.Body.String(), -1) {
			list = append(list, m[1])
		}
		return w.Code, w.Body.String(), list
	}
	want := []string{"5", "3", "2"}
	status, page, list := targets()
	if status != 200 || !slices.Equal(list, want) || strings.Contains(page, "Do not use") || strings.Contains(page, "Imported") {
		t.Fatalf("targets: status %d, got %q, want %q", status, list, want)
	}
	for _, text := range []string{">empty-approved<", ">old/empty-approved.flac<", ">&lt;fallback&gt;.part<", ">old/&lt;fallback&gt;.part.flac<", ">&lt;Saved&gt; / A &amp; B<", ">old/&lt;approved&gt;.flac<", "They may have changed since then. Review the recording and edition before linking."} {
		if !strings.Contains(page, text) {
			t.Errorf("the list of targets lost %q", text)
		}
	}
	if !strings.Contains(request("GET", "/review?id=1", nil).Body.String(), choose) {
		t.Fatal("Review does not lead to the targets")
	}
	validHash := strings.Repeat("a", 64)
	for _, tc := range []struct {
		name, sourceHash, approvedHash string
		match                          bool
	}{
		{"matching", validHash, validHash, true},
		{"uppercase matching", strings.ToUpper(validHash), strings.ToUpper(validHash), true},
		{"different", validHash, strings.Repeat("b", 64), false},
		{"different spelling", validHash, strings.ToUpper(validHash), false},
		{"missing", "", "", false},
		{"short", "abcd", "abcd", false},
		{"invalid hex", strings.Repeat("z", 64), strings.Repeat("z", 64), false},
		{"too long", validHash + "a", validHash + "a", false},
	} {
		t.Run("saved digest "+tc.name, func(t *testing.T) {
			setBody(1, bodies[0][:len(bodies[0])-1]+`,"SourceHash":`+strconv.Quote(tc.sourceHash)+`}`)
			setBody(5, bodies[4][:len(bodies[4])-1]+`,"SourceHash":"different current source","ApprovedSourceHash":`+strconv.Quote(tc.approvedHash)+`}`)
			setBody(2, bodies[1][:len(bodies[1])-1]+`,"SourceHash":`+strconv.Quote(tc.sourceHash)+`,"ApprovedSourceHash":"different approved source"}`)
			expected := want
			if tc.match { // The song also stands above the list.
				expected = append([]string{"5"}, want...)
			}
			if status, page, list := targets(); status != 200 || !slices.Equal(list, expected) || strings.Contains(page, "Same saved bytes") != tc.match {
				t.Fatalf("targets: status %d, got %q, want %q", status, list, expected)
			}
		})
	}
	setBody(1, bodies[0])
	setBody(2, bodies[1])
	setBody(5, bodies[4])
	for _, state := range []string{"held", "queued", "active", "review", "replaced", "unknown"} {
		setBody(7, strings.Replace(bodies[6], "skipped", state, -1))
		if status, _, list := targets(); status != 200 || !slices.Equal(list, want) {
			t.Fatal("ineligible target changed the list", state, status, list)
		}
	}
	setBody(7, bodies[6])
	for _, change := range []string{`"State":"held"`, `"State":"queued"`, `"State":"active"`, `"State":"published"`, `"State":"skipped"`, `"State":"replaced"`, `"Approved":{}`, `"Approved":{},"NewIdentity":"new"`, `"Release":{"ID":1}`} {
		t.Run(change, func(t *testing.T) {
			setBody(1, bodies[0][:len(bodies[0])-1]+","+change+"}")
			w := request("GET", "/review?id=1", nil)
			if status, _, list := targets(); w.Code != 200 || strings.Contains(w.Body.String(), choose) || status != 200 || list != nil {
				t.Fatal("ineligible source offered link targets", w.Code, status, list)
			}
		})
	}
	// An incomplete journal is protected evidence; the detail read refuses it.
	setBody(1, bodies[0][:len(bodies[0])-1]+`,"Pending":{}}`)
	if w := request("GET", "/review?id=1", nil); w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), choose) {
		t.Fatal("unsupported journal was exposed to link review", w.Code)
	}
	if status, _, list := targets(); status != http.StatusInternalServerError || list != nil {
		t.Fatal("unsupported journal was exposed to the targets", status)
	}
	setBody(1, bodies[0])
	w := request("GET", "/review", nil)
	page = w.Body.String()
	newer, older := strings.Index(page, "Other review"), strings.Index(page, "New review")
	if w.Code != 200 || newer < 0 || older < newer || strings.Contains(page, "&lt;Saved&gt;") || strings.Contains(page, choose) {
		t.Fatal("Review list changed its rows or order", w.Code)
	}
	for _, corrupt := range []string{"{", `{"State":"skipped","Attempt":"invalid"}`, `{"State":"review","Retry":{"Due":"invalid"}}`} {
		setBody(9, corrupt)
		w := request("GET", "/review?id=1", nil)
		page := w.Body.String()
		if w.Code != 200 || !strings.Contains(page, "New review") || !strings.Contains(page, choose) {
			t.Fatalf("a damaged record changed another review: %d %s", w.Code, page)
		}
		if status, _, list := targets(); status != 200 || !slices.Equal(list, want) {
			t.Fatal("a damaged record changed the targets", status, list)
		}
		for path, status := range map[string]int{"/review?id=invalid": 400, "/review?id=0": 400, "/review?id=9999": 404, "/review": 200} {
			if w := request("GET", path, nil); w.Code != status {
				t.Fatalf("unrelated saved row changed status at %s: %d", path, w.Code)
			}
		}
	}
	setBody(9, bodies[8])
}

func TestRetainOutputsNeedsConsent(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.MkdirAll(input, 0700); e != nil {
		t.Fatal(e)
	}
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2",
		"-metadata", "title=Song", "-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist",
		"-metadata", "disc=1", "-metadata", "track=1", filepath.Join(input, "Song.flac")).CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	store, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j, _ := store.Get(1)
	if e = store.Approve(1, j.Revision, j.Proposed, "Synthetic check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ProcessOne(t.Context()); e != nil {
		t.Fatal(e)
	}
	j, _ = store.Get(1)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if e = os.WriteFile(filepath.Join(store.OutputPath, j.Owned[0].Path), []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrfPattern.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/outputs?id=1", nil).Body.String()
	if !strings.Contains(page, ">Changed</span>") || !strings.Contains(page, `id="retain-button"`) {
		t.Fatal("changed output or retain form not shown")
	}
	form := url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}}
	retain := regexp.MustCompile(`(?s)<form method="post" action="/outputs/retain".*?</form>`).FindString(page)
	for _, m := range regexp.MustCompile(`name="seen" value="([a-f0-9]*)"`).FindAllStringSubmatch(retain, -1) {
		form.Add("seen", m[1])
	}
	if j, _ = store.Get(1); j.State != "held" {
		t.Fatal("refused request changed the job")
	}

	if w := request("POST", "/outputs/retain", form); w.Code != 303 {
		t.Fatalf("retain: %d %s", w.Code, w.Body.String())
	}
	if j, _ = store.Get(1); j.State != "published" || !j.Owned[0].External {
		t.Fatalf("retain not saved: %s", j.Message)
	}
	// A new source path is linked to the published track only after explicit
	// confirmation on the comparison page.
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2",
		"-metadata", "title=Song", filepath.Join(input, "Song (upgrade).flac")).CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	if page = request("GET", "/link/choose?id=2", nil).Body.String(); !strings.Contains(page, `href="/link?id=2&amp;target=1"`) {
		t.Fatal("published track not offered for linking")
	}
	page = request("GET", "/link?id=2&target=1", nil).Body.String()
	if !strings.Contains(page, "Song (upgrade).flac") || !strings.Contains(page, "Song.flac") || !strings.Contains(page, `id="link-button"`) {
		t.Fatal("link page does not compare both sources")
	}
	revisions := regexp.MustCompile(`name="(revision|target_revision)" value="(\d+)"`).FindAllStringSubmatch(page, -1)
	form = url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"2"}, "target": {"1"}, "revision": {revisions[0][2]}, "target_revision": {revisions[1][2]}, "note": {"Synthetic listening check"}}
	if j, _ = store.Get(2); j.Approved != nil {
		t.Fatal("refused link changed the new track")
	}

	if w := request("POST", "/link", form); w.Code != 303 {
		t.Fatalf("link: %d %s", w.Code, w.Body.String())
	}
	if j, _ = store.Get(1); j.State != "replaced" {
		t.Fatalf("link not saved: %s", j.Message)
	}
	if page = request("GET", "/review?id=2", nil).Body.String(); !strings.Contains(page, `href="/link/cancel?id=2"`) {
		t.Fatal("cancellation not reachable from review")
	}
	page = request("GET", "/link/cancel?id=2", nil).Body.String()
	for _, want := range []string{"Song (upgrade).flac", "Song.flac", "retained external file", `aria-describedby="cancel-consequences"`, `id="cancel-link-button"`, "No work is queued", "not a general unlink or output rollback"} {
		if !strings.Contains(page, want) {
			t.Fatalf("confirmation missing %q", want)
		}
	}
	revisions = regexp.MustCompile(`name="(revision|target_revision)" value="(\d+)"`).FindAllStringSubmatch(page, -1)
	cancel := url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"2"}, "target": {"1"}, "revision": {revisions[0][2]}, "target_revision": {revisions[1][2]}}
	for _, key := range []string{"revision", "target_revision", "target", "csrf"} {
		bad, _ := url.ParseQuery(cancel.Encode())

		want := 400
		switch key {
		case "target":
			bad.Set(key, "2")
		case "csrf":
			bad.Set(key, "forged")
			want = 403
		default:
			bad.Set(key, "0")
		}
		if w := request("POST", "/link/cancel", bad); w.Code != want {
			t.Fatalf("cancel with invalid %s: %d %s", key, w.Code, w.Body.String())
		}
		if got, _ := store.Get(2); strconv.Itoa(got.Revision) != cancel.Get("revision") || got.Replaces != 1 {
			t.Fatal("rejected cancellation changed the link")
		}
	}

	r := httptest.NewRequest("POST", "/link/cancel", strings.NewReader(cancel.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://untrusted.invalid")
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin cancellation accepted")
	}
	if w = request("POST", "/link/cancel", cancel); w.Code != 303 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body.String())
	}
	j, _ = store.Get(1)
	newJob, _ := store.Get(2)
	b, e := os.ReadFile(filepath.Join(store.OutputPath, j.Owned[0].Path))
	if e != nil || string(b) != "external edit" || !j.Owned[0].External || j.State != "published" || newJob.Approved != nil || newJob.Replaces != 0 {
		t.Fatal("cancellation did not restore ownership without changing retained bytes:", e)
	}
	if w = request("POST", "/link/cancel", cancel); w.Code != 400 {
		t.Fatal("repeated cancellation accepted")
	}
	// Publication permanently closes the window, even with current versions.
	if e = store.Link(newJob.ID, newJob.Revision, j.ID, j.Revision, "Same recording"); e != nil {
		t.Fatal(e)
	}
	newJob, _ = store.Get(2)
	if e = store.Approve(2, newJob.Revision, *newJob.Approved, "Same recording", true, false, false, true, newJob.Profile); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ProcessOne(t.Context()); e != nil {
		t.Fatal(e)
	}
	newJob, _ = store.Get(2)
	if newJob.State != "published" {
		t.Fatal(newJob.Message)
	}
	page = request("GET", "/link/cancel?id=2", nil).Body.String()
	if strings.Contains(page, `id="cancel-link-button"`) || !strings.Contains(page, "cannot discard later decisions") {
		t.Fatal("published link offered cancellation")
	}
	j, _ = store.Get(1)
	cancel.Set("revision", strconv.Itoa(newJob.Revision))
	cancel.Set("target_revision", strconv.Itoa(j.Revision))
	if w = request("POST", "/link/cancel", cancel); w.Code != 400 {
		t.Fatal("published link cancelled at current versions")
	}
}

// The identity decision for a changed source is an ordinary form that shows
// both identities, selects no correction by default and needs explicit consent.
func TestDifferentIdentityNeedsConsent(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.MkdirAll(input, 0700); e != nil {
		t.Fatal(e)
	}
	src := func(title string) {
		t.Helper()
		if b, e := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", "-metadata", "title="+title,
			"-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist", "-metadata", "disc=1", "-metadata", "track=1",
			"-metadata", "composer="+title+" composer <credit>", "-metadata", "work="+title+" work", filepath.Join(input, "Song.flac")).CombinedOutput(); e != nil {
			t.Fatal(string(b))
		}
	}
	src("Song")
	store, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j, _ := store.Get(1)
	m := j.Proposed
	m.Tags["TITLE"] = []string{"Saved title"}
	if e = store.Approve(1, j.Revision, m, "Synthetic check", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ProcessOne(t.Context()); e != nil {
		t.Fatal(e)
	}
	src("Other song")
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrfPattern.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	if !strings.Contains(page, "The source file changed after you approved this song") || !strings.Contains(page, `id="carry-TITLE" name="carry" value="TITLE" type="checkbox" >`) || !strings.Contains(page, "Other song") {
		t.Fatal("identity decision not shown with both identities and an unselected correction")
	}
	credits := func(page, basis string) {
		t.Helper()
		panel := regexp.MustCompile(`(?s)<section[^>]*id="credits".*?</section>`).FindString(page)
		for _, want := range []string{"Saved approval — unverified", "Current source — unverified", basis,
			`COMPOSER</th><td><div>Song composer &lt;credit&gt;</div></td><td><div>Other song composer &lt;credit&gt;</div></td>`,
			`WORK</th><td><div>Song work</div></td><td><div>Other song work</div></td>`} {
			if !strings.Contains(panel, want) {
				t.Fatalf("credit comparison lost its snapshot or unverified status: missing %q", want)
			}
		}
	}
	credits(page, "Approval and rebuild reuse the saved tags")
	j, _ = store.Get(1)
	form := url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}, "decision": {"different"}, "note": {"Different edition"}}
	if after, _ := store.Get(1); after.Revision != j.Revision {
		t.Fatal("refused decision changed the job")
	}

	if w := request("POST", "/review/identity", form); w.Code != 303 {
		t.Fatalf("decision: %d %s", w.Code, w.Body.String())
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	if !strings.Contains(page, ">Other song</textarea>") || strings.Contains(page, `name="same_identity"`) || strings.Contains(page, `id="replacement-evidence"`) {
		t.Fatal("different identity review does not start from the new source with the recorded note")
	}
	if j, _ = store.Get(1); j.State != "review" {
		t.Fatal("the decision approved the track")
	}
	credits(page, "Approval starts with the current source proposal")
	catalogue := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		song := map[string]any{"wrapperType": "track", "kind": "song", "trackId": 100, "collectionId": 10, "trackName": "Other song", "artistName": "Artist", "collectionName": "Album", "discNumber": 1, "discCount": 1, "trackNumber": 1, "trackCount": 1, "trackTimeMillis": 1000}
		results := []any{song}
		if r.URL.Path == "/lookup" {
			results = []any{map[string]any{"wrapperType": "collection", "collectionId": 10, "artistName": "Artist", "collectionName": "Album", "trackCount": 1}, song}
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	defer catalogue.Close()
	store.Catalogue.Base = catalogue.URL
	search := classicalApprovalForm(t, page)
	search.Set("store", "US")
	search.Set("by", "artist")
	search.Set("lookup", "find")
	search.Del("note")
	for _, action := range []string{"/review/lookup", "/review/select"} {
		current, _ := store.Get(1)
		search.Set("revision", strconv.Itoa(current.Revision))
		if action == "/review/select" {
			search.Set("candidate", "100")
		}
		repeated, _ := url.ParseQuery(search.Encode())
		repeated["note"] = []string{"one", "two"}
		if w := request("POST", action, repeated); w.Code != 400 {
			t.Fatal("repeated note accepted", action, w.Code)
		}
		if w := request("POST", action, search); w.Code != 303 {
			t.Fatal("omitted note refused", action, w.Code, w.Body.String())
		}
		current, _ = store.Get(1)
		if current.DraftNote != "Different edition" {
			t.Fatal("lost source-bound draft note", action, current.DraftNote)
		}
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	// Returning to the saved approval leads back to the identity decision.
	form = url.Values{"csrf": form["csrf"], "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}, "decision": {"same"}}
	if w := request("POST", "/review/identity", form); w.Code != 303 || !strings.HasSuffix(w.Header().Get("Location"), "#identity") {
		t.Fatalf("return to the saved approval: %d %s", w.Code, w.Header().Get("Location"))
	}
	if j, _ = store.Get(1); j.Fresh() || !strings.HasPrefix(j.Message, "Different-identity review discarded") {
		t.Fatalf("return not recorded: %s", j.Message)
	}
	page = request("GET", "/review?id=1", nil).Body.String()
	if !strings.Contains(page, "Previous approval evidence (historical") || !strings.Contains(page, "Synthetic check") || !strings.Contains(page, j.ApprovedSourceHash) {
		t.Fatal("historical source evidence missing")
	}
	approval := classicalApprovalForm(t, page)
	approval.Set("complete", "yes")
	approval.Set("profile", "0")
	approval.Del("note")
	if w := request("POST", "/approve", approval); w.Code != 303 {
		t.Fatal("same identity approval", w.Code, w.Body.String())
	}
	j, _ = store.Get(1)
	if j.ApprovalNote != "" || j.ApprovedSourceHash != j.SourceHash {
		t.Fatal("old approval evidence attached to new bytes", j.ApprovalNote)
	}
}

// Choosing a lyric file is an ordinary form that shows the text and needs
// explicit confirmation that it matches the recording.
func TestLyricChoiceNeedsConfirmation(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.MkdirAll(input, 0700); e != nil {
		t.Fatal(e)
	}
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2",
		"-metadata", "title=Song", filepath.Join(input, "Song.flac")).CombinedOutput(); e != nil {
		t.Fatal(string(b))
	}
	if e := os.WriteFile(filepath.Join(input, "Song.LrC"), []byte("[00:01.00]Synthetic <line>"), 0600); e != nil {
		t.Fatal(e)
	}
	store, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrfPattern.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	// Opening the lyric files saves the review form unapproved; a stale form
	// is refused, shown with its entries, and saves nothing.
	page = request("GET", "/review?id=1", nil).Body.String()
	if !strings.Contains(page, `formaction="/review/lyrics"`) {
		t.Fatal("review does not open the lyric files")
	}
	rev, _ := strconv.Atoi(regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1])
	form := url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {strconv.Itoa(rev - 1)}, "TITLE": {"Edited song"}, "note": {"Synthetic evidence"}}
	if w := request("POST", "/review/lyrics", form); w.Code != 400 || !strings.Contains(w.Body.String(), "Edited song") || !strings.Contains(w.Body.String(), "Synthetic evidence") {
		t.Fatalf("stale form: %d", w.Code)
	}
	if j, _ := store.Get(1); j.Revision != rev || j.Draft != nil || j.DraftNote != "" {
		t.Fatal("stale form saved its draft")
	}
	form.Set("revision", strconv.Itoa(rev))
	if w := request("POST", "/review/lyrics", form); w.Code != 303 || w.Header().Get("Location") != "/lyrics?id=1" {
		t.Fatalf("open lyric files: %d %s", w.Code, w.Header().Get("Location"))
	}
	if j, _ := store.Get(1); j.State != "review" || j.Draft["TITLE"] != "Edited song" || j.DraftNote != "Synthetic evidence" {
		t.Fatal("edits and note not saved as an unapproved draft")
	}
	page = request("GET", "/lyrics?id=1", nil).Body.String()
	if !strings.Contains(page, "[00:01.00]Synthetic &lt;line&gt;") || !strings.Contains(page, `id="choose-lrc"`) || strings.Contains(page, `id="choose-txt"`) {
		t.Fatal("lyric text or choice form not shown")
	}
	form = url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"1"}, "file": {".lrc"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}}
	for _, m := range regexp.MustCompile(`name="seen" value="([^"]*)"`).FindAllStringSubmatch(page, 2) {
		form.Add("seen", html.UnescapeString(m[1]))
	}
	if j, _ := store.Get(1); j.ChosenLyrics != nil {
		t.Fatal("refused choice was saved")
	}

	seen := form["seen"]
	_, observed, e := store.LyricFiles(1)
	if e != nil {
		t.Fatal(e)
	}
	form["seen"] = []string{observed[0].Hash, observed[1].Hash}
	if w := request("POST", "/lyrics", form); w.Code != 400 {
		t.Fatal("old hash-only form accepted")
	}
	form["seen"] = seen
	// Use an intermediate name: a direct case-only rename can be a no-op.
	if e := os.Rename(filepath.Join(input, "Song.LrC"), filepath.Join(input, "Song.saved")); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(filepath.Join(input, "Song.saved"), filepath.Join(input, "Song.LRC")); e != nil {
		t.Fatal(e)
	}
	if w := request("POST", "/lyrics", form); w.Code != 400 || !strings.Contains(w.Body.String(), "Song.LRC") {
		t.Fatal("stale path accepted or current path hidden")
	}
	if e := os.Rename(filepath.Join(input, "Song.LRC"), filepath.Join(input, "Song.saved")); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(filepath.Join(input, "Song.saved"), filepath.Join(input, "Song.LrC")); e != nil {
		t.Fatal(e)
	}
	// Case-only conflicts require a case-sensitive source directory.
	if _, e := os.Stat(filepath.Join(input, "Song.lrc")); os.IsNotExist(e) {
		if e := os.WriteFile(filepath.Join(input, "Song.lrc"), []byte("[00:01.00]Synthetic <line>"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(input, "Song.TXT"), []byte("Plain"), 0600); e != nil {
			t.Fatal(e)
		}
		page = request("GET", "/lyrics?id=1", nil).Body.String()
		if !strings.Contains(page, "Conflicting .lrc lyric filenames") || !strings.Contains(page, "Song.LrC") || !strings.Contains(page, "Song.lrc") || strings.Contains(page, `id="choose-txt"`) || strings.Contains(page, `id="choose-lrc"`) {
			t.Fatal("ambiguous files offered or conflict details hidden")
		}
		_, observed, _ = store.LyricFiles(1)
		form["seen"] = []string{observed[0].Seen(), observed[1].Seen()}
		form.Set("file", ".txt")

		if w := request("POST", "/lyrics", form); w.Code != 400 {
			t.Fatal("plain form bypassed ambiguous timed names")
		}
		for _, name := range []string{"Song.lrc", "Song.TXT"} {
			if e := os.Remove(filepath.Join(input, name)); e != nil {
				t.Fatal(e)
			}
		}
	} else if e != nil {
		t.Fatal(e)
	} else {
		t.Log("case-insensitive source directory: case-only conflicts cannot be created")
	}
	form["seen"] = seen
	form.Set("file", ".lrc")
	if j, _ := store.Get(1); j.ChosenLyrics != nil {
		t.Fatal("stale or ambiguous forms saved a choice")
	}
	if w := request("POST", "/lyrics", form); w.Code != 303 {
		t.Fatalf("choice: %d %s", w.Code, w.Body.String())
	}
	if page = request("GET", "/review?id=1", nil).Body.String(); !strings.Contains(page, "Chosen lyric file Song.LrC") || !strings.Contains(page, ">Edited song</textarea>") || !strings.Contains(page, ">Synthetic evidence</textarea>") {
		t.Fatal("review does not show the chosen lyric file with the kept edits and note")
	}
	// After publication, choosing a plain file only previews a lyric refresh.
	// It needs the rejection of the approved timed lyrics, and approval needs
	// its own consent.
	j, _ := store.Get(1)
	m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Edited song"}, "ARTIST": {"A"}, "ALBUM": {"B"}, "ALBUMARTIST": {"A"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {"1"}}}
	if e = store.Approve(1, j.Revision, m, "Synthetic evidence", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ProcessOne(t.Context()); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(input, "Song.TXT"), []byte("Plain <text>"), 0600); e != nil {
		t.Fatal(e)
	}
	if page = request("GET", "/jobs", nil).Body.String(); !strings.Contains(page, `href="/lyrics?id=1"`) {
		t.Fatal("published row does not offer a lyric refresh")
	}
	page = request("GET", "/lyrics?id=1", nil).Body.String()
	if !strings.Contains(page, `id="choose-txt">Preview Song.TXT`) || !strings.Contains(page, "Song.LrC") {
		t.Fatal("lyric refresh preview form not shown")
	}
	form = url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"1"}, "file": {".txt"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}}
	for _, m := range regexp.MustCompile(`name="seen" value="([^"]*)"`).FindAllStringSubmatch(page, 2) {
		form.Add("seen", html.UnescapeString(m[1]))
	}
	if w := request("POST", "/lyrics", form); w.Code != 303 || w.Header().Get("Location") != "/lyrics?id=1#preview" {
		t.Fatalf("preview: %d %s", w.Code, w.Header().Get("Location"))
	}
	page = request("GET", "/lyrics?id=1", nil).Body.String()
	if !strings.Contains(page, `aria-label="Proposed lyric file">Plain &lt;text&gt;</pre>`) || !strings.Contains(page, `aria-label="Approved lyric file">[00:01.00]Synthetic &lt;line&gt;</pre>`) || !strings.Contains(page, `id="apply-lyrics"`) {
		t.Fatal("preview does not show the approved and proposed lyrics")
	}
	apply := url.Values{"csrf": {csrfPattern.FindStringSubmatch(page)[1]}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}}
	if j, _ = store.Get(1); j.State != "published" || !j.Approved.TimedLyrics {
		t.Fatal("refused lyric refresh changed the track")
	}

	if e := os.Rename(filepath.Join(input, "Song.TXT"), filepath.Join(input, "Song.saved")); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(filepath.Join(input, "Song.saved"), filepath.Join(input, "Song.Txt")); e != nil {
		t.Fatal(e)
	}
	if w := request("POST", "/lyrics/apply", apply); w.Code != 400 {
		t.Fatal("stale path refresh approved")
	}
	if j, _ = store.Get(1); j.State != "published" || !j.Approved.TimedLyrics {
		t.Fatal("stale path changed approved lyrics")
	}
	if e := os.Rename(filepath.Join(input, "Song.Txt"), filepath.Join(input, "Song.saved")); e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(filepath.Join(input, "Song.saved"), filepath.Join(input, "Song.TXT")); e != nil {
		t.Fatal(e)
	}
	if w := request("POST", "/lyrics/apply", apply); w.Code != 303 {
		t.Fatalf("lyric refresh approval: %d", w.Code)
	}
	if j, _ = store.Get(1); j.State != "queued" || j.Approved.Value("LYRICS") != "Plain <text>" || j.Approved.Value("TITLE") != "Edited song" {
		t.Fatal("lyric refresh not approved as previewed")
	}
}

// A release association is an ordinary form that compares the chosen tracks,
// preselects nothing and needs evidence and explicit consent.
func TestReleaseAssociationNeedsConsent(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	for i, folder := range []string{"CD1", "CD2"} {
		if e := os.MkdirAll(filepath.Join(input, folder), 0700); e != nil {
			t.Fatal(e)
		}
		if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", "-metadata", "title=Song <"+folder+">",
			"-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist", "-metadata", "disc="+strconv.Itoa(i+1)+"/2", "-metadata", "track=1",
			filepath.Join(input, folder, "01.flac")).CombinedOutput(); e != nil {
			t.Fatal(string(b))
		}
	}
	store, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrfPattern.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/releases", nil).Body.String()
	if !strings.Contains(page, `value="1" id="choose-1">`) || !strings.Contains(page, `value="2" id="choose-2">`) || regexp.MustCompile(`<input[^>]*\schecked`).MatchString(page) {
		t.Fatal("tracks not offered, or a track was preselected")
	}
	csrf := csrfPattern.FindStringSubmatch(page)[1]
	for i, chosen := range [][]string{{"1"}, {"1", "2"}} {
		page = request("GET", "/release?"+url.Values{"track": chosen}.Encode(), nil).Body.String()
		if !strings.Contains(page, "Song &lt;CD1&gt;") || !strings.Contains(page, "If you save this association, the compared tracks would have this coverage:") || !strings.Contains(page, "completeness of the release is unknown") || !strings.Contains(page, `id="release-button"`) || regexp.MustCompile(`<input[^>]*\schecked(?:\s|>)`).MatchString(page) {
			t.Fatal("comparison lacks escaped titles, unknown completeness or unchecked identity consent")
		}
		seen := regexp.MustCompile(`name="seen" value="(\d+:\d+)"`).FindAllStringSubmatch(page, -1)
		if len(seen) != len(chosen) {
			t.Fatal("compared versions missing")
		}
		note := "Booklet <position " + strconv.Itoa(i+1) + ">"
		form := url.Values{"csrf": {csrf}, "track": chosen, "note": {note}}
		for _, match := range seen {
			form.Add("seen", match[1])
		}

		form.Add("seen", seen[0][1])
		if w := request("POST", "/release", form); w.Code != 400 {
			t.Fatalf("association with a repeated version: %d", w.Code)
		}
		form["seen"] = form["seen"][:len(seen)]
		form.Set("note", "")
		if w := request("POST", "/release", form); w.Code != 400 {
			t.Fatalf("association without evidence: %d", w.Code)
		}
		if j, _ := store.Get(int64(i + 1)); j.Release != nil {
			t.Fatal("a refused association was saved")
		}
		form.Set("note", note)
		if w := request("POST", "/release", form); w.Code != 303 {
			t.Fatalf("association: %d %s", w.Code, w.Body.String())
		}
		if w := request("POST", "/release", form); w.Code != 400 {
			t.Fatalf("stale association accepted: %d", w.Code)
		}
		if j, _ := store.Get(int64(i + 1)); j.Release == nil || j.Release.Note != note || j.State != "review" || j.Approved != nil {
			t.Fatalf("association not saved independently or granted approval: %+v", j)
		}
	}
	// Processing still needs each track's separate approval.
	for _, n := range []int64{1, 2} {
		j, _ := store.Get(n)
		if e = store.Approve(n, j.Revision, j.Proposed, "Synthetic check", false, false, false, true, j.Profile); e != nil {
			t.Fatal(e)
		}
		if _, e = store.ProcessOne(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	// Removal is offered per member and needs consent and the current version.
	if page = request("GET", "/releases", nil).Body.String(); !strings.Contains(page, `href="/release/leave?id=1"`) {
		t.Fatal("removal not offered")
	}
	page = request("GET", "/release/leave?id=1", nil).Body.String()
	before, _ := store.Get(1)
	leave := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {regexp.MustCompile(`name="revision" value="(\d+)"`).FindStringSubmatch(page)[1]}}

	leave.Set("revision", strconv.Itoa(before.Revision-1))
	if w := request("POST", "/release/leave", leave); w.Code != 400 {
		t.Fatalf("stale removal: %d", w.Code)
	}
	if j, _ := store.Get(1); j.Release == nil || j.Revision != before.Revision {
		t.Fatal("a refused removal changed the track")
	}
	leave.Set("revision", strconv.Itoa(before.Revision))
	if w := request("POST", "/release/leave", leave); w.Code != 303 {
		t.Fatalf("removal: %d %s", w.Code, w.Body.String())
	}
	if j, _ := store.Get(1); j.Release != nil || j.State != "published" || !slices.Equal(j.Owned, before.Owned) {
		t.Fatalf("removal not saved or changed more: %+v", j)
	}
}

// A release-wide correction is previewed, then approved with consent and
// evidence; the approval form carries only the previewed values.
func TestReleaseCorrectionNeedsPreviewAndConsent(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	for i, folder := range []string{"CD1", "CD2"} {
		if e := os.MkdirAll(filepath.Join(input, folder), 0700); e != nil {
			t.Fatal(e)
		}
		if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ac", "2", "-metadata", "title=Song",
			"-metadata", "artist=Artist", "-metadata", "album=Album", "-metadata", "album_artist=Artist", "-metadata", "disc="+strconv.Itoa(i+1), "-metadata", "track=1",
			filepath.Join(input, folder, "01.flac")).CombinedOutput(); e != nil {
			t.Fatal(string(b))
		}
	}
	store, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, e = store.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	seen := map[int64]int{}
	for _, n := range []int64{1, 2} {
		j, _ := store.Get(n)
		if e = store.Approve(n, j.Revision, j.Proposed, "Synthetic check", false, false, false, true, j.Profile); e != nil {
			t.Fatal(e)
		}
		if _, e = store.ProcessOne(t.Context()); e != nil {
			t.Fatal(e)
		}
		j, _ = store.Get(n)
		seen[n] = j.Revision
	}
	if e = store.Join([]int64{1, 2}, seen, false, "Booklet"); e != nil {
		t.Fatal(e)
	}
	handler, e := New(store, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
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
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	csrfPattern := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrfPattern.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("sign-in failed")
	}
	page = request("GET", "/release/correct?release=1", nil).Body.String()
	csrf := csrfPattern.FindStringSubmatch(page)[1]
	if strings.Contains(page, `action="/release/correct/apply"`) {
		t.Fatal("approval offered without a preview")
	}
	apply := url.Values{"csrf": {csrf}, "release": {"1"}, "preview": {"1"}, "ALBUM": {"Album <deluxe>"}, "ALBUMARTIST": {"Artist"}, "note": {"Booklet"}}
	if w := request("POST", "/release/correct/apply", apply); w.Code != 400 {
		t.Fatalf("approval without a preview: %d", w.Code)
	}
	if w := request("POST", "/release/correct", url.Values{"csrf": {csrf}, "release": {"1"}, "ALBUM": {" "}, "ALBUMARTIST": {"Artist"}}); w.Code != 400 {
		t.Fatalf("empty album previewed: %d", w.Code)
	}
	if w := request("POST", "/release/correct", url.Values{"csrf": {csrf}, "release": {"1"}, "ALBUM": {"Album <deluxe>"}, "ALBUMARTIST": {"Artist"}}); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	page = request("GET", "/release/correct?release=1", nil).Body.String()
	number := regexp.MustCompile(`name="preview" value="(\d+)"`).FindStringSubmatch(page)
	if number == nil || !strings.Contains(page, `name="ALBUM" value="Album &lt;deluxe&gt;"`) || strings.Contains(page, "<deluxe>") {
		t.Fatal("preview not shown with escaped values and an approval form")
	}
	apply.Set("preview", number[1])

	apply.Set("ALBUM", "Tampered")
	if w := request("POST", "/release/correct/apply", apply); w.Code != 400 {
		t.Fatalf("tampered approval: %d", w.Code)
	}
	if j, _ := store.Get(1); j.Approved.Value("ALBUM") != "Album" || j.State != "published" {
		t.Fatal("a refused approval changed a track")
	}
	apply.Set("ALBUM", "Album <deluxe>")
	if w := request("POST", "/release/correct/apply", apply); w.Code != 303 {
		t.Fatalf("approval: %d %s", w.Code, w.Body.String())
	}
	for _, n := range []int64{1, 2} {
		if j, _ := store.Get(n); j.Approved.Value("ALBUM") != "Album <deluxe>" || j.State != "queued" || j.FieldSources["ALBUM"] != "manual" {
			t.Fatalf("correction not applied: %+v", j)
		}
	}
	if w := request("POST", "/release/correct/apply", apply); w.Code != 400 {
		t.Fatalf("replayed approval: %d", w.Code)
	}
}
