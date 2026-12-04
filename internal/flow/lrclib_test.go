package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const lrclibSummary = `[{"id":123,"trackName":"<synthetic>","artistName":"Test artist","albumName":"Album","duration":12.5,"instrumental":false,"hasWordSync":false,"hasPlainLyrics":true,"hasSyncedLyrics":true,"hasLyricsfile":true}]`

func lrclibResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}
func TestLRCLIBSummaryBounds(t *testing.T) {
	if r, e := readLRCLIB([]byte(lrclibSummary)); e != nil || len(r) != 1 || r[0].Title != "<synthetic>" {
		t.Fatal(r, e)
	}
	for _, body := range []string{"null", lrclibSummary + "{}", strings.Replace(lrclibSummary, `"id":123`, `"id":123,"ID":123`, 1), strings.Replace(lrclibSummary, `"id":123`, `"id":123,"plainLyrics":"body"`, 1), strings.Replace(lrclibSummary, `"hasWordSync":false,`, "", 1), "[" + strings.Trim(lrclibSummary, "[]") + strings.Repeat(","+strings.Trim(lrclibSummary, "[]"), 20) + "]"} {
		if _, e := readLRCLIB([]byte(body)); e == nil {
			t.Fatal("accepted invalid summary", body)
		}
	}
}
func TestLRCLIBReviewRetentionAndFreshness(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	calls := 0
	s.LRCLIB.interval = 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Path != "/api/v2/search" || r.Header.Get("User-Agent") != userAgent || r.URL.Query().Get("track_name") == "" || r.URL.Query().Get("artist_name") == "" {
			t.Error("bad request", r.URL)
		}
		if calls == 1 {
			return lrclibResponse(200, lrclibSummary), nil
		}
		return lrclibResponse(500, ""), nil
	})}
	if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, false); e == nil || calls != 0 {
		t.Fatal("missing consent", e)
	}
	if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	old := j.LRCLIBSearch.Results
	if len(old) != 1 || j.Approved != nil || j.LRCLIBSearch.ResultRevision != j.Revision {
		t.Fatal("bad evidence", j.LRCLIBSearch)
	}
	// Drop the cached search so the next search sends a request.
	if _, e := s.db.Exec("DELETE FROM lrclib_cache"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.LRCLIBSearch.Status != "failed" || !reflect.DeepEqual(j.LRCLIBSearch.Results, old) {
		t.Fatal("lost results")
	}
	if e := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e == nil || calls != 2 {
		t.Fatal("changed source searched", e)
	}
}
func TestLRCLIBReviewChangedDuringDispatchAdmission(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.LRCLIB.interval = 0
	calls := 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return lrclibResponse(200, lrclibSummary), nil
	})}
	// Model a concurrent review change after the first check, as reservation commits.
	_, err := s.db.Exec(`CREATE TRIGGER change_review_at_lrclib_reservation AFTER INSERT ON lrclib_cooldown BEGIN UPDATE jobs SET body=json_set(body, '$.Revision', json_extract(body, '$.Revision') + 1) WHERE id=1; END`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err == nil || calls != 0 {
		t.Fatalf("changed review was dispatched: error=%v calls=%d", err, calls)
	}
}

type lrclibChangeOnRead struct {
	io.ReadCloser
	once   sync.Once
	change func()
}

func (r *lrclibChangeOnRead) Read(p []byte) (int, error) {
	r.once.Do(r.change)
	return r.ReadCloser.Read(p)
}

