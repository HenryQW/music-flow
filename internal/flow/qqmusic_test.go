package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const qqSample = `{"code":0,"data":{"song":{"list":[{"songid":42,"songmid":"abc123","songname":"<Synthetic>","albumname":"Album","interval":123,"singer":[{"name":"Artist"}],"pay":{"payplay":1,"paydownload":1,"paytrackprice":2}}]}}}`

func TestQQMusicSearchEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	calls := 0
	s.QQMusic.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "c.y.qq.com" || r.Header.Get("Referer") != "http://m.y.qq.com" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Forwarded-For") != "" {
			t.Error("unsafe request", r.URL, r.Header)
		}
		if calls == 1 {
			return lrclibResponse(200, qqSample), nil
		}
		return lrclibResponse(500, ""), nil
	})
	if _, e := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, false); e == nil || calls != 0 {
		t.Fatal("consent", e)
	}
	if _, e := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Approved != nil || len(j.QQMusicSearch.Results) != 1 || j.QQMusicSearch.Results[0].PayPlay != 1 {
		t.Fatal("missing unapproved paid result", j.QQMusicSearch)
	}
	if _, e := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.QQMusicSearch.Status != "failed" || len(j.QQMusicSearch.Results) != 1 {
		t.Fatal("lost earlier evidence", j.QQMusicSearch)
	}
}
func TestQQMusicRejectInvalidResponse(t *testing.T) {
	for _, body := range []string{`{}`, strings.Replace(qqSample, `"code":0`, `"code":3`, 1), strings.Replace(qqSample, `"songid":42`, `"songid":42,"SONGID":42`, 1), strings.Replace(qqSample, `"payplay":1,`, "", 1), strings.Replace(qqSample, `<Synthetic>`, `\ud800`, 1)} {
		if _, e := readQQMusic([]byte(body)); e == nil {
			t.Fatal("accepted invalid response", body)
		}
	}
}

func TestQQMusicStaleResponse(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		response := lrclibResponse(200, qqSample)
		response.Body = &lrclibChangeOnRead{ReadCloser: response.Body, change: func() {
			current := mustJob(t, s)
			current.Message = "changed during search"
			if err := s.save(&current); err != nil {
				t.Error(err)
			}
		}}
		return response, nil
	})
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err == nil {
		t.Fatal("stale response accepted")
	}
	if got := mustJob(t, s); got.QQMusicSearch.Status != "incomplete" || len(got.QQMusicSearch.Results) != 0 {
		t.Fatal("stale result saved")
	}
}

func TestQQMusicTransportRejectsRedirectAndOversize(t *testing.T) {
	c := newQQMusic(nil)
	calls := 0
	c.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://other.example/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err := c.search(t.Context(), "title", "artist"); err == nil || calls != 1 {
		t.Fatal("redirect followed", err, calls)
	}
	c.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return lrclibResponse(200, strings.Repeat("x", (512<<10)+1)), nil
	})
	if _, err := c.search(t.Context(), "title", "artist"); err == nil {
		t.Fatal("oversized response accepted")
	}
}
func TestQQMusicCancellation(t *testing.T) {
	c := newQQMusic(nil)
	started := make(chan struct{})
	c.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := c.search(ctx, "title", "artist")
		result <- err
	}()
	<-started
	cancel()
	if err := <-result; err == nil {
		t.Fatal("cancelled request succeeded")
	}
}

func TestQQMusicDuplicateSavedEvidenceCannotBeOverwritten(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return lrclibResponse(200, qqSample), nil
	})
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	raw := recoveryBody(t, s, j.ID)
	edited := strings.Replace(raw, `"QQMusicSearch":{`, `"QQMusicSearch":null,"QQMusicSearch":{`, 1)
	if edited == raw {
		t.Fatal("missing saved search")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", edited, j.ID); err != nil {
		t.Fatal(err)
	}
	j.Message = "unrelated edit"
	if err := s.save(&j); err == nil {
		t.Fatal("save accepted repeated search evidence")
	}
	if recoveryBody(t, s, j.ID) != edited {
		t.Fatal("save rewrote the evidence")
	}
}

func TestQQMusicConcurrentWritesPreserveEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.QQMusic.interval = 0
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { return lrclibResponse(200, qqSample), nil })
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var beforeHistory int
	if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&beforeHistory); err != nil {
		t.Fatal(err)
	}
	var external string
	writes := 0
	writeOther := func() {
		writes++
		var body string
		if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
			t.Fatal(err)
		}
		var changed Job
		if err := json.Unmarshal([]byte(body), &changed); err != nil {
			t.Fatal(err)
		}
		changed.DraftNote = fmt.Sprintf("independent writer evidence %d", writes)
		b, err := json.Marshal(changed)
		if err != nil {
			t.Fatal(err)
		}
		external = string(b)
		if _, err := other.Exec("UPDATE jobs SET body=? WHERE id=?", external, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	_, err = s.beginReviewExact(j.ID, j.Revision, nil, func(current *Job) error {
		current.QQMusicSearch.Status = "incomplete"
		writeOther()
		return nil
	})
	if err == nil {
		t.Fatal("concurrent writer was overwritten at search admission")
	}
	if got := recoveryBody(t, s, j.ID); got != external {
		t.Fatal("admission changed the external job")
	}
	var history int
	if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&history); err != nil || history != beforeHistory {
		t.Fatal("refused admission changed history", err)
	}
	j = mustJob(t, s)
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		resp := lrclibResponse(200, qqSample)
		resp.Body = &lrclibChangeOnRead{ReadCloser: resp.Body, change: writeOther}
		return resp, nil
	})
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err == nil {
		t.Fatal("stale result accepted")
	}
	if got := recoveryBody(t, s, j.ID); got != external {
		t.Fatal("result changed the external job")
	}
	if got := mustJob(t, s); got.QQMusicSearch.Status != "incomplete" || len(got.QQMusicSearch.Results) != 1 || got.QQMusicSearch.Results[0].PayPlay != 1 {
		t.Fatal("prior consent or candidate lost", got.QQMusicSearch)
	}
	if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&history); err != nil || history != beforeHistory+1 {
		t.Fatal("stale result changed history", err)
	}
	current, body, err := s.getWithBody(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeOtherDistinct := strings.Replace(external, "independent writer evidence 2", "later writer evidence", 1)
	if _, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", writeOtherDistinct, j.ID); err != nil {
		t.Fatal(err)
	}
	current.QQMusicSearch.Status = "results"
	if err = s.saveIfBody(&current, body); err == nil {
		t.Fatal("result save overwrote a later writer")
	}
	if got := recoveryBody(t, s, j.ID); got != writeOtherDistinct {
		t.Fatal("later writer changed")
	}
}

func TestQQMusicDurableCooldownAndCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	calls := 0
	transport := dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	s.QQMusic.Transport = transport
	if _, err := s.QQMusic.search(t.Context(), "title", "artist"); err == nil {
		t.Fatal("rate limit accepted")
	}
	var saved string
	if err := s.db.QueryRow("SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, saved)
	if err != nil || time.Until(at) < 50*time.Second {
		t.Fatal("retry-after was not saved", saved, err)
	}
	restarted := newQQMusic(s.db)
	restarted.Transport = transport
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := restarted.search(ctx, "title", "artist"); err == nil || calls != 1 {
		t.Fatal("restart bypassed cooldown", err, calls)
	}
	if _, err := s.db.Exec("UPDATE qq_music_cooldown SET until='pending' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	restarted = newQQMusic(s.db)
	restarted.Transport = transport
	if _, err := restarted.search(t.Context(), "title", "artist"); err == nil || calls != 1 {
		t.Fatal("pending request sent after restart", err, calls)
	}
	if !slices.Contains(heldProviders(s), "QQ Music") {
		t.Fatal("pending cooldown not visible")
	}
	if _, err := s.db.Exec("DELETE FROM qq_music_cooldown WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	restarted = newQQMusic(s.db)
	restarted.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) { return nil, context.Canceled })
	if _, err := restarted.search(t.Context(), "title", "artist"); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if err := s.db.QueryRow("SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&saved); err != nil || saved != "pending" {
		t.Fatal("cancelled request lost unknown cooldown", saved, err)
	}
}

