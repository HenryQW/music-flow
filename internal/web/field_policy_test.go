package web

import (
	"encoding/json"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestFieldPolicyReview(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Draft = map[string]string{"ALBUM": "Saved album edit"}
	j.DraftNote = "Saved evidence"
	saveArrivalWebJob(t, f, j, false)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, key := range j.PolicyFields() {
		if !strings.Contains(page, `data-policy-field="`+key+`"`) {
			t.Fatalf("missing policies for %s", key)
		}
	}
	approval := classicalApprovalForm(t, page)
	v := url.Values{"csrf": {approval.Get("csrf")}, "id": {"1"}, "revision": {approval.Get("revision")}, "field": {"TITLE"}, "flag": {"lock"}, "enabled": {"true"}, "TITLE": {" My title "}}
	save := func() flow.Job {
		t.Helper()
		w := f.request("POST", "/review/field-policy", v.Encode(), "")
		var result struct {
			Revision int
			Set      string
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
		if line := between(f.request("GET", "/review?id=1", "", "").Body.String(), "data-controls-set>", "<"); result.Set == "" || line != result.Set {
			t.Fatalf("the answer says %q, a new page says %q", result.Set, line)
		}
		j, err := f.store.Get(1)
		if err != nil || j.Revision != result.Revision || j.DraftNote != "Saved evidence" || j.Draft["ALBUM"] != "Saved album edit" {
			t.Fatal("revision or unrelated draft changed", err)
		}
		v.Set("revision", strconv.Itoa(result.Revision))
		return j
	}
	j = save()
	if p := j.FieldPolicies["TITLE"]; !p.Locked || p.ExcludeMatch || p.CoreValue != "My title" {
		t.Fatal("lock did not persist edited title", p)
	}
	v.Del("TITLE")
	v.Set("flag", "exclude")
	j = save()
	if p := j.FieldPolicies["TITLE"]; !p.Locked || !p.ExcludeMatch {
		t.Fatal("independent flags", p)
	}
	v.Set("field", "COMMENT")
	save()
	v.Set("field", "TITLE")
	v.Set("flag", "lock")
	v.Set("enabled", "false")
	j = save()
	if p := j.FieldPolicies["TITLE"]; p.Locked || !p.ExcludeMatch || !j.MatchExcluded("COMMENT") {
		t.Fatal("unlock disturbed another flag")
	}
	page = f.request("GET", "/review?id=1", "", "").Body.String()
	if tag := regexp.MustCompile(`<textarea[^>]*id="match-title"[^>]*>`).FindString(page); !strings.Contains(tag, "disabled") {
		t.Fatal("excluded match title remains editable")
	}
	v.Set("field", "COMMENT")
	v.Set("flag", "exclude")
	if j := save(); j.MatchExcluded("COMMENT") || !j.MatchExcluded("TITLE") {
		t.Fatal("clearing exclusion affected a second field")
	}
	approval = classicalApprovalForm(t, f.request("GET", "/review?id=1", "", "").Body.String())
	approval.Del("match_title") // Disabled controls do not participate in native form submission.
	approval.Set("designation:COMMENT", "uncertain")
	approval.Set("complete", "yes")
	if w := f.request("POST", "/approve", approval.Encode(), ""); w.Code != 303 {
		t.Fatal("ordinary approval after toggling", w.Code, w.Body.String())
	}
}

func TestFieldPolicyRefusesStaleAndAmbiguousRequests(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	csrf := classicalApprovalForm(t, page).Get("csrf")
	before, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		change func(url.Values)
		suffix string
		code   int
	}{
		{func(v url.Values) { v.Set("revision", "4") }, "", 409},
		{func(v url.Values) { v.Set("enabled", "yes") }, "", 400},
		{func(v url.Values) { v.Add("enabled", "false") }, "", 400},
		{func(v url.Values) { v.Set("ARTIST", "unexpected edit") }, "", 400},
		{func(v url.Values) { v.Set("field", "UNKNOWN") }, "", 400},
		{func(v url.Values) { v.Del("field") }, "", 400},
		{func(v url.Values) { v.Set("csrf", "expired") }, "", 403},
		{func(v url.Values) {}, "?id=1", 400},
	} {
		v := url.Values{"csrf": {csrf}, "id": {"1"}, "revision": {"5"}, "field": {"TITLE"}, "flag": {"exclude"}, "enabled": {"true"}}
		tc.change(v)
		if w := f.request("POST", "/review/field-policy"+tc.suffix, v.Encode(), ""); w.Code != tc.code {
			t.Errorf("expected %d, got %d: %s", tc.code, w.Code, w.Body.String())
		}
	}
	after, err := f.store.Get(1)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("refusal modified song", err)
	}
}

