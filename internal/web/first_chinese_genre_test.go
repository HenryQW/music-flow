package web

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestFirstChineseGenreWebForms(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/review/convert-genre?id=1", "", ""); w.Code != http.StatusSeeOther {
		t.Fatal("unauthenticated GET", w.Code)
	}
	if w := f.request("POST", "/review/convert-genre", "", ""); w.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated POST", w.Code)
	}
	f.cookies = cookies
	page := f.request("GET", "/review/convert-genre?id=1", "", "")
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(f.request("GET", "/review?id=1", "", "").Body.String())
	if page.Code != 200 || len(csrf) != 2 {
		t.Fatal("page", page.Code, page.Body.String())
	}
	base := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"preview"}, "evidence": {"Independent written evidence"}, "chinese": {"yes"}}
	for _, bad := range []url.Values{
		{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"preview"}, "evidence": {"Independent written evidence"}},
		{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"preview"}, "evidence": {""}, "chinese": {"yes"}},
		{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"preview"}, "evidence": {"Independent written evidence"}, "chinese": {"yes", "yes"}},
		{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"save"}},
		{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"discard"}},
		{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "action": {"discard"}, "accept": {"yes", "yes"}},
	} {
		if w := f.request("POST", "/review/convert-genre", bad.Encode(), ""); w.Code != 400 {
			t.Fatalf("invalid form accepted: %v %d", bad, w.Code)
		}
	}
	if w := f.request("POST", "/review/convert-genre?id=1", base.Encode(), ""); w.Code != 400 {
		t.Fatal("mixed query", w.Code)
	}
	if w := f.request("POST", "/review/convert-genre", base.Encode(), "https://untrusted.invalid"); w.Code != 403 {
		t.Fatal("origin", w.Code)
	}
	j, err := f.store.Get(1)
	if err != nil || j.Revision != 5 || j.Approved != nil || j.FirstChineseGenre != nil {
		t.Fatal("rejected form changed job", err)
	}
	base.Set("revision", "4")
	if w := f.request("POST", "/review/convert-genre", base.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "stale or unavailable") {
		t.Fatal("stale preview", w.Code, w.Body.String())
	}
}

