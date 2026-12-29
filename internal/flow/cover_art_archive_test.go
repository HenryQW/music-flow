package flow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type coverArtRoundTrip func(*http.Request) (*http.Response, error)

func (f coverArtRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCoverArtListingRejectsUntrustedRedirect(t *testing.T) {
	c := newCoverArtArchive(nil)
	calls := 0
	c.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://coverartarchive.org/release/76df3287-6cda-33eb-8e9a-044b5e15ffdd/" {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://invalid.example/image"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if _, err := c.listing(context.Background(), "76df3287-6cda-33eb-8e9a-044b5e15ffdd"); err == nil || calls != 1 {
		t.Fatalf("redirect should be refused: calls=%d err=%v", calls, err)
	}
}

func TestCoverArtCooldownSurvivesRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": {"3"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	const release = "76df3287-6cda-33eb-8e9a-044b5e15ffdd"
	if _, err := s.coverArt.listing(t.Context(), release); err == nil {
		t.Fatal("rate limit was accepted")
	}
	s.Close()
	s = reopen()
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := s.coverArt.listing(ctx, release); err == nil || calls != 1 {
		t.Fatalf("restart bypassed cooldown: calls=%d err=%v", calls, err)
	}
	if _, err := s.db.Exec("UPDATE cover_art_cooldown SET until='pending' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.coverArt.listing(t.Context(), release); err == nil || calls != 1 {
		t.Fatalf("interrupted request bypassed hold: calls=%d err=%v", calls, err)
	}
}

func TestCoverArtListingBoundaries(t *testing.T) {
	const release = "76df3287-6cda-33eb-8e9a-044b5e15ffdd"
	item := `{"id":24546038908,"approved":true,"front":true,"back":false,"types":["Front"],"comment":"","image":"http://invalid.example/secret.jpg"}`
	body := func(id string, rows string) []byte {
		return []byte(fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[%s]}`, id, rows))
	}
	got, err := readCoverArtListing(body(release, item), release)
	if err != nil || len(got.Images) != 1 || got.Images[0].ID != "24546038908" || !got.Images[0].Front {
		t.Fatalf("valid numeric summary: %#v %v", got, err)
	}
	for name, raw := range map[string][]byte{
		"different release":      body("00000000-0000-0000-0000-000000000000", item),
		"duplicate image fields": body(release, strings.Replace(item, `"front":true`, `"front":true,"Front":false`, 1)),
		"duplicate image id":     body(release, item+","+item),
		"missing array":          []byte(fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s"}`, release)),
		"oversized":              append(body(release, item), make([]byte, 1<<20)...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readCoverArtListing(raw, release); err == nil {
				t.Fatal("accepted unsafe listing")
			}
		})
	}
	quoted := strings.Replace(item, `"id":24546038908`, `"id":"24546038908"`, 1)
	if _, err := readCoverArtListing(body(release, quoted), release); err != nil {
		t.Fatalf("valid string identifier: %v", err)
	}
}

func TestCoverArtObservationConsentAndRetention(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	before := j
	files := recoveryFiles(t, s)
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://coverartarchive.org/release/"+mbReleaseID+"/" {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":24546038908,"approved":true,"front":true,"back":false,"types":["Front"],"comment":"","image":"http://invalid.example/secret.jpg"}]}`, mbReleaseID)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	token := j.RecordingObservation().CoverArtToken()
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, token, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, "forged", true); err == nil {
		t.Fatal("forged binding accepted")
	}
	got, _ := s.Get(j.ID)
	if calls != 0 || !reflect.DeepEqual(before, got) {
		t.Fatal("refusal changed state or sent a request")
	}
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, token, true); err != nil {
		t.Fatal(err)
	}
	j, _ = s.Get(j.ID)
	p := j.RecordingObservation().CoverArt
	if calls != 1 || p.Status != "observed" || p.Preview.Release != mbReleaseID || len(p.Preview.Images) != 1 || p.Preview.Images[0].ID != "24546038908" {
		t.Fatalf("bad observation: %+v", p)
	}
	if !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.Draft, before.Draft) || j.Approved != nil || j.Selected != nil || j.Release != nil || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("observation changed authority, metadata or files")
	}
	prior := p.Preview
	// Drop the cached listing so the next observation sends a request.
	if _, err := s.db.Exec("DELETE FROM cover_art_cache"); err != nil {
		t.Fatal(err)
	}
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	})
	failure := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true)
	if failure == nil {
		t.Fatal("invalid listing accepted")
	}
	j, _ = s.Get(j.ID)
	p = j.RecordingObservation().CoverArt
	if p.Status != "failed" || !reflect.DeepEqual(p.Preview, prior) {
		t.Fatal("failure lost earlier observation")
	}
	s.Close()
	s = reopen()
	j, _ = s.Get(j.ID)
	if p = j.RecordingObservation().CoverArt; p.Status != "failed" || !reflect.DeepEqual(p.Preview, prior) {
		t.Fatal("restart lost observation or failure")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.RecordingSearch.Selected.CoverArt.Preview.Images[0].Future', 'preserve') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	calls = 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err == nil || calls != 0 || recoveryBody(t, s, j.ID) != raw {
		t.Fatalf("unknown nested evidence changed or dispatched: calls=%d err=%v", calls, err)
	}
}

func TestCoverArtDispatchRejectsChangedReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	})
	trigger := fmt.Sprintf(`CREATE TRIGGER change_review_at_cover_art_reservation AFTER INSERT ON cover_art_cooldown BEGIN UPDATE jobs SET body=json_set(body, '$.Revision', json_extract(body, '$.Revision') + 1) WHERE id=%d; END`, j.ID)
	if _, err := s.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err == nil || calls != 0 {
		t.Fatalf("changed review was dispatched: calls=%d err=%v", calls, err)
	}
}

func TestCoverArtRejectsUnknownSavedEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	raw := recoveryBody(t, s, j.ID)
	raw = raw[:len(raw)-1] + `,"FutureEvidence":{"unsafe":1}}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err == nil {
		t.Fatal("unsupported saved evidence accepted")
	}
	if calls != 0 || recoveryBody(t, s, j.ID) != raw {
		t.Fatal("unsupported evidence was changed or a request was sent")
	}
}

func TestCoverArtLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := recordingRelationshipLinkTarget(t, s)
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	synctest.Test(t, func(t *testing.T) {
		s.slots = make(chan struct{}, 2)
		s.slots <- struct{}{}
		s.slots <- struct{}{}
		calls := 0
		s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
		})
		done := make(chan error, 1)
		go func() {
			done <- s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true)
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

func TestCoverArtDiscardsChangedSourceResponse(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[]}`, mbReleaseID)
		reader := &lrclibChangeOnRead{ReadCloser: io.NopCloser(strings.NewReader(body)), change: func() {
			if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
				t.Error(err)
			}
		}}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: reader, Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err == nil || calls != 1 {
		t.Fatalf("changed source accepted: calls=%d err=%v", calls, err)
	}
	j, _ = s.Get(j.ID)
	if p := j.RecordingObservation().CoverArt; p.Status != "incomplete" || p.Preview != nil {
		t.Fatalf("stale response was saved: %+v", p)
	}
}

