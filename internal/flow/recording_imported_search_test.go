package flow

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestImportedRecordingSearch(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.Proposed.Tags["MusicBrainz Track Id"] = []string{strings.ToUpper(id)}
	j.Proposed.Tags["SPOTIFY_TRACKID"] = []string{"unrelated"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	original := j.Proposed
	calls := 0
	body := recordingSearchBody
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Query().Get("query") != `rid:"`+id+`"` || r.URL.Query().Get("limit") != "25" {
			t.Error("unexpected query", r.URL)
		}
		return recordingSearchResponse(body), nil
	})
	draft := map[string]string{"TITLE": "", "ARTIST": "", "ALBUM": "Review album", NoteField: "unapproved note"}
	if _, err := s.SearchImportedRecording(t.Context(), j.ID, j.Revision, j.SourceHash, id, draft); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RecordingSearch.Status != "results" || j.RecordingSearch.ResultMethod != "imported recording identifier" || j.Shown("TITLE") != "" || j.Shown("ARTIST") != "" || j.Shown("ALBUM") != "Review album" || j.DraftNote != "unapproved note" || !reflect.DeepEqual(j.Proposed, original) || j.AcceptedRecordingIdentity != nil || j.InitialReview != nil || j.Approved != nil || j.Pending != nil || j.State != "review" || len(s.queued) != 0 {
		t.Fatal("unexpected state", j.RecordingSearch)
	}
	token := j.RecordingSearch.ResultToken()
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, token+":"+id, draft); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	selected := j.RecordingSearch.Selected
	if selected == nil || j.AcceptedRecordingIdentity != nil || j.Approved != nil || j.Pending != nil || j.InitialReview != nil || !reflect.DeepEqual(j.Proposed, original) {
		t.Fatal("selection changed approval or imported metadata")
	}
	body = strings.Replace(recordingSearchBody, id, "22222222-2222-4222-8222-222222222222", 1)
	if _, err := s.SearchImportedRecording(t.Context(), j.ID, j.Revision, j.SourceHash, id, draft); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RecordingSearch.Status != "failed" || j.RecordingSearch.ResultToken() != token || !reflect.DeepEqual(j.RecordingSearch.Selected, selected) {
		t.Fatal("prior evidence lost", j.RecordingSearch)
	}
	if calls != 2 {
		t.Fatal("unexpected requests", calls)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("unapproved work ran", err)
	}
}

func TestImportedRecordingSearchBoundaries(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	for _, trial := range []struct {
		name                      string
		tags                      map[string][]string
		stale, changed, staleHash bool
	}{
		{"other provider", map[string][]string{"SPOTIFY_TRACKID": {id}}, false, false, false},
		{"release track", map[string][]string{"MUSICBRAINZ_RELEASETRACKID": {id}}, false, false, false},
		{"multiple values", map[string][]string{"MUSICBRAINZ_TRACKID": {id, id}}, false, false, false},
		{"duplicate aliases", map[string][]string{"MUSICBRAINZ_TRACKID": {id}, "MusicBrainz Track Id": {id}}, false, false, false},
		{"conflicting aliases", map[string][]string{"MUSICBRAINZ_TRACKID": {id}, "MusicBrainz Track Id": {"22222222-2222-4222-8222-222222222222"}}, false, false, false},
		{"punctuation alias", map[string][]string{"MUSICBRAINZ_TRACKID": {id}, "MUSICBRAINZ-TRACK-ID": {id}}, false, false, false},
		{"unicode alias", map[string][]string{"MUSICBRAINZ_TRACKID": {id}, "MUSICBRAINZ_界TRACKID": {id}}, false, false, false},
		{"confusable alias", map[string][]string{"MUSICBRAINZ_TRACKID": {id}, "MUSICBRAINZ_TRАCKID": {id}}, false, false, false},
		{"fullwidth alias", map[string][]string{"MUSICBRAINZ_TRACKID": {id}, "ＭＵＳＩＣＢＲＡＩＮＺ＿ＴＲＡＣＫＩＤ": {id}}, false, false, false},
		{"invalid value", map[string][]string{"MUSICBRAINZ_TRACKID": {id + `" OR *:*`}}, false, false, false},
		{"stale revision", map[string][]string{"MUSICBRAINZ_TRACKID": {id}}, true, false, false},
		{"changed source", map[string][]string{"MUSICBRAINZ_TRACKID": {id}}, false, true, false},
		{"stale hash", map[string][]string{"MUSICBRAINZ_TRACKID": {id}}, false, false, true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			for k, v := range trial.tags {
				j.Proposed.Tags[k] = v
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				return recordingSearchResponse(recordingSearchBody), nil
			})
			if trial.changed {
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			rev := j.Revision
			if trial.stale {
				rev--
			}
			hash := j.SourceHash
			if trial.staleHash {
				hash = "old"
			}
			if _, err := s.SearchImportedRecording(t.Context(), j.ID, rev, hash, id, nil); err == nil {
				t.Fatal("invalid input accepted")
			}
			current := mustJob(t, s)
			if calls != 0 || current.RecordingSearch != nil || current.Revision != j.Revision {
				t.Fatal("rejected request changed state", calls)
			}
		})
	}
}

