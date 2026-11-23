package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func releaseLinksBody() string {
	return fmt.Sprintf(`{"id":%q,"relations":[{"target-type":"url","type":"streaming","url":{"resource":"https://music.apple.com/gb/album/1636365498"}},{"target-type":"url","type":"purchase for download","url":{"resource":"https://music.apple.com/gb/album/1636365498"}},{"target-type":"url","type":"other <unsafe>","url":{"resource":"https://music.apple.com.evil.test/gb/album/12"}}]}`, mbReleaseID)
}

func TestRecordingReleaseLinksObservation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	before := j
	files := recoveryFiles(t, s)
	body := " \n" + strings.Replace(releaseLinksBody(), `"type":"streaming"`, `"type":"streaming","direction":"backward","id":"relationship-id","begin":"2001-02-03","attributes":["live"],"future":{"value":"<unsafe>","escaped":"\\u0041"}`, 1) + "\n "
	calls := 0
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/ws/2/release/"+mbReleaseID || r.URL.Query().Get("inc") != "url-rels" || r.URL.Query().Get("fmt") != "json" || len(r.URL.Query()) != 2 {
			t.Errorf("unexpected request %s", r.URL)
		}
		return recordingSearchResponse(body), nil
	})
	token := j.RecordingObservation().ReleaseLinksToken()
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, token, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, "forged", true); err == nil {
		t.Fatal("forged binding accepted")
	}
	got, _ := s.Get(j.ID)
	if calls != 0 || !reflect.DeepEqual(before, got) {
		t.Fatal("refusal changed state or sent request")
	}
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, token, true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	p := j.RecordingObservation().ReleaseLinks
	if calls != 1 || p.Status != "observed" || p.Preview.Release != mbReleaseID || len(p.Preview.Links) != 2 || p.Preview.Other != 1 || p.Preview.Links[0].Store != "GB" || p.Preview.Links[0].Collection != "1636365498" {
		t.Fatalf("bad observation: %+v", p)
	}
	if p.Preview.Native == nil || string(p.Preview.Native.Response) != body || p.Preview.Native.Source != before.Source || p.Preview.Native.SourceHash != before.SourceHash || p.Preview.Native.Selection != before.RecordingObservation().token() || p.Preview.Native.RequestRevision != before.Revision || p.Preview.Native.Attempt != 1 || p.Preview.Native.ConsentedAt.IsZero() {
		t.Fatal("native response or request binding was not retained exactly")
	}
	if !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.Draft, before.Draft) || j.Approved != nil || j.Selected != nil || j.Release != nil || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("observation changed authority, metadata or files")
	}
	prior := p.Preview
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"id":"bad","relations":[]}`), nil
	})
	failure := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true)
	if failure == nil {
		t.Fatal("wrong release accepted")
	}
	j, _ = s.Get(j.ID)
	p = j.RecordingObservation().ReleaseLinks
	if p.Status != "failed" || p.Failure != failure.Error() || !reflect.DeepEqual(p.Preview, prior) {
		t.Fatal("failure lost earlier observation or its reason")
	}
	s.Close()
	s = reopen()
	j, _ = s.Get(j.ID)
	if p = j.RecordingObservation().ReleaseLinks; p.Failure != failure.Error() || !reflect.DeepEqual(p.Preview, prior) {
		t.Fatal("restart lost observation or failure reason")
	}
}

func TestRecordingReleaseLinksFirstFailureIsVisible(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		r := recordingSearchResponse(`{}`)
		r.StatusCode = http.StatusNotFound
		return r, nil
	})
	failure := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true)
	if failure == nil {
		t.Fatal("missing release was accepted")
	}
	j, _ = s.Get(j.ID)
	attempt := j.RecordingObservation().ReleaseLinks
	if attempt.Status != "failed" || attempt.Failure != failure.Error() || attempt.Preview != nil || strings.Contains(attempt.Failure, "earlier observation") {
		t.Fatalf("first failure was misreported: %+v", attempt)
	}
}

func TestRecordingReleaseLinksResponseBoundaries(t *testing.T) {
	valid := releaseLinksBody()
	for _, body := range []string{
		strings.Replace(valid, `"relations":[`, `"relations":null,"RELATIONS":[`, 1),
		strings.Replace(valid, `"resource":`, `"resource":"https://evil.test","RESOURCE":`, 1),
		strings.Replace(valid, `"type":"streaming"`, `"type":"\ud800"`, 1),
		strings.Replace(valid, `"id":`, `"id":"bad","ID":`, 1),
		strings.Replace(valid, `"type":"streaming"`, `"type":"streaming","TYPE":"other"`, 1),
		strings.Replace(valid, `"type":"streaming"`, `"type":"`+string([]byte{0xff})+`"`, 1),
		strings.Replace(valid, `"target-type":"url"`, `"target-type":"artist"`, 1),
		strings.Replace(valid, `"resource":"https://music.apple.com/gb/album/1636365498"`, `"missing":"value"`, 1),
		strings.Replace(valid, `"relations":[`, `"relations":[`+strings.Repeat(`{"target-type":"url","type":"x","url":{"resource":"https://other.test/"}},`, 100), 1),
		strings.Repeat(" ", 4<<20) + valid,
	} {
		if _, _, err := readReleaseLinks([]byte(body), mbReleaseID); err == nil {
			t.Fatalf("accepted malformed response %.120s", body)
		}
	}
	links, _, err := readReleaseLinks([]byte(strings.Replace(valid, "music.apple.com/gb/album/1636365498", "music.apple.com/gb/album/020", 2)), mbReleaseID)
	if err != nil || len(links) != 0 {
		t.Fatal("unsupported links were accepted", links, err)
	}
}

func TestRecordingReleaseLinksRejectsChangedSourceAndSavedEvidence(t *testing.T) {
	for _, mode := range []string{"source", "raw", "retry", "response"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
			synctest.Test(t, func(t *testing.T) {
				s.slots = make(chan struct{}, 2)
				s.MusicBrainz.next = time.Time{}
				calls := 0
				mutate := func() {
					if mode == "source" {
						if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
							t.Error(err)
						}
						return
					}
					raw := recoveryBody(t, s, j.ID)
					raw = raw[:len(raw)-1] + `,"FutureEvidence":{"unsafe":1}}`
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
						t.Error(err)
					}
				}
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					calls++
					r := recordingSearchResponse(releaseLinksBody())
					if mode == "retry" || mode == "response" {
						mutate()
					}
					if mode == "retry" {
						r.StatusCode = 500
					}
					return r, nil
				})
				if mode == "source" || mode == "raw" {
					s.slots <- struct{}{}
					s.slots <- struct{}{}
				}
				done := make(chan error, 1)
				go func() {
					done <- s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true)
				}()
				if mode == "source" || mode == "raw" {
					synctest.Wait()
					mutate()
					<-s.slots
					<-s.slots
				}
				if err := <-done; err == nil {
					t.Fatal("changed source or evidence accepted")
				}
				want := 0
				if mode == "retry" || mode == "response" {
					want = 1
				}
				if calls != want {
					t.Fatalf("sent %d requests, want %d", calls, want)
				}
			})
		})
	}
}

func TestRecordingReleaseLinksRejectsUnknownAndOversizedSavedEvidence(t *testing.T) {
	for _, mode := range []string{"unknown", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
			raw := recoveryBody(t, s, j.ID)
			value := `{"unsafe":1}`
			if mode == "oversized" {
				value = `"` + strings.Repeat("x", MaxInitialRecordBytes) + `"`
			}
			raw = raw[:len(raw)-1] + `,"FutureEvidence":` + value + `}`
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				return recordingSearchResponse(releaseLinksBody()), nil
			})
			if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err == nil {
				t.Fatal("unsupported saved evidence accepted")
			}
			if calls != 0 || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("unsupported evidence was changed or request sent")
			}
		})
	}
}

func TestRecordingReleaseLinksLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := recordingRelationshipLinkTarget(t, s)
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	synctest.Test(t, func(t *testing.T) {
		s.slots = make(chan struct{}, 2)
		s.slots <- struct{}{}
		s.slots <- struct{}{}
		calls := 0
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
			calls++
			return recordingSearchResponse(releaseLinksBody()), nil
		})
		done := make(chan error, 1)
		go func() {
			done <- s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true)
		}()
		synctest.Wait()
		j = jobAt(t, s, j.Source)
		prior := j.RecordingSearch
		if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity link"); err != nil {
			t.Fatal(err)
		}
		linked, replaced, blocked, err := s.LinkCancellation(j.ID)
		if err != nil || blocked != nil {
			t.Fatal(err, blocked)
		}
		if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
			t.Fatal(err)
		}
		restored := jobAt(t, s, j.Source)
		if !reflect.DeepEqual(prior, restored.RecordingSearch) {
			t.Fatal("cancellation lost observation")
		}
		<-s.slots
		<-s.slots
		if err = <-done; err == nil || calls != 0 || !reflect.DeepEqual(restored, jobAt(t, s, j.Source)) {
			t.Fatal("cancelled link allowed old request", err, calls)
		}
	})
}

func TestRecordingReleaseLinksNativeCapacityAndLegacy(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	body := releaseLinksBody()
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(body), nil
	})
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	prior := j.RecordingObservation().ReleaseLinks.Preview
	// The raw body fits the transport limit, but its base64 representation
	// does not fit the selected-observation limit.
	body = strings.Replace(releaseLinksBody(), `"relations":`, `"future":"`+strings.Repeat("x", maxRecordingObservationBytes)+`","relations":`, 1)
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err == nil {
		t.Fatal("oversized encoded evidence was accepted")
	}
	j, _ = s.Get(j.ID)
	if j.RecordingObservation().ReleaseLinks.Status != "failed" || !reflect.DeepEqual(j.RecordingObservation().ReleaseLinks.Preview, prior) {
		t.Fatal("capacity failure replaced earlier evidence")
	}
	// A pre-feature observation has no wire and remains readable after restart.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body,'$.RecordingSearch.Selected.ReleaseLinks.Preview.Native') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j, err := s.Get(j.ID)
	if err != nil || j.RecordingObservation().ReleaseLinks.Preview.Native != nil || len(j.RecordingObservation().ReleaseLinks.Preview.Links) != 2 {
		t.Fatal("legacy observation did not remain readable", err)
	}
}

func TestRecordingReleaseLinksNativeRejectsMalformedSavedEvidence(t *testing.T) {
	for _, mutation := range []string{"null", "invalid-body", "duplicate", "duplicate-summary", "unknown", "mismatched-summary", "noncanonical-response", "legacy-null-entry", "legacy-null-url", "legacy-missing-url"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(releaseLinksBody()), nil })
			if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(mutation, "legacy-") {
				base := `json_remove(body,'$.RecordingSearch.Selected.ReleaseLinks.Preview.Native')`
				expr := base
				switch mutation {
				case "legacy-null-entry":
					expr = `json_set(` + base + `,'$.RecordingSearch.Selected.ReleaseLinks.Preview.Links[0]',NULL)`
				case "legacy-null-url":
					expr = `json_set(` + base + `,'$.RecordingSearch.Selected.ReleaseLinks.Preview.Links[0].URL',NULL)`
				case "legacy-missing-url":
					expr = `json_remove(` + base + `,'$.RecordingSearch.Selected.ReleaseLinks.Preview.Links[0].URL')`
				}
				if _, err := s.db.Exec("UPDATE jobs SET body="+expr+" WHERE id=?", j.ID); err != nil {
					t.Fatal(err)
				}
			}
			raw := recoveryBody(t, s, j.ID)
			switch mutation {
			case "null":
				raw = strings.Replace(raw, `"Native":{`, `"Native":null,"native":{`, 1)
			case "invalid-body":
				var job Job
				if err := json.Unmarshal([]byte(raw), &job); err != nil {
					t.Fatal(err)
				}
				job.RecordingSearch.Selected.ReleaseLinks.Preview.Native.Response = []byte(`{"id":"wrong","relations":[]}`)
				b, err := json.Marshal(job)
				if err != nil {
					t.Fatal(err)
				}
				raw = string(b)
			case "duplicate":
				raw = strings.Replace(raw, `"RequestRevision":`, `"RequestRevision":1,"requestrevision":`, 1)
			case "duplicate-summary":
				raw = strings.Replace(raw, `"Relation":"streaming"`, `"Relation":"streaming","relation":"streaming"`, 1)
			case "unknown":
				raw = strings.Replace(raw, `"Native":{`, `"Native":{"Future":1,`, 1)
			case "noncanonical-response":
				body := []byte(releaseLinksBody())
				encoded, _ := json.Marshal(body)
				values := make([]int, len(body))
				for i, b := range body {
					values[i] = int(b)
				}
				array, _ := json.Marshal(values)
				raw = strings.Replace(raw, `"Response":`+string(encoded), `"Response":`+string(array), 1)
			case "mismatched-summary":
				raw = strings.Replace(raw, `"Relation":"streaming"`, `"Relation":"other"`, 1)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(j.ID); err == nil {
				t.Fatal("malformed evidence was readable as valid")
			}
			j.Message = "unrelated"
			if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("malformed evidence was rewritten", err)
			}
		})
	}
}

func TestRecordingReleaseLinksKeepsFrozenInitialReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	j.InitialReview = &InitialReview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, At: time.Now().UTC()}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	before := recoveryBody(t, s, j.ID)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(releaseLinksBody()), nil
	})
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err == nil || calls != 0 || recoveryBody(t, s, j.ID) != before {
		t.Fatal("request changed a frozen review or contacted provider", err, calls)
	}
}

func TestRecordingReleaseLinksCancellationAndInterruptedRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(releaseLinksBody()), nil })
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	prior := j.RecordingObservation().ReleaseLinks.Preview
	synctest.Test(t, func(t *testing.T) {
		s.slots = make(chan struct{}, 2)
		s.slots <- struct{}{}
		s.slots <- struct{}{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- s.ObserveRecordingReleaseLinks(ctx, j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true)
		}()
		synctest.Wait()
		started, err := s.Get(j.ID)
		if err != nil || started.RecordingObservation().ReleaseLinks.Status != "incomplete" || !reflect.DeepEqual(started.RecordingObservation().ReleaseLinks.Preview, prior) {
			t.Fatal("started attempt lost prior", err)
		}
		cancel()
		if err = <-done; err == nil {
			t.Fatal("cancellation succeeded")
		}
		<-s.slots
		<-s.slots
	})
	j, _ = s.Get(j.ID)
	if j.RecordingObservation().ReleaseLinks.Status != "failed" || !reflect.DeepEqual(j.RecordingObservation().ReleaseLinks.Preview, prior) {
		t.Fatal("cancellation lost prior")
	}
	// Simulate a process stopping after the persisted start and before completion.
	j.RecordingObservation().ReleaseLinks.Status = "incomplete"
	j.RecordingObservation().ReleaseLinks.Failure = ""
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j, err := s.Get(j.ID)
	if err != nil || j.RecordingObservation().ReleaseLinks.Status != "incomplete" || !reflect.DeepEqual(j.RecordingObservation().ReleaseLinks.Preview, prior) {
		t.Fatal("restart lost interrupted attempt or prior", err)
	}
}

func TestRecordingReleaseLinksReplacedRequestIsDiscarded(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	synctest.Test(t, func(t *testing.T) {
		s.MusicBrainz.next = time.Time{}
		s.slots = make(chan struct{}, 2)
		s.slots <- struct{}{}
		s.slots <- struct{}{}
		calls := 0
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
			calls++
			return recordingSearchResponse(releaseLinksBody()), nil
		})
		first := make(chan error, 1)
		go func() {
			first <- s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true)
		}()
		synctest.Wait()
		current, err := s.Get(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		second := make(chan error, 1)
		go func() {
			second <- s.ObserveRecordingReleaseLinks(t.Context(), current.ID, current.Revision, current.RecordingObservation().ReleaseLinksToken(), true)
		}()
		synctest.Wait()
		<-s.slots
		<-s.slots
		if err := <-first; err == nil {
			t.Fatal("replaced request succeeded")
		}
		if err := <-second; err != nil {
			t.Fatal("replacement request failed", err)
		}
		current, err = s.Get(j.ID)
		if err != nil || calls != 1 || current.RecordingObservation().ReleaseLinks.Number != 2 || current.RecordingObservation().ReleaseLinks.Preview.Native.Attempt != 2 {
			t.Fatal("wrong request retained", calls, err)
		}
	})
}

func TestRecordingReleaseLinksMalformedNativeQueueHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(releaseLinksBody()), nil })
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	j.State = "queued"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"RequestRevision":`, `"RequestRevision":1,"requestrevision":`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "ordinary.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("unrelated work did not proceed", ran, err)
	}
	if got, err := s.Get(other.ID); err != nil || got.State != "review" {
		t.Fatal("unrelated work did not finish", err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("held native evidence was rewritten")
	}
}

func TestRecordingReleaseLinksReservesFailureCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(releaseLinksBody()), nil })
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	makeStart := func(n int) Job {
		t.Helper()
		encoded, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		var c Job
		if err = json.Unmarshal(encoded, &c); err != nil {
			t.Fatal(err)
		}
		p := c.RecordingSearch.Selected
		p.ReleaseLinks.Preview.Native.Response = []byte(strings.Replace(releaseLinksBody(), `"relations":`, `"future":"`+strings.Repeat("x", n)+`","relations":`, 1))
		old := p.ReleaseLinks
		p.ReleaseLinks = &RecordingReleaseLinks{Number: old.Number + 1, Release: old.Release, InspectionToken: old.InspectionToken, Status: "incomplete", AttemptedAt: time.Now().UTC(), Preview: old.Preview}
		return c
	}
	lo, hi := 0, maxRecordingObservationBytes
	for lo+1 < hi {
		mid := (lo + hi) / 2
		if checkRecordingObservationSize(makeStart(mid)) == nil {
			lo = mid
		} else {
			hi = mid
		}
	}
	start := makeStart(lo - 20)
	failure := makeStart(lo - 20)
	failure.RecordingSearch.Selected.ReleaseLinks.Status = "failed"
	failure.RecordingSearch.Selected.ReleaseLinks.Failure = strings.Repeat("x", 900)
	if checkRecordingObservationSize(start) != nil || checkRecordingObservationSize(failure) == nil {
		t.Fatal("fixture did not reach failure capacity boundary")
	}
	j.RecordingSearch.Selected.ReleaseLinks.Preview.Native.Response = start.RecordingSearch.Selected.ReleaseLinks.Preview.Native.Response
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	before := recoveryBody(t, s, j.ID)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return nil, fmt.Errorf("%s", strings.Repeat("x", 900))
	})
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err == nil {
		t.Fatal("request with insufficient failure capacity was accepted")
	}
	if calls != 0 || recoveryBody(t, s, j.ID) != before {
		t.Fatalf("request was dispatched or saved without failure capacity: calls=%d", calls)
	}
	// Once the reserve fits, a maximally escaped provider error is saved.
	j.RecordingSearch.Selected.ReleaseLinks.Preview.Native.Response = makeStart(lo - 6000).RecordingSearch.Selected.ReleaseLinks.Preview.Native.Response
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	prior := j.RecordingObservation().ReleaseLinks.Preview
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("%s", strings.Repeat("<", 900))
	})
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err == nil {
		t.Fatal("failed provider request unexpectedly succeeded")
	}
	j, _ = s.Get(j.ID)
	if j.RecordingObservation().ReleaseLinks.Status != "failed" || !reflect.DeepEqual(j.RecordingObservation().ReleaseLinks.Preview, prior) {
		t.Fatal("escaped failure or earlier observation was not retained")
	}
}
