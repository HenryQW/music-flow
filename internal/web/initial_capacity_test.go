package web

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"html/template"
	"image"
	"image/jpeg"
	"maps"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestInitialPreparationGrowthAfterRouteAdmission(t *testing.T) {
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
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic','{"ID":1,"Revision":1,"State":"review"}')`); err != nil {
		t.Fatal(err)
	}
	templates, err := template.New("initial").Funcs(template.FuncMap{"profileSummary": profileSummary, "stateLabel": func(s string) string { return s }, "join": strings.Join, "lyricsOf": lyricsOf}).ParseFS(assets, "templates/initial.html")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: store, templates: templates, session: session{"test-session", "test-token", time.Now().Add(time.Hour)}}
	// The existing action wrapper gives a deterministic boundary after route
	// admission. No production hook or timing assumption is needed.
	handler := s.auth(s.initialRequest(func(w http.ResponseWriter, r *http.Request, csrf string) {
		// A decode of this oversized target would fail before field validation.
		if _, err := db.Exec("UPDATE jobs SET body=printf('%.*c',?,'!') WHERE id=1", flow.MaxInitialRecordBytes+1); err != nil {
			t.Fatal(err)
		}
		s.prepareInitial(w, r, csrf)
	}))
	form := url.Values{"csrf": {"test-token"}, "id": {"1"}, "note": {"<script>keep this choice</script>"}, "release_field": {"ALBUM", "ALBUMARTIST"}}
	r := httptest.NewRequest("POST", "/review/initial", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.AddCookie(&http.Cookie{Name: "session", Value: "test-session"})
	w := httptest.NewRecorder()
	handler(w, r)
	body := w.Body.String()
	if w.Code != http.StatusConflict || len(body) > 4096 || !strings.Contains(body, "&lt;script&gt;keep this choice&lt;/script&gt;") || strings.Contains(body, "<script>") || !strings.Contains(body, "ALBUMARTIST") {
		t.Fatal("growth bypassed bounded refusal or lost submitted choices", w.Code, len(body))
	}
}

// Contract for the protected selection form, independent of the implementation limit.
const maxFormTracks = 1000

func TestInitialCapacityOrdinaryForm(t *testing.T) {
	for _, n := range []int{100, maxFormTracks} {
		t.Run(strconv.Itoa(n), func(t *testing.T) { initialCapacityOrdinaryForm(t, n) })
	}
}

