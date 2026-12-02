package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewITunesFieldLinks(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for _, tc := range []struct {
		name, sourceHash, title, artist string
		wantTitle, wantArtist           bool
	}{
		{"different values", f.job.SourceHash, "Other <title>", "Other artist", true, true},
		{"equal values", f.job.SourceHash, "Imported", "Artist", false, false},
		{"stale selection", "earlier source", "Other title", "Other artist", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := f.job
			j.Selected = &flow.Selection{SourceHash: tc.sourceHash, At: time.Now().UTC(), UniqueTrack: true, Candidate: flow.Candidate{Store: "HK", CollectionID: 7, TrackID: 42, Title: tc.title, Artist: tc.artist, Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000}}
			saveArrivalWebJob(t, f, j, false)
			w := f.request("GET", "/review?id=1", "", "")
			if w.Code != http.StatusOK {
				t.Fatalf("review: %d", w.Code)
			}
			body := w.Body.String()
			for _, field := range []struct {
				key, target string
				visible     bool
			}{{"TITLE", "title", tc.wantTitle}, {"ARTIST", "artist", tc.wantArtist}} {
				row := regexp.MustCompile(`(?s)<div class="primary-field"[^>]*data-key="` + field.key + `".*?</div>\s*<p class="hint".*?</p>\s*(?:<p class="hint" data-itunes-review[^>]*>.*?</p>)?`).FindString(body)
				link := regexp.MustCompile(`<p class="hint" data-itunes-review[^>]*>`).FindString(row)
				if field.visible && (link == "" || strings.Contains(link, "hidden") || !strings.Contains(row, `href="#itunes-`+field.target+`-review"`)) {
					t.Errorf("%s link missing or hidden: %s", field.key, row)
				}
				if !field.visible && link != "" && !strings.Contains(link, "hidden") {
					t.Errorf("%s link unexpectedly visible: %s", field.key, row)
				}
				if field.visible && strings.Count(body, `id="itunes-`+field.target+`-review"`) != 1 {
					t.Errorf("%s target missing or duplicated", field.key)
				}
			}
			if strings.Count(body, `name="itunes_title_note"`) != 1 || strings.Count(body, `name="itunes_artist_note"`) != 1 {
				t.Error("evidence inputs missing or duplicated")
			}
			current, err := f.store.Get(1)
			if err != nil || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil {
				t.Fatal("viewing review created authority")
			}
			if tc.name == "different values" {
				form := classicalApprovalForm(t, body)
				for _, path := range []string{"/review/itunes-title", "/review/itunes-artist"} {
					response := f.request("POST", path, form.Encode(), "")
					if response.Code != http.StatusBadRequest {
						t.Errorf("%s accepted without independent evidence: %d", path, response.Code)
					}
				}
				current, err = f.store.Get(1)
				if err != nil || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil {
					t.Fatal("missing evidence created authority")
				}
			}
		})
	}
}
