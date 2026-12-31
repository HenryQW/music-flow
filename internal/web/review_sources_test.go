package web

import (
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestRejectedApprovalRetainsSourceAndEditedTitle(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Selected = &flow.Selection{SourceHash: j.SourceHash, Candidate: flow.Candidate{Store: "HK", TrackID: 42, CollectionID: 7, Title: "Imported", Artist: "Artist", Album: "Other album", Disc: 1, Discs: 1, Track: 1, Tracks: 4, TrackURL: "https://music.apple.com/track"}, AlbumArtist: ""}
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash, Candidates: []flow.Candidate{{Store: "HK", TrackID: 42, CollectionID: 7, Title: "Changed title", Artist: "Artist"}}}
	if j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("fixture must contain a stale selection")
	}
	saveArrivalWebJob(t, f, j, false)
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	form := classicalApprovalForm(t, page)
	form.Set("TITLE", "Edited title")
	form.Set("TRACKNUMBER", "bad")
	response := f.request("POST", "/approve", form.Encode(), "")
	if response.Code != 400 {
		t.Fatalf("invalid position accepted: %d", response.Code)
	}
	page = response.Body.String()
	for _, want := range []string{`data-saved-value="Imported"`, `data-saved-origin="From the file"`, `data-default-value="Imported"`, `data-default-origin="From the file"`, `>Edited title</textarea>`} {
		if !strings.Contains(page, want) {
			t.Errorf("rerender missing %q", want)
		}
	}
	if !strings.Contains(page, "iTunes: 3 of 5 comparable values agree (saved selection)") || !strings.Contains(page, "iTunes saved selection</th>") {
		t.Fatal("comparison must identify retained selection")
	}
	current, err := f.store.Get(j.ID)
	if err != nil || current.Approved != nil || current.Selected == nil || current.Selected.Title != "Imported" {
		t.Fatal("rejected approval changed the saved selection or approved metadata", err)
	}
}
