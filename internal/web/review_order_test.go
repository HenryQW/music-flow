package web

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestReviewDefaultSubmitSavesPrimaryFields(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	w := f.request("GET", "/review?id=1", "", "")
	_, after, ok := strings.Cut(w.Body.String(), `<form method="post" action="/approve"`)
	if !ok || w.Code != http.StatusOK {
		t.Fatalf("missing review form: status %d", w.Code)
	}
	form, _, _ := strings.Cut(after, `</form>`)
	first := regexp.MustCompile(`<button\b[^>]*>`).FindString(form)
	attr := func(name string) string {
		match := regexp.MustCompile(` ` + name + `="([^"]*)"`).FindStringSubmatch(first)
		if len(match) == 2 {
			return html.UnescapeString(match[1])
		}
		return ""
	}
	values := classicalApprovalForm(t, w.Body.String())
	values.Set("TITLE", "Unsaved edit")
	if name := attr("name"); name != "" {
		values.Set(name, attr("value"))
	}
	action := attr("formaction")
	if action == "" {
		action = "/approve"
	}
	saved := f.request("POST", action, values.Encode(), "")
	job, err := f.store.Get(1)
	if saved.Code != http.StatusOK || err != nil || job.Draft["TITLE"] != "Unsaved edit" || job.Approved != nil || job.Pending != nil {
		t.Fatalf("default submit failed to save an unapproved draft: status %d, error %v", saved.Code, err)
	}
}

func TestReviewSecondaryFieldsOpenForSavedOptionalConflict(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	approved := j.Proposed
	approved.Tags = make(map[string][]string, len(j.Proposed.Tags))
	for key, values := range j.Proposed.Tags {
		approved.Tags[key] = values
	}
	approved.Tags["COMMENT"] = []string{"Saved reference"}
	approved.Designated = map[string]string{"COMMENT": "identifier"}
	j.Approved = &approved
	j.ApprovedSourceHash = "earlier source"
	saveArrivalWebJob(t, f, j, false)
	w := f.request("GET", "/review?id=1", "", "")
	body := w.Body.String()
	secondary := regexp.MustCompile(`(?s)<details class="review-tools"([^>]*)>\s*<summary>Secondary fields`).FindStringSubmatch(body)
	if w.Code != http.StatusOK || len(secondary) != 2 || !strings.Contains(secondary[1], "open") || !strings.Contains(body, "Choose explicitly") {
		t.Fatalf("saved optional conflict: status %d, secondary %q", w.Code, secondary)
	}
}

func TestReviewSecondaryFieldsOpenForIdentifierConflict(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for _, tc := range []struct {
		name   string
		values []string
		open   bool
	}{
		{"optional only", nil, false},
		{"identifier without conflict", []string{mbRecording}, false},
		{"conflicting identifier", []string{mbRecording, mbRelease}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := f.job
			j.Proposed.Tags = map[string][]string{}
			for k, v := range f.job.Proposed.Tags {
				j.Proposed.Tags[k] = v
			}
			if tc.values != nil {
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = tc.values
			}
			saveArrivalWebJob(t, f, j, false)
			w := f.request("GET", "/review?id=1", "", "")
			if w.Code != http.StatusOK {
				t.Fatalf("review: %d", w.Code)
			}
			re := regexp.MustCompile(`(?s)<details class="review-tools"([^>]*)>\s*<summary>Secondary fields`)
			m := re.FindStringSubmatch(w.Body.String())
			if len(m) != 2 || strings.Contains(m[1], "open") != tc.open {
				t.Fatalf("secondary disclosure: %q", m)
			}
		})
	}
}
