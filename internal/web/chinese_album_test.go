package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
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

func TestChineseAlbumWebReview(t *testing.T) {
	dir := t.TempDir()
	input, data, output := filepath.Join(dir, "input"), filepath.Join(dir, "data"), filepath.Join(dir, "output")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(input, "track.flac"), []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(data, input, output)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("source")))
	m := flow.Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Artist"}, "ALBUM": {"繁體中文"}, "ALBUMARTIST": {"Artist"}, "TRACKNUMBER": {"1"}, "DISCNUMBER": {"1"}}}
	j := flow.Job{ID: 1, Revision: 1, State: "failed", Source: "track.flac", SourceHash: hash, ApprovedSourceHash: hash, Approved: &m, Proposed: m, Release: &flow.Membership{ID: 1}, FieldSources: map[string]string{"ALBUM": "manual"}, Correction: &flow.Correction{Release: 1, Fields: []string{"ALBUM"}, Note: "Previous <credit>", At: time.Now().UTC()}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	h, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	request := func(method, path string, values url.Values) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(values.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	token := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		m := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(w.Body.String())
		if len(m) != 2 {
			t.Fatal("missing token")
		}
		return m[1]
	}
	w := request("GET", "/login", nil)
	w = request("POST", "/login", url.Values{"csrf": {token(w)}, "password": {"synthetic-password-for-tests"}})
	if w.Code != 303 {
		t.Fatal(w.Code)
	}
	w = request("GET", "/release/correct?release=1", nil)
	csrf := token(w)
	preview := url.Values{"csrf": {csrf}, "release": {"1"}, "evidence": {"Chinese <booklet>"}, "chinese": {"yes"}}
	if w = request("POST", "/release/convert-album", preview); w.Code != 303 {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	w = request("GET", "/release/correct?release=1", nil)
	page := w.Body.String()
	if !strings.Contains(page, `name="ALBUM" rows="2" maxlength="4096" aria-describedby="correct-ALBUM-help" required>繁體中文</textarea>`) || !strings.Contains(page, "Converted album: 繁体中文") {
		t.Fatal("ordinary form did not retain approved album")
	}
	for _, path := range []string{"/release/correct", "/release/convert-album"} {
		for _, signedIn := range []bool{false, true} {
			r := httptest.NewRequest("POST", path, strings.NewReader(url.Values{"csrf": {"expired"}, "release": {"1"}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if signedIn {
				for _, cookie := range cookies {
					r.AddCookie(cookie)
				}
			}
			response := httptest.NewRecorder()
			h.ServeHTTP(response, r)
			want := http.StatusUnauthorized
			if signedIn {
				want = http.StatusForbidden
			}
			if response.Code != want || !strings.Contains(response.Body.String(), "may remain active") {
				t.Errorf("%s signedIn=%v: expected %d and preview warning, got %d %q", path, signedIn, want, response.Code, response.Body.String())
			}
		}
	}
	w = request("GET", "/release/correct?release=1", nil)
	if !strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("rejected unauthenticated request changed the earlier preview")
	}
	if _, err = db.Exec(`CREATE TRIGGER refuse_preview_retirement BEFORE DELETE ON release_previews BEGIN SELECT RAISE(FAIL,'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	badRetirement := url.Values{"csrf": {csrf}, "release": {"1"}, "evidence": {"one", "two"}, "chinese": {"yes"}}
	w = request("POST", "/release/convert-album", badRetirement)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") || strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Error("failed conversion preview retirement must warn and hide approval")
	}
	ordinaryRetirement := url.Values{"csrf": {csrf}, "release": {"1"}, "ALBUM": {"Different"}, "ALBUMARTIST": {"Artist"}}
	w = request("POST", "/release/correct", ordinaryRetirement)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") || strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Error("failed ordinary preview replacement must warn and hide approval")
	}
	if _, err = db.Exec(`DROP TRIGGER refuse_preview_retirement`); err != nil {
		t.Fatal(err)
	}
	if w = request("POST", "/release/correct", url.Values{"csrf": {csrf}, "release": {"invalid"}, "ALBUM": {"A"}, "ALBUMARTIST": {"Artist"}}); w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") {
		t.Error("invalid ordinary release must warn about an active preview")
	}
	ambiguousConversion := url.Values{"csrf": {csrf}, "release": {"1", "2"}, "evidence": {"Chinese booklet"}, "chinese": {"yes"}}
	w = request("POST", "/release/convert-album", ambiguousConversion)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") || strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Error("ambiguous conversion must warn and hide approval")
	}
	ambiguousConversion["release"] = []string{"invalid", "1"}
	if w = request("POST", "/release/convert-album", ambiguousConversion); w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") {
		t.Error("invalid first release must warn about an active preview")
	}
	second := j
	second.ID, second.Source, second.Release = 2, "other.flac", &flow.Membership{ID: 2}
	secondBody, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", second.ID, second.Source, string(secondBody)); err != nil {
		t.Fatal(err)
	}
	ambiguousConversion["release"] = []string{"2", "1"}
	if w = request("POST", "/release/convert-album", ambiguousConversion); w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") {
		t.Error("a preview on a later release must be covered by the warning")
	}
	for _, path := range []string{"/release/convert-album?bad=%zz", "/release/correct?bad=%zz"} {
		if w = request("POST", path, preview); w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") {
			t.Errorf("invalid form for %s must warn about an active preview", path)
		}
	}
	w = request("GET", "/release/correct?release=1", nil)
	if !strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("ambiguous conversion retired an unrelated preview")
	}
	// A malformed replacement must not render the prior approval action.
	bad := url.Values{"csrf": {csrf}, "release": {"1"}, "evidence": {"one", "two"}, "chinese": {"yes"}}
	if w = request("POST", "/release/convert-album", bad); w.Code != 400 || strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("malformed replacement offered old preview")
	}
	w = request("GET", "/release/correct?release=1", nil)
	if strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("malformed replacement left old preview actionable after reload")
	}
	if w = request("POST", "/release/convert-album", preview); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	bad.Set("release", "01")
	if w = request("POST", "/release/convert-album", bad); w.Code != 400 {
		t.Fatalf("malformed noncanonical release: %d", w.Code)
	}
	w = request("GET", "/release/correct?release=1", nil)
	if strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("malformed replacement with noncanonical release left old preview actionable")
	}
	// Previewing the untouched ordinary form must not silently convert the album.
	ordinary := url.Values{"csrf": {csrf}, "release": {"1"}, "ALBUM": {"繁體中文"}, "ALBUMARTIST": {"Artist"}}
	if w = request("POST", "/release/correct", ordinary); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("GET", "/release/correct?release=1", nil)
	if strings.Contains(w.Body.String(), `action="/release/correct/apply"`) {
		t.Fatal("unchanged ordinary preview became actionable")
	}
	if w = request("POST", "/release/convert-album", preview); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("GET", "/release/correct?release=1", nil)
	page = w.Body.String()
	ambiguous := url.Values{"csrf": {csrf}, "release": {"1", "2"}, "ALBUM": {""}, "ALBUMARTIST": {"Artist"}}
	if w = request("POST", "/release/correct", ambiguous); w.Code != 400 || !strings.Contains(w.Body.String(), "may remain active") {
		t.Error("ambiguous replacement must warn that existing previews may remain active")
	}
	w = request("GET", "/release/correct?release=1", nil)
	if !strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("ambiguous replacement retired a preview")
	}
	invalid := url.Values{"csrf": {csrf}, "release": {"1"}, "ALBUM": {""}, "ALBUMARTIST": {"Artist"}}
	if w = request("POST", "/release/correct", invalid); w.Code != 400 {
		t.Fatal("invalid ordinary correction accepted")
	}
	w = request("GET", "/release/correct?release=1", nil)
	if strings.Contains(w.Body.String(), `action="/release/convert-album/apply"`) {
		t.Fatal("invalid ordinary replacement left conversion actionable")
	}
	if w = request("POST", "/release/convert-album", preview); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = request("GET", "/release/correct?release=1", nil)
	page = w.Body.String()
	n := regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(page)
	if len(n) != 2 {
		t.Fatal("missing conversion approval")
	}
	apply := url.Values{"csrf": {csrf}, "release": {"1"}, "preview": {n[1]}, "note": {"New <credit>"}, "accept": {"yes"}}
	if w = request("POST", "/release/convert-album/apply", apply); w.Code != 400 {
		t.Fatal("accepted without credit consent")
	}
	apply.Del("accept")
	apply.Set("credit", "yes")
	if w = request("POST", "/release/convert-album/apply", apply); w.Code != 400 {
		t.Fatal("accepted without release consent")
	}
	apply.Set("accept", "yes")
	if w = request("POST", "/release/convert-album/apply", apply); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w = request("POST", "/approve", url.Values{"csrf": {csrf}, "id": {"1"}}); w.Code != 400 || !strings.Contains(w.Body.String(), "Chinese &lt;booklet&gt;") {
		t.Fatalf("rejected ordinary approval lost conversion history: %d", w.Code)
	}
	w = request("GET", "/correct-track?id=1", nil)
	page = w.Body.String()
	for _, want := range []string{"Historical Chinese album conversions", "Chinese &lt;booklet&gt;", "New &lt;credit&gt;", "Previous &lt;credit&gt;", "繁體中文", "繁体中文", "Conversion technical record"} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing audit %q", want)
		}
	}
}

func TestReviewDistinguishesMissingJobFromSnapshotErrors(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(dir, "data")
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
	j := flow.Job{ID: 1, Source: "synthetic.flac", ChineseAlbumHistory: []flow.ChineseAlbumDecision{{Snapshot: 1}}}
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(body)); err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store}
	request := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.review(w, httptest.NewRequest("GET", "/review?id="+id, nil), "")
		return w
	}
	if w := request("2"); w.Code != http.StatusNotFound {
		t.Fatalf("missing job: %d %s", w.Code, w.Body.String())
	}
	if w := request("1"); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Cannot read review job") {
		t.Fatalf("missing snapshot: %d %s", w.Code, w.Body.String())
	}
	for name, page := range map[string]func(http.ResponseWriter, *http.Request, string){
		"title":        s.chineseTitlePage,
		"artist":       s.chineseArtistPage,
		"first title":  s.firstChineseTitlePage,
		"instrumental": s.instrumentalPage,
		"genre":        s.genreCorrectionPage,
		"identifiers":  s.identifiersPage,
		"refresh":      s.refreshPage,
		"leave":        s.leavePage,
		"link":         s.linkPage,
	} {
		t.Run(name, func(t *testing.T) {
			for _, check := range []struct {
				id   string
				want int
			}{{"1", http.StatusInternalServerError}, {"2", http.StatusNotFound}} {
				w := httptest.NewRecorder()
				page(w, httptest.NewRequest("GET", "/?id="+check.id+"&target=3", nil), "")
				if w.Code != check.want {
					t.Errorf("job %s: got %d, want %d", check.id, w.Code, check.want)
				}
			}
		})
	}
	missingHistory := httptest.NewRecorder()
	s.history(missingHistory, httptest.NewRequest("GET", "/history?id=1", nil), "")
	if missingHistory.Code != http.StatusInternalServerError {
		t.Fatalf("missing history snapshot: %d %s", missingHistory.Code, missingHistory.Body.String())
	}
	if _, err = db.Exec("INSERT INTO chinese_album_snapshots(id,body) VALUES(1,'null')"); err != nil {
		t.Fatal(err)
	}
	if w := request("1"); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Cannot read review job") {
		t.Fatalf("invalid snapshot: %d %s", w.Code, w.Body.String())
	}
	history := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.history(w, httptest.NewRequest("GET", "/history?id="+id, nil), "")
		return w
	}
	if w := history("2"); w.Code != http.StatusNotFound {
		t.Fatalf("missing history job: %d %s", w.Code, w.Body.String())
	}
	if w := history("1"); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Cannot read job or album conversion history") {
		t.Fatalf("invalid job history: %d %s", w.Code, w.Body.String())
	}
	track := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.trackCorrectionPage(w, httptest.NewRequest("GET", "/correct-track?id="+id, nil), "")
		return w
	}
	if w := track("2"); w.Code != http.StatusNotFound {
		t.Fatalf("missing track: %d %s", w.Code, w.Body.String())
	}
	if w := track("1"); w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "Cannot read track or album conversion history") {
		t.Fatalf("invalid track history: %d %s", w.Code, w.Body.String())
	}
	if _, err = db.Exec("UPDATE jobs SET body='{' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if w := history("1"); w.Code != http.StatusInternalServerError {
		t.Fatalf("invalid job data: %d %s", w.Code, w.Body.String())
	}
}
