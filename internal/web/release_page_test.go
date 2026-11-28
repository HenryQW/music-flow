package web

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// An ordinary GET form keeps ticked tracks across Releases pages, and the
// comparison returns to the listing with its tracks still ticked.
func TestReleasesPageKeepsChoiceAcrossPages(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for i := range 120 {
		source := fmt.Sprintf("Folder %d/%03d.flac", i%3, i)
		body := fmt.Sprintf(`{"ID":%d,"Source":%q,"State":"review"}`, 100+i, source)
		if i >= 110 {
			body = fmt.Sprintf(`{"ID":%d,"Source":%q,"Release":{"ID":4}}`, 100+i, source)
		}
		if _, err := f.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", 100+i, source, body); err != nil {
			t.Fatal(err)
		}
	}
	checked := regexp.MustCompile(`<input[^>]*\schecked(?:\s|>)`)
	get := func(path string, status int) string {
		t.Helper()
		w := f.request("GET", path, "", "")
		if w.Code != status {
			t.Fatalf("%s: status %d", path, w.Code)
		}
		return w.Body.String()
	}
	page := get("/releases", http.StatusOK)
	if !strings.Contains(page, `id="release-4"`) || !strings.Contains(page, `formaction="/releases" name="page" value="2" id="releases-next"`) || checked.MatchString(page) {
		t.Fatal("first page lacks the release, the next-page button, or preselects a track")
	}
	// Track 100 sorts onto page 1 and track 1 onto page 2 among tracks in no release.
	page = get("/releases?page=2&track=100&track=1&track=99999", http.StatusOK)
	if len(checked.FindAllString(page, -1)) != 2 || !strings.Contains(page, `value="1" id="choose-1" checked>`) || !strings.Contains(page, `value="100" id="choose-100" checked>`) ||
		!strings.Contains(page, "Chosen on other pages") || !strings.Contains(page, "Folder 0/000.flac</span>, in no release, page 1") ||
		!strings.Contains(page, "Chosen track(s) 99999 are not listed now") || !strings.Contains(page, `value="1" id="releases-previous"`) {
		t.Fatal("choices across pages or missing-track warning lost")
	}
	if page = get("/releases?release=4", http.StatusOK); !strings.Contains(page, `id="release-4"`) {
		t.Fatal("release link did not open the page of the release")
	}
	for _, path := range []string{"/releases?page=0", "/releases?page=1&page=2", "/releases?release=x", "/releases?track=x", "/releases?track=1&track=1", "/release?track=99999"} {
		get(path, http.StatusBadRequest)
	}
	// Carry a release member to page 2, then add the fixture track from that page.
	page = get("/releases?page=2&track=210", http.StatusOK)
	if !strings.Contains(page, `value="210" id="choose-210" checked>`) || !strings.Contains(page, `value="1" id="choose-1">`) {
		t.Fatal("release member or joining track missing on page 2")
	}
	page = get("/release?track=210&track=1", http.StatusOK)
	if !strings.Contains(page, `href="/releases?track=210&amp;track=1">Back to releases`) {
		t.Fatal("comparison does not return with its tracks ticked")
	}
	form := url.Values{"note": {"Synthetic booklet matches these positions."}}
	for _, field := range regexp.MustCompile(`<input type="hidden" name="(csrf|track|seen)" value="([^"]+)">`).FindAllStringSubmatch(page, -1) {
		form.Add(field[1], field[2])
	}
	if len(form["seen"]) != 11 || strings.Join(form["track"], ",") != "210,1" {
		t.Fatal("comparison lost chosen tracks or other members of the release")
	}
	if w := f.request("POST", "/release", form.Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatalf("association returned %d", w.Code)
	}
	if j, err := f.store.Get(1); err != nil || j.Release == nil || j.Release.ID != 4 {
		t.Fatal("chosen track did not join the selected release", err)
	}
	if _, err := f.db.Exec("UPDATE jobs SET body='{' WHERE id=105"); err != nil {
		t.Fatal(err)
	}
	if page = get("/releases?track=1", http.StatusInternalServerError); !strings.Contains(page, "1 saved job(s) cannot be read") || !strings.Contains(page, "Job numbers: 105.") || strings.Contains(page, `id="release-compare"`) {
		t.Fatal("unreadable job hidden or listing shown")
	}
}
