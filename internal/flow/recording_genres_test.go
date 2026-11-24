package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const genreTestID = "12345678-1234-4234-8234-123456789abc"

func genreReview(t *testing.T, s *Store) Job {
	t.Helper()
	return saveApprovalIdentity(t, s, identityApprovalReview(t, s, "synthetic-genre.flac", mbReleaseID, 1))
}

func genreBody(recording, genres string) string {
	return fmt.Sprintf(`{"id":%q,"genres":%s,"future":{"unchanged":"<evidence>"}}`, recording, genres)
}

func TestRecordingGenreConsentRetentionAndRetirement(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := genreReview(t, s)
	before := j
	files := recoveryFiles(t, s)
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock <tag>","count":7}]`, genreTestID))
	status := http.StatusOK
	calls := 0
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/ws/2/recording/"+before.RecordingObservation().Result.ID || r.URL.RawQuery != "inc=genres&fmt=json" {
			t.Errorf("unexpected request %s", r.URL)
		}
		response := recordingSearchResponse(body)
		response.StatusCode = status
		return response, nil
	})
	if s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), false) == nil || s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, "forged", true) == nil {
		t.Fatal("consent or binding bypassed")
	}
	if calls != 0 || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) {
		t.Fatal("refusal changed state or sent request")
	}
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	observed := j.RecordingObservation().GenreObservation
	if observed.Status != "observed" || len(observed.Preview.Genres) != 1 || observed.Preview.Genres[0].Name != "rock <tag>" || string(observed.Preview.Response) != body {
		t.Fatalf("bad observation: %+v", observed)
	}
	prior := observed.Preview
	if !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.Draft, before.Draft) || j.Approved != nil || j.Release != nil || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("observation changed metadata, identity authority, queue or files")
	}
	body = genreBody(j.RecordingObservation().Result.ID, `[]`)
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	observed = j.RecordingObservation().GenreObservation
	if observed.Status != "empty" || observed.Empty == nil || string(observed.Empty.Response) != body || !reflect.DeepEqual(prior, observed.Preview) {
		t.Fatal("empty result did not preserve separate prior evidence")
	}
	body = `{"id":"wrong","genres":[]}`
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err == nil {
		t.Fatal("wrong recording accepted")
	}
	j = jobAt(t, s, j.Source)
	observed = j.RecordingObservation().GenreObservation
	if observed.Status != "failed" || observed.Failure == "" || observed.Empty != nil || !reflect.DeepEqual(prior, observed.Preview) {
		t.Fatal("failure did not preserve separate prior evidence")
	}
	status = http.StatusNotFound
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err == nil {
		t.Fatal("missing recording accepted")
	}
	j = jobAt(t, s, j.Source)
	observed = j.RecordingObservation().GenreObservation
	if observed.Status != "failed" || !strings.Contains(observed.Failure, "requested recording identifier") || !reflect.DeepEqual(prior, observed.Preview) {
		t.Fatal("missing-recording failure implied identity or lost prior evidence")
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if j.RecordingObservation().GenreObservation.Status != "failed" || !reflect.DeepEqual(prior, j.RecordingObservation().GenreObservation.Preview) {
		t.Fatal("restart lost attempt or prior")
	}
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingObservation().GenreObservation != nil || j.RecordingIdentityDraft() != nil {
		t.Fatal("discard retained genre evidence")
	}
}

func TestRecordingGenreWireAndProtectedRewrite(t *testing.T) {
	for _, invalid := range []string{
		`{"id":"wrong","genres":[]}`,
		fmt.Sprintf(`{"id":%q,"genres":null}`, mbRecording),
		fmt.Sprintf(`{"id":%q,"genres":[],"GENRES":[]}`, mbRecording),
		fmt.Sprintf(`{"id":%q,"genres":[{"id":%q,"name":"x","NAME":"y"}]}`, mbRecording, genreTestID),
		fmt.Sprintf(`{"id":%q,"genres":[{"id":%q,"name":"\ud800"}]}`, mbRecording, genreTestID),
		fmt.Sprintf(`{"id":%q,"genres":[],"future":%q}`, mbRecording, strings.Repeat("x", maxRecordingGenreWireBytes)),
	} {
		if _, err := readRecordingGenres([]byte(invalid), mbRecording); err == nil {
			t.Fatalf("accepted invalid wire %.120s", invalid)
		}
	}
	for _, mutation := range []string{"duplicate", "null", "unknown", "summary", "hidden-parent", "identity-consent"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := genreReview(t, s)
			body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock"}]`, genreTestID))
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
			if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			switch mutation {
			case "duplicate":
				raw = strings.Replace(raw, `"GenreObservation":{`, `"GenreObservation":null,"genreobservation":{`, 1)
			case "null":
				raw = strings.Replace(raw, `"GenreObservation":{`, `"GenreObservation":null,"othergenre":{`, 1)
			case "unknown":
				raw = strings.Replace(raw, `"GenreObservation":{`, `"GenreObservation":{"Future":1,`, 1)
			case "summary":
				raw = strings.Replace(raw, `"Name":"rock"`, `"Name":"other"`, 1)
			case "hidden-parent":
				raw = raw[:len(raw)-1] + `,"recordingsearch":null}`
			case "identity-consent":
				p := j.RecordingSearch.Selected
				p.IdentityDraft.RecordingAt = time.Time{}
				a := AcceptedRecordingIdentity{RecordingIdentityDraft: *p.IdentityDraft, Result: p.Result, Revision: p.Revision, Inspection: p.Inspection}
				p.GenreObservation.Authority = a.Reference()
				bytes, err := json.Marshal(j)
				if err != nil {
					t.Fatal(err)
				}
				raw = string(bytes)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(j.ID); err == nil {
				t.Fatal("corrupt observation was readable")
			}
			j.RecordingSearch = nil
			if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("corrupt observation rewritten", err)
			}
			initial := []byte(fmt.Sprintf(`{"Members":[{"Before":%s,"After":%s}]}`, raw, raw))
			if err := checkInitialInspectionWires(initial); err == nil {
				t.Fatal("initial snapshot accepted corrupt observation")
			}
		})
	}
}

