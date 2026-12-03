package web

import (
	"net/http"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReviewITunesFieldsRequireIndependentEvidence(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Selected = &flow.Selection{SourceHash: j.SourceHash, At: time.Now().UTC(), UniqueTrack: true, Candidate: flow.Candidate{Store: "HK", CollectionID: 7, TrackID: 42, Title: "Other title", Artist: "Other artist", Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000}}
	saveArrivalWebJob(t, f, j, false)
	w := f.request("GET", "/review?id=1", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("review: %d", w.Code)
	}
	body := w.Body.String()
	current, err := f.store.Get(1)
	if err != nil || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil {
		t.Fatal("viewing review created authority")
	}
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
