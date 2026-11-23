package flow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTracklistEvidenceRejectsAmbiguousAndStale(t *testing.T) {
	at := time.Now().UTC()
	var response struct {
		Results []itunesResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(twoSongCollection), &response); err != nil {
		t.Fatal(err)
	}
	c, ok := candidate(response.Results[1], "HK")
	if !ok {
		t.Fatal("invalid synthetic song")
	}
	selected := Selection{Candidate: c, CollectionAlbum: c.Album, AlbumArtist: "Album artist", SourceHash: "synthetic-hash", At: at, Total: 2, UniqueTrack: true}
	j := Job{State: "review", Source: "synthetic.flac", SourceHash: selected.SourceHash, Selected: &selected}
	j.CollectionObservation = &ITunesCollectionObservation{
		Attempt:  ITunesCollectionAttempt{Source: j.Source, SourceHash: j.SourceHash, ReviewRevision: 1, Number: 1, Store: c.Store, CollectionID: c.CollectionID, TrackID: c.TrackID, At: at, Status: "observed; completeness not established"},
		Retained: &ITunesCollectionSnapshot{Source: j.Source, SourceHash: j.SourceHash, ReviewRevision: 1, Selection: selected, At: at, Wire: collectionWireBytes(twoSongCollection)},
	}
	id := func(n int) string { return fmt.Sprintf("%08d-0000-4000-8000-%012d", n, n) }
	result := RecordingSearchResult{ID: id(1), Title: "Recording"}
	j.RecordingSearch = &RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, ResultAt: at, Results: []RecordingSearchResult{result}}
	layout := ReleaseLayout{Release: id(2), Media: 1, Positions: []LayoutPosition{
		{Disc: 1, Track: 1, Tracks: 2, ReleaseTrack: id(3), Recording: result.ID, Title: "First"},
		{Disc: 1, Track: 2, Tracks: 2, ReleaseTrack: id(4), Recording: result.ID, Title: "Second"},
	}}
	j.RecordingSearch.Selected = &RecordingObservation{Source: j.Source, SourceHash: j.SourceHash, ListToken: j.RecordingSearch.ResultToken(), Result: result, At: at, Inspection: RecordingInspection{Number: 1, Release: layout.Release, Status: "observed", AttemptedAt: at, Preview: &RecordingReleaseObservation{Number: 1, Layout: layout, At: at}}}
	baseline, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	testCases := []struct {
		name   string
		change func(*Job)
	}{
		{"duplicate MusicBrainz position", func(j *Job) { j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[1].Track = 1 }},
		{"duplicate iTunes position", func(j *Job) {
			p := j.CollectionObservation.Retained
			p.Wire = []byte(strings.Replace(string(p.Wire), `"trackNumber":2`, `"trackNumber":1`, 1))
		}},
		{"missing iTunes position", func(j *Job) {
			p := j.CollectionObservation.Retained
			p.Wire = []byte(strings.Replace(string(p.Wire), `"trackNumber":2,`, "", 1))
		}},
		{"earlier MusicBrainz attempt", func(j *Job) { j.RecordingSearch.Selected.Inspection.Number++ }},
		{"failed iTunes retry", func(j *Job) { j.CollectionObservation.Attempt.Status = "failed" }},
		{"changed selected song", func(j *Job) { j.Selected.TrackID++ }},
	}
	if got, err := tracklistEvidence(j); err != nil || len(got.MusicBrainz) != 2 || len(got.ITunes) != 2 || got.ITunes[1].Duration != "Unknown" {
		t.Fatal("valid independent observations", got, err)
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var changed Job
			if err := json.Unmarshal(baseline, &changed); err != nil {
				t.Fatal(err)
			}
			tc.change(&changed)
			if _, err := tracklistEvidence(changed); err == nil {
				t.Fatal("ambiguous or stale evidence displayed")
			}
		})
	}
}
