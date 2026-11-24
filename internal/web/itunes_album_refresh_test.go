package web

import (
	"bytes"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

// The saved observation here exercises presentation only. The flow tests
// establish accepted evidence and application through the actual user actions.
func TestITunesAlbumRefreshWebConsentAndEscaping(t *testing.T) {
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
	if err := f.store.SetPriority(f.store.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	page, err := f.store.ITunesAlbumRefresh(1)
	if err != nil || page.RequestBlocked != nil {
		t.Fatal(err, page.RequestBlocked)
	}
	wire := []byte(`{"resultCount":3,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Fresh <script> title","artistName":"Album artist","trackCount":2},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"First","artistName":"Artist","collectionName":"Fresh <script> title","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":2,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"Second","artistName":"Artist","collectionName":"Fresh <script> title","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":2,"trackTimeMillis":1000}]}`)
	at := time.Now().UTC()
	attempt := flow.ITunesAlbumRefreshAttempt{Version: 1, Status: "observed", Release: mbRelease, Title: "Fresh <script> title", Store: "HK", CollectionID: 20, Response: wire, Members: page.Members, Order: f.store.Settings().Priority, Epoch: f.store.Settings().PriorityEpoch, ConsentedAt: at, ObservedAt: at}
	raw, err = json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO release_itunes_album_observations(release,body) VALUES(1,?)", string(raw)); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/release/itunes-album-refresh?release=1", "", "")
	body := w.Body.String()
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if w.Code != 200 || len(csrf) != 2 || !strings.Contains(body, "Fresh &lt;script&gt; title") || strings.Contains(body, "Fresh <script> title") {
		t.Fatal("observation was not rendered safely", w.Code, body)
	}
	for _, id := range []string{"album-request-consent", "album-title-consent", "album-nonmixed-consent"} {
		if !strings.Contains(body, `id="`+id+`"`) {
			t.Fatal("missing separate consent", id)
		}
	}
	form := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "attempt": {"1"}, "title_note": {"Original sleeve"}, "nonmixed_note": {"Not mixed language"}, "title_consent": {"yes"}}
	if w := f.request("POST", "/release/itunes-album-refresh/preview", form.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "separate consents") {
		t.Fatal("missing non-mixed consent accepted", w.Code, w.Body.String())
	}
	form["nonmixed_consent"] = []string{"yes", "yes"}
	if w := f.request("POST", "/release/itunes-album-refresh/preview", form.Encode(), ""); w.Code != 400 {
		t.Fatal("duplicate consent accepted", w.Code)
	}
	tmpl, err := template.New("review").ParseFS(assets, "templates/itunes_album_refresh.html")
	if err != nil {
		t.Fatal(err)
	}
	var rendered bytes.Buffer
	review := Page{CSRF: csrf[1], ITunesAlbumRefresh: flow.ITunesAlbumRefreshPage{Release: 1, Preview: &flow.ITunesAlbumRefreshPreview{Number: 1, Attempt: attempt}}}
	if err := tmpl.ExecuteTemplate(&rendered, "itunes-album-refresh", review); err != nil {
		t.Fatal(err)
	}
	checkbox := regexp.MustCompile(`<input[^>]*id="album-apply-consent"[^>]*>`).FindString(rendered.String())
	if !strings.Contains(checkbox, `type="checkbox"`) || !strings.Contains(checkbox, " required") || strings.Contains(checkbox, " checked") {
		t.Fatal("application consent is not a separate unchecked requirement", checkbox)
	}
	apply := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "preview": {"1"}}
	if w := f.request("POST", "/release/itunes-album-refresh/apply", apply.Encode(), ""); w.Code != 400 || !strings.Contains(w.Body.String(), "application consent") {
		t.Fatal("missing application consent accepted", w.Code, w.Body.String())
	}
	if _, err := f.db.Exec(`UPDATE settings SET body=json_set(body,'$.FutureConfig','keep') WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	unavailable := f.request("GET", "/release/itunes-album-refresh?release=1", "", "")
	if unavailable.Code != 200 || !strings.Contains(unavailable.Body.String(), "Current source order: unavailable") {
		t.Fatal("unsupported saved priority displayed as current", unavailable.Code, unavailable.Body.String())
	}
	f.cookies = nil
	if w := f.request("GET", "/release/itunes-album-refresh?release=1", "", ""); w.Code != 303 {
		t.Fatal("anonymous page exposed", w.Code)
	}
	if w := f.request("POST", "/release/itunes-album-refresh/apply", apply.Encode(), ""); w.Code != 401 {
		t.Fatal("anonymous application accepted", w.Code)
	}
}