func TestCoverArtValidatedRedirects(t *testing.T) {
	const release = "76df3287-6cda-33eb-8e9a-044b5e15ffdd"
	for name, tc := range map[string]struct {
		url string
		hop int
	}{
		"other domain":                {"https://archive.org.invalid/download/mbid-" + release + "/index.json", 0},
		"insecure":                    {"http://archive.org/download/mbid-" + release + "/index.json", 0},
		"wrong release":               {"https://archive.org/download/mbid-00000000-0000-0000-0000-000000000000/index.json", 0},
		"image instead of metadata":   {"https://dn711103.ca.archive.org/0/items/mbid-" + release + "/image.jpg", 1},
		"untrusted archive subdomain": {"https://untrusted.ca.archive.org/0/items/mbid-" + release + "/index.json", 1},
		"credentials":                 {"https://user@archive.org/download/mbid-" + release + "/index.json", 0},
		"query":                       {"https://archive.org/download/mbid-" + release + "/index.json?x=1", 0},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := coverArtRedirect(tc.url, release, tc.hop); err == nil {
				t.Fatal("unsafe redirect accepted")
			}
		})
	}
	c := newCoverArtArchive(nil)
	c.interval = 0
	calls := 0
	c.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		var status int
		var location, body string
		switch calls {
		case 1:
			if r.URL.String() != "https://coverartarchive.org/release/"+release+"/" {
				t.Fatal(r.URL)
			}
			status, location = http.StatusTemporaryRedirect, "https://archive.org/download/mbid-"+release+"/index.json"
		case 2:
			if r.URL.String() != "https://archive.org/download/mbid-"+release+"/index.json" {
				t.Fatal(r.URL)
			}
			status, location = http.StatusFound, "https://dn711103.ca.archive.org/0/items/mbid-"+release+"/index.json"
		case 3:
			if r.URL.String() != "https://dn711103.ca.archive.org/0/items/mbid-"+release+"/index.json" {
				t.Fatal(r.URL)
			}
			status, body = http.StatusOK, `{"release":"https://musicbrainz.org/release/`+release+`","images":[]}`
		default:
			t.Fatal("unexpected request")
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {location}, "Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	if result, err := c.listing(t.Context(), release); err != nil || calls != 3 || result.Release != release {
		t.Fatalf("valid listing redirects failed: calls=%d result=%+v err=%v", calls, result, err)
	}
}

type coverArtChangeOnClose struct {
	io.ReadCloser
	change func()
}

func (r *coverArtChangeOnClose) Close() error {
	r.change()
	return r.ReadCloser.Close()
}

func TestCoverArtRedirectStopsWhenReviewChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body := &coverArtChangeOnClose{ReadCloser: io.NopCloser(strings.NewReader("")), change: func() {
			current, err := s.Get(j.ID)
			if err != nil {
				t.Error(err)
				return
			}
			if err := s.SaveDraft(j.ID, current.Revision, map[string]string{}); err != nil {
				t.Error(err)
			}
		}}
		return &http.Response{StatusCode: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"https://archive.org/download/mbid-" + mbReleaseID + "/index.json"}}, Body: body, Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err == nil || calls != 1 {
		t.Fatalf("changed review allowed redirect: calls=%d err=%v", calls, err)
	}
}

func TestCoverArtNullFlagPreservesEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[{"id":1,"approved":true,"front":true,"back":false,"types":["Front"],"comment":""}]}`, mbReleaseID)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "unrelated.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	original := recoveryBody(t, s, j.ID)
	var raw string
	for _, path := range []string{
		"$.RecordingSearch.Selected.CoverArt.Number",
		"$.RecordingSearch.Selected.CoverArt.Preview.At",
		"$.RecordingSearch.Selected.CoverArt.Preview.Images",
		"$.RecordingSearch.Selected.CoverArt.Preview.Images[0].ID",
		"$.RecordingSearch.Selected.CoverArt.Preview.Images[0].Approved",
		"$.RecordingSearch.Selected.CoverArt.Preview.Images[0].Front",
		"$.RecordingSearch.Selected.CoverArt.Preview.Images[0].Types",
		"$.RecordingSearch.Selected.CoverArt.Preview.Images[0].Types[0]",
	} {
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, ?, NULL) WHERE id=?`, original, path, j.ID); err != nil {
			t.Fatal(err)
		}
		raw = recoveryBody(t, s, j.ID)
		if _, err := s.Get(j.ID); err == nil {
			t.Fatalf("null evidence was accepted: %s", path)
		}
		if err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision+1, "ignored", true); err == nil || recoveryBody(t, s, j.ID) != raw {
			t.Fatalf("null evidence was rewritten: %s", path)
		}
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(?, '$.RecordingSearch.Selected.CoverArt.Preview.Images[0].Approved') WHERE id=?`, original, j.ID); err != nil {
		t.Fatal(err)
	}
	raw = recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("missing archive approval was displayed as false")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, '$.LinkPrior.Review.RecordingSearch', json_extract(?, '$.RecordingSearch'), '$.LinkPrior.Review.RecordingSearch.Selected.CoverArt.Preview.Images[0].Approved', NULL, '$.RecordingSearch', NULL) WHERE id=?`, original, original, j.ID); err != nil {
		t.Fatal(err)
	}
	raw = recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("null linked artwork evidence was accepted")
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart changed saved artwork evidence")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("incompatible artwork evidence blocked unrelated queued work")
	}
}

