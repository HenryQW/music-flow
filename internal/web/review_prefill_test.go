package web

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewPrefillKeepsSearchEvidenceSeparate(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	delete(f.job.Proposed.Tags, "TITLE")
	f.job.Proposed.Tags["DATE"] = []string{"2004-02"}
	f.job.Proposed.Tags["GENRE"] = []string{"Rhythm & Blues"}
	saveArrivalWebJob(t, f, f.job, false)
	page := f.request("GET", "/review?id=1", "", "")
	if !regexp.MustCompile(`<textarea\b[^>]*\bname="note"[^>]*\bid="approval-evidence"`).MatchString(page.Body.String()) {
		t.Fatal("optional identity note is not editable")
	}
	form := classicalApprovalForm(t, page.Body.String())
	if form.Get("TITLE") != "Synthetic" || form.Get("match_title") != "Saved <recording>" || form.Get("note") != "" {
		t.Fatalf("unexpected title %q, search %q, evidence %q", form.Get("TITLE"), form.Get("match_title"), form.Get("note"))
	}
	for key, value := range map[string]string{"date": "2004-02", "genre": "Rhythm &amp; Blues"} {
		page := f.request("GET", "/review/"+key+"?id=1", "", "")
		if page.Code != 200 || !strings.Contains(page.Body.String(), `name="`+key+`" value="`+value+`"`) {
			t.Fatalf("missing editable %s", key)
		}
	}
	form.Set("TITLE", "")
	form.Set("match_title", "Independent query")
	w := f.request("POST", "/approve", form.Encode(), "")
	if w.Code != 400 {
		t.Fatalf("incomplete approval: %d", w.Code)
	}
	retry := classicalApprovalForm(t, w.Body.String())
	if retry.Get("TITLE") != "" || retry.Get("match_title") != "Independent query" {
		t.Fatal("rejected edits replaced by defaults")
	}
	if w := f.request("POST", "/review/lyrics", form.Encode(), ""); w.Code != 303 {
		t.Fatalf("save cleared title: %d", w.Code)
	}
	page = f.request("GET", "/review?id=1", "", "")
	if classicalApprovalForm(t, page.Body.String()).Get("TITLE") != "" {
		t.Fatal("cleared title repopulated on reload")
	}
}

func TestReviewPrefillKeepsTitleEvidenceOutOfApproval(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{"11111111-1111-4111-8111-111111111111"}
	f.job.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{"22222222-2222-4222-8222-222222222222"}
	f.job.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{"33333333-3333-4333-8333-333333333333"}
	f.job.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
	f.job.Proposed.Tags["TRACKNUMBER"] = []string{"1/1"}
	f.job.Duration = 1
	ids := f.job.Proposed.Identifiers()
	e := flow.Evidence{Identifiers: ids, SourceHash: f.job.SourceHash, At: time.Now(), ReleaseID: ids.Release, RecordingID: ids.Recording, Disc: 1, Media: 1, Track: 1, Tracks: 1, Millis: 1000, Listed: true, TitleStructure: true, TrackTitle: "Reviewed title"}
	f.job.MusicBrainz = &e
	f.job.DraftTitle = &flow.TitleChoice{Evidence: e, Note: "Separate title evidence"}
	if problem := f.job.TitleProblem(); problem != "" {
		t.Fatal(problem)
	}
	saveArrivalWebJob(t, f, f.job, false)
	page := f.request("GET", "/review?id=1", "", "")
	if page.Code != 200 {
		t.Fatal(page.Code)
	}
	form := classicalApprovalForm(t, page.Body.String())
	if form.Get("title_note") != "Separate title evidence" || form.Get("note") != "" {
		t.Fatal("title evidence did not stay separate from identity approval")
	}
}

func TestReviewPrefillUsesOnlyCurrentSelectionNotes(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	selected := flow.Selection{SourceHash: f.job.SourceHash, Candidate: flow.Candidate{Store: "US", TrackID: 1, CollectionID: 2, Title: "Selected", Artist: "Selected artist"}}
	f.job.Selected = &selected
	f.job.DraftITunesTitle = &flow.ITunesTitleChoice{Selection: selected, Note: "Source booklet <title>"}
	f.job.DraftITunesArtist = &flow.ITunesArtistChoice{Selection: selected, Note: "Printed artist credits"}
	read := func() url.Values {
		saveArrivalWebJob(t, f, f.job, false)
		w := f.request("GET", "/review?id=1", "", "")
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return classicalApprovalForm(t, w.Body.String())
	}
	form := read()
	if form.Get("itunes_title_note") != "Source booklet <title>" || form.Get("itunes_artist_note") != "Printed artist credits" || form.Get("note") != "" {
		t.Fatal("saved field evidence did not stay with its decision")
	}
	selected.CollectionID++
	form = read()
	if form.Get("itunes_title_note") != "" || form.Get("itunes_artist_note") != "" {
		t.Fatal("different edition inherited evidence")
	}
}
