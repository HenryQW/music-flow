package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

// One record that the app cannot read takes no other song from a page.
func TestDamagedRecordHidesNoOtherSong(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":   `{`,
		"wrong type": `{"ID":2,"State":"review","Attempt":"invalid"}`,
		"other song": `{"ID":1,"State":"published","Source":"Synthetic.flac"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if err := f.store.SetAutoMatchEnabled(false, 0); err != nil { // Song 1 waits in Review.
				t.Fatal(err)
			}
			if _, err := f.db.Exec("INSERT INTO jobs(id,source,body) VALUES(2,'Folder/Broken.flac',?)", body); err != nil {
				t.Fatal(err)
			}
			for path, other := range map[string]string{
				"/":                       `href="/review?id=1"`,
				"/jobs":                   `id="job-1"`,
				"/jobs?state=held":        "1 of 2 songs",
				"/jobs?state=held&q=brok": "1 of 2 songs",
				"/review":                 `href="/review?id=1`,
			} {
				w := f.request("GET", path, "", "")
				page := w.Body.String()
				if w.Code != http.StatusOK || !strings.Contains(page, "Broken") || !strings.Contains(page, other) || !strings.Contains(page, "cannot read the saved record") {
					t.Errorf("%s: status %d, names the song %t, shows the other %t", path, w.Code, strings.Contains(page, "Broken"), strings.Contains(page, other))
				}
			}
			// No action fits a record that the app cannot read.
			row := regexp.MustCompile(`(?s)<li class="song" id="job-2">.*?</li>`).FindString(f.request("GET", "/jobs", "", "").Body.String())
			if row == "" || strings.Contains(row, "<form") || strings.Contains(row, "<button") {
				t.Errorf("the row of the damaged record: %q", row)
			}
			var saved string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=2").Scan(&saved); err != nil || saved != body {
				t.Error("a page changed the record", err)
			}
		})
	}
}