func TestLRCLIBDispatchKeepsReviewStable(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.LRCLIB.interval = 0
	entered, headers := make(chan struct{}), make(chan struct{})
	reader, writer := io.Pipe()
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
		close(entered)
		<-headers
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: reader}, nil
	})}
	search := make(chan error, 1)
	go func() {
		_, err := s.SearchLRCLIB(context.Background(), j.ID, j.Revision, j.SourceHash, nil, true)
		search <- err
	}()
	<-entered
	changed := make(chan error, 1)
	go func() { changed <- s.SaveDraft(j.ID, j.Revision+1, map[string]string{}) }()
	select {
	case err := <-changed:
		close(headers)
		_ = writer.Close()
		t.Fatalf("review changed before dispatch completed: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	close(headers)
	if err := <-changed; err != nil {
		_ = writer.Close()
		t.Fatalf("review did not resume after response headers: %v", err)
	}
	_, _ = io.WriteString(writer, lrclibSummary)
	_ = writer.Close()
	if err := <-search; err == nil {
		t.Fatal("stale response was saved after the review changed")
	}
}

func TestLRCLIBStaleResponse(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
		response := lrclibResponse(200, lrclibSummary)
		response.Body = &lrclibChangeOnRead{ReadCloser: response.Body, change: func() {
			current := mustJob(t, s)
			current.Message = "changed during search"
			if e := s.save(&current); e != nil {
				t.Error(e)
			}
		}}
		return response, nil
	})}
	if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e == nil {
		t.Fatal("stale response accepted")
	}
	if got := mustJob(t, s); got.LRCLIBSearch.Status != "incomplete" || len(got.LRCLIBSearch.Results) != 0 {
		t.Fatal("stale result saved")
	}
}
func TestLRCLIBSavedEvidenceGuardAndLink(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, old := linkPair(t, s)
	s.LRCLIB.interval = 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) { return lrclibResponse(200, lrclibSummary), nil })}
	if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	j.Draft = nil
	j.Lookup, j.Selected, j.DraftTitle, j.DraftITunesTitle, j.DraftITunesArtist, j.DraftResolution = nil, nil, nil, nil, nil, nil
	j.Duration = 15.4
	j.Proposed.Tags["TITLE"] = []string{"Lanterns on Still Water"}
	j.Proposed.Tags["ARTIST"] = []string{"Fixture Ensemble"}
	j.Proposed.Tags["ALBUM"] = []string{"Offline Samples"}
	j.LRCLIBSearch.Results = []LRCLIBResult{lanternResult}
	j.LRCLIBSearch.Title, j.LRCLIBSearch.ResultTitle = "Lanterns on Still Water", "Lanterns on Still Water"
	j.LRCLIBSearch.Artist, j.LRCLIBSearch.ResultArtist = "Fixture Ensemble", "Fixture Ensemble"
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	s.LRCLIB.client = lrclibFixtureClient(lrclibFixtures)
	if _, e := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, 4101, "Synthetic rights basis", true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e := s.ChooseLRCLIBLyrics(j.ID, j.Revision, j.SourceHash, ".lrc", "Compared synthetic recording", true, true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	prior, preview, choice := j.LRCLIBSearch, j.LRCLIBLyrics, j.ChosenLyrics
	if choice == nil || choice.LRCLIB == nil || choice.LRCLIB.Basis != "Synthetic rights basis" || choice.LRCLIB.ResponseSHA256 == "" {
		t.Fatal("selected lyrics lack source or rights evidence")
	}
	if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Explicit source-link evidence"); e != nil {
		t.Fatal(e)
	}
	linked, replaced, blocked, e := s.LinkCancellation(j.ID)
	if e != nil || blocked != nil || linked.LRCLIBSearch != nil || linked.LRCLIBLyrics != nil || linked.ChosenLyrics != nil || !reflect.DeepEqual(linked.LinkPrior.Review.LRCLIBSearch, prior) || !reflect.DeepEqual(linked.LinkPrior.Review.LRCLIBLyrics, preview) || !reflect.DeepEqual(linked.LinkPrior.Review.ChosenLyrics, choice) {
		t.Fatal(e, blocked)
	}
	if e = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.LRCLIBSearch, prior) || !reflect.DeepEqual(j.LRCLIBLyrics, preview) || !reflect.DeepEqual(j.ChosenLyrics, choice) {
		t.Fatal("link cancellation lost selected lyrics or their evidence")
	}
	j.ChosenLyrics.LRCLIB.Selection.Source = "different.flac"
	if e = s.save(&j); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic recording identity", false, false, false, true, j.Profile); e == nil || !strings.Contains(e.Error(), "different source") {
		t.Fatal("approval accepted lyrics bound to another source")
	}
	j.ChosenLyrics.LRCLIB.Selection.Source = j.Source
	if e = s.save(&j); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic recording identity", false, false, false, true, j.Profile); e != nil {
		t.Fatal("approval after cancellation failed", e)
	}
	approved := jobAt(t, s, j.Source)
	if approved.Approved == nil || !reflect.DeepEqual(approved.Approved.LRCLIBLyrics, choice.LRCLIB) || approved.Approved.Lyrics != choice.Text {
		t.Fatal("approval lost selected lyrics or their evidence")
	}
	raw := recoveryBody(t, s, j.ID)
	edited := strings.Replace(raw, `"LRCLIBLyrics":{`, `"LRCLIBLyrics":{"futureEvidence":"keep",`, 1)
	if edited == raw {
		t.Fatal("no marker")
	}
	if _, e = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", edited, j.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Get(j.ID); e == nil {
		t.Fatal("unknown evidence was decoded")
	}
	if recoveryBody(t, s, j.ID) != edited {
		t.Fatal("rewrote unknown evidence")
	}
}
func TestLRCLIBConcurrentCooldown(t *testing.T) {
	for _, status := range []int{429, 503, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			c := newLRCLIB(nil)
			c.interval = 300 * time.Millisecond
			var mu sync.Mutex
			var times []time.Time
			c.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
				mu.Lock()
				defer mu.Unlock()
				times = append(times, time.Now())
				if len(times) == 1 {
					r := lrclibResponse(status, "")
					r.Header.Set("Retry-After", "1")
					return r, nil
				}
				return lrclibResponse(200, lrclibSummary), nil
			})}
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); _, _, _ = c.search(context.Background(), "t", "a") }()
			time.Sleep(20 * time.Millisecond)
			go func() { defer wg.Done(); _, _, _ = c.search(context.Background(), "t", "a") }()
			wg.Wait()
			if len(times) != 2 || times[1].Sub(times[0]) < time.Second {
				t.Fatal("cooldown bypassed", times)
			}
		})
	}
}

