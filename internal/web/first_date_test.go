package web

import (
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestFirstDateProtectedReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.Proposed.Tags["YEAR"] = []string{"1999", "<untrusted>"}
	raw, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), f.job.ID); err != nil {
		t.Fatal(err)
	}
	p := f.request("GET", "/review/date?id=1", "", "")
	if p.Code != 200 || !strings.Contains(p.Body.String(), `The input also has YEAR: <span class="value">1999</span> <span class="value">&lt;untrusted&gt;</span>`) {
		t.Fatal("missing separate YEAR warning", p.Code, p.Body.String())
	}
	main := f.form(t)
	v := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "source": {f.job.SourceHash}, "action": {"save"}, "date": {"2020-02-29"}, "rationale": {"Independent <listening>"}}
	before := f.job
	for _, consent := range [][]string{nil, {"yes", "yes"}} {
		v["accept"] = consent
		w := f.request("POST", "/review/date", v.Encode(), "")
		if w.Code != 400 || !strings.Contains(w.Body.String(), "Independent &lt;listening&gt;") {
			t.Fatal("consent refusal lost pending values", w.Code)
		}
		got, err := f.store.Get(1)
		if err != nil || !reflect.DeepEqual(before, got) {
			t.Fatal("refusal changed state", err)
		}
	}
	v.Set("accept", "yes")
	v.Set("rationale", "Independent\x00evidence")
	w := f.request("POST", "/review/date", v.Encode(), "")
	if w.Code != 400 {
		t.Fatalf("null character in date evidence was accepted: %d", w.Code)
	}
	got, err := f.store.Get(1)
	if err != nil || !reflect.DeepEqual(before, got) {
		t.Fatal("invalid evidence changed the review", err)
	}
	v.Set("rationale", "Independent <listening>")
	w = f.request("POST", "/review/date", v.Encode(), "")
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body.String())
	}
	got, err = f.store.Get(1)
	if err != nil || got.DraftDate == nil || got.Approved != nil || got.Pending != nil {
		t.Fatal("date granted other authority", err)
	}
	page := f.request("GET", "/review?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "2020-02-29") || !strings.Contains(page.Body.String(), "Independent &lt;listening&gt;") {
		t.Fatal("approval review omitted saved date or rationale", page.Code)
	}
	association := f.request("GET", "/release?track=1", "", "")
	if association.Code != 200 || !strings.Contains(association.Body.String(), "Discard each joining track's unapproved manual release date separately before association") {
		t.Fatal("association omitted the separate date-discard requirement", association.Code)
	}
	p = f.request("GET", "/review/date?id=1", "", "")
	if p.Code != 200 || !strings.Contains(p.Body.String(), "A changed source does not prevent discard of this saved decision") {
		t.Fatal("date page omitted changed-source recovery", p.Code)
	}
}
