package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestProviderDateObservationProtectedAndEscaped(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Release = &flow.Membership{ID: 1, Note: "Exact synthetic release", At: time.Now().UTC()}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	releases := f.request("GET", "/releases", "", "")
	if releases.Code != 200 || !strings.Contains(releases.Body.String(), `href="/release/date-observation?release=1"`) {
		t.Fatal("associated release has no observation link")
	}
	page := f.request("GET", "/release/date-observation?release=1", "", "")
	checkbox := regexp.MustCompile(`<input[^>]*id="date-request-consent"[^>]*>`).FindString(page.Body.String())
	if page.Code != 200 || !strings.Contains(page.Body.String(), "does not apply metadata") || !strings.Contains(checkbox, `type="checkbox"`) || !strings.Contains(checkbox, " required") || strings.Contains(checkbox, " checked") || !strings.Contains(page.Body.String(), `for="date-request-consent"`) {
		t.Fatalf("unsafe observation page: %d %s", page.Code, page.Body.String())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	snapshot := regexp.MustCompile(`name="snapshot" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 || len(snapshot) != 2 {
		t.Fatal("missing form tokens")
	}
	v := url.Values{"csrf": {csrf[1]}, "snapshot": {snapshot[1]}, "release": {"1"}}
	if w := f.request("POST", "/release/date-observation", v.Encode(), ""); w.Code != 400 || f.provider.calls != 0 || !strings.Contains(w.Body.String(), "consent is required") {
		t.Fatalf("missing consent dispatched or not shown: %d", w.Code)
	}
	v.Set("consent", "yes")
	v.Set("csrf", "wrong")
	if w := f.request("POST", "/release/date-observation", v.Encode(), ""); w.Code != 403 || f.provider.calls != 0 {
		t.Fatal("invalid form token accepted", w.Code)
	}
	cookies := f.cookies
	f.cookies = nil
	if w := f.request("GET", "/release/date-observation?release=1", "", ""); w.Code != http.StatusSeeOther {
		t.Fatal("anonymous page exposed", w.Code)
	}
	f.cookies = cookies
	members, err := f.store.ProviderDate(1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	wire := fmt.Sprintf(`{"id":"%s","title":"Release <script>","date":"2024","media":[{"position":1,"track-count":1,"track-offset":0,"tracks":[{"id":"00000001-0000-4000-8000-000000000000","position":1,"title":"Track <script>","length":1000,"recording":{"id":"%s","title":"Recording"}}]}]}`, mbRelease, mbRecording)
	a := flow.ProviderDateAttempt{Version: 1, Generation: 2, Status: "failed", Failure: "MusicBrainz date is missing", Members: members.Members, ConsentedAt: at,
		Observation: &flow.ProviderDateEvidence{Generation: 1, Release: mbRelease, Date: "2024", Precision: "year", Response: wire, Members: members.Members, ConsentedAt: at, ObservedAt: at}}
	raw, err = json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO release_date_observations(release,body) VALUES(1,?)", string(raw)); err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/release/date-observation?release=1", "", "")
	body := page.Body.String()
	if page.Code != 200 || !strings.Contains(body, "Generation 2") || !strings.Contains(body, "failed") || !strings.Contains(body, "MusicBrainz date is missing") || !strings.Contains(body, "Generation 1") || !strings.Contains(body, "&lt;script&gt;") || strings.Contains(body, "Release <script>") {
		t.Fatalf("failure, prior evidence or escaping: %d %s", page.Code, body)
	}
	j.Message = strings.Repeat("x", flow.MaxInitialRecordBytes)
	raw, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/release/date-observation?release=1", "", "")
	body = page.Body.String()
	if page.Code != 200 || !strings.Contains(body, "Current membership is unknown") || !strings.Contains(body, "Generation 1") || strings.Contains(body, `name="consent"`) || strings.Contains(body, "No current members") {
		t.Fatalf("unknown membership page: %d %s", page.Code, body)
	}
	v.Set("csrf", csrf[1])
	v.Set("snapshot", members.Token)
	if w := f.request("POST", "/release/date-observation", v.Encode(), ""); w.Code != 400 || f.provider.calls != 0 || !strings.Contains(w.Body.String(), "Current membership is unknown") {
		t.Fatalf("unknown membership dispatched or hidden: %d %s", w.Code, w.Body.String())
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", "{", j.ID); err != nil {
		t.Fatal(err)
	}
	releases = f.request("GET", "/releases", "", "")
	if releases.Code != 200 || !strings.Contains(releases.Body.String(), `href="/release/date-observation?release=1"`) || !strings.Contains(releases.Body.String(), "Current releases could not be read") || strings.Contains(releases.Body.String(), `id="release-compare"`) {
		t.Fatalf("saved observation link unavailable for damaged jobs: %d %s", releases.Code, releases.Body.String())
	}
}

func TestProviderDateCanceledPostSkipsPageScan(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Release = &flow.Membership{ID: 1, Note: "Exact synthetic release", At: time.Now().UTC()}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/release/date-observation?release=1", "", "")
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	snapshot := regexp.MustCompile(`name="snapshot" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 || len(snapshot) != 2 {
		t.Fatal("missing tokens")
	}
	v := url.Values{"csrf": {csrf[1]}, "snapshot": {snapshot[1]}, "release": {"1"}, "consent": {"yes"}}
	for _, deadline := range []bool{false, true} {
		var ctx context.Context
		var cancel context.CancelFunc
		if deadline {
			ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		} else {
			ctx, cancel = context.WithCancel(context.Background())
			cancel()
		}
		r := httptest.NewRequest("POST", "/release/date-observation", strings.NewReader(v.Encode())).WithContext(ctx)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range f.cookies {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		cancel()
		if w.Code != http.StatusRequestTimeout || strings.Contains(w.Body.String(), "Current members") || f.provider.calls != 0 {
			t.Fatalf("canceled request scanned page: %d %s", w.Code, w.Body.String())
		}
	}
}

func TestProviderDateObservationRemainsVisibleAfterLastMemberLeaves(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Release = &flow.Membership{ID: 1, Note: "Exact synthetic release", At: time.Now().UTC()}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	members, err := f.store.ProviderDate(1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	wire := fmt.Sprintf(`{"id":"%s","title":"Release","date":"2024","media":[{"position":1,"track-count":1,"track-offset":0,"tracks":[{"id":"00000001-0000-4000-8000-000000000000","position":1,"title":"Track","length":1000,"recording":{"id":"%s","title":"Recording"}}]}]}`, mbRelease, mbRecording)
	oldWire := strings.Replace(strings.Replace(wire, `"date":"2024"`, `"date":"2023"`, 1), `"title":"Release"`, `"title":"Release <script>"`, 1)
	a := flow.ProviderDateAttempt{Version: 1, Generation: 2, Status: "observed", Members: members.Members, ConsentedAt: at,
		Observation: &flow.ProviderDateEvidence{Generation: 2, Release: mbRelease, Date: "2024", Precision: "year", Response: wire, Members: members.Members, ConsentedAt: at, ObservedAt: at},
		History:     []flow.ProviderDateEvidence{{Generation: 1, Release: mbRelease, Date: "2023", Precision: "year", Response: oldWire, Members: members.Members, ConsentedAt: at, ObservedAt: at}}}
	raw, err = json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO release_date_observations(release,body) VALUES(1,?)", string(raw)); err != nil {
		t.Fatal(err)
	}
	if err = f.store.Leave(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	releases := f.request("GET", "/releases", "", "")
	if releases.Code != 200 || !strings.Contains(releases.Body.String(), `href="/release/date-observation?release=1"`) {
		t.Fatalf("no link to historical observation: %d", releases.Code)
	}
	page := f.request("GET", "/release/date-observation?release=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "2024") || !strings.Contains(page.Body.String(), "2023") || !strings.Contains(page.Body.String(), "Earlier observations") || !strings.Contains(page.Body.String(), "&lt;script&gt;") || !strings.Contains(page.Body.String(), members.Members[0].SourceHash) || strings.Contains(page.Body.String(), `name="consent"`) {
		t.Fatalf("historical observation not read-only: %d %s", page.Code, page.Body.String())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing form token")
	}
	form := url.Values{"csrf": {csrf[1]}, "snapshot": {"forged"}, "release": {"1"}, "consent": {"yes"}}
	if w := f.request("POST", "/release/date-observation", form.Encode(), ""); w.Code != http.StatusBadRequest {
		t.Fatalf("empty release accepted a request: %d", w.Code)
	}
	if f.provider.calls != 0 {
		t.Fatal("empty release dispatched provider request")
	}
}

type providerDateCancelTransport func(*http.Request) (*http.Response, error)

func (f providerDateCancelTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProviderDateCanceledPostReportsOutcomeSaveFailure(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.RecordingSearch.Selected.Revision = f.job.Revision
	saveArrivalWebJob(t, f, f.job, false)
	seedNativeIdentityInspection(t, f)
	identity := f.request("POST", "/review/recordings/identity", f.form(t).Encode(), "")
	if identity.Code != http.StatusOK {
		t.Fatal(identity.Code, identity.Body.String())
	}
	approve := classicalApprovalForm(t, identity.Body.String())
	approve.Set("complete", "yes")
	approve.Set("accept", "yes")
	if w := f.request("POST", "/approve", approve.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code, w.Body.String())
	}
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	j.State = "skipped"
	j.Release = &flow.Membership{ID: 1, Note: "Synthetic edition association", At: time.Now().UTC()}
	jobRaw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(jobRaw), j.ID); err != nil {
		t.Fatal(err)
	}
	members, err := f.store.ProviderDate(1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	wire := fmt.Sprintf(`{"id":"%s","title":"Saved release","date":"2024","media":[{"position":1,"track-count":1,"track-offset":0,"tracks":[{"id":"00000001-0000-4000-8000-000000000000","position":1,"title":"Track","length":1000,"recording":{"id":"%s","title":"Recording"}}]}]}`, mbRelease, mbRecording)
	prior := flow.ProviderDateAttempt{Version: 1, Generation: 1, Status: "observed", Members: members.Members, ConsentedAt: at,
		Observation: &flow.ProviderDateEvidence{Generation: 1, Release: mbRelease, Date: "2024", Precision: "year", Response: wire, Members: members.Members, ConsentedAt: at, ObservedAt: at}}
	priorRaw, err := json.Marshal(prior)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO release_date_observations(release,body) VALUES(1,?)", string(priorRaw)); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`CREATE TRIGGER synthetic_date_result_failure BEFORE UPDATE ON release_date_observations WHEN NEW.body LIKE '%"Status":"failed"%' BEGIN SELECT RAISE(ABORT, 'synthetic outcome save failure'); END`); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/release/date-observation?release=1", "", "")
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	snapshot := regexp.MustCompile(`name="snapshot" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 || len(snapshot) != 2 {
		t.Fatal("missing request tokens")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	http.DefaultTransport = providerDateCancelTransport(func(*http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, context.Canceled
	})
	v := url.Values{"csrf": {csrf[1]}, "snapshot": {snapshot[1]}, "release": {"1"}, "consent": {"yes"}}
	r := httptest.NewRequest("POST", "/release/date-observation", strings.NewReader(v.Encode())).WithContext(ctx)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range f.cookies {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if calls != 1 {
		t.Fatalf("expected synthetic request before cancellation, got %d: %d %s", calls, w.Code, w.Body.String())
	}
	var saved string
	if err = f.db.QueryRow("SELECT body FROM release_date_observations WHERE release=1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	var pending flow.ProviderDateAttempt
	if err = json.Unmarshal([]byte(saved), &pending); err != nil {
		t.Fatal(err)
	}
	if pending.Status != "pending" || pending.Observation == nil || pending.Observation.Response != wire {
		t.Fatal("pending record or prior response changed")
	}
	var afterJob string
	if err = f.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&afterJob); err != nil || afterJob != string(jobRaw) {
		t.Fatal("job evidence changed", err)
	}
	if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "pending record remains") || !strings.Contains(w.Body.String(), "could not be saved") || strings.Contains(w.Body.String(), "Current members") {
		t.Fatalf("save failure hidden after cancellation: %d %s", w.Code, w.Body.String())
	}
}
