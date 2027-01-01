package web

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestDamagedRecordHidesNoOtherSong(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":   `{`,
		"wrong type": `{"ID":2,"State":"review","Attempt":"invalid"}`,
		"other song": `{"ID":1,"State":"published","Source":"Synthetic.flac"}`,
		"other file": `{"ID":2,"Revision":1,"State":"review","Source":"Synthetic.flac"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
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
				if w.Code != http.StatusOK || !strings.Contains(page, "Broken") || !strings.Contains(page, other) || !strings.Contains(page, "cannot use the saved record") {
					t.Errorf("%s: status %d, names the song %t, shows the other %t", path, w.Code, strings.Contains(page, "Broken"), strings.Contains(page, other))
				}
			}
			row := regexp.MustCompile(`(?s)<li class="song" id="job-2">.*?</li>`).FindString(f.request("GET", "/jobs", "", "").Body.String())
			if row == "" || strings.Contains(row, "<form") || strings.Contains(row, "<button") {
				t.Errorf("the row of the damaged record: %q", row)
			}
			says := func(texts ...string) {
				t.Helper()
				own := f.request("GET", "/review?id=2", "", "")
				for _, want := range append(texts, "Folder/Broken.flac", "The saved record of this song is damaged", "The app changed nothing in the record", "Keep a copy of the database", `href="/jobs?state=held"`) {
					if !strings.Contains(own.Body.String(), want) {
						t.Errorf("the page of the damaged record does not say %q", want)
					}
				}
				if own.Code != http.StatusInternalServerError || strings.Contains(own.Body.String(), `id="review-form"`) || strings.Contains(own.Body.String(), `name="id" value="1"`) {
					t.Errorf("the page of the damaged record: status %d", own.Code)
				}
			}
			refuses := func() {
				t.Helper()
				page := f.request("GET", "/review?id=1", "", "").Body.String()
				if points := between(page, `class="open-points"`, "</ul>"); !strings.Contains(points, `cannot use the saved record of "Folder/Broken.flac"`) || !strings.Contains(points, `href="/review?id=2"`) {
					t.Errorf("before the approval the page says %q", points)
				}
				before, err := f.store.Get(1)
				if err != nil {
					t.Fatal(err)
				}
				w := f.request("POST", "/approve", initialArtistForm(t, f).Encode(), "")
				answer := between(w.Body.String(), "Action not completed", "</div>")
				if after, err := f.store.Get(1); err != nil || !reflect.DeepEqual(before, after) {
					t.Error("the refused approval changed the song", err)
				}
				if w.Code != http.StatusBadRequest || !strings.Contains(answer, `cannot use the saved record of "Folder/Broken.flac"`) || regexp.MustCompile("json:|JSON input|identifier").MatchString(answer) {
					t.Errorf("the refused approval: status %d, %q", w.Code, answer)
				}
			}
			says()
			refuses()
			if _, err := f.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(2,?,'invalid record')", fmt.Sprintf("%x", sha256.Sum256([]byte(body)))); err != nil {
				t.Fatal(err)
			}
			says(`href="/jobs/capacity-hold?id=2"`, "Reason: invalid record")
			refuses()
			var saved string
			if err := f.db.QueryRow("SELECT body FROM jobs WHERE id=2").Scan(&saved); err != nil || saved != body {
				t.Error("a page changed the record", err)
			}
			if _, err := f.db.Exec("DELETE FROM jobs WHERE id=2"); err != nil {
				t.Fatal(err)
			}
			if page := f.request("GET", "/review?id=1", "", "").Body.String(); strings.Contains(page, "Folder/Broken.flac") {
				t.Error("the page names a record that is gone")
			}
			if w := f.request("POST", "/approve", initialArtistForm(t, f).Encode(), ""); w.Code != http.StatusSeeOther {
				t.Error("the approval after the repair", w.Code)
			}
		})
	}
}
