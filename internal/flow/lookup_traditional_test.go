package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestLookupTraditionalChineseFallbackRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("country") == "TW" {
			fmt.Fprint(w, `{"results":[]}`)
			return true
		}
		return false
	}
	j, src := lookupSource(t, s, f)
	before, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	draft := map[string]string{"TITLE": "  臺灣 台湾 日本語 カナ & café <x>　", "ALBUM": " 原版  Album\n臺灣　台湾 "}
	q := Query{Store: "traditional-chinese", By: "album", Fresh: true}
	if err = s.Lookup(t.Context(), j.ID, j.Revision, draft, q); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	want := []LookupAttempt{{"TW", "empty"}, {"HK", "candidates returned"}, {"CN", "not attempted"}}
	if f.count() != 2 || j.Lookup.Store != "HK" || len(j.Lookup.Candidates) == 0 || !reflect.DeepEqual(j.Lookup.Attempts, want) {
		t.Fatalf("unexpected fallback: %+v", j.Lookup)
	}
	f.mu.Lock()
	requests := append([]string(nil), f.requests...)
	f.mu.Unlock()
	for _, request := range requests {
		u, err := url.Parse(request)
		if err != nil {
			t.Fatal(err)
		}
		values := u.Query()
		if u.Path != "/search" || values.Get("term") != "臺灣 台湾 日本語 カナ & café <x> 原版 Album 臺灣 台湾" || values.Get("entity") != "song" || values.Get("media") != "music" || values.Get("limit") != "25" || len(values) != 5 {
			t.Fatalf("text or native search changed: %s", request)
		}
	}
	for _, c := range j.Lookup.Candidates {
		if c.Store != "HK" {
			t.Fatal("candidate lost its concrete storefront")
		}
	}
	if j.Draft["TITLE"] != draft["TITLE"] || j.Draft["ALBUM"] != draft["ALBUM"] {
		t.Fatal("search changed saved input text")
	}
	if j.Selected != nil || j.Approved != nil || j.DraftITunesTitle != nil || j.DraftITunesArtist != nil || j.State != "review" {
		t.Fatal("search granted authority")
	}
	s.Close()
	s = reopen()
	s.Catalogue.Base = f.URL
	got := mustJob(t, s)
	if !reflect.DeepEqual(got, j) || got.Query.Store != "traditional-chinese" || got.Query.By != "album" || got.Query.Fresh {
		t.Fatal("restart changed saved query, draft or attempts")
	}
	if err = s.Select(t.Context(), got.ID, got.Revision, nil, 1721464906); err != nil {
		t.Fatal(err)
	}
	got = mustJob(t, s)
	if got.Selected == nil || f.last().Get("country") != "HK" || got.Selected.Store != "HK" || got.Selected.CollectionID != 1721464893 || got.Selected.TrackID != 1721464906 {
		t.Fatal("selection lost concrete candidate identity")
	}
	if after, err := fileHash(src); err != nil || after != before {
		t.Fatal("search changed source bytes", err)
	}
}

func TestLookupTraditionalChineseEmptyCacheAndRetry(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	f.reply = func(w http.ResponseWriter, r *http.Request) bool {
		fmt.Fprint(w, `{"results":[]}`)
		return true
	}
	j, _ := lookupSource(t, s, f)
	q := Query{Store: TraditionalChineseStores, By: "artist"}
	for i, fresh := range []bool{false, false, true} {
		q.Fresh = fresh
		if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, q); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if j.Lookup.Store != "CN" || len(j.Lookup.Candidates) != 0 || j.Lookup.Failure != "" || !reflect.DeepEqual(j.Lookup.Attempts, []LookupAttempt{{"TW", "empty"}, {"HK", "empty"}, {"CN", "empty"}}) {
			t.Fatalf("empty search: %+v", j.Lookup)
		}
		if want := []int{3, 3, 6}[i]; f.count() != want {
			t.Fatalf("cache or retry changed: %d requests, want %d", f.count(), want)
		}
	}
}

func TestLookupTraditionalChineseFailureKeepsResultsAndSelection(t *testing.T) {
	for _, response := range []struct {
		name string
		code int
		body string
	}{
		{"forbidden", 403, ""}, {"limited", 429, ""},
		{"malformed", 200, `{`}, {"missing-results", 200, `{}`}, {"null-results", 200, `{"results":null}`},
		{"unreadable", 200, `{"results":[{"wrapperType":"track","kind":"song","trackId":1}]}`},
	} {
		t.Run(response.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			f := newFakeITunes(t)
			j, _ := lookupSource(t, s, f)
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "TW", By: "artist"}); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 1721464906); err != nil {
				t.Fatal(err)
			}
			before := mustJob(t, s)
			f.mu.Lock()
			f.reply = func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Query().Get("country") == "TW" {
					fmt.Fprint(w, `{"results":[]}`)
				} else {
					w.WriteHeader(response.code)
					fmt.Fprint(w, response.body)
				}
				return true
			}
			f.mu.Unlock()
			if err := s.Lookup(t.Context(), j.ID, before.Revision, map[string]string{"ALBUM": "Kept edit"}, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if f.count() != 4 || got.Lookup.Failure == "" || !strings.Contains(got.Lookup.Failure, "HK storefront") || !reflect.DeepEqual(got.Lookup.Attempts, []LookupAttempt{{"TW", "empty"}, {"HK", "failed"}, {"CN", "not attempted"}}) {
				t.Fatalf("failure continued or hidden: %+v", got.Lookup)
			}
			if got.Lookup.Store != "TW" || got.Lookup.At != before.Lookup.At || !reflect.DeepEqual(got.Lookup.Candidates, before.Lookup.Candidates) || !reflect.DeepEqual(got.Selected, before.Selected) || got.Draft["ALBUM"] != "Kept edit" {
				t.Fatal("failure changed earlier candidates, identity or draft")
			}
		})
	}
}

