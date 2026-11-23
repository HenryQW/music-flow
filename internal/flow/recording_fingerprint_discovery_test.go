package flow

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFingerprintRecordingDiscovery(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	const first = "11111111-1111-4111-8111-111111111111"
	const second = "22222222-2222-4222-8222-222222222222"
	j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Failure: "later attempt failed", Results: []Match{{Recordings: []string{first, second, first}}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	calls := 0
	body := recordingSearchBody
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		if got, want := r.URL.Query().Get("query"), `rid:"`+first+`" OR rid:"`+second+`"`; got != want || r.URL.Query().Get("limit") != "25" {
			t.Errorf("query %q, want %q", got, want)
		}
		return recordingSearchResponse(body), nil
	})
	draft := map[string]string{"TITLE": "", "ARTIST": "", NoteField: "unapproved"}
	if _, err := s.SearchFingerprintRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, draft); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	p := j.RecordingSearch
	if p.Status != "results" || p.ResultMethod != "saved fingerprint identifiers" || len(p.Results) != 1 || p.Results[0].ID != first || j.Approved != nil || j.Pending != nil || j.State != "review" || len(s.queued) != 0 {
		t.Fatal("wrong discovery or authority", p)
	}
	token := p.ResultToken()
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, token+":"+first, nil); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	selected := j.RecordingSearch.Selected
	for _, trial := range []struct{ response, status string }{
		{`{"count":0,"offset":0,"recordings":[]}`, "empty"},
		{strings.Replace(recordingSearchBody, first, "33333333-3333-4333-8333-333333333333", 1), "failed"},
		{`{`, "failed"},
	} {
		body = trial.response
		if _, err := s.SearchFingerprintRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, draft); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if j.RecordingSearch.Status != trial.status || j.RecordingSearch.ResultToken() != token || !reflect.DeepEqual(j.RecordingSearch.Selected, selected) {
			t.Fatal("attempt replaced saved result or selection", j.RecordingSearch)
		}
	}
	if calls != 4 {
		t.Fatal("unexpected calls", calls)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("unapproved work ran", err)
	}
}

func TestFingerprintDiscoveryKeepsEarlierSearch(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	const id = "11111111-1111-4111-8111-111111111111"
	j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{id}}}}
	j.RecordingSearch = &RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, ResultTitle: "Old title", ResultArtist: "Old artist", ResultAt: time.Now(), Results: []RecordingSearchResult{{ID: id, Title: "Old result"}}}
	token := j.RecordingSearch.ResultToken()
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
	})
	if _, err := s.SearchFingerprintRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RecordingSearch.Status != "empty" || j.RecordingSearch.ResultToken() != token || j.RecordingSearch.ResultMethod != "" {
		t.Fatal("earlier list changed", j.RecordingSearch)
	}
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, token+":"+id, nil); err != nil {
		t.Fatal("earlier list cannot be selected", err)
	}
}

func TestFingerprintRecordingDiscoveryBoundaries(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	for _, trial := range []string{"missing", "stale fingerprint", "missing time", "invalid ID", "too many", "stale revision", "stale source", "changed bytes", "during response", "review changed", "lookup forbidden"} {
		t.Run(trial, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now(), Results: []Match{{Recordings: []string{id}}}}
			switch trial {
			case "missing":
				j.AcoustID = nil
			case "stale fingerprint":
				j.AcoustID.SourceHash = "old"
			case "missing time":
				j.AcoustID.At = time.Time{}
			case "invalid ID":
				j.AcoustID.Results[0].Recordings = []string{`x" OR *:*`}
			case "lookup forbidden":
				j.State = "skipped"
			case "too many":
				for i := 0; i < 26; i++ {
					j.AcoustID.Results[0].Recordings = append(j.AcoustID.Results[0].Recordings, fmt.Sprintf("%08x-1111-4111-8111-111111111111", i))
				}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if trial == "review changed" {
					current := mustJob(t, s)
					if err := s.SaveDraft(j.ID, current.Revision, map[string]string{NoteField: "newer review"}); err != nil {
						t.Error(err)
					}
				}
				if trial == "during response" {
					return &http.Response{StatusCode: 200, Body: relationshipResponseBody{strings.NewReader(recordingSearchBody), func() {
						if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
							t.Error(err)
						}
					}}}, nil
				}
				return recordingSearchResponse(recordingSearchBody), nil
			})
			rev, hash := j.Revision, j.SourceHash
			if trial == "stale revision" {
				rev--
			}
			if trial == "stale source" {
				hash = "old"
			}
			if trial == "changed bytes" {
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.SearchFingerprintRecordings(t.Context(), j.ID, rev, hash, nil); err == nil {
				t.Fatal("invalid evidence accepted")
			}
			current := mustJob(t, s)
			if trial == "during response" || trial == "review changed" {
				if calls != 1 || current.RecordingSearch == nil || current.RecordingSearch.Status != "incomplete" {
					t.Fatal("stale response saved", calls, current.RecordingSearch)
				}
			} else if calls != 0 || current.RecordingSearch != nil || current.Revision != j.Revision {
				t.Fatal("rejected request changed state or sent request", calls, current.RecordingSearch)
			}
		})
	}
}
