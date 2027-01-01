package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewReleaseComparisonShowsIncomplete(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	f.job.Release = &flow.Membership{ID: 1}
	f.job.DraftRelease = &flow.ReleaseReuse{Source: f.job.Source, SourceHash: f.job.SourceHash, Revision: f.job.Revision,
		Authority: flow.ReleaseAuthority{Suppliers: []flow.ReleaseSupplier{{ID: 2, Source: "supplier", Tags: map[string][]string{"ALBUM": {"Saved album"}}}}}, Keys: []string{"ALBUM"}}
	target, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, string(target), f.job.ID); err != nil {
		t.Fatal(err)
	}
	body := `{"Source":"unrelated","Message":"` + strings.Repeat("x", flow.MaxInitialRecordBytes+1) + `"}`
	if _, err := f.db.Exec(`INSERT INTO jobs(source,body) VALUES(?,?)`, "unrelated", body); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Accepted release comparison incomplete") || !strings.Contains(w.Body.String(), "Saved album") || !strings.Contains(w.Body.String(), "Discard release choices") {
		t.Fatalf("status=%d missing incomplete message or saved choice", w.Code)
	}
	var afterTarget string
	if err := f.db.QueryRow(`SELECT body FROM jobs WHERE id=?`, f.job.ID).Scan(&afterTarget); err != nil || afterTarget != string(target) {
		t.Fatal("comparison changed the saved decision", err)
	}
	var saved string
	if err := f.db.QueryRow(`SELECT body FROM jobs WHERE source=?`, "unrelated").Scan(&saved); err != nil || saved != body {
		t.Fatal("comparison changed saved job", err)
	}
	shown := classicalApprovalForm(t, w.Body.String())
	form := url.Values{"csrf": {shown.Get("csrf")}, "id": {strconv.FormatInt(f.job.ID, 10)}, "revision": {strconv.Itoa(f.job.Revision)}, "release_source": {f.job.SourceHash}, "release_action": {"discard"}, "note": {""}}
	for _, key := range flow.Core {
		form.Set(key, f.job.Shown(key))
	}
	for _, tag := range f.job.IdentifierTags() {
		form.Set("identifier:"+tag.Key, "omit")
	}
	w = f.request("POST", "/review/release-values", form.Encode(), "")
	if w.Code != http.StatusOK {
		t.Fatalf("discard failed with status %d: %s", w.Code, w.Body.String())
	}
	j, err := f.store.Get(f.job.ID)
	if err != nil || j.DraftRelease != nil {
		t.Fatalf("saved choice was not discarded: %v", err)
	}
	if err := f.db.QueryRow(`SELECT body FROM jobs WHERE source=?`, "unrelated").Scan(&saved); err != nil || saved != body {
		t.Fatal("discard changed unrelated saved job", err)
	}
}

