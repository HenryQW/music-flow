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

func TestProviderAlbumWebConsentAndHistory(t *testing.T) {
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
	j.Release = &flow.Membership{ID: 1, Note: "Synthetic exact edition", At: time.Now().UTC()}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	order := f.store.Settings().Priority
	for i := range order {
		if order[i] == "MusicBrainz" {
			order[0], order[i] = order[i], order[0]
			break
		}
	}
	if err := f.store.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	members, err := f.store.ProviderAlbum(1)
	if err != nil || members.RequestBlocked != nil {
		t.Fatal(err, members.RequestBlocked)
	}
	var native map[string]json.RawMessage
	if err := json.Unmarshal([]byte(j.AcceptedRecordingIdentity.Inspection.Preview.NativeText()), &native); err != nil {
		t.Fatal(err)
	}
	native["title"], _ = json.Marshal("Fresh <script> title")
	wire, err := json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	attempt := flow.ProviderAlbumAttempt{Version: 1, Status: "observed", Release: mbRelease, Title: "Fresh <script> title", Response: wire, Members: members.Members, Order: order, Epoch: f.store.Settings().PriorityEpoch, ConsentedAt: at, ObservedAt: at}
	raw, err = json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	result, err := f.db.Exec("INSERT INTO release_album_observations(release,body) VALUES(1,?)", string(raw))
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil || id != 1 {
		t.Fatal(err, id)
	}
	page := f.request("GET", "/release/album-refresh?release=1", "", "")
	body := page.Body.String()
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if page.Code != 200 || len(csrf) != 2 || !strings.Contains(body, "Fresh &lt;script&gt; title") || strings.Contains(body, "Fresh <script> title") || !strings.Contains(body, "id=\"album-title-consent\"") || !strings.Contains(body, "id=\"album-nonmixed-consent\"") {
		t.Fatal("unsafe or incomplete observation page", page.Code, body)
	}
	if !strings.Contains(body, `for="album-nonmixed-note">Written evidence that this is not a mixed-language release`) || !strings.Contains(body, `for="album-nonmixed-consent">I confirm this is not a mixed-language release`) {
		t.Fatal("review does not identify the mixed-language restriction")
	}
	form := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "attempt": {"1"}, "title_note": {"Original sleeve"}, "nonmixed_note": {"Release is not mixed"}, "title_consent": {"yes"}}
	if w := f.request("POST", "/release/album-refresh/preview", form.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "separate consents") {
		t.Fatal("missing non-mixed consent accepted", w.Code, w.Body.String())
	}
	form.Set("nonmixed_consent", "yes")
	if w := f.request("POST", "/release/album-refresh/preview", form.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/release/album-refresh?release=1", "", "")
	body = page.Body.String()
	consentAt := strings.Index(body, `id="album-apply-consent"`)
	queueAt := strings.Index(body, "Applying a preview queues changed published members.")
	checkbox := regexp.MustCompile(`<input[^>]*id="album-apply-consent"[^>]*>`).FindString(body)
	preview := regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(body)
	if page.Code != 200 || consentAt < 0 || queueAt < 0 || queueAt > consentAt || len(preview) != 2 || !strings.Contains(checkbox, `type="checkbox"`) || !strings.Contains(checkbox, " required") || strings.Contains(checkbox, " checked") || !strings.Contains(body, `for="album-apply-consent"`) {
		t.Fatal("unsafe application preview", page.Code, body)
	}
	apply := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "preview": {preview[1]}}
	if w := f.request("POST", "/release/album-refresh/apply", apply.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "consent is required") {
		t.Fatal("missing apply consent accepted", w.Code, w.Body.String())
	}
	apply.Set("consent", "yes")
	apply.Set("csrf", "forged")
	if w := f.request("POST", "/release/album-refresh/apply", apply.Encode(), ""); w.Code != 403 {
		t.Fatal("forged csrf accepted", w.Code)
	}
	apply.Set("csrf", csrf[1])
	apply["consent"] = []string{"yes", "yes"}
	if w := f.request("POST", "/release/album-refresh/apply", apply.Encode(), ""); w.Code != 400 {
		t.Fatal("duplicate consent accepted", w.Code)
	}
	apply.Set("consent", "yes")
	if w := f.request("POST", "/release/album-refresh/apply", apply.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, err := f.store.Get(1)
	if err != nil || saved.State != "skipped" || saved.Approved.Value("ALBUM") != "Fresh <script> title" || saved.FieldSources["ALBUM"] != "MusicBrainz" {
		t.Fatal("unexpected application", saved.State, err)
	}
	page = f.request("GET", "/release/album-refresh?release=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Original sleeve") || !strings.Contains(page.Body.String(), "Release is not mixed") || !strings.Contains(page.Body.String(), "&lt;script&gt;") || f.provider.calls != 0 {
		t.Fatal("saved evidence or offline guarantee", page.Code, page.Body.String(), f.provider.calls)
	}
	f.cookies = nil
	if w := f.request("GET", "/release/album-refresh?release=1", "", ""); w.Code != 303 {
		t.Fatal("anonymous page exposed", w.Code)
	}
	if w := f.request("POST", "/release/album-refresh/apply", apply.Encode(), ""); w.Code != 401 {
		t.Fatal("anonymous application accepted", w.Code)
	}
}