func TestQQMusicSerializesAndPacesRequests(t *testing.T) {
	c := newQQMusic(nil)
	started, release := make(chan struct{}), make(chan struct{})
	calls := make(chan struct{}, 2)
	c.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls <- struct{}{}
		close(started)
		<-release
		return lrclibResponse(200, qqSample), nil
	})
	first := make(chan error, 1)
	go func() { _, err := c.search(t.Context(), "title", "artist"); first <- err }()
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.search(ctx, "title", "artist"); err == nil {
		t.Fatal("second request bypassed serialized dispatch")
	}
	if len(calls) != 1 {
		t.Fatal("second request reached transport")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel2()
	if _, err := c.search(ctx2, "title", "artist"); err == nil || len(calls) != 1 {
		t.Fatal("second request bypassed pacing", err)
	}
}

func TestQQMusicServiceUnavailablePersistsRetryAfter(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Header: http.Header{"Retry-After": {"45"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if _, err := s.QQMusic.search(t.Context(), "title", "artist"); err == nil {
		t.Fatal("service error accepted")
	}
	var saved string
	if err := s.db.QueryRow("SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, saved)
	if err != nil || time.Until(at) < 40*time.Second {
		t.Fatal("service retry-after not saved", saved, err)
	}
}

func TestQQMusicWriterLockAtAdmissionAndResult(t *testing.T) {
	for _, phase := range []string{"admission", "result"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			s.QQMusic.interval = 0
			s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { return lrclibResponse(200, qqSample), nil })
			if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			var history int
			if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&history); err != nil {
				t.Fatal(err)
			}
			lockWriter := func() *sql.Tx {
				tx, err := other.Begin()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
					t.Fatal(err)
				}
				return tx
			}
			var tx *sql.Tx
			locked := make(chan struct{})
			if phase == "admission" {
				tx = lockWriter()
			} else {
				s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
					resp := lrclibResponse(200, qqSample)
					resp.Body = &lrclibChangeOnRead{ReadCloser: resp.Body, change: func() { tx = lockWriter(); close(locked) }}
					return resp, nil
				})
			}
			result := make(chan error, 1)
			go func() {
				_, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
				result <- err
			}()
			if phase == "result" {
				<-locked
			} else {
				deadline := time.Now().Add(2 * time.Second)
				for s.mu.TryLock() {
					s.mu.Unlock()
					if time.Now().After(deadline) {
						t.Fatal("search did not start")
					}
					time.Sleep(time.Millisecond)
				}
			}
			// Let the search reach its writer-locked save while the other connection holds the writer.
			time.Sleep(150 * time.Millisecond)
			var raw string
			if err := tx.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var changed Job
			if err := json.Unmarshal([]byte(raw), &changed); err != nil {
				t.Fatal(err)
			}
			changed.DraftNote = "concurrent writer kept"
			b, err := json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := <-result; err == nil {
				t.Fatal("concurrent change accepted")
			}
			if got := recoveryBody(t, s, j.ID); got != string(b) {
				t.Fatal("concurrent body changed")
			}
			got := mustJob(t, s)
			if len(got.QQMusicSearch.Results) != 1 || got.Approved != nil {
				t.Fatal("earlier candidate or consent changed")
			}
			var after int
			if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if phase == "result" {
				history++
			}
			if after != history {
				t.Fatal("refused save changed history", after, history)
			}
		})
	}
}

func TestQQMusicOrdinarySaveRejectsConcurrentEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	stale := recordingSearchJob(t, s)
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	raw := recoveryBody(t, s, stale.ID)
	var changed Job
	if err := json.Unmarshal([]byte(raw), &changed); err != nil {
		t.Fatal(err)
	}
	changed.QQMusicSearch = &QQMusicSearch{Source: changed.Source, SourceHash: changed.SourceHash, Number: 1, Status: "results", Results: []QQMusicResult{{ID: 42, MID: "abc", Title: "Title", Artist: "Artist", Album: "Album", Duration: 10}}}
	encoded, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", string(encoded), stale.ID); err != nil {
		t.Fatal(err)
	}
	stale.Message = "ordinary edit"
	if err = s.save(&stale); err == nil {
		t.Fatal("ordinary save erased concurrent search evidence")
	}
	if got := recoveryBody(t, s, stale.ID); got != string(encoded) {
		t.Fatal("concurrent search evidence changed")
	}
}

