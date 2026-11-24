package web

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

// This synthetic saved job tests the actual review page, not media processing.
func TestReleaseDateCorrectionShowsSeparateYearAndPriorEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.State = "skipped"
	j.Proposed.Tags["DATE"] = []string{"1998"}
	j.Proposed.Tags["YEAR"] = []string{"1999", "<input>"}
	approved := j.Proposed
	j.Approved = &approved
	j.ApprovedSourceHash = j.SourceHash
	j.ApprovalNote = "Synthetic approval"
	j.Release = &flow.Membership{ID: 1, Note: "Exact edition", At: time.Now().UTC()}
	j.FieldSources = map[string]string{"DATE": "manual"}
	j.AcceptedReleaseDate = &flow.ReleaseDateChoice{Date: "1998", Note: "Earlier provider date", ConsentAt: time.Now().UTC()}
	j.TrackCorrections = map[string]flow.TrackCorrection{"DATE": {Before: []string{"1997"}, Values: []string{"1998"}, Source: j.Source, SourceHash: j.SourceHash, Note: "Earlier <edition> evidence", At: time.Now().UTC()}}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/review?id=1", "/history?id=1"} {
		w := f.request("GET", path, "", "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), "Earlier approved release date evidence") || !strings.Contains(w.Body.String(), "Earlier provider date") {
			t.Fatalf("%s omitted earlier provider evidence or its status: %d", path, w.Code)
		}
	}
	if err := f.store.PreviewDateCorrection(1, "2020"); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/release/correct?release=1", "", "")
	body := w.Body.String()
	for _, want := range []string{`<p>Approved YEAR: <span class="value">1999</span> <span class="value">&lt;input&gt;</span> </p>`, `<p>Input YEAR: <span class="value">1999</span> <span class="value">&lt;input&gt;</span> </p>`, `<p>Earlier DATE evidence: Earlier &lt;edition&gt; evidence</p>`, `<p>Evidence source: Synthetic.flac (` + j.SourceHash + `).</p>`, `<p>Earlier original DATE values: <span class="value">1997</span> </p>`, `YEAR is a separate tag. Players can display dates differently.`, `The release date form changes only DATE.`, `A new preview replaces any earlier release preview, including a conversion in progress.`} {
		if w.Code != 200 || !strings.Contains(body, want) {
			t.Fatalf("date preview omitted %q: status %d", want, w.Code)
		}
	}
	if strings.Contains(body, "<input>") || strings.Contains(body, "Earlier <edition> evidence") {
		t.Fatal("date preview did not escape evidence")
	}
	before, err := f.store.Correction(1)
	if err != nil || before.Preview == nil {
		t.Fatal("missing saved preview", err)
	}
	match := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("missing form token")
	}
	v := url.Values{"csrf": {match[1]}, "release": {"1"}, "date": {"2021", "2022"}}
	w = f.request("POST", "/release/correct-date", v.Encode(), "")
	if w.Code != 400 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
		t.Fatal("invalid replacement did not warn about retained preview", w.Code, w.Body.String())
	}
	after, err := f.store.Correction(1)
	if err != nil || after.Preview == nil || after.Preview.Number != before.Preview.Number {
		t.Fatal("invalid replacement changed the earlier preview", err)
	}
	v.Set("date", "2021")
	v.Set("csrf", "invalid")
	w = f.request("POST", "/release/correct-date", v.Encode(), "")
	if w.Code != 403 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
		t.Fatal("invalid token did not warn about retained preview", w.Code)
	}
	r := httptest.NewRequest("POST", "/release/correct-date", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 401 || !strings.Contains(w.Body.String(), releasePreviewWarning) {
		t.Fatal("expired session did not warn about retained preview", w.Code)
	}
}
