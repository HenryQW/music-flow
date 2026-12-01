package web

import (
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewSourcesCompareAndRerender(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Selected = &flow.Selection{SourceHash: j.SourceHash, Candidate: flow.Candidate{Store: "HK", TrackID: 42, CollectionID: 7, Title: "Imported", Artist: "Artist", Album: "Other album", Disc: 1, Discs: 1, Track: 1, Tracks: 4, TrackURL: "https://music.apple.com/track"}, AlbumArtist: ""}
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash, Candidates: []flow.Candidate{{Store: "HK", TrackID: 42, CollectionID: 7, Title: "Changed title", Artist: "Artist"}}}
	if j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("fixture must contain a stale selection")
	}
	saveArrivalWebJob(t, f, j, false)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, want := range []string{"iTunes: 3 of 5 comparable values agree", "File and iTunes differ", "iTunes value missing", "1/3", "1/4", "Track in Apple Music", "<legend>Album position</legend>", `name="DISCNUMBER"`, `name="TRACKNUMBER"`} {
		if !strings.Contains(page, want) {
			t.Errorf("review missing %q", want)
		}
	}
	form := classicalApprovalForm(t, page)
	form.Set("TITLE", "Edited title")
	form.Set("TRACKNUMBER", "bad")
	response := f.request("POST", "/approve", form.Encode(), "")
	if response.Code != 400 {
		t.Fatalf("invalid position accepted: %d", response.Code)
	}
	page = response.Body.String()
	for _, want := range []string{`data-saved-value="Imported"`, `data-saved-origin="Imported"`, `data-default-value="Imported"`, `data-default-origin="Imported"`, `>Edited title</textarea>`} {
		if !strings.Contains(page, want) {
			t.Errorf("rerender missing %q", want)
		}
	}
	if !strings.Contains(page, "iTunes: 3 of 5 comparable values agree (saved selection)") || !strings.Contains(page, "iTunes saved selection</th>") {
		t.Fatal("comparison must identify retained selection")
	}
}

func TestReviewSourcesSavedOriginAndMissingCandidate(t *testing.T) {
	j := flow.Job{State: "review", Source: "file.flac", SourceHash: "new", Approved: &flow.Metadata{Tags: map[string][]string{"TITLE": {"Saved"}, "ARTIST": {"Credit"}}}, FieldSources: map[string]string{"TITLE": "manual"}, Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"File"}}}}
	got := fields(j, nil)
	if got[0].Origin != "Your edit" || got[1].Origin != "Saved approval, origin unknown" || got[1].Comparison != "File tag missing" {
		t.Fatalf("saved origins or missing file: %#v", got)
	}
	got = fields(j, map[string]string{"TITLE": "New"})
	if got[0].Origin != "Your edit" || got[0].Proposed != "New" {
		t.Fatalf("submitted edit lost: %#v", got[0])
	}
}

func TestReviewSourcesOriginBaselines(t *testing.T) {
	j := flow.Job{State: "review", Source: "file.flac", SourceHash: "current", Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Default"}}}, Draft: map[string]string{"TITLE": "Manual"}}
	for _, tc := range []struct{ value, origin string }{
		{"Manual", "Your edit"}, {"Default", "Imported"}, {"Other", "Your edit"},
	} {
		f := fields(j, map[string]string{"TITLE": tc.value})[0]
		if f.Origin != tc.origin || f.SavedValue != "Manual" || f.SavedOrigin != "Your edit" || f.DefaultValue != "Default" || f.DefaultOrigin != "Imported" {
			t.Fatalf("submitted %q: %#v", tc.value, f)
		}
	}
	j.Draft["TITLE"] = "Default"
	f := fields(j, map[string]string{"TITLE": "Default"})[0]
	if f.Origin != "Your edit" || f.SavedOrigin != "Your edit" || f.DefaultOrigin != "Imported" {
		t.Fatalf("same-text manual origin lost: %#v", f)
	}
	j.Draft = nil
	j.Proposed.Tags["TITLE"] = nil
	f = fields(j, map[string]string{"TITLE": ""})[0]
	if f.Origin != "Your edit" || f.DefaultOrigin != "Your edit" {
		t.Fatalf("cleared filename title must be manual: %#v", f)
	}
	f = fields(j, map[string]string{"TITLE": "file"})[0]
	if f.Origin != "Your edit" {
		t.Fatalf("submitted filename suggestion becomes manual: %#v", f)
	}
}

func TestReviewSourcesBlankCredits(t *testing.T) {
	j := flow.Job{State: "review", SourceHash: "current", Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Same"}, "ARTIST": {"", ""}, "ALBUM": {" A "}}}, Selected: &flow.Selection{SourceHash: "current", Candidate: flow.Candidate{Title: "Same", Artist: "\n", Album: "A"}}}
	p := Page{Job: j, Fields: fields(j, nil)}
	p.sourceSummary()
	if p.SourceSummary != "iTunes: 1 of 2 comparable values agree (saved selection)" || p.Fields[1].Comparison != "File tag and iTunes value missing" || p.Fields[2].Comparison != "File and iTunes differ" {
		t.Fatalf("blank credits or exact comparison: %q %#v", p.SourceSummary, p.Fields)
	}
}
func TestReviewSourcesUsesCurrentCandidateAndMissingPosition(t *testing.T) {
	j := flow.Job{State: "review", SourceHash: "current", Proposed: flow.Metadata{Tags: map[string][]string{"ARTIST": {"File artist"}, "DISCNUMBER": {"1/1"}}}, Selected: &flow.Selection{SourceHash: "current", Candidate: flow.Candidate{Artist: "Current artist"}}, DraftITunesArtist: &flow.ITunesArtistChoice{Selection: flow.Selection{Candidate: flow.Candidate{Artist: "Earlier artist"}}}}
	got := fields(j, nil)
	if got[1].Catalogue != "Current artist" || got[1].Comparison != "File and iTunes differ" || got[4].Catalogue != "" || got[4].Comparison != "iTunes value missing" {
		t.Fatalf("stale candidate or invented position: %#v", got)
	}
}