func TestQQMusicDispatchExcludesConcurrentWriter(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	var writeErr error
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		_, writeErr = other.Exec("UPDATE jobs SET body=json_set(body, '$.DraftNote', 'changed before dispatch') WHERE id=?", j.ID)
		return lrclibResponse(200, qqSample), nil
	})
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
		t.Fatal(err)
	}
	if writeErr == nil || !strings.Contains(strings.ToLower(writeErr.Error()), "database is locked") {
		t.Fatalf("independent writer was not blocked by SQLite: %v", writeErr)
	}
	if got := mustJob(t, s); got.QQMusicSearch == nil || got.QQMusicSearch.Status != "results" {
		t.Fatal("result lost")
	}
}

func TestQQMusicEvidenceSurvivesLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()

	j, old := linkPair(t, s)
	old.QQMusicApproval = &QQMusicSearch{Source: old.Source, SourceHash: old.SourceHash, Status: "results", Selected: &QQMusicSelection{Source: old.Source, SourceHash: old.SourceHash, Identity: "Prior approved evidence"}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	evidence := &QQMusicSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", ResultAt: time.Now().UTC(), ResultRevision: j.Revision, Results: []QQMusicResult{{ID: 42, MID: "abc", Title: "Title", Artist: "Artist", Album: "Album", Duration: 10}}}
	j.QQMusicSearch = evidence
	j.Lookup, j.Selected, j.DraftTitle, j.DraftITunesTitle, j.DraftITunesArtist, j.DraftResolution = nil, nil, nil, nil, nil, nil
	j.ChosenLyrics = nil
	delete(j.Proposed.Tags, "LYRICS")
	if err := s.input.Remove("new.txt"); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if _, err := s.SelectQQMusic(j.ID, j.Revision, j.SourceHash, form(j), 42, "Synthetic recording identity", "Synthetic title source", "Synthetic artist source", ".lrc", "[00:01.00] Synthetic line", "Synthetic lyric identity", "Synthetic lyric rights"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior := j.QQMusicSearch.Selected
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic identity"); err != nil {
		t.Fatal(err)
	}
	linked := jobAt(t, s, j.Source)
	replaced := jobAt(t, s, old.Source)
	if linked.QQMusicApproval == nil || linked.QQMusicApproval.Selected.Identity != "Prior approved evidence" {
		t.Fatal("link lost approved provider provenance")
	}
	if linked.LinkPrior == nil || linked.LinkPrior.Review.QQMusicSearch == nil {
		t.Fatal("link lost prior evidence")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if restored.QQMusicApproval != nil {
		t.Fatal("cancellation retained linked approval evidence")
	}
	if restored.QQMusicSearch == nil || restored.QQMusicSearch.Selected == nil || !reflect.DeepEqual(restored.QQMusicSearch.Selected, prior) {
		t.Fatal("cancellation lost the selected song or its source and rights evidence")
	}
	if _, err := restored.checkedQQMusicSelection(); err != nil {
		t.Fatal("restored selection cannot be approved", err)
	}
	if err := s.Approve(restored.ID, restored.Revision, restored.Proposed, "Synthetic recording identity", false, false, false, true, restored.Profile); err != nil {
		t.Fatal("approval after cancellation failed", err)
	}
	approved := jobAt(t, s, j.Source)
	if approved.QQMusicApproval == nil || approved.QQMusicApproval.Selected == nil || approved.QQMusicApproval.Selected.LyricRights != "Synthetic lyric rights" || approved.Approved.Lyrics == "" {
		t.Fatal("approval lost selected song, lyrics or rights")
	}
}