func TestLRCLIBCapacityAndHold(t *testing.T) {
	for _, kind := range []string{"hold", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			calls := 0
			s.LRCLIB.interval = 0
			s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) { calls++; return lrclibResponse(200, lrclibSummary), nil })}
			if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			raw := recoveryBody(t, s, j.ID)
			if kind == "hold" {
				if _, e := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(raw), ""); e != nil {
					t.Fatal(e)
				}
			} else {
				raw = strings.Replace(raw, `"LRCLIBSearch":{`, `"LRCLIBSearch":{"futureEvidence":"`+strings.Repeat("x", MaxInitialRecordBytes)+`",`, 1)
				if _, e := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); e == nil || calls != 1 {
				t.Fatal("hold or oversized record was searched", e, calls)
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("protected evidence rewritten")
			}
		})
	}
}
func TestLRCLIBNullSavedFlagPreservesEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := recordingSearchJob(t, s)
	s.LRCLIB.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return lrclibResponse(200, lrclibSummary), nil
	})
	if _, err := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "unrelated.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	original := recoveryBody(t, s, j.ID)
	for _, field := range []string{"Instrumental", "HasWordSync", "HasPlainLyrics", "HasSyncedLyrics", "HasLyricsfile"} {
		path := "$.LRCLIBSearch.Results[0]." + field
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, ?, NULL) WHERE id=?`, original, path, j.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(j.ID); err == nil {
			t.Fatalf("null flag accepted: %s", field)
		}
	}
	for _, path := range []string{"$.LRCLIBSearch.Status", "$.LRCLIBSearch.Source", "$.LRCLIBSearch.Results[0].Title", "$.LRCLIBSearch.Results[0].ID"} {
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, ?, NULL) WHERE id=?`, original, path, j.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(j.ID); err == nil {
			t.Fatalf("null evidence accepted: %s", path)
		}
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(?, '$.LRCLIBSearch.Results') WHERE id=?`, original, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("missing result evidence accepted")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(?, '$.LRCLIBSearch.Results[0].HasPlainLyrics') WHERE id=?`, original, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("missing flag accepted")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, '$.LinkPrior.Review.LRCLIBSearch', json_extract(?, '$.LRCLIBSearch'), '$.LinkPrior.Review.LRCLIBSearch.Results[0].HasPlainLyrics', NULL, '$.LRCLIBSearch', NULL) WHERE id=?`, original, original, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart changed evidence")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("unrelated job blocked")
	}
}

func TestLRCLIBNormalPacing(t *testing.T) {
	c := newLRCLIB(nil)
	var times []time.Time
	c.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
		times = append(times, time.Now())
		return lrclibResponse(200, lrclibSummary), nil
	})}
	for i := 0; i < 2; i++ {
		if _, _, e := c.search(t.Context(), "t", "a"); e != nil {
			t.Fatal(e)
		}
	}
	if len(times) != 2 || times[1].Sub(times[0]) < 300*time.Millisecond {
		t.Fatal("pacing bypassed", times)
	}
}

func TestLRCLIBCooldownSurvivesRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	calls := 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		r := lrclibResponse(429, "")
		r.Header.Set("Retry-After", "3")
		return r, nil
	})}
	if _, _, e := s.LRCLIB.search(t.Context(), "title", "artist"); e == nil {
		t.Fatal("rate limit accepted")
	}
	s.Close()
	s = reopen()
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(*http.Request) (*http.Response, error) { calls++; return lrclibResponse(200, lrclibSummary), nil })}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, _, e := s.LRCLIB.search(ctx, "title", "artist"); e == nil || calls != 1 {
		t.Fatal("restart bypassed cooldown", e, calls)
	}
	if _, e := s.db.Exec("UPDATE lrclib_cooldown SET until='pending' WHERE id=1"); e != nil {
		t.Fatal(e)
	}
	if _, _, e := s.LRCLIB.search(t.Context(), "title", "artist"); e == nil || calls != 1 {
		t.Fatal("interrupted request bypassed hold", e, calls)
	}
}

// A search is reused for an hour. A hit sends no request, keeps the cooldown
// and saves the provider observation time; failures are not cached.
func TestLRCLIBSearchCache(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.LRCLIB.interval = 0
	calls := 0
	s.LRCLIB.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return lrclibResponse(500, ""), nil
		}
		return lrclibResponse(200, lrclibSummary), nil
	})}
	search := func() (*LRCLIBSearch, error) {
		t.Helper()
		j = mustJob(t, s)
		_, err := s.SearchLRCLIB(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
		j = mustJob(t, s)
		return j.LRCLIBSearch, err
	}
	if p, err := search(); err != nil || calls != 1 || p.Status != "failed" {
		t.Fatalf("server failure accepted: calls=%d err=%v", calls, err)
	}
	first, err := search()
	if err != nil || calls != 2 || first.Status != "results" {
		t.Fatalf("failure was cached: calls=%d err=%v", calls, err)
	}
	cooldown := savedCooldown(t, s, "lrclib_cooldown")
	hit, err := search()
	if err != nil || calls != 2 || hit.Status != "results" || !hit.ResultAt.Equal(first.ResultAt) || savedCooldown(t, s, "lrclib_cooldown") != cooldown {
		t.Fatalf("cache hit: calls=%d err=%v at=%v first=%v", calls, err, hit.ResultAt, first.ResultAt)
	}
	refuse := context.WithValue(t.Context(), providerRequestCheckKey{}, func() error { return errors.New("synthetic refusal") })
	if _, _, err := s.LRCLIB.search(refuse, first.ResultTitle, first.ResultArtist); err == nil || calls != 2 {
		t.Fatalf("cache hit skipped the request check: calls=%d err=%v", calls, err)
	}
	if _, err := s.db.Exec("UPDATE lrclib_cooldown SET until='pending' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if p, err := search(); err != nil || calls != 2 || p.Status != "failed" {
		t.Fatalf("cache hit bypassed the interrupted-request hold: calls=%d err=%v", calls, err)
	}
	if _, err := s.db.Exec("UPDATE lrclib_cooldown SET until=? WHERE id=1", cooldown); err != nil {
		t.Fatal(err)
	}
	var cachedResult string
	if err := s.db.QueryRow("SELECT body FROM lrclib_cache").Scan(&cachedResult); err != nil {
		t.Fatal(err)
	}
	item := strings.TrimSuffix(strings.TrimPrefix(cachedResult, "["), "]")
	for name, body := range map[string]string{
		"invalid syntax": "[",
		"empty":          "[]",
		"null":           "null",
		"duplicate":      "[" + item + "," + item + "]",
		"out of range":   strings.Replace(cachedResult, `"Duration":12.5`, `"Duration":86401`, 1),
		"blank artist":   strings.Replace(cachedResult, `"Artist":"Test artist"`, `"Artist":" "`, 1),
	} {
		if _, err := s.db.Exec("UPDATE lrclib_cache SET body=?", body); err != nil {
			t.Fatal(err)
		}
		p, err := search()
		if err != nil || calls != 2 || p.Status != "failed" || !p.ResultAt.Equal(first.ResultAt) || !reflect.DeepEqual(p.Results, first.Results) {
			t.Fatalf("%s: invalid cache changed the review or sent a request: calls=%d err=%v", name, calls, err)
		}
	}
	if _, err := s.db.Exec("UPDATE lrclib_cache SET at=at-?", (2 * time.Hour).Nanoseconds()); err != nil {
		t.Fatal(err)
	}
	if p, err := search(); err != nil || calls != 3 || !p.ResultAt.After(first.ResultAt) {
		t.Fatalf("expired entry was reused: calls=%d err=%v", calls, err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := search(); err == nil || calls != 3 {
		t.Fatalf("cache hit accepted a changed source: calls=%d err=%v", calls, err)
	}
}
