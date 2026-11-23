package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestReleaseDateObservationDisplay(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	p := f.job.RecordingSearch.Selected
	p.ReleaseDateObservation = &flow.ReleaseDateObservation{Source: f.job.Source, SourceHash: f.job.SourceHash, Release: mbRelease, Number: 1, InspectedAt: p.Inspection.Preview.At, Status: "ambiguous", Fields: []flow.ReleaseDateField{{Key: `"date"`, Value: `"<unsafe>"`}, {Key: `"DATE"`, Value: `"2020"`}}}
	p.Inspection.Status = "failed"
	body, err := json.Marshal(f.job)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), f.job.ID); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	for _, want := range []string{"Retained earlier observation", "MusicBrainz release date observation", "ambiguous", "&lt;unsafe&gt;", "2020", "not a date selection"} {
		if !strings.Contains(page, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(page, "<unsafe>") {
		t.Fatal("provider date was not escaped")
	}
}
