package web

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestFirstSpecialistNavigationAndControls(t *testing.T) {
	for _, tc := range []struct{ name, field, value string }{
		{"date", "DATE", "2020-02-29"},
		{"genre", "GENRE", "Alternative"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			page := f.request("GET", "/review/"+tc.name+"?id=1", "", "")
			body := page.Body.String()
			for _, want := range []string{
				`<a href="/review" aria-current="true">`,
				`<nav class="crumbs" aria-label="Breadcrumb"><a href="/review">Review</a>`,
				`<a href="/review?id=1">`,
				`<span aria-current="page">` + strings.ToUpper(tc.name[:1]) + tc.name[1:] + `</span>`,
				`Source hash: <span class="value">` + f.job.SourceHash + `</span>`,
				`data-policy-field="` + tc.field + `"`,
				`These controls save immediately. Save the ` + tc.name + ` and rationale separately.`,
			} {
				if !strings.Contains(body, want) {
					t.Errorf("missing %q", want)
				}
			}
			header := regexp.MustCompile(`(?s)<section class="track-head">.*?</section>`).FindString(body)
			if page.Code != 200 || strings.Contains(body, "A raw alias or identifier decision blocks this choice.") || strings.Contains(header, f.job.SourceHash) {
				t.Fatalf("incorrect specialist page: %d", page.Code)
			}

			main := f.form(t)
			policy := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(f.job.Revision)}, "field": {tc.field}, "flag": {"lock"}, "enabled": {"true"}}
			if w := f.request("POST", "/review/field-policy", policy.Encode(), ""); w.Code != 200 {
				t.Fatalf("save field control: %d %s", w.Code, w.Body.String())
			}
			j, err := f.store.Get(1)
			if err != nil || !j.FieldPolicies[tc.field].Locked || j.DraftDate != nil || j.DraftGenre != nil {
				t.Fatalf("field control changed specialist draft: %+v %v", j, err)
			}
			decision := url.Values{"csrf": {main.Get("csrf")}, "id": {"1"}, "revision": {fmt.Sprint(j.Revision)}, "source": {j.SourceHash}, "action": {"save"}, tc.name: {tc.value}, "rationale": {"Independent evidence"}}
			if w := f.request("POST", "/review/"+tc.name, decision.Encode(), ""); w.Code != 303 {
				t.Fatalf("save specialist draft: %d %s", w.Code, w.Body.String())
			}
			j, err = f.store.Get(1)
			if err != nil || (tc.name == "date" && j.DraftDate == nil) || (tc.name == "genre" && j.DraftGenre == nil) || j.Approved != nil {
				t.Fatalf("specialist decision not saved as draft: %+v %v", j, err)
			}
		})
	}
}
