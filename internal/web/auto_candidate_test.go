package web

import (
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestAutoCandidateEligibility(t *testing.T) {
	const recording = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	itunes := flow.Candidate{Store: "US", CollectionID: 20, TrackID: 30, Title: "Song <title>", Artist: "Artist & band", Album: "Album"}
	search := &flow.RecordingSearch{Source: "sample.flac", SourceHash: "hash", ResultAt: time.Now(), Results: []flow.RecordingSearchResult{{ID: recording, Title: "Recording <title>", Artist: "Singer"}}}
	job := flow.Job{State: "review", Source: "sample.flac", SourceHash: "hash", Lookup: &flow.Lookup{SourceHash: "hash", At: time.Now(), Candidates: []flow.Candidate{itunes}}, RecordingSearch: search}
	for _, key := range []string{"iTunes:US:20:30", "MusicBrainz:" + recording} {
		if (Page{Job: job}).AutoCandidate(key).Target == "" {
			t.Errorf("current candidate %q unavailable", key)
		}
	}

	t.Run("unavailable actions retain identifiers", func(t *testing.T) {
		cases := []struct {
			name, key string
			modify    func(*flow.Job)
		}{
			{"wrong storefront", "iTunes:GB:20:30", func(*flow.Job) {}},
			{"wrong collection", "iTunes:US:21:30", func(*flow.Job) {}},
			{"stale lookup", "iTunes:US:20:30", func(j *flow.Job) { j.Lookup.SourceHash = "old" }},
			{"missing lookup time", "iTunes:US:20:30", func(j *flow.Job) { j.Lookup.At = time.Time{} }},
			{"ambiguous track", "iTunes:US:20:30", func(j *flow.Job) {
				j.Lookup.Candidates = append(j.Lookup.Candidates, flow.Candidate{TrackID: 30, Store: "GB", CollectionID: 21})
			}},
			{"already chosen", "iTunes:US:20:30", func(j *flow.Job) {
				j.Selected = &flow.Selection{Candidate: itunes, CollectionAlbum: "Album", SourceHash: "hash", UniqueTrack: true}
			}},
			{"stale recording", "MusicBrainz:" + recording, func(j *flow.Job) { j.RecordingSearch.SourceHash = "old" }},
			{"ambiguous recording", "MusicBrainz:" + recording, func(j *flow.Job) {
				j.RecordingSearch.Results = append(j.RecordingSearch.Results, j.RecordingSearch.Results[0])
			}},
			{"closed review", "MusicBrainz:" + recording, func(j *flow.Job) { j.State = "published" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				j := job
				lookup := *job.Lookup
				lookup.Candidates = append([]flow.Candidate(nil), lookup.Candidates...)
				j.Lookup = &lookup
				recordings := *job.RecordingSearch
				recordings.Results = append([]flow.RecordingSearchResult(nil), recordings.Results...)
				j.RecordingSearch = &recordings
				tc.modify(&j)
				got := (Page{Job: j}).AutoCandidate(tc.key)
				if got.Target != "" {
					t.Fatalf("got %+v", got)
				}
			})
		}
	})
}
