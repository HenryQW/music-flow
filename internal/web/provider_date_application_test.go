package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestProviderDateApplicationProtectedConsentAndHistory(t *testing.T) {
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
	native := j.AcceptedRecordingIdentity.Inspection.Preview.NativeText()
	wire := strings.Replace(native, "{", `{"date":"2024-02",`, 1)
	evidence := flow.ProviderDateEvidence{Generation: 1, Release: mbRelease, Date: "2024-02", Precision: "month", Response: wire, Members: members.Members, ConsentedAt: at, ObservedAt: at}
	attempt := flow.ProviderDateAttempt{Version: 1, Generation: 1, Status: "observed", Members: members.Members, ConsentedAt: at, Observation: &evidence}
	raw, err = json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO release_date_observations(release,body) VALUES(1,?)", string(raw)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/release/date-observation?release=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Preview this observed DATE") {
		t.Fatal(page.Code, page.Body.String())
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing csrf")
	}
	preview := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "generation": {"1"}}
	if w := f.request("POST", "/release/date-application/preview", preview.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/release/date-application?release=1", "", "")
	body := page.Body.String()
	consentAt := strings.Index(body, `id="provider-date-apply-consent"`)
	queueAt := strings.Index(body, "Changed published members are queued for processing.")
	retainedAt := strings.Index(body, "Their existing output stays until a validated replacement is ready.")
	if queueAt < 0 || retainedAt < 0 || consentAt < 0 || queueAt > consentAt || retainedAt > consentAt || strings.Contains(body, "does not approve identity, import or processing") {
		t.Fatal("preview did not explain the processing effect before consent", body)
	}
	checkbox := regexp.MustCompile(`<input[^>]*id="provider-date-apply-consent"[^>]*>`).FindString(body)
	if page.Code != 200 || !strings.Contains(body, "2024-02") || !strings.Contains(body, "month") || !strings.Contains(body, "&lt;script&gt;") || strings.Contains(body, "<script>bad") || !strings.Contains(checkbox, `type="checkbox"`) || !strings.Contains(checkbox, " required") || strings.Contains(checkbox, " checked") || !strings.Contains(body, `for="provider-date-apply-consent"`) {
		t.Fatal("unsafe preview", page.Code, body)
	}
	number := regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(body)
	if len(number) != 2 {
		t.Fatal("missing preview number")
	}
	form := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "preview": {number[1]}}
	if w := f.request("POST", "/release/date-application/apply", form.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "consent is required") {
		t.Fatal("missing consent accepted", w.Code, w.Body.String())
	}
	form.Set("consent", "yes")
	form.Set("csrf", "forged")
	if w := f.request("POST", "/release/date-application/apply", form.Encode(), ""); w.Code != 403 {
		t.Fatal("forged csrf accepted", w.Code)
	}
	form.Set("csrf", csrf[1])
	form["consent"] = []string{"yes", "yes"}
	if w := f.request("POST", "/release/date-application/apply", form.Encode(), ""); w.Code != 400 {
		t.Fatal("duplicate consent accepted", w.Code)
	}
	form.Set("consent", "yes")
	if w := f.request("POST", "/release/date-application/apply", form.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, err := f.store.Get(1)
	if err != nil || saved.State != "skipped" || saved.Approved.Value("DATE") != "2024-02" || saved.FieldSources["DATE"] != "MusicBrainz" {
		t.Fatal("unexpected saved result", saved.State, err)
	}
	page = f.request("GET", "/release/date-application?release=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "application consent") || !strings.Contains(page.Body.String(), "&lt;script&gt;") {
		t.Fatal("missing saved evidence", page.Code, page.Body.String())
	}
	if f.provider.calls != 0 {
		t.Fatal("application contacted provider")
	}
	f.cookies = nil
	if w := f.request("GET", "/release/date-application?release=1", "", ""); w.Code != 303 {
		t.Fatal("anonymous application page exposed", w.Code)
	}
	if w := f.request("POST", "/release/date-application/apply", form.Encode(), ""); w.Code != 401 {
		t.Fatal("anonymous apply accepted", w.Code)
	}
}