func TestLookupTraditionalChineseStaleOrCancelledFallback(t *testing.T) {
	for _, stop := range []string{"source", "review", "retry-source", "cancel"} {
		t.Run(stop, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			f := newFakeITunes(t)
			j, src := lookupSource(t, s, f)
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "TW", By: "artist"}); err != nil {
				t.Fatal(err)
			}
			before := mustJob(t, s)
			started, release := make(chan struct{}), make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			f.mu.Lock()
			f.reply = func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Query().Get("country") == "HK" {
					close(started)
					<-release
					if stop == "retry-source" {
						w.WriteHeader(503)
					}
				}
				fmt.Fprint(w, `{"results":[]}`)
				return true
			}
			f.mu.Unlock()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- s.Lookup(ctx, j.ID, before.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true})
			}()
			<-started
			switch stop {
			case "source", "retry-source":
				if err := os.WriteFile(src, []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "review":
				current := mustJob(t, s)
				if err := s.SaveDraft(current.ID, current.Revision, map[string]string{"ALBUM": "New review"}); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			}
			close(release)
			if err := <-done; err == nil || stop == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("stale or cancelled fallback accepted", err)
			}
			got := mustJob(t, s)
			if f.count() != 3 || !reflect.DeepEqual(got.Lookup, before.Lookup) || got.Query.Store != TraditionalChineseStores || got.Approved != nil {
				t.Fatal("late fallback changed earlier results or continued")
			}
		})
	}
}

func TestLookupTraditionalChineseNeedsIndependentApproval(t *testing.T) {
	for _, path := range []string{"individual", "initial"} {
		t.Run(path, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			f := newFakeITunes(t)
			s.Catalogue.Base = f.URL
			source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist"}); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 1721464906); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if f.count() != 2 || j.Selected.Store != "TW" || j.Approved != nil || j.DraftITunesTitle != nil || j.DraftITunesArtist != nil || j.Shown("TITLE") != j.Proposed.Value("TITLE") || j.Shown("ARTIST") != j.Proposed.Value("ARTIST") {
				t.Fatal("hint or selection granted field or processing authority")
			}
			if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
				t.Fatal("search queued work", err)
			}
			input := initialInput(j)
			approve := func(in ApprovalInput) error {
				if path == "initial" {
					return s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, in, true)
				}
				return s.Approve(j.ID, j.Revision, in.Metadata, in.Note, false, false, false, in.ImportComplete, in.Profile)
			}
			missing := input
			missing.Note = ""
			if err := approve(missing); err == nil {
				t.Fatal("search replaced independent identity evidence")
			}
			missing = input
			missing.ImportComplete = false
			if err := approve(missing); err == nil {
				t.Fatal("search replaced completed-import consent")
			}
			if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
				t.Fatal("refused approval changed review")
			}
			if err := approve(input); err != nil {
				t.Fatal(err)
			}
			if path == "initial" {
				prepared := mustJob(t, s)
				if prepared.State != "review" || prepared.Approved != nil || prepared.InitialReview == nil || prepared.Query.Store != TraditionalChineseStores {
					t.Fatal("saved initial review granted processing approval")
				}
				number, err := s.PreviewInitial(revisions(prepared))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, false); err == nil {
					t.Fatal("initial processing consent was inferred")
				}
				if err = s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
			}
			got := mustJob(t, s)
			if got.State != "queued" || got.Approved == nil || got.Query != nil || got.Lookup != nil || got.Selected.Store != "TW" || got.ITunesTitle != nil || got.ITunesArtist != nil || got.AcceptedRecordingIdentity != nil || f.count() != 2 {
				t.Fatal("approval changed authority or made more requests")
			}
			for _, key := range Core {
				if got.Approved.Value(key) != j.Proposed.Value(key) || got.FieldSources[key] != "imported" {
					t.Fatal("hint granted metadata authority", key)
				}
			}
		})
	}
}

func TestLookupSingleChineseStorefrontDoesNotFallback(t *testing.T) {
	for _, store := range []string{"TW", "HK", "CN"} {
		t.Run(store, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			f := newFakeITunes(t)
			f.reply = func(w http.ResponseWriter, r *http.Request) bool {
				fmt.Fprint(w, `{"results":[]}`)
				return true
			}
			j, _ := lookupSource(t, s, f)
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: store, By: "artist"}); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if f.count() != 1 || f.last().Get("country") != store || got.Lookup.Store != store || len(got.Lookup.Attempts) != 0 || got.Query.Store != store {
				t.Fatal("individual storefront became a guided search")
			}
		})
	}
}
