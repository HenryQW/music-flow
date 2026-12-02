package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestAutoCandidateLinks(t *testing.T) {
	const recording = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	itunes := flow.Candidate{Store: "US", CollectionID: 20, TrackID: 30, Title: "Song <title>", Artist: "Artist & band", Album: "Album"}
	search := &flow.RecordingSearch{Source: "sample.flac", SourceHash: "hash", ResultAt: time.Now(), Results: []flow.RecordingSearchResult{{ID: recording, Title: "Recording <title>", Artist: "Singer"}}}
	job := flow.Job{State: "review", Source: "sample.flac", SourceHash: "hash", Lookup: &flow.Lookup{SourceHash: "hash", At: time.Now(), Candidates: []flow.Candidate{itunes}}, RecordingSearch: search}
	page := Page{Job: job, AutoMatch: flow.AutoMatchResult{Status: "exhausted", Candidates: []string{"iTunes:US:20:30", "MusicBrainz:" + recording, "iTunes:GB:20:30", "MusicBrainz:unknown"}}}
	tmpl, err := template.ParseFiles("templates/auto_match.html")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := tmpl.ExecuteTemplate(&out, "auto-match-result", page); err != nil {
		t.Fatal(err)
	}
	body := out.String()
	for _, want := range []string{`<a href="#choose-30">iTunes: Song &lt;title&gt; · Artist &amp; band</a>`, `<a href="#recording-pick-` + recording + `">MusicBrainz: Recording &lt;title&gt; · Singer</a>`, `<li>iTunes:GB:20:30</li>`, `<li>MusicBrainz:unknown</li>`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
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
				if got.Target != "" || got.Label != tc.key {
					t.Fatalf("got %+v", got)
				}
			})
		}
	})
}

func TestAutoCandidateReviewTargets(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash, At: time.Now(), Candidates: []flow.Candidate{{Store: "US", CollectionID: 20, TrackID: 30, Title: "Song", Artist: "Artist", Album: "Album"}}}
	saveArrivalWebJob(t, f, j, false)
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
	result, err := json.Marshal(flow.AutoMatchResult{Status: "retry", Candidates: []string{"iTunes:US:20:30", "MusicBrainz:" + mbRecording}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness) VALUES(?,?,?,?,0,0,0,'')`, j.ID, fmt.Sprintf("%x", sha256.Sum256(input)), "retry", result); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review?id=1", "", "")
	body := w.Body.String()
	for _, want := range []string{`href="#choose-30"`, `id="choose-30"`, `href="#recording-pick-` + mbRecording + `"`, `id="recording-pick-` + mbRecording + `"`} {
		if w.Code != 200 || !strings.Contains(body, want) {
			t.Errorf("review status %d missing %q", w.Code, want)
		}
	}
}
