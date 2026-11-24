package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestFirstChineseGenreWebImportedConsent(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Proposed.Tags["GENRE"] = []string{"搖滾"}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review/convert-genre?id=1", "", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "搖滾") || !strings.Contains(page.Body.String(), `name="credit_evidence"`) {
		t.Fatal("missing independent imported review", page.Code)
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page.Body.String())
	if len(csrf) != 2 {
		t.Fatal("missing csrf")
	}
	form := url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {strconv.Itoa(j.Revision)}, "action": {"preview"}, "evidence": {"Traditional Chinese independent language assessment"}, "chinese": {"yes"}, "credit_evidence": {"Independent original genre evidence"}}
	if w := f.request("POST", "/review/convert-genre", form.Encode(), ""); w.Code != 400 {
		t.Fatal("accepted without original consent", w.Code)
	}
	current, err := f.store.Get(1)
	if err != nil || current.FirstChineseGenre != nil {
		t.Fatal("invalid review changed job", err)
	}
	form.Set("credit_consent", "yes")
	if w := f.request("POST", "/review/convert-genre", form.Encode(), ""); w.Code != 303 {
		t.Fatal("imported preview", w.Code, w.Body.String())
	}
	current, err = f.store.Get(1)
	if err != nil || current.FirstChineseGenre == nil || current.FirstChineseGenre.ImportedReview.Note != "Independent original genre evidence" {
		t.Fatal("original review lost", err)
	}
	page = f.request("GET", "/review/convert-genre?id=1", "", "")
	if page.Code != 200 || !strings.Contains(page.Body.String(), "Independent original genre evidence") || !strings.Contains(page.Body.String(), "摇滚") {
		t.Fatal("review evidence absent", page.Code)
	}
	form = url.Values{"csrf": {csrf[1]}, "id": {"1"}, "revision": {strconv.Itoa(current.Revision)}, "action": {"save"}}
	if w := f.request("POST", "/review/convert-genre", form.Encode(), ""); w.Code != 400 {
		t.Fatal("conversion accepted without consent", w.Code)
	}
	form.Set("accept", "yes")
	if w := f.request("POST", "/review/convert-genre", form.Encode(), ""); w.Code != 303 {
		t.Fatal("save", w.Code, w.Body.String())
	}
	current, err = f.store.Get(1)
	if err != nil || current.Approved != nil || current.FirstChineseGenre == nil || current.FirstChineseGenre.AcceptedAt.IsZero() {
		t.Fatal("save granted approval or lost consent", err)
	}
}