func TestReviewPagesKeepOlderTracksReachable(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	// Exercise ordinary manual review with catalogue matching stopped.
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	_, err := f.db.Exec(`WITH RECURSIVE ids(id) AS (VALUES(2) UNION ALL SELECT id+2 FROM ids WHERE id<204)
		INSERT INTO jobs(id,source,body) SELECT id, id||'.flac', json_object('ID',id,'Source',id||'.flac','State','review') FROM ids`)
	if err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review", "", "")
	body := page.Body.String()
	if page.Code != 200 || !strings.Contains(body, ">103 waiting<") || strings.Count(body, `href="/review?id=`) != 100 ||
		!strings.Contains(body, `href="/review?at=4"`) || strings.Contains(body, `href="/review?id=4"`) {
		t.Fatalf("first Review page returned status %d with the wrong links", page.Code)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=json_set(body,'$.State','skipped') WHERE id=4"); err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/review?at=4", "", "")
	body = page.Body.String()
	if page.Code != 200 || !strings.Contains(body, ">102 waiting<") || strings.Count(body, `href="/review?id=`) != 2 || !strings.Contains(body, `href="/review?id=2"`) ||
		!strings.Contains(body, `href="/review?id=1#`) || !strings.Contains(body, "Newest reviews") || strings.Contains(body, "Older reviews") {
		t.Fatalf("last Review page after a state change returned status %d with the wrong links", page.Code)
	}
	for _, path := range []string{"/review?at=0", "/review?at=4&at=2", "/review?at=%ZZ"} {
		if page := f.request("GET", path, "", ""); page.Code != http.StatusBadRequest {
			t.Fatalf("%s returned status %d", path, page.Code)
		}
	}
	if _, err := f.db.Exec("UPDATE jobs SET body='{' WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	page = f.request("GET", "/review", "", "")
	body = page.Body.String()
	if page.Code != 200 || !strings.Contains(body, ">101 waiting<") || strings.Count(body, `href="/review?id=`) != 100 || !strings.Contains(body, ">2.flac<") || !strings.Contains(body, `href="/review?at=1"`) {
		t.Fatalf("corrupt older row removed other tracks from Review, status %d", page.Code)
	}
}

func TestReviewOversizedPublishedLinkTargetRemainsAvailable(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	body := `{"ID":2,"Source":"other","State":"published","Approved":{"Tags":{"TITLE":["Saved target"]}},"Message":"` + strings.Repeat("x", flow.MaxInitialRecordBytes+1) + `"}`
	if _, err := f.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(2,?,?)`, "other", body); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/link/choose?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Saved target") || !strings.Contains(w.Body.String(), `href="/link?id=1&amp;target=2"`) {
		t.Fatalf("oversized published target missing: status=%d", w.Code)
	}
	var saved string
	if err := f.db.QueryRow(`SELECT body FROM jobs WHERE source=?`, "other").Scan(&saved); err != nil || saved != body {
		t.Fatal("saved job changed", err)
	}
}

func TestReviewOversizedTargetComparisonIsExplicit(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	f.job.Release = &flow.Membership{ID: 1}
	body, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body)+strings.Repeat(" ", flow.MaxInitialRecordBytes+1), f.job.ID); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Accepted release comparison incomplete") {
		t.Fatalf("oversized target comparison did not report incomplete: status=%d", w.Code)
	}
}

func TestReviewOversizedStoredSourceRemainsAccessible(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	if _, err := f.db.Exec("UPDATE jobs SET source=? WHERE id=?", strings.Repeat("x", flow.MaxInitialRecordBytes+1), f.job.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/review", "/review?id=1"} {
		w := f.request("GET", path, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s refused oversized stored source: status=%d", path, w.Code)
		}
	}
}

func TestReviewOversizedJobDoesNotMaskOlderDamagedRecord(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	if _, err := f.db.Exec("INSERT INTO jobs(source,body) VALUES('invalid','{'),('large',?)", `{"State":"skipped","Message":"`+strings.Repeat("x", flow.MaxInitialRecordBytes+1)+`"}`); err != nil {
		t.Fatal(err)
	}
	list := f.request("GET", "/review", "", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), ">invalid<") {
		t.Fatalf("review list masked an older damaged record: status=%d", list.Code)
	}
	detail := f.request("GET", "/review?id=1", "", "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "Synthetic.flac") {
		t.Fatalf("unrelated corrupt job prevented review: status=%d", detail.Code)
	}
	invalid := f.request("GET", "/review?id=invalid", "", "")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid job number returned status=%d", invalid.Code)
	}
}

func TestReviewOversizedOrdinaryApprovalAdmission(t *testing.T) {
	for _, size := range []int{flow.MaxInitialRecordBytes + 1, flow.MaxInitialJobBytes + 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			f := recordingIdentityWebFixtureWithTransport(t, false)
			if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := f.db.Exec("UPDATE jobs SET body=json_remove(body,'$.RecordingSearch') || ? WHERE id=?", strings.Repeat(" ", size), f.job.ID); err != nil {
				t.Fatal(err)
			}
			list := f.request("GET", "/review", "", "")
			page := f.request("GET", "/review?id=1", "", "")
			if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "Synthetic.flac") || page.Code != http.StatusOK {
				t.Fatalf("large ordinary job inaccessible: list=%d (%s), detail=%d (%s)", list.Code, list.Body.String(), page.Code, page.Body.String())
			}
			form := classicalApprovalForm(t, page.Body.String())
			form.Set("note", "Evidence retained")

			form.Set("complete", "yes")
			w := f.request("POST", "/approve", form.Encode(), "")
			if w.Code != http.StatusSeeOther {
				t.Fatalf("valid no-edition approval refused: status=%d body=%s", w.Code, w.Body.String())
			}
			j, err := f.store.Get(f.job.ID)
			if err != nil || j.Approved == nil {
				t.Fatalf("approval was not saved: %v", err)
			}
		})
	}
}

func TestQQMusicOversizedRefusalRetainsSubmittedText(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	form := classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	form.Set("qqmusic_search", f.job.SourceHash)
	form.Set("note", "Unique submitted evidence")
	if _, err := f.db.Exec("UPDATE jobs SET body=body || ? WHERE id=?", strings.Repeat(" ", flow.MaxInitialRecordBytes+1), f.job.ID); err != nil {
		t.Fatal(err)
	}
	w := f.request("POST", "/review/qqmusic", form.Encode(), "")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Unique submitted evidence") || !strings.Contains(w.Body.String(), "read-only") {
		t.Fatalf("refusal lost submitted text: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestLidarrOversizedReceiptKeepsHeldReportsVisible(t *testing.T) {
	f := recordingIdentityWebFixtureWithTransport(t, false)
	oversized := strings.Repeat("x", (64<<10)+1)
	if _, err := f.db.Exec("INSERT INTO lidarr_receipt(id,body) VALUES(1,?)", oversized); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", "synthetic report", oversized); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/jobs", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Saved Lidarr receipt is oversized or invalid") || !strings.Contains(w.Body.String(), "synthetic report") || !strings.Contains(w.Body.String(), "original evidence is held") {
		t.Fatalf("held evidence missing: status=%d", w.Code)
	}
	w = f.request("GET", "/review?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Saved Lidarr receipt is oversized or invalid") {
		t.Fatalf("review receipt warning missing: status=%d", w.Code)
	}
}