// A listing is reused for an hour. A hit sends no request, keeps the cooldown
// and saves the provider observation time; failures are not cached.
func TestCoverArtListingCache(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	s.coverArt.interval = 0
	calls := 0
	s.coverArt.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body := fmt.Sprintf(`{"release":"https://musicbrainz.org/release/%s","images":[]}`, mbReleaseID)
		if calls == 1 {
			body = `{}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	observe := func() (*CoverArtObservation, error) {
		t.Helper()
		j, _ = s.Get(j.ID)
		err := s.ObserveCoverArt(t.Context(), j.ID, j.Revision, j.RecordingObservation().CoverArtToken(), true)
		j, _ = s.Get(j.ID)
		return j.RecordingObservation().CoverArt, err
	}
	if _, err := observe(); err == nil || calls != 1 {
		t.Fatalf("invalid listing accepted: calls=%d err=%v", calls, err)
	}
	first, err := observe()
	if err != nil || calls != 2 {
		t.Fatalf("failure was cached: calls=%d err=%v", calls, err)
	}
	cooldown := savedCooldown(t, s, "cover_art_cooldown")
	hit, err := observe()
	if err != nil || calls != 2 || hit.Status != "observed" || !hit.Preview.At.Equal(first.Preview.At) || savedCooldown(t, s, "cover_art_cooldown") != cooldown {
		t.Fatalf("cache hit: calls=%d err=%v at=%v first=%v", calls, err, hit.Preview.At, first.Preview.At)
	}
	refuse := context.WithValue(t.Context(), providerRequestCheckKey{}, func() error { return errors.New("synthetic refusal") })
	if _, err := s.coverArt.listing(refuse, mbReleaseID); err == nil || calls != 2 {
		t.Fatalf("cache hit skipped the request check: calls=%d err=%v", calls, err)
	}
	if _, err := s.db.Exec("UPDATE cover_art_cooldown SET until='pending' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := observe(); err == nil || calls != 2 {
		t.Fatalf("cache hit bypassed the interrupted-request hold: calls=%d err=%v", calls, err)
	}
	if _, err := s.db.Exec("UPDATE cover_art_cooldown SET until=? WHERE id=1", cooldown); err != nil {
		t.Fatal(err)
	}
	item := `{"ID":"1","Approved":true,"Front":true,"Back":false,"Types":["Front"],"Comment":""}`
	for name, body := range map[string]string{
		"another release": fmt.Sprintf(`{"Release":%q,"Images":[%s]}`, mbRecording, item),
		"missing images":  fmt.Sprintf(`{"Release":%q}`, mbReleaseID),
		"duplicate image": fmt.Sprintf(`{"Release":%q,"Images":[%s,%s]}`, mbReleaseID, item, item),
	} {
		if _, err := s.db.Exec("UPDATE cover_art_cache SET body=?", body); err != nil {
			t.Fatal(err)
		}
		p, err := observe()
		if err == nil || calls != 2 || p.Status != "failed" || !reflect.DeepEqual(p.Preview, hit.Preview) {
			t.Fatalf("%s cache entry changed the previous observation: calls=%d err=%v", name, calls, err)
		}
	}
	if _, err := s.db.Exec("UPDATE cover_art_cache SET body='{'"); err != nil {
		t.Fatal(err)
	}
	if p, err := observe(); err == nil || calls != 2 || p.Status != "failed" {
		t.Fatalf("unreadable cache was hidden or replaced by a request: calls=%d err=%v", calls, err)
	}
	if _, err := s.db.Exec("UPDATE cover_art_cache SET at=at-?", (2 * time.Hour).Nanoseconds()); err != nil {
		t.Fatal(err)
	}
	if p, err := observe(); err != nil || calls != 3 || !p.Preview.At.After(first.Preview.At) {
		t.Fatalf("expired entry was reused: calls=%d err=%v", calls, err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := observe(); err == nil || calls != 3 {
		t.Fatalf("cache hit accepted a changed source: calls=%d err=%v", calls, err)
	}
}

// coverArtImageFixture serves the documented 307 and 302 redirects to one
// archive file and then the given final response. It never contacts a network.
func coverArtImageFixture(t *testing.T, c *coverArtArchive, release, id, first, second string, final func() *http.Response) *int {
	t.Helper()
	calls := 0
	c.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		redirect := func(status int, location string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: http.Header{"Location": {location}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		switch calls {
		case 1:
			if r.URL.String() != "https://coverartarchive.org/release/"+release+"/"+id || r.Header.Get("User-Agent") != userAgent {
				t.Fatalf("unexpected first request: %s", r.URL)
			}
			return redirect(http.StatusTemporaryRedirect, first)
		case 2:
			if r.URL.String() != first {
				t.Fatalf("unexpected second request: %s", r.URL)
			}
			return redirect(http.StatusFound, second)
		case 3:
			if r.URL.String() != second {
				t.Fatalf("unexpected image request: %s", r.URL)
			}
			resp := final()
			resp.Request = r
			return resp, nil
		}
		t.Fatal("unexpected extra request")
		return nil, nil
	})
	return &calls
}

func coverArtImageBytes(t *testing.T, format string, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{200, 20, 20, 255})
	var b bytes.Buffer
	var err error
	if format == "png" {
		err = png.Encode(&b, img)
	} else {
		err = jpeg.Encode(&b, img, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func coverArtImageResponse(kind string, data []byte) func() *http.Response {
	return func() *http.Response {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {kind}}, ContentLength: int64(len(data)), Body: io.NopCloser(bytes.NewReader(data))}
	}
}

// Offline validation path for exact image retrieval; see docs/PROVIDER-ENTRY.md.
func TestCoverArtImageRetrievesExactImage(t *testing.T) {
	const release, id = "76df3287-6cda-33eb-8e9a-044b5e15ffdd", "829521842"
	for suffix, kind := range map[string]string{"jpg": "image/jpeg", "png": "image/png"} {
		t.Run(suffix, func(t *testing.T) {
			c := newCoverArtArchive(nil)
			c.interval = 0
			data := coverArtImageBytes(t, suffix, 64, 48)
			file := "mbid-" + release + "-" + id + "." + suffix
			calls := coverArtImageFixture(t, c, release, id,
				"https://archive.org/download/mbid-"+release+"/"+file,
				"https://ia800100.us.archive.org/12/items/mbid-"+release+"/"+file,
				coverArtImageResponse(kind, data))
			got, err := c.image(t.Context(), release, id)
			if err != nil || *calls != 3 {
				t.Fatalf("calls=%d err=%v", *calls, err)
			}
			if got.Release != release || got.ID != id || got.Format != suffix || got.Width != 64 || got.Height != 48 || got.SHA256 != artworkHash(data) || !bytes.Equal(got.Data, data) {
				t.Fatalf("unexpected image: %+v", got)
			}
		})
	}
}

func TestCoverArtImageRefusesOtherIdentity(t *testing.T) {
	const release, id = "76df3287-6cda-33eb-8e9a-044b5e15ffdd", "123"
	file := "mbid-" + release + "-" + id + ".jpg"
	for name, tc := range map[string]struct {
		url string
		hop int
	}{
		"other release":     {"https://archive.org/download/mbid-00000000-0000-0000-0000-000000000000/mbid-00000000-0000-0000-0000-000000000000-123.jpg", 0},
		"release mismatch":  {"https://archive.org/download/mbid-" + release + "/mbid-00000000-0000-0000-0000-000000000000-123.jpg", 0},
		"longer image id":   {"https://archive.org/download/mbid-" + release + "/mbid-" + release + "-1234.jpg", 0},
		"thumbnail":         {"https://archive.org/download/mbid-" + release + "/mbid-" + release + "-123_thumb250.jpg", 0},
		"sized thumbnail":   {"https://archive.org/download/mbid-" + release + "/mbid-" + release + "-123-250.jpg", 0},
		"unsupported gif":   {"https://archive.org/download/mbid-" + release + "/mbid-" + release + "-123.gif", 0},
		"listing":           {"https://archive.org/download/mbid-" + release + "/index.json", 0},
		"insecure":          {"http://archive.org/download/mbid-" + release + "/" + file, 0},
		"port":              {"https://archive.org:8443/download/mbid-" + release + "/" + file, 0},
		"query":             {"https://archive.org/download/mbid-" + release + "/" + file + "?x=1", 0},
		"encoded path":      {"https://archive.org/download/mbid-" + release + "/mbid-" + release + "-123%2Ejpg", 0},
		"server too early":  {"https://ia800100.us.archive.org/12/items/mbid-" + release + "/" + file, 0},
		"untrusted server":  {"https://evil.us.archive.org/12/items/mbid-" + release + "/" + file, 1},
		"server other item": {"https://ia800100.us.archive.org/12/items/mbid-00000000-0000-0000-0000-000000000000/" + file, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := coverArtImageRedirect(tc.url, release, id, tc.hop); err == nil {
				t.Fatal("unsafe image redirect accepted")
			}
		})
	}
	c := newCoverArtArchive(nil)
	c.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("request sent for an invalid identity: %s", r.URL)
		return nil, nil
	})
	for _, bad := range [][2]string{{release, "front"}, {release, "0"}, {release, "0123"}, {release, "123-250"}, {strings.ToUpper(release), id}, {"", id}} {
		if _, err := c.image(t.Context(), bad[0], bad[1]); err == nil {
			t.Fatalf("accepted identity %q", bad)
		}
	}
}

func TestCoverArtImageRefusesUnsafeResponses(t *testing.T) {
	const release, id = "76df3287-6cda-33eb-8e9a-044b5e15ffdd", "829521842"
	file := func(suffix string) string { return "mbid-" + release + "-" + id + "." + suffix }
	first := func(suffix string) string { return "https://archive.org/download/mbid-" + release + "/" + file(suffix) }
	second := func(suffix string) string {
		return "https://ia800100.us.archive.org/12/items/mbid-" + release + "/" + file(suffix)
	}
	jpg := coverArtImageBytes(t, "jpg", 16, 16)
	pngData := coverArtImageBytes(t, "png", 16, 16)
	streamed := func(data []byte) func() *http.Response {
		return func() *http.Response {
			resp := coverArtImageResponse("image/jpeg", data)()
			resp.ContentLength = -1
			return resp
		}
	}
	for name, tc := range map[string]struct {
		firstSuffix, secondSuffix string
		final                     func() *http.Response
	}{
		"changed suffix":     {"jpg", "png", coverArtImageResponse("image/png", pngData)},
		"wrong content type": {"jpg", "jpg", coverArtImageResponse("text/html", jpg)},
		"declared oversize": {"jpg", "jpg", func() *http.Response {
			r := coverArtImageResponse("image/jpeg", jpg)()
			r.ContentLength = maxArchiveArtworkBytes + 1
			return r
		}},
		"streamed oversize": {"jpg", "jpg", streamed(append(append([]byte(nil), jpg...), make([]byte, maxArchiveArtworkBytes)...))},
		"empty":             {"jpg", "jpg", streamed(nil)},
		"truncated":         {"jpg", "jpg", coverArtImageResponse("image/jpeg", jpg[:len(jpg)/2])},
		"png labelled jpeg": {"jpg", "jpg", coverArtImageResponse("image/jpeg", pngData)},
		"too wide":          {"png", "png", coverArtImageResponse("image/png", coverArtImageBytes(t, "png", maxCoverArtSide+1, 1))},
		"not found after hops": {"jpg", "jpg", func() *http.Response {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCoverArtArchive(nil)
			c.interval = 0
			coverArtImageFixture(t, c, release, id, first(tc.firstSuffix), second(tc.secondSuffix), tc.final)
			if got, err := c.image(t.Context(), release, id); err == nil || got.Data != nil {
				t.Fatalf("unsafe image accepted: %+v", got)
			}
		})
	}
	t.Run("direct image without redirects", func(t *testing.T) {
		c := newCoverArtArchive(nil)
		c.client.Transport = coverArtRoundTrip(func(r *http.Request) (*http.Response, error) {
			resp := coverArtImageResponse("image/jpeg", jpg)()
			resp.Request = r
			return resp, nil
		})
		if _, err := c.image(t.Context(), release, id); err == nil {
			t.Fatal("image accepted without the documented redirects")
		}
	})
}
