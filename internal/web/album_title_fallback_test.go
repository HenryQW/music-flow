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

// The saved request exercises presentation and authentication only. The flow
// tests establish the MusicBrainz basis and application through user actions.
func TestAlbumTitleFallbackWebEscapingAndAuthentication(t *testing.T) {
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
	order := []string{"MusicBrainz", "iTunes", "QQ Music", "NetEase", "Cover Art Archive", "LRCLIB"}
	if err := f.store.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	page, err := f.store.AlbumTitleFallback(1)
	if err != nil || page.RequestBlocked == nil || !strings.Contains(page.RequestBlocked.Error(), "MusicBrainz") {
		t.Fatal("request without a MusicBrainz basis was not blocked", err, page.RequestBlocked)
	}
	wire := []byte(`{"resultCount":3,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Fresh <script> title","artistName":"Album artist","trackCount":2},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"First","artistName":"Artist","collectionName":"Fresh <script> title","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":2,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"Second","artistName":"Artist","collectionName":"Fresh <script> title","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":2,"trackTimeMillis":1000}]}`)
	at := time.Now().UTC()
	attempt := flow.AlbumTitleFallbackAttempt{Version: 1, Basis: 1, BasisHash: strings.Repeat("0", 64), ITunes: flow.ITunesAlbumRefreshAttempt{Version: 1, Status: "observed", Release: mbRelease, Title: "Fresh <script> title", Store: "HK", CollectionID: 20, Response: wire, Members: page.Members, Order: order, Epoch: f.store.Settings().PriorityEpoch, ConsentedAt: at, ObservedAt: at}}
	raw, err = json.Marshal(attempt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO release_album_fallback_observations(release,body) VALUES(1,?)", string(raw)); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/release/album-title-fallback?release=1", "", "")
	body := w.Body.String()
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if w.Code != 200 || len(csrf) != 2 || !strings.Contains(body, "Fresh &lt;script&gt; title") || strings.Contains(body, "Fresh <script> title") || !strings.Contains(body, "A new request is blocked") {
		t.Fatal("fallback request was not rendered safely", w.Code, body)
	}
	if releases := f.request("GET", "/releases", "", ""); releases.Code != 200 || !strings.Contains(releases.Body.String(), `href="/release/album-title-fallback?release=1"`) {
		t.Fatal("saved fallback request is not reachable from releases", releases.Code)
	}
	// Each written decision needs its own affirmative consent; missing input is refused.
	counts := func() (int, int) {
		var observations, previews int
		if err := f.db.QueryRow("SELECT (SELECT count(*) FROM release_album_fallback_observations),(SELECT count(*) FROM release_album_fallback_previews)").Scan(&observations, &previews); err != nil {
			t.Fatal(err)
		}
		return observations, previews
	}
	preview := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "attempt": {"1"}, "title_note": {"Booklet identifies the original title"}, "nonmixed_note": {"Booklet confirms a single language"}}
	for _, consent := range []string{"", "title_consent", "nonmixed_consent"} {
		form := url.Values{}
		for k, v := range preview {
			form[k] = v
		}
		if consent != "" {
			form.Set(consent, "yes")
		}
		if w := f.request("POST", "/release/album-title-fallback/preview", form.Encode(), ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "separate consents") {
			t.Fatal("preview without both consents was not refused", consent, w.Code, w.Body.String())
		}
	}
	missing := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "attempt": {"1"}, "nonmixed_note": {"Booklet confirms a single language"}, "title_consent": {"yes"}, "nonmixed_consent": {"yes"}}
	if w := f.request("POST", "/release/album-title-fallback/preview", missing.Encode(), ""); w.Code != http.StatusBadRequest {
		t.Fatal("preview without title evidence was accepted", w.Code)
	}
	observe := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "snapshot": {"token"}}
	if w := f.request("POST", "/release/album-title-fallback/observe", observe.Encode(), ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "consent") {
		t.Fatal("request without consent was not refused", w.Code)
	}
	if observations, previews := counts(); observations != 1 || previews != 0 {
		t.Fatal("refused form changed saved evidence", observations, previews)
	}
	// A storage failure names no database detail.
	if _, err := f.db.Exec("ALTER TABLE release_album_fallback_applications RENAME TO hidden_fallback_applications"); err != nil {
		t.Fatal(err)
	}
	broken := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "preview": {"1"}, "apply_consent": {"yes"}}
	if w := f.request("POST", "/release/album-title-fallback/apply", broken.Encode(), ""); w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "no such table") || strings.Contains(w.Body.String(), "fallback_applications") {
		t.Fatal("storage failure exposed internal detail", w.Code, w.Body.String())
	}
	apply := url.Values{"csrf": {csrf[1]}, "release": {"1"}, "preview": {"1"}}
	f.cookies = nil
	if w := f.request("GET", "/release/album-title-fallback?release=1", "", ""); w.Code != 303 {
		t.Fatal("anonymous page exposed", w.Code)
	}
	if w := f.request("POST", "/release/album-title-fallback/apply", apply.Encode(), ""); w.Code != 401 {
		t.Fatal("anonymous application accepted", w.Code)
	}
}
