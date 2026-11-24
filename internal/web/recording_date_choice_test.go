package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewedReleaseDateAuthenticatedConsent(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.Proposed.Tags["YEAR"] = []string{"1999", "<untrusted>"}
	p := f.job.RecordingSearch.Selected
	// Build the same synthetic observation binding as the inspected release.
	binding, err := json.Marshal(struct {
		Source, SourceHash, ListToken string
		Result                        flow.RecordingSearchResult
		Revision                      int
		At                            time.Time
	}{p.Source, p.SourceHash, p.ListToken, p.Result, p.Revision, p.At})
	if err != nil {
		t.Fatal(err)
	}
	p.ReleaseDateObservation = &flow.ReleaseDateObservation{
		Source: f.job.Source, SourceHash: f.job.SourceHash,
		Selection: fmt.Sprintf("%x", sha256.Sum256(binding)),
		Release:   p.Inspection.Preview.Layout.Release, Number: p.Inspection.Preview.Number,
		Revision: p.Revision, InspectedAt: p.Inspection.Preview.At,
		Status: "supplied", Precision: "day",
		Fields: []flow.ReleaseDateField{{Key: `"date"`, Value: `"2020-02-07"`}},
	}
	raw, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), f.job.ID); err != nil {
		t.Fatal(err)
	}
	identity := f.form(t)
	if w := f.request("POST", "/review/recordings/identity", identity.Encode(), ""); w.Code != 200 {
		t.Fatal("identity", w.Code)
	}
	f.job, err = f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if f.job.RecordingDateToken() == "" || !strings.Contains(page, "2020-02-07") || !strings.Contains(page, `The input also has YEAR: <span class="value">1999</span> <span class="value">&lt;untrusted&gt;</span>`) || regexp.MustCompile(`id="recording-date-accept"[^>]*\bchecked\b`).MatchString(page) {
		t.Fatal("missing date choice or unchecked consent")
	}
	for _, expr := range []string{
		`id="recording-inspection-help"[^>]*>[^<]*release date`,
		`id="recording-search-limits"[^>]*>[^<]*release date`,
		`id="recording-selection-help"[^>]*>[^<]*release date`,
		`for="recording-identity-discard-accept"[^>]*>[^<]*release date`,
	} {
		if !regexp.MustCompile(expr).MatchString(page) {
			t.Fatal("identity-changing action does not disclose the date decision it removes")
		}
	}
	v := classicalApprovalForm(t, page)
	v.Set("recording_date_save", f.job.RecordingDateToken())
	v.Set("recording_date_note", "Synthetic <booklet> edition date")
	v.Set("recording_date_accept", "yes")
	before := f.job
	for _, values := range [][]string{nil, {"yes", "yes"}} {
		bad, _ := url.ParseQuery(v.Encode())
		bad["recording_date_accept"] = values
		w := f.request("POST", "/review/recordings/date", bad.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Synthetic &lt;booklet&gt; edition date") || regexp.MustCompile(`id="recording-date-accept"[^>]*\bchecked\b`).MatchString(w.Body.String()) {
			t.Fatal("unsafe consent or lost evidence", w.Code)
		}
		after, err := f.store.Get(1)
		if err != nil || !reflect.DeepEqual(before, after) || f.provider.calls != 0 {
			t.Fatal("refusal changed state", err)
		}
	}
	if w := f.request("POST", "/review/recordings/date", v.Encode(), ""); w.Code != 200 {
		t.Fatal("save", w.Code, w.Body.String())
	}
	after, err := f.store.Get(1)
	if err != nil || after.RecordingDateChoice() == nil || after.RecordingDateChoice().Date != "2020-02-07" || after.Approved != nil || after.Pending != nil || f.provider.calls != 0 {
		t.Fatal("date save granted other authority", err)
	}
}