func initialCapacityOrdinaryForm(t *testing.T, n int) {
	t.Helper()
	dir := t.TempDir()
	input := filepath.Join(dir, "input")
	if err := os.Mkdir(input, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := flow.Open(filepath.Join(dir, "data"), input, filepath.Join(dir, "output"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The heavy-record case stresses the byte limit. At the track limit, the
	// protected form saves the last review before previewing all members.
	// No media decoder or provider is involved.
	db, err := sql.Open("sqlite", filepath.Join(dir, "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var art bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 192, 192))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range img.Pix {
		img.Pix[i] = byte(rng.Uint32())
	}
	if err = jpeg.Encode(&art, img, &jpeg.Options{Quality: 75}); err != nil {
		t.Fatal(err)
	}
	members := url.Values{}
	payload := bytes.Repeat([]byte("synthetic source bytes only\n"), 40000)
	note := strings.Repeat("Synthetic <identity> evidence. ", 60)
	if n == maxFormTracks {
		art.Reset()
		payload = []byte("synthetic source bytes only\n")
		note = "Synthetic <identity> evidence."
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(payload))
	var artworkSHA256 string
	if art.Len() != 0 {
		artworkSHA256 = fmt.Sprintf("%x", sha256.Sum256(art.Bytes()))
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := range n {
		id := int64(math.MaxInt64 - n + i)
		path := fmt.Sprintf("synthetic-%04d.flac", i)
		if err = os.WriteFile(filepath.Join(input, path), payload, 0600); err != nil {
			t.Fatal(err)
		}
		m := flow.Metadata{Tags: map[string][]string{"TITLE": {path}, "ARTIST": {"Artist"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Artist"}, "DISCNUMBER": {"1"}, "TRACKNUMBER": {strconv.Itoa(i + 1)}}}
		in := flow.ApprovalInput{Metadata: flow.Metadata{Tags: maps.Clone(m.Tags), Designated: map[string]string{"COMMENT": "uncertain"}}, Note: note, ImportComplete: true, Profile: 7}
		j := flow.Job{ID: id, Revision: math.MaxInt64 - 1, Source: path, SourceHash: hash, State: "review", Proposed: m}
		j.Proposed.ArtworkSHA256, j.Proposed.ArtworkBytes = artworkSHA256, art.Len()
		j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("Synthetic exact optional evidence <credit>. ", 100)}
		if n == maxFormTracks {
			j.Proposed.Tags["COMMENT"] = []string{"Synthetic <credit>."}
		}
		j.Release = &flow.Membership{ID: 1, Note: "Explicit synthetic exact-edition membership", At: time.Unix(1, 0).UTC()}
		if n == maxFormTracks && i == n-1 {
			j.Revision-- // The final protected save brings this to the same revision as its peers.
		} else {
			members.Add("member", fmt.Sprintf("%d:%d", id, j.Revision))
			j.InitialReview = &flow.InitialReview{Revision: j.Revision, Source: path, SourceHash: hash, Order: s.Settings().Priority, Input: in, At: time.Unix(1, 0).UTC()}
		}
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", id, path, string(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	handler, err := New(s, "synthetic-password-for-tests", "http://localhost:8080", LidarrConfig{})
	if err != nil {
		t.Fatal(err)
	}
	var cookies []*http.Cookie
	buildRequest := func(method, path string, form url.Values) *http.Request {
		r := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		return r
	}
	request := func(method, path string, form url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, buildRequest(method, path, form))
		cookies = append(cookies, w.Result().Cookies()...)
		return w
	}
	token := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`)
	page := request("GET", "/login", nil).Body.String()
	if w := request("POST", "/login", url.Values{"password": {"synthetic-password-for-tests"}, "csrf": {token.FindStringSubmatch(page)[1]}}); w.Code != 303 {
		t.Fatal("login failed")
	}
	page = request("GET", "/initial", nil).Body.String()
	csrf := token.FindStringSubmatch(page)[1]
	if n == maxFormTracks {
		j, err := s.Get(math.MaxInt64 - 1)
		if err != nil {
			t.Fatal(err)
		}
		form := url.Values{"csrf": {csrf}, "id": {strconv.FormatInt(j.ID, 10)}, "revision": {strconv.Itoa(j.Revision)}, "initial_source": {hash}, "title_order": {strings.Join(s.Settings().Priority, "|")}, "initial_note": {note}, "identifier_note": {"Synthetic optional evidence"}, "profile": {"7"}, "designation:COMMENT": {"uncertain"}, "complete": {"yes"}}
		for _, key := range flow.Core {
			form.Set(key, j.Proposed.Value(key))
		}
		if w := request("POST", "/review/initial", form); w.Code != 200 {
			t.Fatal("complete review refused", w.Code)
		}
		members.Add("member", fmt.Sprintf("%d:%d", j.ID, j.Revision+1))
	}
	members.Set("csrf", csrf)
	t.Logf("maximum-width selection form: %d bytes", len(members.Encode()))
	start := time.Now()
	previewResponse := request("POST", "/initial/preview", members)
	if previewResponse.Code != 303 {
		t.Fatal("target selection refused", previewResponse.Code)
	}
	var jobBytes, largest, previewBytes int64
	if err = db.QueryRow("SELECT sum(octet_length(body)),max(octet_length(body)) FROM jobs").Scan(&jobBytes, &largest); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT octet_length(body) FROM initial_previews").Scan(&previewBytes); err != nil {
		t.Fatal(err)
	}
	t.Logf("preview handler: elapsed=%s job_bytes=%d largest_record=%d preview_bytes=%d artwork_each=%d source_each=%d", time.Since(start), jobBytes, largest, previewBytes, art.Len(), len(payload))
	start = time.Now()
	w := request("GET", "/initial", nil)
	t.Logf("render: tracks=%d bytes=%d elapsed=%s", n, w.Body.Len(), time.Since(start))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "synthetic-0000.flac") || !strings.Contains(w.Body.String(), fmt.Sprintf("synthetic-%04d.flac", n-1)) || strings.Contains(w.Body.String(), "<identity>") || strings.Contains(w.Body.String(), "Synthetic &lt;identity&gt; evidence.") {
		t.Fatal("incomplete or unsafe preview display", w.Code)
	}
	number := regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(w.Body.String())[1]
	if previewResponse.Header().Get("Location") != "/initial?preview="+number+"#initial-preview" {
		t.Fatal("preview redirect missed the exact selection", previewResponse.Header().Get("Location"))
	}
	for _, index := range []int{0, n - 1} {
		w = request("GET", fmt.Sprintf("/initial/member?preview=%s&member=%d", number, index), nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "Synthetic &lt;identity&gt; evidence.") {
			t.Fatal("exact member detail lost evidence", index, w.Code)
		}
	}
	members.Add("member", members["member"][0])
	if w = request("POST", "/initial/preview", members); w.Code != 400 {
		t.Fatal("duplicate selection accepted", w.Code)
	}
	members["member"] = members["member"][:n]
	for i := n; i <= maxFormTracks; i++ {
		members.Add("member", fmt.Sprintf("%d:1", i+1))
	}
	if w = request("POST", "/initial/preview", members); w.Code != 400 || !strings.Contains(w.Body.String(), "select 1 to 1000 saved reviews") {
		t.Fatal("one-over request did not report the selection limit", w.Code)
	}
	// Hold a fully loaded snapshot at the response writer. No concurrent
	// initial route may load another snapshot, even while the store is unlocked.
	slow := &initialSlowResponse{ResponseRecorder: httptest.NewRecorder(), entered: make(chan struct{}), resume: make(chan struct{})}
	finished := make(chan struct{})
	var resume sync.Once
	release := func() { resume.Do(func() { close(slow.resume) }) }
	defer release()
	go func() { handler.ServeHTTP(slow, buildRequest("GET", "/initial", nil)); close(finished) }()
	select {
	case <-slow.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("response did not reach writer")
	}
	results := make(chan string, 32)
	for i := range 32 {
		go func() {
			paths := []string{"/initial", "/initial/preview", "/initial/apply", "/review/initial"}
			method := "POST"
			if i%4 == 0 {
				method = "GET"
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, buildRequest(method, paths[i%4], url.Values{"csrf": {csrf}}))
			if response.Code != 503 || response.Body.Len() > 256 {
				results <- fmt.Sprintf("busy response %d bytes=%d", response.Code, response.Body.Len())
			} else {
				results <- ""
			}
		}()
	}
	for range 32 {
		select {
		case problem := <-results:
			if problem != "" {
				t.Error(problem)
			}
		case <-time.After(5 * time.Second):
			release()
			<-finished
			t.Fatal("concurrent request waited for slow response")
		}
	}
	logInitialMemory(t, "slow response with 32 concurrent refusals")
	release()
	<-finished
	if slow.Code != 200 {
		t.Fatal("slow response failed", slow.Code)
	}

	// A stale current revision must not look selected. Warn before either list.
	first := int64(math.MaxInt64 - n)
	var before string
	if err = db.QueryRow("SELECT body FROM jobs WHERE id=?", first).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE jobs SET body=json_set(body,'$.Revision',1) WHERE id=?", first); err != nil {
		t.Fatal(err)
	}
	w = request("GET", "/initial", nil)
	text := w.Body.String()
	warning, count, list := strings.Index(text, `id="initial-blocked"`), strings.Index(text, `id="initial-frozen-count"`), strings.Index(text, `id="initial-selection"`)
	if w.Code != 200 || warning < 0 || count < 0 || warning > list || count > list || !strings.Contains(text, "Revision 1 · This revision is not in the saved selection") || strings.Contains(text, `action="/initial/apply"`) {
		t.Fatal("stale warning or exact selected revision lost")
	}
	if _, err = db.Exec("UPDATE jobs SET body=? WHERE id=?", before, first); err != nil {
		t.Fatal(err)
	}

	if n != maxFormTracks {
		// This heavy-record case leaves room for unselected growth records.
		// Keep a prior large preview durable, then grow current job data beyond
		// admission. Refusal must precede preview decode, Get and ReleaseValues.
		var savedPreview string
		if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&savedPreview); err != nil {
			t.Fatal(err)
		}
		// Current jobs still fit, but new unselected raw data makes the exact
		// approved set too large. Display must hide consent without source reads.
		var frozen flow.InitialPreview
		if err = json.Unmarshal([]byte(savedPreview), &frozen); err != nil {
			t.Fatal(err)
		}
		projected := 0
		for _, member := range frozen.Members {
			j := member.After
			j.Revision++
			j.InitialReview = nil
			j.Message += fmt.Sprintf(" Reviewed initial-library selection %s approved.", number)
			b, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			projected += len(b)
		}
		for remaining, i := flow.MaxInitialJobBytes-projected+1, 0; remaining > 0; i++ {
			n := min(remaining, flow.MaxInitialRecordBytes)
			body := fmt.Sprintf(`{"ID":%d}`, i+1)
			if _, err = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", i+1, fmt.Sprintf("growth-%d", i), body+strings.Repeat(" ", n-len(body))); err != nil {
				t.Fatal(err)
			}
			remaining -= n
		}
		if err = s.CheckInitialCapacity(); err != nil {
			t.Fatal("current jobs must fit before projected refusal", err)
		}
		sourcePath := filepath.Join(input, "synthetic-0000.flac")
		if err = os.Remove(sourcePath); err != nil {
			t.Fatal(err)
		}
		w = request("GET", "/initial", nil)
		if w.Code != http.StatusConflict || w.Body.Len() > 4096 || !strings.Contains(w.Body.String(), "proposed saved jobs do not fit") || strings.Contains(w.Body.String(), `action="/initial/apply"`) {
			t.Fatal("projected growth did not hide consent without source reads", w.Code)
		}
		if err = os.WriteFile(sourcePath, payload, 0600); err != nil {
			t.Fatal(err)
		}
		w = request("POST", "/initial/apply", url.Values{"csrf": {csrf}, "preview": {number}})
		if w.Code != http.StatusConflict || w.Body.Len() > 4096 || !strings.Contains(w.Body.String(), "proposed saved jobs do not fit") {
			t.Fatal("projected apply refusal was not small and classified", w.Code, w.Body.Len())
		}
		var retained string
		if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&retained); err != nil || retained != savedPreview {
			t.Fatal("projected refusal changed preview", err)
		}
		if _, err = db.Exec("DELETE FROM jobs WHERE source LIKE 'growth-%'"); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE initial_previews SET body=body || printf('%.*c',?,' ')", flow.MaxInitialPreviewBytes); err != nil {
			t.Fatal(err)
		}
		for i := range 16 {
			if _, err = db.Exec("INSERT INTO jobs(source,body) VALUES(?,json_object('padding',printf('%.*c',?,'x')))", fmt.Sprintf("over-budget-%d", i), flow.MaxInitialRecordBytes-64); err != nil {
				t.Fatal(err)
			}
		}
		submitted := url.Values{"csrf": {csrf}, "id": {strconv.FormatInt(first, 10)}, "revision": {strconv.Itoa(math.MaxInt64 - 1)}, "initial_source": {hash}, "title_order": {strings.Join(s.Settings().Priority, "|")}, "profile": {"7"}, "note": {"Submitted <identity>"}, "identifier_note": {"Submitted <identifier>"}, "relationship_note": {"Submitted <relationship>"}, "designation:COMMENT": {"uncertain"}, "complete": {"yes"}}
		for _, key := range flow.Core {
			submitted.Set(key, "Submitted <"+key+">")
		}
		var allocBefore, allocAfter runtime.MemStats
		runtime.ReadMemStats(&allocBefore)
		for _, path := range []string{"/review/initial", "/initial/preview", "/initial/apply", "/initial"} {
			method := "POST"
			if path == "/initial" {
				method = "GET"
			}
			w = request(method, path, submitted)
			if w.Code != 409 || w.Body.Len() > 16000 || !strings.Contains(w.Body.String(), flow.ErrInitialCapacity.Error()) || strings.Contains(w.Body.String(), "saved preview must") || strings.Contains(w.Body.String(), `action="/approve"`) {
				t.Fatal("capacity refusal loaded review or preview", path, w.Code, w.Body.Len())
			}
			if method == "POST" && (!strings.Contains(w.Body.String(), "Submitted &lt;relationship&gt;") || strings.Contains(w.Body.String(), "Submitted <")) {
				t.Fatal("capacity refusal lost or failed to escape submitted choices")
			}
		}
		runtime.ReadMemStats(&allocAfter)
		t.Logf("four over-budget handler refusals: allocated_bytes=%d", allocAfter.TotalAlloc-allocBefore.TotalAlloc)
		if allocAfter.TotalAlloc-allocBefore.TotalAlloc > 4<<20 {
			t.Fatal("capacity refusal allocated a library-sized snapshot")
		}
		var durableNumber int64
		var durableSize int
		if err = db.QueryRow("SELECT id,octet_length(body) FROM initial_previews").Scan(&durableNumber, &durableSize); err != nil || strconv.FormatInt(durableNumber, 10) != number || durableSize != len(savedPreview)+flow.MaxInitialPreviewBytes {
			t.Fatal("capacity refusal changed durable preview", err)
		}
		if _, err = db.Exec("DELETE FROM jobs WHERE source LIKE 'over-budget-%'"); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("UPDATE initial_previews SET body=?", savedPreview); err != nil {
			t.Fatal(err)
		}
		logInitialMemory(t, "large prior preview and refused library")
	}
	if n == maxFormTracks {
		consent := url.Values{"csrf": {csrf}, "preview": {number}}
		var history int
		var preview string
		if err = db.QueryRow("SELECT count(*) FROM history").Scan(&history); err != nil {
			t.Fatal(err)
		}
		if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&preview); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_initial_capacity BEFORE INSERT ON history WHEN NEW.job=%d AND NEW.state='queued' BEGIN SELECT RAISE(ABORT,'late History write'); END", first)); err != nil {
			t.Fatal(err)
		}

		if w = request("POST", "/initial/apply", consent); w.Code != 400 || !strings.Contains(w.Body.String(), "late History write") {
			t.Fatal("approval did not reach the injected History failure", w.Code)
		}
		var changed, after int
		var retained string
		if err = db.QueryRow("SELECT count(*) FROM jobs WHERE json_extract(body,'$.State')!='review' OR json_extract(body,'$.Approved') IS NOT NULL OR json_extract(body,'$.Revision')!=?", math.MaxInt64-1).Scan(&changed); err != nil {
			t.Fatal(err)
		}
		if err = db.QueryRow("SELECT count(*) FROM history").Scan(&after); err != nil || changed != 0 || after != history {
			t.Fatal("failed consent changed jobs or History", err)
		}
		if err = db.QueryRow("SELECT body FROM initial_previews").Scan(&retained); err != nil || retained != preview {
			t.Fatal("failed consent changed preview", err)
		}
		if _, err = db.Exec("DROP TRIGGER refuse_initial_capacity"); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.SetSettings(7, true); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if w = request("POST", "/initial/apply", url.Values{"csrf": {csrf}, "preview": {number}}); w.Code != 303 {
		t.Fatal("single consent refused", w.Code)
	}
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil || location.Path != "/jobs" || location.Fragment != "" || len(location.Query()) != 1 || location.Query().Get("notice") != "Reviewed initial-library selection "+number+" approved and queued." {
		t.Fatal("apply redirect lost the committed selection", w.Header().Get("Location"), err)
	}
	t.Logf("final consent handler: elapsed=%s", time.Since(start))
	logInitialMemory(t, "final consent")
	var queued int
	if err = db.QueryRow("SELECT count(*) FROM jobs WHERE json_extract(body,'$.State')='queued' AND json_extract(body,'$.Profile')=7").Scan(&queued); err != nil || queued != n {
		t.Fatal("single consent lost selected reviews", queued, err)
	}
	if err = s.CheckInitialCapacity(); err != nil {
		t.Fatal("resulting saved jobs exceed admission", err)
	}
	var history, previews int
	if err = db.QueryRow("SELECT count(*) FROM history WHERE state='queued'").Scan(&history); err != nil || history != n {
		t.Fatal("missing queued History", history, err)
	}
	if err = db.QueryRow("SELECT count(*) FROM initial_previews").Scan(&previews); err != nil || previews != 0 {
		t.Fatal("consumed preview remains", err)
	}
	if w = request("POST", "/initial/apply", url.Values{"csrf": {csrf}, "preview": {number}}); w.Code != 400 {
		t.Fatal("consent replay accepted", w.Code)
	}
	for i := range n {
		j, err := s.Get(int64(math.MaxInt64 - n + i))
		if err != nil || j.Approved == nil || j.InitialReview != nil || j.ApprovalNote != strings.TrimSpace(note) || j.ApprovedSourceHash != hash || j.Approved.Designated["COMMENT"] != "uncertain" || j.Approved.ArtworkSHA256 != artworkSHA256 || j.Approved.ArtworkBytes != art.Len() || !maps.EqualFunc(j.Approved.Tags, j.Proposed.Tags, func(a, b []string) bool { return slices.Equal(a, b) }) {
			t.Fatal("approval lost exact reviewed values", i, err)
		}
		data, err := os.ReadFile(filepath.Join(input, j.Source))
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != hash {
			t.Fatal("source changed", i, err)
		}
	}
	if ran, err := s.ProcessOne(t.Context()); err != nil || ran {
		t.Fatal("paused worker processed a track", err)
	}
}

// A blocked network write has the same handler lifetime as this writer.
type initialSlowResponse struct {
	*httptest.ResponseRecorder
	entered, resume chan struct{}
	once            sync.Once
}

func (w *initialSlowResponse) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered); <-w.resume })
	return w.ResponseRecorder.Write(p)
}
func logInitialMemory(t *testing.T, phase string) {
	t.Helper()
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, line := range strings.Split(string(status), "\n") {
			if strings.HasPrefix(line, "VmHWM:") {
				t.Log(phase, line)
			}
		}
	}
	if peak, err := os.ReadFile("/sys/fs/cgroup/memory.peak"); err == nil {
		t.Logf("%s cgroup_peak_bytes=%s", phase, strings.TrimSpace(string(peak)))
	}
}