func TestImportedRecordingSearchConcurrentWriterDuringStart(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{id}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var external string
	_, err = s.beginReviewExact(j.ID, j.Revision, nil, func(current *Job) error {
		if current.ImportedRecordingID() != id {
			t.Fatal("unexpected consented identifier")
		}
		var body string
		if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
			t.Fatal(err)
		}
		var edited Job
		if err := json.Unmarshal([]byte(body), &edited); err != nil {
			t.Fatal(err)
		}
		edited.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{"22222222-2222-4222-8222-222222222222"}
		edited.DraftNote = "other writer's evidence"
		bytes, err := json.Marshal(edited)
		if err != nil {
			t.Fatal(err)
		}
		external = string(bytes)
		if _, err := other.Exec("UPDATE jobs SET body=? WHERE id=?", external, j.ID); err != nil {
			t.Fatal(err)
		}
		return nil
	})
	if err == nil {
		t.Fatal("overwrote a concurrent writer after consent validation")
	}
	var got string
	if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&got); e != nil || got != external {
		t.Fatal("external writer was not preserved", e)
	}
}

func TestImportedRecordingSearchConcurrentWriterDuringRequest(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{id}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var external string
	calls := 0
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		var body string
		if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
			t.Fatal(err)
		}
		var edited Job
		if err := json.Unmarshal([]byte(body), &edited); err != nil {
			t.Fatal(err)
		}
		edited.DraftNote = "other writer's evidence"
		edited.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{"22222222-2222-4222-8222-222222222222"}
		bytes, err := json.Marshal(edited)
		if err != nil {
			t.Fatal(err)
		}
		external = string(bytes)
		if _, err := other.Exec("UPDATE jobs SET body=? WHERE id=?", external, j.ID); err != nil {
			t.Fatal(err)
		}
		return recordingSearchResponse(recordingSearchBody), nil
	})
	_, err = s.SearchImportedRecording(t.Context(), j.ID, j.Revision, j.SourceHash, id, nil)
	if err == nil || calls != 1 {
		t.Fatalf("concurrent change accepted: calls=%d error=%v", calls, err)
	}
	var got string
	if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&got); e != nil || got != external {
		t.Fatal("external writer was not preserved", e)
	}
}

func TestImportedRecordingSearchAttemptAndRetainedResultIdentifiers(t *testing.T) {
	const first = "11111111-1111-4111-8111-111111111111"
	const second = "22222222-2222-4222-8222-222222222222"
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{first}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	body := recordingSearchBody
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if _, err := s.SearchImportedRecording(t.Context(), j.ID, j.Revision, j.SourceHash, first, nil); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RecordingSearch.ImportedID != first || j.RecordingSearch.ResultImportedID != first {
		t.Fatal("successful result lacks identifier", j.RecordingSearch)
	}
	token := j.RecordingSearch.ResultToken()
	j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{second}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, trial := range []struct{ body, status string }{
		{`{"count":0,"offset":0,"recordings":[]}`, "empty"},
		{`{"count":1,"offset":0,"recordings":[{"id":"invalid","title":"wrong"}]}`, "failed"},
	} {
		body = trial.body
		if _, err := s.SearchImportedRecording(t.Context(), j.ID, j.Revision, j.SourceHash, second, nil); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		p := j.RecordingSearch
		if p.Status != trial.status || p.ImportedID != second || p.ResultImportedID != first || p.ResultToken() != token {
			t.Fatal("attempt or retained result lost provenance", p)
		}
	}
}

func TestImportedRecordingSearchConcurrentWriterBeforeResultSave(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	job := recordingSearchJob(t, s)
	current, body, err := s.getWithBody(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	changed := current
	changed.DraftNote = "new evidence after result check"
	bytes, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec("UPDATE jobs SET body=? WHERE id=?", string(bytes), job.ID); err != nil {
		t.Fatal(err)
	}
	current.RecordingSearch = &RecordingSearch{Status: "empty"}
	if err := s.saveIfBody(&current, body); err == nil {
		t.Fatal("stale result save overwrote a concurrent writer")
	}
	var saved string
	if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", job.ID).Scan(&saved); err != nil || saved != string(bytes) {
		t.Fatal("concurrent evidence changed", err)
	}
}
