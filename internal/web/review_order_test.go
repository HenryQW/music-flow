package web

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewManualMatchOrder(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	for _, tc := range []struct {
		name  string
		job   flow.Job
		early bool
	}{
		{"unmatched", f.job, true},
		{"chosen", func() flow.Job { j := f.job; j.Selected = &flow.Selection{SourceHash: j.SourceHash}; return j }(), false},
		{"ineligible", func() flow.Job { j := f.job; j.Pending = &flow.Journal{}; return j }(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveArrivalWebJob(t, f, tc.job, false)
			w := f.request("GET", "/review?id=1", "", "")
			if w.Code != http.StatusOK {
				t.Fatalf("review: %d", w.Code)
			}
			body := w.Body.String()
			primary := strings.Index(body, `id="metadata"`)
			manual := strings.Index(body, `id="manual-match"`)
			approval := strings.Index(body, `aria-label="Approval"`)
			if primary < 0 || (tc.job.CanLookup() && (manual < 0 || (manual < primary) != tc.early || (!tc.early && (approval < primary || manual < approval)))) || (!tc.job.CanLookup() && manual >= 0) {
				t.Fatalf("manual=%d primary=%d approval=%d", manual, primary, approval)
			}
			for _, marker := range []string{`id="metadata"`, `name="csrf" value=`, `name="TITLE"`, `name="identifier_note"`} {
				// The page can have other forms; only count the main review form.
				form := strings.SplitN(strings.SplitN(body, `<form method="post" action="/approve"`, 2)[1], `</form>`, 2)[0]
				if n := strings.Count(form, marker); n != 1 {
					t.Errorf("%s occurs %d times", marker, n)
				}
			}
			if tc.job.CanLookup() {
				form := strings.SplitN(strings.SplitN(body, `<form method="post" action="/approve"`, 2)[1], `</form>`, 2)[0]
				for _, marker := range []string{`id="manual-match"`, `id="lookup-button"`, `name="match_title"`} {
					if n := strings.Count(form, marker); n != 1 {
						t.Errorf("%s occurs %d times", marker, n)
					}
				}
				visibleSave := strings.Index(form, `>Save primary fields</button>`)
				if visibleSave < strings.Index(form, `id="field-TRACKNUMBER"`) || strings.Count(form, `>Save primary fields</button>`) != 1 {
					t.Error("the review needs one visible save action after the edited fields")
				}
				ids := map[string]bool{}
				for _, match := range regexp.MustCompile(`\sid="([^"]+)"`).FindAllStringSubmatch(form, -1) {
					if ids[match[1]] {
						t.Errorf("duplicate control ID %q", match[1])
					}
					ids[match[1]] = true
				}
				first := regexp.MustCompile(`<button\b[^>]*>`).FindString(form)
				if !strings.Contains(first, `name="save_primary"`) || !strings.Contains(first, `formaction="/review/save-primary"`) {
					t.Errorf("unsafe default submit: %s", first)
				}
			}
		})
	}
}

func TestReviewMatchedAutoResultOrder(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.RecordingSearch = nil
	saveArrivalWebJob(t, f, j, false)
	// Seed a source-bound automatic result, as the background matcher would.
	tags := map[string][]string{}
	for _, key := range []string{"TITLE", "ARTIST", "ALBUM", "DISCNUMBER", "TRACKNUMBER"} {
		tags[key] = j.Proposed.Tags[key]
	}
	input, err := json.Marshal(struct {
		Source, SourceHash     string
		Duration               float64
		Tags                   map[string][]string
		Hints, Evidence, Audio any
	}{j.Source, j.SourceHash, j.Duration, tags, nil, nil, nil})
	if err != nil {
		t.Fatal(err)
	}
	token := fmt.Sprintf("%x", sha256.Sum256(input))
	var seq int
	var name, database string
	if err := f.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &database); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(database)), "input", j.Source))
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	witness := fmt.Sprintf("size=%d mtime=%d ctime=%d dev=%d ino=%d", info.Size(), info.ModTime().UnixNano(), stat.Ctim.Nano(), stat.Dev, stat.Ino)
	if _, err := f.db.Exec(`INSERT INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness) VALUES(?,?,?, ?,0,0,0,?)`, j.ID, token, "matched", `{"Status":"matched"}`, witness); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review?id=1", "", "")
	body := w.Body.String()
	primary, approval, manual := strings.Index(body, `id="metadata"`), strings.Index(body, `aria-label="Approval"`), strings.Index(body, `id="manual-match"`)
	if w.Code != http.StatusOK || !strings.Contains(body, "Catalogue match found") || primary < 0 || approval < primary || manual < approval || strings.Count(body, `id="manual-match"`) != 1 {
		t.Fatalf("matched review: status %d, primary=%d approval=%d manual=%d", w.Code, primary, approval, manual)
	}
	header := regexp.MustCompile(`(?s)<section class="track-head".*?</section>`).FindString(body)
	if !strings.Contains(header, `href="#metadata"`) || !strings.Contains(header, `href="#approval"`) || strings.Contains(body, "Check the listening copy and approve processing") {
		t.Error("matched review must retain header navigation without a duplicate matched-card link")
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
