package web

import (
	"encoding/json"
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
)

const notificationPassword = "separate-synthetic-notification-password"

func TestLidarrConfiguration(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if e := os.WriteFile(secret, []byte(notificationPassword+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if config, e := LoadLidarrConfig("", ""); e != nil || config.prefix != "" {
		t.Fatal("disabled configuration failed", e)
	}
	for _, pair := range [][2]string{{secret, ""}, {"", "/music"}, {secret, "/"}, {secret, "relative"}, {secret, "/music/"}, {secret, "/music/../other"}, {secret, "/music/.hidden"}, {secret, "C:\\music"}, {secret, "/music\n"}, {secret, "/music//audio"}, {secret + "missing", "/music"}} {
		if _, e := LoadLidarrConfig(pair[0], pair[1]); e == nil {
			t.Fatal("invalid setup accepted", pair[1])
		}
	}
	for _, password := range []string{"", "short", strings.Repeat("x", 257), "a-password-with\nembedded-newline", strings.Repeat("x", 1025)} {
		if e := os.WriteFile(secret, []byte(password), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := LoadLidarrConfig(secret, "/music"); e == nil {
			t.Fatal("invalid secret accepted")
		}
	}
}

func TestLidarrReceiverAuthorizationReportsAndActions(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if e := os.Mkdir(input, 0700); e != nil {
		t.Fatal(e)
	}
	secret := filepath.Join(dir, "notification-secret")
	if e := os.WriteFile(secret, []byte(notificationPassword), 0600); e != nil {
		t.Fatal(e)
	}
	config, e := LoadLidarrConfig(secret, "/tmp/library")
	if e != nil {
		t.Fatal(e)
	}
	s, e := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	handler, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", config)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := New(s, notificationPassword, "http://localhost:8080", config); e == nil {
		t.Fatal("same administrator and notification secret accepted")
	}
	request := func(method, path, body, content, user, password, origin string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if content != "" {
			r.Header.Set("Content-Type", content)
		}
		if user != "" {
			r.SetBasicAuth(user, password)
		}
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
	status := func() flow.LidarrStatus {
		t.Helper()
		v, e := s.LidarrStatus()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	// Exact native bodies from the isolated pinned probe in docs/OPERATIONS.md.
	// Test uses built-in examples; Download uses invented catalogue identity.
	test := `{
  "artist": {
    "id": 1,
    "name": "Test Name",
    "path": "C:\\testpath",
    "mbId": "aaaaa-aaa-aaaa-aaaaaa",
    "tags": [
      "test-tag"
    ]
  },
  "albums": [
    {
      "id": 123,
      "title": "Test title"
    }
  ],
  "eventType": "Test",
  "instanceName": "Lidarr",
  "applicationUrl": ""
}`
	// Authentication runs before parsing, even for malformed or oversized data.
	before := status()
	for _, credentials := range [][2]string{{"", ""}, {"lidarr", "synthetic-password-for-tests"}, {"administrator", notificationPassword}, {"lidarr", "incorrect"}} {
		w := request("POST", "/notifications/lidarr", strings.Repeat("x", flow.LidarrBodyLimit+1), "application/json", credentials[0], credentials[1], "", nil)
		if w.Code != 401 {
			t.Fatal("authentication did not precede parsing", w.Code)
		}
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	login := request("GET", "/login", "", "", "", "", "", nil)
	csrf := token.FindStringSubmatch(login.Body.String())[1]
	form := url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {csrf}}
	signed := request("POST", "/login", form.Encode(), "application/x-www-form-urlencoded", "", "", "", login.Result().Cookies())
	if signed.Code != 303 {
		t.Fatal("sign in failed")
	}
	cookies := signed.Result().Cookies()
	settings := request("GET", "/settings", "", "", "", "", "", cookies)
	csrf = token.FindStringSubmatch(settings.Body.String())[1]
	if strings.Contains(settings.Body.String(), notificationPassword) || !strings.Contains(settings.Body.String(), "Separate notification secret: present") || !strings.Contains(settings.Body.String(), "Live emitted payload unverified") {
		t.Fatal("configuration visibility or secret leak")
	}
	if w := request("POST", "/notifications/lidarr", test, "application/json", "", "", "", cookies); w.Code != 401 {
		t.Fatal("administrator cookie authorized receiver")
	}
	for _, tc := range []struct {
		method, path, body, content, origin string
		code                                int
	}{
		{"GET", "/notifications/lidarr", test, "application/json", "", 405},
		{"PUT", "/notifications/lidarr", test, "application/json", "", 405},
		{"POST", "/notifications/lidarr", test, "text/plain", "", 415},
		{"POST", "/notifications/lidarr", test, "application/json; charset=latin1", "", 415},
		{"POST", "/notifications/lidarr", test, "application/json", "https://hostile.invalid", 403},
		{"POST", "/notifications/lidarr", test, "application/json", "http://localhost:8080", 403},
		{"POST", "/notifications/lidarr?password=never", test, "application/json", "", 403},
		{"POST", "/notifications/lidarr", `{"eventType":"Test","eventType":"Test"}`, "application/json", "", 400},
		{"POST", "/notifications/lidarr", test + `null`, "application/json", "", 400},
		{"POST", "/notifications/lidarr", strings.Repeat("x", flow.LidarrBodyLimit+1), "application/json", "", 413},
	} {
		if w := request(tc.method, tc.path, tc.body, tc.content, "lidarr", notificationPassword, tc.origin, nil); w.Code != tc.code {
			t.Fatalf("refusal %s: %d want %d", tc.path, w.Code, tc.code)
		}
	}
	r := httptest.NewRequest("POST", "/notifications/lidarr", strings.NewReader(test))
	r.SetBasicAuth("lidarr", notificationPassword)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("browser fetch accepted")
	}
	for _, path := range []string{"/notifications/lidarr/", "/notifications/%6cidarr", "/notifications/../notifications/lidarr", "/notifications/lidarr/action"} {
		if w := request("POST", path, test, "application/json", "lidarr", notificationPassword, "https://hostile.invalid", nil); w.Code != 403 {
			t.Fatal("receiver exception weakened another path", path, w.Code)
		}
	}
	for _, header := range []string{"Authorization", "Content-Type", "Content-Encoding"} {
		r := httptest.NewRequest("POST", "/notifications/lidarr", strings.NewReader(test))
		r.SetBasicAuth("lidarr", notificationPassword)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Add(header, "unsupported")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 401 && w.Code != 415 {
			t.Fatal("ambiguous authentication or content headers accepted", header, w.Code)
		}
	}
	if !reflect.DeepEqual(before, status()) {
		t.Fatal("rejected requests changed state")
	}
	for _, path := range []string{"/settings", "/notifications/lidarr/action"} {
		if w := request("POST", path, "profile=1", "application/x-www-form-urlencoded", "lidarr", notificationPassword, "", nil); w.Code != 401 {
			t.Fatal("notification secret authorized browser mutation", path, w.Code)
		}
		if w := request("POST", path, "profile=1", "application/x-www-form-urlencoded", "", "", "", cookies); w.Code != 403 {
			t.Fatal("missing request token accepted", path)
		}
		if w := request("POST", path, url.Values{"csrf": {csrf}}.Encode(), "application/x-www-form-urlencoded", "", "", "https://hostile.invalid", cookies); w.Code != 403 {
			t.Fatal("hostile origin accepted", path)
		}
	}
	if w := request("POST", "/notifications/lidarr", test, "application/json; charset=utf-8", "lidarr", notificationPassword, "", nil); w.Code != 204 {
		t.Fatal("native Test failed", w.Code, w.Body.String())
	}
	if got := status(); got.Receipt.Event != "Test" || got.Receipt.Files != 0 || got.Receipt.At.IsZero() || len(got.Hints) != 0 {
		t.Fatal("Test did not save only a receipt", got)
	}
	if jobs, e := s.List(); e != nil || len(jobs) != 0 {
		t.Fatal("Test created a job", e)
	}
	capturedDownload := `{
  "artist": {
    "id": 1,
    "name": "SYNTHETIC TEST Artist",
    "path": "/tmp/library/SYNTHETIC TEST Artist",
    "mbId": "989b7995-989b-4999-8999-000000000001",
    "overview": "SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence",
    "genres": [],
    "images": [],
    "tags": []
  },
  "album": {
    "id": 1,
    "mbId": "989b7995-989b-4999-8999-000000000002",
    "title": "SYNTHETIC TEST Album",
    "overview": "SYNTHETIC TEST DATABASE FIXTURE - invented catalogue; no provider evidence",
    "albumType": "Album",
    "secondaryAlbumTypes": [],
    "releaseDate": "2020-01-01T00:00:00Z",
    "genres": [],
    "images": []
  },
  "tracks": [
    {
      "id": 1,
      "title": "SYNTHETIC TEST Tone 1",
      "trackNumber": "1",
      "qualityVersion": 0
    }
  ],
  "trackFiles": [
    {
      "id": 2,
      "path": "/tmp/library/SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.wav",
      "quality": "WAV",
      "qualityVersion": 1,
      "size": 396944,
      "dateAdded": "2026-11-03T09:49:59.0046102Z"
    }
  ],
  "isUpgrade": false,
  "eventType": "Download",
  "instanceName": "Lidarr",
  "applicationUrl": ""
}`
	// A new synthetic tone exercises intake, not the native import.
	wav := filepath.Join(input, "SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.wav")
	if e := os.MkdirAll(filepath.Dir(wav), 0700); e != nil {
		t.Fatal(e)
	}
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", wav).CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	original, e := os.ReadFile(wav)
	if e != nil {
		t.Fatal(e)
	}
	if w := request("POST", "/notifications/lidarr", capturedDownload, "application/json", "lidarr", notificationPassword, "", nil); w.Code != 204 {
		t.Fatal("captured Download failed", w.Code, w.Body.String())
	}
	captured := status()
	if captured.Receipt.Event != "Download" || captured.Receipt.Files != 1 || captured.Receipt.At.IsZero() || len(captured.Hints) != 1 {
		t.Fatal("captured Download receipt or hint missing", captured)
	}
	hint := captured.Hints[0]
	want := flow.LidarrHint{ID: hint.ID, Revision: 1, ReportedPath: "/tmp/library/SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.wav", Prefix: "/tmp/library", Relative: "SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.wav", FileID: 2, AlbumID: 1, Album: "SYNTHETIC TEST Album", ReleaseGroup: "989b7995-989b-4999-8999-000000000002", Upgrade: false, State: "pending", Problem: hint.Problem, Received: captured.Receipt.At}
	if !reflect.DeepEqual(hint, want) || captured.Counts["pending"] != 1 {
		t.Fatal("captured Download changed evidence or gained observation authority", hint)
	}
	page := request("GET", "/jobs", "", "", "", "", "", cookies).Body.String()
	for _, text := range []string{hint.ReportedPath, "pending"} {
		if !strings.Contains(page, text) {
			t.Fatal("captured source is not visible", text)
		}
	}
	if n, e := s.Scan(t.Context()); e != nil || n != 1 {
		t.Fatal("captured source was not discovered", n, e)
	}
	observed := status()
	if observed.Counts["observed"] != 1 {
		t.Fatal("scan did not observe report", observed)
	}
	if jobs, e := s.List(); e != nil || len(jobs) != 1 || jobs[0].State != "review" || jobs[0].Approved != nil {
		t.Fatal("captured Download bypassed review", e)
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("captured Download queued publication", e)
	}
	if files, e := os.ReadDir(filepath.Join(dir, "output", "library")); e != nil || len(files) != 0 {
		t.Fatal("captured Download published files", e)
	}
	if b, e := os.ReadFile(wav); e != nil || string(b) != string(original) {
		t.Fatal("source changed", e)
	}
	if e := s.LidarrAction(observed.Hints[0].ID, observed.Hints[0].Revision, "dismiss"); e != nil {
		t.Fatal(e)
	}
	payload := `{"eventType":"Download","album":{"id":12,"mbId":"11111111-2222-3333-4444-555555555555","title":"Reported <album>"},"isUpgrade":true,"tracks":[{"id":900,"title":"Not linked","trackNumber":"1"}],"trackFiles":[{"id":5,"path":"/tmp/library/<track>.flac"},{"id":6,"path":"/tmp/library/a.aiff"},{"id":7,"path":"/elsewhere/b.flac"}],"deletedFiles":[{"id":1,"path":"/old.flac"}],"applicationUrl":"http://untrusted.invalid/never-fetch","downloadId":"do-not-store"}`
	if w := request("POST", "/notifications/lidarr", payload, "application/json", "lidarr", notificationPassword, "", nil); w.Code != 204 {
		t.Fatal("Download failed", w.Code, w.Body.String())
	}
	received := status()
	for _, keys := range []string{`"s":1,"ſ":2`, `"s":1,"\u017f":2`, `"custom":1,"custom":2`, `"custom":1,"cu\u0073tom":2`, `"i\u017fUpgrade":false`} {
		body := strings.TrimSuffix(payload, "}") + "," + keys + "}"
		if w := request("POST", "/notifications/lidarr", body, "application/json", "lidarr", notificationPassword, "", nil); w.Code != 400 {
			t.Fatal("case-fold duplicate accepted", keys, w.Code)
		}
		if !reflect.DeepEqual(received, status()) {
			t.Fatal("duplicate key changed receipt or hints")
		}
	}
	// Different ordinary keys remain valid; missing groups remain evidence
	// absence, not a reason to reject an otherwise valid path report.
	field := `"mbId":"11111111-2222-3333-4444-555555555555",`
	for _, replacement := range []string{"", `"mbId":null,`, `"mbId":"",`, `"mbId":"00000000-0000-0000-0000-000000000000",`} {
		body := strings.TrimSuffix(strings.Replace(payload, field, replacement, 1), "}") + `,"s":1,"t":2}`
		if w := request("POST", "/notifications/lidarr", body, "application/json", "lidarr", notificationPassword, "", nil); w.Code != 204 {
			t.Fatal("absent group rejected", w.Code, w.Body.String())
		}
		for _, h := range status().Hints {
			if h.ReleaseGroup != "" {
				t.Fatal("absent group invented an identifier", h)
			}
		}
	}
	received = status()
	for _, value := range []string{`0`, `"malformed"`, `" "`} {
		body := strings.Replace(payload, field, `"mbId":`+value+`,`, 1)
		if w := request("POST", "/notifications/lidarr", body, "application/json", "lidarr", notificationPassword, "", nil); w.Code != 400 {
			t.Fatal("malformed group accepted", w.Code)
		}
		if !reflect.DeepEqual(received, status()) {
			t.Fatal("malformed group changed receipt or hints")
		}
	}
	raw, _ := json.Marshal(received)
	if strings.Contains(string(raw), "do-not-store") || strings.Contains(string(raw), "untrusted.invalid") || len(received.Hints) != 3 {
		t.Fatal("unneeded payload saved", received)
	}
	jobs, e := s.List()
	if e != nil || len(jobs) != 1 || jobs[0].Source != "SYNTHETIC TEST Artist/01 - SYNTHETIC TEST Tone 1.wav" || jobs[0].State != "review" {
		t.Fatal("receiver inspected or queued a file")
	}
	jobsPage := request("GET", "/jobs", "", "", "", "", "", cookies).Body.String()
	if !strings.Contains(jobsPage, "&lt;track&gt;.flac") || !strings.Contains(jobsPage, "unsupported") || !strings.Contains(jobsPage, "unmapped") || strings.Contains(jobsPage, notificationPassword) {
		t.Fatal("unsafe or missing report display")
	}
	// A source becomes Review only through safe discovery, not the request.
	src := filepath.Join(input, "<track>.flac")
	if b, e := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.1", src).CombinedOutput(); e != nil {
		t.Fatal(string(b), e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	jobs, e = s.List()
	if e != nil || len(jobs) != 2 {
		t.Fatal("expected both discovered tracks", e)
	}
	var reviewID int64
	for _, job := range jobs {
		if job.Source == "<track>.flac" {
			reviewID = job.ID
		}
	}
	if reviewID == 0 {
		t.Fatal("reported track was not discovered")
	}
	review := request("GET", "/review?id="+strconv.FormatInt(reviewID, 10), "", "", "", "", "", cookies).Body.String()
	for _, want := range []string{"Unverified Lidarr report and source observation", "Reported &lt;album&gt;", "same bytes as the Review snapshot", "Review source version", "release group not reported"} {
		if !strings.Contains(review, want) {
			t.Fatal("missing evidence distinction", want)
		}
	}
	h := status().Hints[0]
	olderID, newestID := strconv.FormatInt(jobs[1].ID, 10), strconv.FormatInt(jobs[0].ID, 10)
	olderPage := request("GET", "/jobs?at="+olderID, "", "", "", "", "", cookies).Body.String()
	formHTML := regexp.MustCompile(`(?s)<form[^>]* action="/notifications/lidarr/action">.*?</form>`).FindString(olderPage)
	if !strings.Contains(formHTML, `name="at" value="`+olderID+`"`) {
		t.Fatal("Lidarr form lost its Jobs page cursor")
	}
	action := url.Values{"csrf": {csrf}, "id": {strconv.FormatInt(h.ID, 10)}, "revision": {strconv.Itoa(h.Revision)}, "action": {"retry"}, "at": {olderID, newestID}}
	w = request("POST", "/notifications/lidarr/action", action.Encode(), "application/x-www-form-urlencoded", "", "", "", cookies)
	if w.Code != http.StatusBadRequest || !reflect.DeepEqual(status().Hints[0], h) {
		t.Fatal("ambiguous cursor did not block retry", w.Code)
	}
	action.Set("at", olderID)
	wantLocation := "/jobs?at=" + olderID + "#lidarr-reports"
	w = request("POST", "/notifications/lidarr/action", action.Encode(), "application/x-www-form-urlencoded", "", "", "", cookies)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != wantLocation || status().Hints[0].State != "pending" {
		t.Fatal("protected retry failed or lost its Jobs page", w.Code, w.Header().Get("Location"))
	}
	w = request("POST", "/notifications/lidarr/action", action.Encode(), "application/x-www-form-urlencoded", "", "", "", cookies)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `id="job-`+olderID+`"`) || strings.Contains(w.Body.String(), `id="job-`+newestID+`"`) {
		t.Fatal("stale retry did not reopen its Jobs page", w.Code)
	}
	action.Set("revision", strconv.Itoa(status().Hints[0].Revision))
	action.Set("action", "dismiss")
	if w = request("POST", "/notifications/lidarr/action", action.Encode(), "application/x-www-form-urlencoded", "", "", "", cookies); w.Code != http.StatusSeeOther || w.Header().Get("Location") != wantLocation || len(status().Hints) != 2 {
		t.Fatal("dismiss failed or lost its Jobs page", w.Code, w.Header().Get("Location"))
	}
	jobs, e = s.List()
	if e != nil || len(jobs) != 2 {
		t.Fatal("actions changed discovered jobs", e)
	}
	for _, job := range jobs {
		if job.State != "review" || job.Approved != nil {
			t.Fatal("actions changed review or queued work", job.ID)
		}
	}
	disabled, e := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if e != nil {
		t.Fatal(e)
	}
	w = httptest.NewRecorder()
	disabled.ServeHTTP(w, httptest.NewRequest("POST", "/notifications/lidarr", strings.NewReader(test)))
	if w.Code != 404 {
		t.Fatal("disabled receiver accepted request")
	}
	s.Close()
	if w = request("POST", "/notifications/lidarr", payload, "application/json", "lidarr", notificationPassword, "", nil); w.Code != 503 || strings.Contains(w.Body.String(), "do-not-store") {
		t.Fatal("failed save claimed receipt", w.Code)
	}
}