func TestFieldPolicyPublishedSong(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.State, j.Approved, j.ApprovedSourceHash = "published", &j.Proposed, j.SourceHash
	saveArrivalWebJob(t, f, j, false)
	jobs := f.request("GET", "/jobs", "", "").Body.String()
	if !strings.Contains(jobs, `href="/review?id=1#metadata"`) {
		t.Fatal("missing link to approved song controls")
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	csrf := regexp.MustCompile(`data-csrf="([^"]+)"`).FindStringSubmatch(page)
	if len(csrf) != 2 || !strings.Contains(page, `data-policy-field="COMMENT"`) {
		t.Fatal("missing approved song controls")
	}
	v := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {"5"}, "field": {"COMMENT"}, "flag": {"lock"}, "enabled": {"true"}}
	if w := f.request("POST", "/review/field-policy", v.Encode(), ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	after, err := f.store.Get(1)
	if err != nil || !after.FieldPolicies["COMMENT"].Locked || !reflect.DeepEqual(after.Approved, j.Approved) || after.State != "published" {
		t.Fatal("approved policy update", err)
	}
}

func TestNativeFieldPolicy(t *testing.T) {
	for _, approved := range []bool{false, true} {
		t.Run(strconv.FormatBool(approved), func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			j := f.job
			if approved {
				j.State, j.Approved, j.ApprovedSourceHash = "published", &j.Proposed, j.SourceHash
			} else {
				j.Draft = map[string]string{"TITLE": "Saved draft title"}
			}
			saveArrivalWebJob(t, f, j, false)
			review := f.request("GET", "/review?id=1", "", "").Body.String()
			if !strings.Contains(review, `href="/review/field-policy?id=1"`) || !strings.Contains(review, "leaving this page discards unsaved edits") {
				t.Fatal("missing native link or unsaved-edit warning")
			}
			page := f.request("GET", "/review/field-policy?id=1", "", "")
			if page.Code != 200 || !strings.Contains(page.Body.String(), "Lock uses the saved value") {
				t.Fatal(page.Code, page.Body.String())
			}
			csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(page.Body.String())
			if len(csrf) != 2 {
				t.Fatal("missing CSRF")
			}
			v := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "field": {"TITLE"}, "flag": {"lock"}, "enabled": {"true"}, "native": {"saved"}}
			for _, mutate := range []func(url.Values){
				func(v url.Values) { v.Set("native", "other") },
				func(v url.Values) { v.Set("TITLE", "unsaved input") },
				func(v url.Values) { v.Add("enabled", "false") },
			} {
				bad := url.Values{}
				for k, values := range v {
					bad[k] = append([]string(nil), values...)
				}
				mutate(bad)
				if w := f.request("POST", "/review/field-policy", bad.Encode(), ""); w.Code != 400 {
					t.Fatal("invalid native request accepted", w.Code, w.Body.String())
				}
			}
			w := f.request("POST", "/review/field-policy", v.Encode(), "")
			if w.Code != 303 || w.Header().Get("Location") != "/review/field-policy?id=1" {
				t.Fatal(w.Code, w.Header(), w.Body.String())
			}
			after, err := f.store.Get(1)
			if err != nil || !after.FieldPolicies["TITLE"].Locked || after.FieldPolicies["TITLE"].CoreValue != j.Shown("TITLE") {
				t.Fatal("lock did not use saved value", after.FieldPolicies["TITLE"], err)
			}
			if w := f.request("POST", "/review/field-policy", v.Encode(), ""); w.Code != 409 {
				t.Fatal("stale native request accepted", w.Code)
			}
			v.Set("revision", strconv.Itoa(after.Revision))
			v.Set("flag", "exclude")
			w = f.request("POST", "/review/field-policy", v.Encode(), "")
			if w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			after, err = f.store.Get(1)
			if err != nil || !after.MatchExcluded("TITLE") || !after.FieldPolicies["TITLE"].Locked {
				t.Fatal("exclude disturbed lock", err)
			}
			v.Set("revision", strconv.Itoa(after.Revision))
			v.Set("flag", "lock")
			v.Set("enabled", "false")
			if w := f.request("POST", "/review/field-policy", v.Encode(), ""); w.Code != 303 {
				t.Fatal(w.Code, w.Body.String())
			}
			after, err = f.store.Get(1)
			if err != nil || after.FieldPolicies["TITLE"].Locked || !after.MatchExcluded("TITLE") {
				t.Fatal("unlock disturbed exclusion", err)
			}
		})
	}
}
