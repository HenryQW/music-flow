package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.senan.xyz/taglib"
)

func recordingInspectionSearchBody() string {
	body := strings.Replace(recordingSearchBody, `"count":1`, `"count":2`, 1)
	return strings.TrimSuffix(body, "]}") + `,{"id":"` + mbOther + `","title":"Other saved recording"}]}`
}

// Wire fixtures retain each release-track position, including repeated recordings.
func recordingInspectionLayout(count int, title string) string {
	var tracks []string
	for i := 1; i <= count; i++ {
		recording := mbRecording
		if i == 2 {
			recording = mbOther
		}
		tracks = append(tracks, fmt.Sprintf(`{"id":"%08x-0000-4000-8000-000000000000","position":%d,"title":%q,"length":1000,"recording":{"id":"%s","title":"Recording"}}`, i, i, title, recording))
	}
	return fmt.Sprintf(`{"id":"%s","title":"Release <observation>","media":[{"position":1,"track-count":%d,"track-offset":0,"tracks":[%s]}]}`, mbReleaseID, count, strings.Join(tracks, ","))
}

func searchObservation(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(recordingInspectionSearchBody()), nil
	})
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func pickObservation(t *testing.T, s *Store, j Job, recording string) Job {
	t.Helper()
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+recording, nil); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return j
}
func inspectObservation(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ws/2/release/"+mbReleaseID || r.URL.Query().Get("inc") != "recordings artist-credits" || r.URL.Query().Get("fmt") != "json" || len(r.URL.Query()) != 2 || r.Header.Get("User-Agent") != userAgent {
			t.Error("wrong fresh release request", r.URL)
		}
		return recordingSearchResponse(recordingInspectionLayout(3, "Position <title>")), nil
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), strings.ToUpper(mbReleaseID), nil); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestRecordingInspectionSelectionRetentionAndGeneration(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := searchObservation(t, s, recordingSearchJob(t, s))
	files := recoveryFiles(t, s)
	before := j
	token := j.RecordingSearch.ResultToken()
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(recordingSearchBody), nil
	})
	for _, pick := range []string{"", token + ":" + mbReleaseID, "forged:" + mbRecording, fmt.Sprintf("%064d:%s", j.RecordingSearch.Number, mbRecording), token + ":" + mbRecording + ":forged text"} {
		if _, err := s.SelectRecordingResult(j.ID, j.Revision, pick, nil); err == nil {
			t.Fatal("forged selection accepted", pick)
		}
		got, _ := s.Get(j.ID)
		if !reflect.DeepEqual(got, before) || calls != 0 {
			t.Fatal("refused selection changed state or sent request")
		}
	}
	source := filepath.Join(s.InputPath, j.Source)
	original, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(source, []byte("unscanned source change"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SelectRecordingResult(j.ID, j.Revision, token+":"+mbRecording, nil); err == nil || calls != 0 {
		t.Fatal("selection ignored actual source bytes")
	}
	if err = os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	files = recoveryFiles(t, s)
	j = pickObservation(t, s, j, mbRecording)
	if calls != 0 || !reflect.DeepEqual(j.RecordingObservation().Result, j.RecordingSearch.Results[0]) {
		t.Fatal("selection queried or trusted submitted text")
	}
	normalized := j
	normalized.RecordingSearch = before.RecordingSearch
	normalized.Revision = before.Revision
	if !reflect.DeepEqual(normalized, before) || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("selection changed unrelated authority, metadata or files")
	}
	j = inspectObservation(t, s, j)
	selected := j.RecordingObservation()
	preview := selected.Inspection.Preview
	if preview.References(mbRecording) != 2 || len(preview.Layout.Positions) != 3 || preview.Layout.Positions[0].ReleaseTrack == preview.Layout.Positions[2].ReleaseTrack || selected.Inspection.Status != "observed" {
		t.Fatal("repeated recording positions merged", preview)
	}
	for _, empty := range []bool{true, false} {
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
			r := recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`)
			if !empty {
				r.StatusCode = 403
			}
			return r, nil
		})
		if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
			t.Fatal(err)
		}
		j, _ = s.Get(j.ID)
		if j.RecordingSearch.ResultToken() != token || !reflect.DeepEqual(j.RecordingObservation(), selected) {
			t.Fatal("failed/empty latest search replaced retained selection or list generation")
		}
		// The current list remains selectable even though the latest attempt changed.
		if !j.RecordingPickCurrent(token + ":" + mbOther) {
			t.Fatal("retained older list is no longer selectable")
		}
	}
	oldAt := j.RecordingSearch.ResultAt
	j = searchObservation(t, s, j)
	if j.RecordingSearch.Selected != nil {
		t.Fatal("new successful list kept prior selection")
	}
	// Equal provider text and equal clock receipts must not merge list generations.
	copy := *j.RecordingSearch
	copy.ResultAt = oldAt
	if copy.ResultToken() == token {
		t.Fatal("list generation depended on clock or latest-attempt number alone")
	}
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, token+":"+mbRecording, nil); err == nil {
		t.Fatal("old result generation selected with a current revision")
	}
}

func TestRecordingInspectionRetainedLayoutAndBoundaries(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	prior := j.RecordingObservation().Inspection.Preview
	files := recoveryFiles(t, s)
	valid := recordingInspectionLayout(3, "Position <title>")
	trials := []string{
		`{`, strings.Replace(valid, mbReleaseID, mbOther, 1), strings.Replace(valid, `"track-count":3`, `"track-count":4`, 1),
		strings.Replace(valid, `"track-offset":0,`, "", 1), strings.Replace(valid, `"track-offset":0`, `"track-offset":1`, 1),
		strings.Replace(valid, `"position":2`, `"position":1`, 1), strings.Replace(valid, `00000003-0000-4000-8000-000000000000`, `00000001-0000-4000-8000-000000000000`, 1),
		strings.Replace(valid, `"track-offset":0,`, `"track-offset":0,"pregap":{},`, 1), strings.Replace(valid, `"track-offset":0,`, `"track-offset":0,"data-track-count":1,`, 1),
		strings.Replace(valid, `"media":[`, `"media":[],"MEDIA":[`, 1), recordingInspectionLayout(1001, "Too many"),
		recordingInspectionLayout(200, strings.Repeat("x", 1000)), strings.Repeat("x", 4<<20+1),
	}
	calls := 0
	for i, body := range trials {
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return recordingSearchResponse(body), nil })
		if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
			t.Fatal("unsupported layout accepted", i)
		}
		j, _ = s.Get(j.ID)
		p := j.RecordingObservation().Inspection
		if p.Status != "failed" || p.Failure == "" || !reflect.DeepEqual(p.Preview, prior) || p.Number != i+2 || len(s.slots) != 0 || len(s.queued) != 0 || j.Approved != nil || j.MusicBrainz != nil || j.DraftTitle != nil || j.Release != nil || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
			t.Fatal("failure lost old observation or changed authority/files", i, p)
		}
	}
	if calls != len(trials) {
		t.Fatal("malformed data was retried or release cache used", calls)
	}
	before := j
	for _, id := range []string{"", " " + mbReleaseID, mbReleaseID + " ", "https://musicbrainz.org/release/" + mbReleaseID, "../../" + mbReleaseID, strings.Repeat("a", 37)} {
		if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), id, nil); err == nil {
			t.Fatal("non-bare release accepted", id)
		}
		got, _ := s.Get(j.ID)
		if !reflect.DeepEqual(got, before) {
			t.Fatal("invalid release changed state")
		}
	}
	s.Close()
	s = reopen()
	j, _ = s.Get(j.ID)
	if !reflect.DeepEqual(j.RecordingObservation().Inspection.Preview, prior) || j.RecordingObservation().Inspection.Status != "failed" {
		t.Fatal("restart lost retained observation")
	}
	// Another valid release that lists no selected recording is still observation only.
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(strings.ReplaceAll(valid, mbRecording, mbOther)), nil
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.RecordingObservation().Inspection.Preview.References(mbRecording) != 0 || j.Approved != nil {
		t.Fatal("zero references inferred identity")
	}
}

func TestRecordingInspectionFreshness(t *testing.T) {
	for _, when := range []string{"admission", "dispatch", "pacing", "retry", "response"} {
		for _, change := range []string{"source", "selection", "identity", "review"} {
			t.Run(when+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingSearchJob(t, s)
				if change == "identity" {
					m := metadata()
					j.Approved, j.ApprovedSourceHash, j.NewIdentity = &m, digestText("earlier source"), j.SourceHash
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
				j = pickObservation(t, s, searchObservation(t, s, j), mbRecording)
				synctest.Test(t, func(t *testing.T) {
					s.slots = make(chan struct{}, 2)
					s.MusicBrainz.dispatch = make(chan struct{}, 1)
					s.MusicBrainz.next = time.Time{}
					calls := 0
					files := recoveryFiles(t, s)
					mutate := func() {
						current, _ := s.Get(j.ID)
						var err error
						switch change {
						case "source":
							err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600)
						case "selection":
							_, err = s.SelectRecordingResult(j.ID, current.Revision, current.RecordingSearch.ResultToken()+":"+mbOther, nil)
						case "identity":
							err = s.DecideIdentity(j.ID, current.Revision, false, nil, "Return to the earlier identity")
						case "review":
							err = s.SaveDraft(j.ID, current.Revision, map[string]string{NoteField: "Newer review"})
						}
						if err != nil {
							t.Error(err)
						}
						files = recoveryFiles(t, s)
					}
					recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
						calls++
						r := recordingSearchResponse(recordingInspectionLayout(3, "Title"))
						if when == "retry" {
							mutate()
							r.StatusCode = 500
						}
						if when == "response" {
							r.Body = relationshipResponseBody{strings.NewReader(recordingInspectionLayout(3, "Title")), mutate}
						}
						return r, nil
					})
					if when == "admission" {
						s.slots <- struct{}{}
						s.slots <- struct{}{}
					}
					if when == "dispatch" {
						s.MusicBrainz.dispatch <- struct{}{}
					}
					if when == "pacing" {
						s.MusicBrainz.next = time.Now().Add(time.Second)
					}
					done := make(chan error, 1)
					go func() {
						_, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil)
						done <- err
					}()
					want := 1
					if when == "admission" || when == "dispatch" || when == "pacing" {
						synctest.Wait()
						if calls != 0 {
							t.Fatal("request overtook its wait")
						}
						mutate()
						want = 0
						if when == "admission" {
							<-s.slots
							<-s.slots
						}
						if when == "dispatch" {
							<-s.MusicBrainz.dispatch
						}
					}
					if err := <-done; err == nil || calls != want {
						t.Fatal("stale request sent or accepted", err, calls, want)
					}
					current, _ := s.Get(j.ID)
					p := current.RecordingObservation()
					if p != nil && p.Inspection.Preview != nil {
						t.Fatal("late layout accepted")
					}
					if !reflect.DeepEqual(current.Approved, j.Approved) || !reflect.DeepEqual(current.Proposed, j.Proposed) || len(s.slots) != 0 || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
						t.Fatal("stale inspection changed authority or files")
					}
				})
			})
		}
	}
}

func TestRecordingInspectionConcurrentAttemptsAndCancellation(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelled), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording)
			started, release := make(chan struct{}), make(chan struct{})
			calls := 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				r := recordingSearchResponse(recordingInspectionLayout(3, "Title"))
				if calls == 1 {
					close(started)
					<-release
				}
				if cancelled {
					r.Body = relationshipResponseBody{strings.NewReader(recordingInspectionLayout(3, "Title")), cancel}
				}
				return r, nil
			})
			done := make(chan error, 1)
			go func() {
				_, err := s.InspectRecordingRelease(ctx, j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil)
				done <- err
			}()
			<-started
			if cancelled {
				close(release)
				if err := <-done; !errors.Is(err, context.Canceled) {
					t.Fatal("late cancellation lost", err)
				}
				j, _ = s.Get(j.ID)
				if j.RecordingObservation().Inspection.Status != "failed" || j.RecordingObservation().Inspection.Preview != nil {
					t.Fatal("cancelled layout accepted")
				}
				return
			}
			current, _ := s.Get(j.ID)
			second := make(chan error, 1)
			go func() {
				_, err := s.InspectRecordingRelease(t.Context(), current.ID, current.Revision, current.RecordingObservation().RequestToken(), mbReleaseID, nil)
				second <- err
			}()
			deadline := time.Now().Add(5 * time.Second)
			for {
				newer, _ := s.Get(j.ID)
				if newer.RecordingObservation().Inspection.Number == 2 {
					break
				}
				if time.Now().After(deadline) {
					close(release)
					t.Fatal("newer attempt did not start")
				}
				time.Sleep(time.Millisecond)
			}
			close(release)
			if err := <-done; err == nil {
				t.Fatal("older same-state request accepted")
			}
			if err := <-second; err != nil {
				t.Fatal(err)
			}
			j, _ = s.Get(j.ID)
			p := j.RecordingObservation().Inspection
			if calls != 2 || p.Number != 2 || p.Preview.Number != 2 || p.Status != "observed" {
				t.Fatal("newer observation replaced by late result", p)
			}
		})
	}
}

func TestRecordingInspectionInitialAndIndependentApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err == nil {
		t.Fatal("observation supplied identity authority")
	}
	j = prepareInitial(t, s, j, initialInput(j))
	number, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision})
	if err != nil {
		t.Fatal(err)
	}
	page, err := s.Initial()
	if err != nil {
		t.Fatal(err)
	}
	member := page.Preview.Members[0]
	if !strings.Contains(member.Evidence(), "unapproved recording observation") || member.Before.RecordingObservation() == nil || member.After.RecordingSearch != nil || !reflect.DeepEqual(member.Before.RecordingSearch, j.RecordingSearch) {
		t.Fatal("initial snapshot lost evidence or promoted it to approval")
	}
	j = pickObservation(t, s, j, mbOther)
	if j.InitialReview != nil {
		t.Fatal("new selection kept an old complete review")
	}
	if err = s.ApplyInitial(number, true); err == nil {
		t.Fatal("frozen selection inherited a newer observation")
	}
	if err = s.Approve(j.ID, j.Revision, j.Proposed, "Independent manual identity and original-credit evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.RecordingSearch != nil || j.Approved.Value("MUSICBRAINZ_TRACKID") != "" || j.Title != nil || j.ITunesArtist != nil || j.Release != nil || j.FieldSources["TITLE"] != "imported" || j.FieldSources["ARTIST"] != "imported" {
		t.Fatal("independent approval inherited observation authority")
	}
}

func TestRecordingInspectionLimitsRollbackAndLink(t *testing.T) {
	t.Run("limits and rollback", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := searchObservation(t, s, recordingSearchJob(t, s))
		before := j
		if _, err := s.db.Exec("CREATE TRIGGER refuse_recording BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic observation failure'); END"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+mbRecording, nil); err == nil {
			t.Fatal("selection write failure hidden")
		}
		got, _ := s.Get(j.ID)
		if !reflect.DeepEqual(got, before) {
			t.Fatal("failed selection changed state")
		}
		if _, err := s.db.Exec("DROP TRIGGER refuse_recording"); err != nil {
			t.Fatal(err)
		}
		j = inspectObservation(t, s, pickObservation(t, s, j, mbRecording))
		prior := j.RecordingObservation().Inspection.Preview
		if _, err := s.db.Exec("CREATE TRIGGER refuse_observed BEFORE INSERT ON history WHEN NEW.message LIKE 'Recording release inspection: observed.%' BEGIN SELECT RAISE(ABORT,'synthetic observation failure'); END"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil {
			t.Fatal("acceptance write failure hidden")
		}
		j, _ = s.Get(j.ID)
		if j.RecordingObservation().Inspection.Status != "incomplete" || !reflect.DeepEqual(j.RecordingObservation().Inspection.Preview, prior) {
			t.Fatal("failed write erased prior evidence or published new evidence")
		}
		if _, err := s.db.Exec("DROP TRIGGER refuse_observed"); err != nil {
			t.Fatal(err)
		}
		// A record from before whole-job protection can exceed the limit.
		j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes)}
		oversized, err := json.Marshal(jobForSave(j))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(oversized), j.ID); err != nil {
			t.Fatal(err)
		}
		before, _ = s.Get(j.ID)
		calls := 0
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
			calls++
			return recordingSearchResponse(recordingInspectionLayout(3, "Title")), nil
		})
		if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err == nil || calls != 0 {
			t.Fatal("oversized job reached provider")
		}
		got, _ = s.Get(j.ID)
		if !reflect.DeepEqual(got, before) {
			t.Fatal("size refusal truncated old state")
		}
		// Exact encoded per-job boundary, including normal revision invalidation.
		j.Proposed.Tags["COMMENT"] = []string{""}
		raw, _ := json.Marshal(jobForSave(j))
		j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(raw))}
		if err := checkRecordingObservationSize(j); err != nil {
			t.Fatal("exact job byte limit refused", err)
		}
		j.Proposed.Tags["COMMENT"][0] += "x"
		if err := checkRecordingObservationSize(j); err == nil {
			t.Fatal("one-over job byte limit accepted")
		}
	})
	t.Run("link and cancellation", func(t *testing.T) {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		j, old := linkPair(t, s)
		j = inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording))
		prior := j.RecordingSearch
		files := recoveryFiles(t, s)
		if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Explicit synthetic link evidence"); err != nil {
			t.Fatal(err)
		}
		linked, replaced, blocked, err := s.LinkCancellation(j.ID)
		if err != nil || blocked != nil || linked.RecordingSearch != nil {
			t.Fatal(err, blocked)
		}
		if _, err := s.SelectRecordingResult(linked.ID, linked.Revision, prior.ResultToken()+":"+mbRecording, nil); err == nil {
			t.Fatal("linked same-identity review selected a recording")
		}
		if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
			t.Fatal(err)
		}
		s.Close()
		s = reopen()
		j, _ = s.Get(j.ID)
		if !reflect.DeepEqual(j.RecordingSearch, prior) || j.RecordingObservation() == nil || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
			t.Fatal("exact cancellation lost nested observation or changed files")
		}
	})
}

func TestRecordingInspectionSourceAndSkipReset(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	j = inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording))
	if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.RecordingSearch != nil {
		t.Fatal("skip retained nested observation")
	}
	if err := s.Action(j.ID, j.Revision, "review"); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	j = inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording))
	if err := taglib.WriteTags(src, map[string][]string{"TITLE": {"Different synthetic source"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	if j.RecordingSearch != nil {
		t.Fatal("source reset retained nested observation")
	}
}
