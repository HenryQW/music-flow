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