func TestRecordingGenreRejectsLateEvidenceAndRetiresOnApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := genreReview(t, s)
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock"}]`, genreTestID))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior := j.RecordingObservation().GenreObservation.Preview
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
			t.Error(err)
		}
		return recordingSearchResponse(body), nil
	})
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err == nil {
		t.Fatal("changed source accepted late result")
	}
	j = jobAt(t, s, j.Source)
	if p := j.RecordingObservation().GenreObservation; p.Status != "incomplete" || !reflect.DeepEqual(p.Preview, prior) {
		t.Fatal("late response changed saved observation")
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("synthetic source: "+j.Source), 0600); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, j, false)
	if j.RecordingSearch != nil || j.AcceptedRecordingIdentity == nil {
		t.Fatal("approval did not retire observation while retaining reviewed identity")
	}
}

func TestRecordingGenreLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := recordingRelationshipLinkTarget(t, s)
	j := genreReview(t, s)
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock"}]`, genreTestID))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior := j.RecordingSearch
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent synthetic exact identity evidence"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if linked.RecordingSearch != nil || linked.LinkPrior == nil || !reflect.DeepEqual(prior, linked.LinkPrior.Review.RecordingSearch) {
		t.Fatal("link lost or promoted the observation")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(prior, restored.RecordingSearch) {
		t.Fatal("cancellation lost observation")
	}
	if _, err := json.Marshal(restored); err != nil {
		t.Fatal(err)
	}
}

func TestRecordingGenreRefusesUnversionedEvidenceChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := genreReview(t, s)
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock"}]`, genreTestID))
	var changed string
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		current := recoveryBody(t, s, j.ID)
		changed = current[:len(current)-1] + `,"FutureEvidence":{"value":"preserve"}}`
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
			t.Error(err)
		}
		return recordingSearchResponse(body), nil
	})
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err == nil {
		t.Fatal("unversioned change accepted")
	}
	if calls != 1 || recoveryBody(t, s, j.ID) != changed {
		t.Fatal("late result rewrote changed raw evidence")
	}
}

func TestRecordingGenreMalformedQueueHoldAndJournal(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := genreReview(t, s)
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock"}]`, genreTestID))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Name":"rock"`, `"Name":"different"`, 1)
	raw = strings.Replace(raw, `"State":"review"`, `"State":"queued"`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	_, cause := s.Get(j.ID)
	if cause == nil || checkHeldObservationJournal(j.ID, raw, cause) != nil {
		t.Fatal("cannot inspect held journal safely", cause)
	}
	ambiguous := raw[:len(raw)-1] + `,"Pending":null}`
	if checkHeldObservationJournal(j.ID, ambiguous, cause) == nil {
		t.Fatal("ambiguous pending journal accepted")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("queue hold rewrote corrupted evidence")
	}
}

func TestRecordingGenreDifferentIdentityStillNeedsCurrentDraft(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprovalReview(t, s, "synthetic-different.flac", mbReleaseID, 1)
	approved := metadata()
	j.Approved, j.ApprovedSourceHash, j.NewIdentity = &approved, "earlier-source", j.SourceHash
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingGenreToken() != "" {
		t.Fatal("earlier approval granted observation authority")
	}
	j = saveApprovalIdentity(t, s, j)
	body := genreBody(j.RecordingObservation().Result.ID, `[]`)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingObservation().GenreObservation.Status != "empty" || j.ApprovedSourceHash != "earlier-source" {
		t.Fatal("current draft or previous approval changed")
	}
}

func TestRecordingGenreCapacityKeepsPrior(t *testing.T) {
	for _, room := range []int{5000, 15000} {
		t.Run(fmt.Sprintf("remaining-%d", room), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := genreReview(t, s)
			body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"rock"}]`, genreTestID))
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return recordingSearchResponse(body), nil })
			if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			prior := j.RecordingObservation().GenreObservation.Preview
			j.Message = ""
			base, err := json.Marshal(jobForSave(j))
			if err != nil {
				t.Fatal(err)
			}
			j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(base)-room)
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			body = fmt.Sprintf(`{"id":%q,"genres":[{"id":%q,"name":"new"}],"padding":%q}`, j.RecordingObservation().Result.ID, genreTestID, strings.Repeat("x", 20000))
			if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err == nil {
				t.Fatal("unsafe capacity accepted")
			}
			if room == 5000 {
				if calls != 1 || recoveryBody(t, s, j.ID) != raw {
					t.Fatal("admission refusal sent or changed evidence")
				}
			} else {
				j = jobAt(t, s, j.Source)
				if calls != 2 || j.RecordingObservation().GenreObservation.Status != "failed" || !reflect.DeepEqual(j.RecordingObservation().GenreObservation.Preview, prior) {
					t.Fatal("result overflow lost prior or failure")
				}
			}
		})
	}
}