func TestFirstChineseGenreWebPreviewAndDiscard(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	j := f.job
	j.Revision = 7
	j.FirstChineseGenre = &flow.FirstChineseGenreBridge{Source: j.Source, SourceHash: j.SourceHash, Winner: "iTunes", Original: "搖滾 <script>", Phase: "preview", Order: f.store.Settings().Priority, OriginalRevision: 5, InputRevision: 5, Reservations: 1, ExpectedRevision: 7,
		Preview: flow.ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: "搖滾 <script>", Converted: "摇滚 <script>", LanguageEvidence: "Evidence <script>", Revision: 7, At: at,
			ExecutableSHA256: strings.Repeat("a", 64), LibrarySHA256: strings.Repeat("b", 64), MarisaSHA256: strings.Repeat("c", 64),
			ConfigSHA256: "b818534194f27c2d95f01001edb0a5ec49b9050119892cb30a0504bb202cc07c", PhraseSHA256: "edafc46f5c3eca61a754c78e47117e7c73995cacd6c99aadcb8a219d7ae3e53d", CharacterSHA256: "85291e0173e972bbca58c848fb90b3bb41c79674cb61a75645e01bd884ad5927",
			PackageVersions: "libmarisa0=0.2.6-13+b1\nlibopencc-data=1.1.6+ds1-1\nlibopencc1.1=1.1.6+ds1-1\nopencc=1.1.6+ds1-1", ReportedVersion: "Open Chinese Convert (OpenCC) Command Line Tool\nVersion: 1.1.5"}}
	writeJob := func(job flow.Job) {
		t.Helper()
		raw, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), 1); err != nil {
			t.Fatal(err)
		}
	}
	writeJob(j)
	original := *j.FirstChineseGenre
	reserved := original
	reserved.Phase, reserved.ExpectedRevision, reserved.Preview = "reserved", 6, flow.ChineseTitlePreview{}
	j.Revision, j.FirstChineseGenre = 6, &reserved
	writeJob(j)
	reservedPage := f.request("GET", "/review/convert-genre?id=1", "", "")
	if reservedPage.Code != 200 || !strings.Contains(reservedPage.Body.String(), "Conversion in progress") || strings.Contains(reservedPage.Body.String(), `name="action" value="save"`) {
		t.Fatal("reserved phase", reservedPage.Code, reservedPage.Body.String())
	}
	accepted := original
	accepted.Phase, accepted.ExpectedRevision, accepted.AcceptedAt = "accepted", 8, at
	j.Revision, j.FirstChineseGenre = 8, &accepted
	writeJob(j)
	acceptedPage := f.request("GET", "/review/convert-genre?id=1", "", "")
	if acceptedPage.Code != 200 || !strings.Contains(acceptedPage.Body.String(), "Saved conversion, unapproved") || strings.Contains(acceptedPage.Body.String(), `name="action" value="save"`) {
		t.Fatal("accepted phase", acceptedPage.Code, acceptedPage.Body.String())
	}
	initial := accepted
	initial.Phase, initial.ExpectedRevision = "initial", 9
	j.Revision, j.FirstChineseGenre = 9, &initial
	j.InitialReview = &flow.InitialReview{Revision: 9, Source: j.Source, SourceHash: j.SourceHash, Order: f.store.Settings().Priority, At: at}
	writeJob(j)
	initialPage := f.request("GET", "/review/convert-genre?id=1", "", "")
	if initialPage.Code != 200 || !strings.Contains(initialPage.Body.String(), "Saved conversion, unapproved") || !strings.Contains(initialPage.Body.String(), `name="action" value="discard"`) || !strings.Contains(initialPage.Body.String(), "invalidates any saved initial review") || strings.Contains(initialPage.Body.String(), `name="action" value="save"`) {
		t.Fatal("initial conversion cannot be safely discarded", initialPage.Code, initialPage.Body.String())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(initialPage.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing csrf token")
	}
	initialDiscard := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"9"}, "action": {"discard"}}
	if w := f.request("POST", "/review/convert-genre", initialDiscard.Encode(), ""); w.Code != 400 {
		t.Fatal("discard without consent", w.Code)
	}
	initialDiscard.Set("accept", "yes")
	if w := f.request("POST", "/review/convert-genre", initialDiscard.Encode(), ""); w.Code != 303 {
		t.Fatal("discard initial conversion", w.Code, w.Body.String())
	}
	current, err := f.store.Get(1)
	if err != nil || current.FirstChineseGenre != nil || current.InitialReview != nil || current.Approved != nil {
		t.Fatal("discard did not clear only the unapproved conversion and initial review", err)
	}
	j.Revision, j.FirstChineseGenre, j.InitialReview = 7, &original, nil
	writeJob(j)
	page := f.request("GET", "/review/convert-genre?id=1", "", "")
	text := page.Body.String()
	for _, want := range []string{"Winning provider: iTunes", "搖滾 &lt;script&gt;", "摇滚 &lt;script&gt;", "Evidence &lt;script&gt;", "unapproved", "Source and converter evidence", `name="action" value="save"`, `name="action" value="discard"`} {
		if page.Code != 200 || !strings.Contains(text, want) {
			t.Fatalf("missing %q: %d %s", want, page.Code, text)
		}
	}
	if strings.Contains(text, "<script>") || regexp.MustCompile(`name="accept"[^>]*checked`).MatchString(text) {
		t.Fatal("unescaped input or preset consent")
	}
	form := func(action string) url.Values {
		t.Helper()
		for _, block := range regexp.MustCompile(`(?s)<form method="post".*?</form>`).FindAllString(text, -1) {
			if !strings.Contains(block, `name="action" value="`+action+`"`) {
				continue
			}
			v := url.Values{}
			for _, m := range regexp.MustCompile(`name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(block, -1) {
				v.Add(m[1], html.UnescapeString(m[2]))
			}
			v.Del("accept")
			return v
		}
		t.Fatal("missing form", action)
		return nil
	}
	save := form("save")
	save.Set("accept", "yes")
	if w := f.request("POST", "/review/convert-genre", save.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "stale or unavailable") {
		t.Fatal("invalid provider dependencies accepted", w.Code)
	}
	discard := form("discard")
	discard.Set("revision", "6")
	discard.Set("accept", "yes")
	if w := f.request("POST", "/review/convert-genre", discard.Encode(), ""); w.Code != 400 {
		t.Fatal("stale discard", w.Code)
	}
	discard.Set("revision", "7")
	if w := f.request("POST", "/review/convert-genre", discard.Encode(), ""); w.Code != 303 {
		t.Fatal("discard", w.Code, w.Body.String())
	}
	current, err = f.store.Get(1)
	if err != nil || current.FirstChineseGenre != nil || current.Approved != nil {
		t.Fatal("discard changed approval", err)
	}
	current.ChineseGenreHistory = []flow.FirstChineseGenreBridge{accepted}
	writeJob(current)
	historyPage := f.request("GET", "/history?id=1", "", "")
	if historyPage.Code != 200 || !strings.Contains(historyPage.Body.String(), "Earlier approved genre conversions") || !strings.Contains(historyPage.Body.String(), "Winning provider: iTunes") || !strings.Contains(historyPage.Body.String(), "搖滾 &lt;script&gt;") {
		t.Fatal("history evidence", historyPage.Code, historyPage.Body.String())
	}
}

func TestFirstChineseGenreWebReadFailures(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("GET", "/review/convert-genre?id=9999", "", ""); w.Code != 404 {
		t.Fatal("missing job", w.Code)
	}
	f.store.Close()
	if w := f.request("GET", "/review/convert-genre?id=1", "", ""); w.Code != 500 || strings.Contains(w.Body.String(), "database is closed") {
		t.Fatal("unreadable job", w.Code, w.Body.String())
	}
}

func TestFirstChineseGenreWebFailedPreviewCanRetry(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code, w.Body.String())
	}
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ws/2/recording/"+mbRecording {
			t.Fatalf("unexpected synthetic provider request %s", r.URL.Path)
		}
		body := fmt.Sprintf(`{"id":%q,"genres":[{"id":"12345678-1234-4234-8234-123456789abc","name":"中文"}]}`, mbRecording)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	defer func() { http.DefaultTransport = previous }()
	get := func() flow.Job {
		t.Helper()
		j, err := f.store.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	j := get()
	if err := f.store.ObserveRecordingGenres(t.Context(), 1, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal("observe", err)
	}
	j = get()
	if err := f.store.ReviewRecordingGenre(1, j.Revision, j.RecordingGenreToken(), 0, "Independent genre evidence", true); err != nil {
		t.Fatal("choice", err)
	}
	j = get()
	if err := f.store.ResolveRecordingGenres(1, j.Revision, strings.Join(f.store.Settings().Priority, "|"), true); err != nil {
		t.Fatal("resolution", err)
	}
	j = get()
	form := url.Values{"csrf": {f.form(t).Get("csrf")}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"preview"}, "evidence": {"Written evidence for Chinese text"}, "chinese": {"yes"}}
	w := f.request("POST", "/review/convert-genre", form.Encode(), "")
	j = get()
	if w.Code != 400 || j.FirstChineseGenre == nil || j.FirstChineseGenre.Phase != "reserved" || j.Approved != nil {
		t.Fatal("failed conversion did not retain the unapproved reservation", w.Code)
	}
	page := w.Body.String()
	if !strings.Contains(page, `name="action" value="preview"`) || !strings.Contains(page, `name="revision" value="`+strconv.Itoa(j.Revision)+`"`) || !strings.Contains(page, "may still be running") || regexp.MustCompile(`name="chinese"[^>]*checked`).MatchString(page) {
		t.Fatal("failed conversion did not offer a separately consented retry", page)
	}
	form.Set("revision", strconv.Itoa(j.Revision))
	if retry := f.request("POST", "/review/convert-genre", form.Encode(), ""); retry.Code != 400 {
		t.Fatal("unchanged conversion should still fail", retry.Code)
	}
	later := get()
	if later.FirstChineseGenre == nil || later.FirstChineseGenre.OriginalRevision != j.FirstChineseGenre.OriginalRevision || later.Revision <= j.Revision || later.Approved != nil {
		t.Fatal("retry did not preserve the exact unapproved provider decision")
	}
}

func TestFirstChineseGenreStaleInitialCanBeDiscarded(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code, w.Body.String())
	}
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ws/2/recording/"+mbRecording {
			t.Fatalf("unexpected synthetic provider request %s", r.URL.Path)
		}
		body := fmt.Sprintf(`{"id":%q,"genres":[{"id":"12345678-1234-4234-8234-123456789abc","name":"搖滾"}]}`, mbRecording)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	defer func() { http.DefaultTransport = previous }()
	get := func() flow.Job {
		t.Helper()
		j, err := f.store.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	j := get()
	if err := f.store.ObserveRecordingGenres(t.Context(), 1, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal("observe", err)
	}
	j = get()
	if err := f.store.ReviewRecordingGenre(1, j.Revision, j.RecordingGenreToken(), 0, "Independent genre evidence", true); err != nil {
		t.Fatal("choice", err)
	}
	j = get()
	if err := f.store.ResolveRecordingGenres(1, j.Revision, strings.Join(f.store.Settings().Priority, "|"), true); err != nil {
		t.Fatal("resolution", err)
	}
	j = get()
	if err := f.store.PreviewFirstChineseGenre(t.Context(), 1, j.Revision, "Independent Chinese text evidence", true); err != nil {
		t.Fatal("preview", err)
	}
	j = get()
	if err := f.store.SaveFirstChineseGenre(1, j.Revision, true); err != nil {
		t.Fatal("save", err)
	}
	page := f.request("GET", "/review?id=1", "", "")
	if page.Code != 200 {
		t.Fatal("review", page.Code)
	}
	initial := classicalApprovalForm(t, page.Body.String())
	initial.Set("note", "Separate synthetic identity evidence")
	initial.Set("profile", "1")
	initial.Set("designation:COMMENT", "uncertain")
	initial.Set("complete", "yes")
	initial.Set("initial_accept", "yes")
	if w := f.request("POST", "/review/initial", initial.Encode(), ""); w.Code != 200 {
		t.Fatal("initial review", w.Code, w.Body.String())
	}
	j = get()
	if j.InitialReview == nil || j.FirstChineseGenre == nil || j.FirstChineseGenre.Phase != "initial" || j.Approved != nil {
		t.Fatal("initial review was not retained unapproved")
	}
	choice, resolution := j.DraftRecordingGenre, j.DraftGenreResolution
	order := append([]string(nil), f.store.Settings().Priority...)
	changed := append([]string(nil), order...)
	changed[0], changed[1] = changed[1], changed[0]
	if err := f.store.SetPriority(changed); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.PreviewInitial(map[int64]int{j.ID: j.Revision}); err == nil {
		t.Fatal("restored priority revived stale conversion")
	}
	page = f.request("GET", "/review/convert-genre?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), `name="action" value="discard"`) || !strings.Contains(page.Body.String(), "invalidates any saved initial review") {
		t.Fatal("missing stale-initial discard", page.Code, page.Body.String())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing csrf")
	}
	discard := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"discard"}, "accept": {"yes"}}
	if w := f.request("POST", "/review/convert-genre", discard.Encode(), ""); w.Code != 303 {
		t.Fatal("discard", w.Code, w.Body.String())
	}
	after := get()
	if after.FirstChineseGenre != nil || after.InitialReview != nil || after.Approved != nil || !reflect.DeepEqual(after.DraftRecordingGenre, choice) || !reflect.DeepEqual(after.DraftGenreResolution, resolution) {
		t.Fatal("discard lost provider decisions or granted approval")
	}
}

func TestFirstChineseGenreWebRealProviderPreviewAndSave(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if w := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code, w.Body.String())
	}
	previous := http.DefaultTransport
	http.DefaultTransport = coverArtWebTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ws/2/recording/"+mbRecording {
			t.Fatalf("unexpected synthetic provider request %s", r.URL.Path)
		}
		body := fmt.Sprintf(`{"id":%q,"genres":[{"id":"12345678-1234-4234-8234-123456789abc","name":"搖滾"}]}`, mbRecording)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	defer func() { http.DefaultTransport = previous }()
	get := func() flow.Job {
		t.Helper()
		j, err := f.store.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	j := get()
	if err := f.store.ObserveRecordingGenres(t.Context(), 1, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal("observe", err)
	}
	j = get()
	if err := f.store.ReviewRecordingGenre(1, j.Revision, j.RecordingGenreToken(), 0, "Independent genre evidence", true); err != nil {
		t.Fatal("choice", err)
	}
	j = get()
	if err := f.store.ResolveRecordingGenres(1, j.Revision, strings.Join(f.store.Settings().Priority, "|"), true); err != nil {
		t.Fatal("resolution", err)
	}
	page := f.request("GET", "/review/convert-genre?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Last reviewed provider winner: MusicBrainz. Exact original genre: <strong>搖滾</strong>") {
		t.Fatal("candidate", page.Code, page.Body.String())
	}
	extract := func(body, action string) url.Values {
		t.Helper()
		for _, block := range regexp.MustCompile(`(?s)<form method="post".*?</form>`).FindAllString(body, -1) {
			if !strings.Contains(block, `name="action" value="`+action+`"`) {
				continue
			}
			v := url.Values{}
			for _, m := range regexp.MustCompile(`name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(block, -1) {
				v.Add(m[1], html.UnescapeString(m[2]))
			}
			v.Del("chinese")
			v.Del("accept")
			return v
		}
		t.Fatal("missing form", action)
		return nil
	}
	preview := extract(page.Body.String(), "preview")
	preview.Set("evidence", "Independent Chinese text evidence")
	preview.Set("chinese", "yes")
	if w := f.request("POST", "/review/convert-genre", preview.Encode(), ""); w.Code != 303 {
		t.Fatal("preview", w.Code, w.Body.String())
	}
	j = get()
	if j.FirstChineseGenre == nil || j.FirstChineseGenre.Phase != "preview" || j.FirstChineseGenre.Winner != "MusicBrainz" || j.FirstChineseGenre.Preview.Converted != "摇滚" || j.Approved != nil {
		t.Fatal("preview granted approval or lost provider")
	}
	page = f.request("GET", "/review/convert-genre?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Winning provider: MusicBrainz") {
		t.Fatal("winning provider", page.Code)
	}
	save := extract(page.Body.String(), "save")
	save.Set("accept", "yes")
	if w := f.request("POST", "/review/convert-genre", save.Encode(), ""); w.Code != 303 {
		t.Fatal("save", w.Code, w.Body.String())
	}
	j = get()
	if j.FirstChineseGenre == nil || j.FirstChineseGenre.Phase != "accepted" || j.FirstChineseGenre.AcceptedAt.IsZero() || j.Approved != nil {
		t.Fatal("save granted approval or lost consent")
	}
	page = f.request("GET", "/review?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Winning provider: MusicBrainz") || !strings.Contains(page.Body.String(), "Saved genre conversion, unapproved") {
		t.Fatal("review evidence", page.Code, page.Body.String())
	}
	approval := classicalApprovalForm(t, page.Body.String())
	approval.Set("note", "Separate identity evidence for this synthetic track")
	approval.Set("profile", "1")
	approval.Set("designation:COMMENT", "uncertain")
	for _, missing := range []string{"complete", "accept"} {
		trial, _ := url.ParseQuery(approval.Encode())
		trial.Set("complete", "yes")
		trial.Set("accept", "yes")
		trial.Del(missing)
		if w := f.request("POST", "/approve", trial.Encode(), ""); w.Code != 400 || get().Approved != nil {
			t.Fatal("missing processing consent granted approval", missing, w.Code)
		}
	}
	approval.Set("complete", "yes")
	approval.Set("accept", "yes")
	if w := f.request("POST", "/approve", approval.Encode(), ""); w.Code != 303 {
		t.Fatal("separately approved conversion", w.Code, w.Body.String())
	}
	j = get()
	if j.Approved == nil || len(j.Approved.Tags["GENRE"]) != 1 || j.Approved.Tags["GENRE"][0] != "摇滚" || len(j.ChineseGenreHistory) != 1 || j.ChineseGenreHistory[0].Original != "搖滾" {
		t.Fatal("approval did not preserve the reviewed original and converted genre")
	}
}
