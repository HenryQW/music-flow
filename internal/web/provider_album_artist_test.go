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

func TestProviderAlbumArtistWebReview(t *testing.T) {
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
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	order := f.store.Settings().Priority
	for i := range order {
		if order[i] == "MusicBrainz" {
			order[0], order[i] = order[i], order[0]
			break
		}
	}
	if err = f.store.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	members, err := f.store.ProviderAlbum(1)
	if err != nil || members.RequestBlocked != nil {
		t.Fatal(err, members.RequestBlocked)
	}
	var native map[string]json.RawMessage
	if err = json.Unmarshal([]byte(j.AcceptedRecordingIdentity.Inspection.Preview.NativeText()), &native); err != nil {
		t.Fatal(err)
	}
	native["title"], _ = json.Marshal("Synthetic release title")
	native["artist-credit"] = json.RawMessage(`[{"name":"First <script>","joinphrase":" & ","artist":{"id":"11111111-1111-1111-1111-111111111111"}},{"name":"Second","joinphrase":"","artist":{"id":"22222222-2222-2222-2222-222222222222"}}]`)
	wire, err := json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	attempt := flow.ProviderAlbumAttempt{Version: 1, Status: "observed", Release: mbRelease, Title: "Synthetic release title", Response: wire, Members: members.Members, Order: order, Epoch: f.store.Settings().PriorityEpoch, ConsentedAt: at, ObservedAt: at}
	raw, err = json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO release_album_observations(release,body) VALUES(1,?)", string(raw)); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/release/album-artist-refresh?release=1", "", "")
	body := page.Body.String()
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if page.Code != 200 || len(csrf) != 2 || !strings.Contains(body, "First &lt;script&gt;") || !strings.Contains(body, " &amp; ") {
		t.Fatal("credit page", page.Code, body)
	}
	if !strings.Contains(body, `for="nonmixed-note">Written evidence that this is not a mixed-language release`) || !strings.Contains(body, `for="nonmixed-consent">I confirm this is not a mixed-language release`) {
		t.Fatal("consent does not identify mixed-language eligibility")
	}
	form := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "attempt": {"1"}, "credit_note": {"Original sleeve"}, "nonmixed_note": {"Not mixed"}, "nonclassical_note": {"Not classical"}, "credit_consent": {"yes"}, "nonmixed_consent": {"yes"}}
	if w := f.request("POST", "/release/album-artist-refresh/preview", form.Encode(), ""); w.Code != 400 {
		t.Fatal("missing consent", w.Code, w.Body.String())
	}
	form.Set("nonclassical_consent", "yes")
	if w := f.request("POST", "/release/album-artist-refresh/preview", form.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	page = f.request("GET", "/release/album-artist-refresh?release=1", "", "")
	body = page.Body.String()
	preview := regexp.MustCompile(`name="preview" value="([0-9]+)"`).FindStringSubmatch(body)
	if page.Code != 200 || len(preview) != 2 || !strings.Contains(body, "Original sleeve") {
		t.Fatal("preview", page.Code, body)
	}
	apply := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "preview": {preview[1]}}
	if w := f.request("POST", "/release/album-artist-refresh/apply", apply.Encode(), ""); w.Code != 400 {
		t.Fatal("missing application consent", w.Code)
	}
	apply.Set("consent", "yes")
	if w := f.request("POST", "/release/album-artist-refresh/apply", apply.Encode(), ""); w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	j, err = f.store.Get(1)
	if err != nil || j.State != "skipped" || len(j.Approved.Tags["ALBUMARTIST"]) != 2 || j.Approved.Tags["ALBUMARTIST"][0] != "First <script>" {
		t.Fatal("application", err)
	}
}
