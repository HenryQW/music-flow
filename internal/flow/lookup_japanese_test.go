package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestLookupJapaneseFallbackRestartAndLiteralText(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionNullReview(t, s)
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		q := r.URL.Query()
		if r.Method != "GET" || r.URL.Path != "/search" || q.Get("country") != []string{"JP", "US"}[min(int(n)-1, 1)] || q.Get("term") != "カナ 漢字 臺灣 台湾 café <x> 周杰倫 Artist" || q.Get("entity") != "song" || q.Get("media") != "music" || q.Get("limit") != "25" || len(q) != 5 {
			t.Errorf("unexpected native search or changed text: %s", r.URL)
		}
		if q.Get("country") == "JP" {
			fmt.Fprint(w, `{"results":[]}`)
			return
		}
		fmt.Fprint(w, collectionBody)
	})
	draft := map[string]string{"TITLE": "  カナ 漢字 臺灣 台湾 café <x>　", "ARTIST": " 周杰倫\nArtist "}
	if err := s.Lookup(t.Context(), j.ID, j.Revision, draft, Query{Store: "japanese", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if calls.Load() != 2 || got.Lookup.Store != "US" || len(got.Lookup.Candidates) != 1 || got.Lookup.Candidates[0].Store != "US" || !reflect.DeepEqual(got.Lookup.Attempts, []LookupAttempt{{"JP", "empty"}, {"US", "candidates returned"}, {"GB", "not attempted"}}) {
		t.Fatalf("wrong fallback identity or attempts: %+v", got.Lookup)
	}
	if got.Draft["TITLE"] != draft["TITLE"] || got.Draft["ARTIST"] != draft["ARTIST"] || got.Selected != nil || got.Approved != nil || got.DraftITunesTitle != nil || got.DraftITunesArtist != nil || got.State != "review" || !reflect.DeepEqual(got.Proposed, j.Proposed) {
		t.Fatal("search changed exact input or granted authority")
	}
	s.Close()
	s = reopen()
	if after := mustJob(t, s); !reflect.DeepEqual(got, after) || after.Query.Store != "japanese" || after.Query.By != "artist" || after.Query.Fresh {
		t.Fatal("restart lost saved controls, exact text or attempts")
	}
}

func checkJapaneseRetainedReview(t *testing.T, before, got Job) {
	t.Helper()
	if !reflect.DeepEqual(before.Selected, got.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, got.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, got.DraftITunesArtist) || !reflect.DeepEqual(before.DraftResolution, got.DraftResolution) || !reflect.DeepEqual(before.DraftArtistResolution, got.DraftArtistResolution) || !reflect.DeepEqual(before.Draft, got.Draft) || !reflect.DeepEqual(before.Proposed, got.Proposed) {
		t.Fatal("search replaced earlier selection, field decisions or metadata")
	}
	if !reflect.DeepEqual(before.Lookup.Collection, got.Lookup.Collection) || before.Lookup.CollectionIntegrity != got.Lookup.CollectionIntegrity || before.Lookup.CollectionSelectionIntegrity != got.Lookup.CollectionSelectionIntegrity || got.checkCollectionEvidence() != nil || got.Approved != nil || got.State != "review" || got.Pending != nil || len(got.Owned) != 0 {
		t.Fatal("search lost numeric provenance or granted processing authority")
	}
}

func TestLookupJapaneseEmptyAndFailedNumericTransition(t *testing.T) {
	for _, response := range []struct {
		name string
		code int
		body string
	}{
		{"empty", 200, `{"results":[]}`}, {"forbidden", 403, ""}, {"limited", 429, ""},
		{"malformed", 200, `{`}, {"null-results", 200, `{"results":null}`},
		{"unreadable", 200, `{"results":[{"wrapperType":"track","kind":"song","trackId":1}]}`},
	} {
		t.Run(response.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/lookup" {
					fmt.Fprint(w, collectionBody)
					return
				}
				if r.URL.Query().Get("country") == "JP" {
					fmt.Fprint(w, `{"results":[]}`)
					return
				}
				w.WriteHeader(response.code)
				fmt.Fprint(w, response.body)
			})
			before := collectionNullSelected(t, s, j)
			q := Query{Store: JapaneseStores, By: "artist"}
			if err := s.Lookup(t.Context(), j.ID, before.Revision, nil, q); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			checkJapaneseRetainedReview(t, before, got)
			if response.name == "empty" {
				if calls.Load() != 4 || got.Lookup.Store != "GB" || got.Lookup.Origin != "" || len(got.Lookup.Candidates) != 0 || got.Lookup.Failure != "" || !reflect.DeepEqual(got.Lookup.Attempts, []LookupAttempt{{"JP", "empty"}, {"US", "empty"}, {"GB", "empty"}}) {
					t.Fatal("all-empty plan changed order or origin", got.Lookup)
				}
				for _, fresh := range []bool{false, true} {
					q.Fresh = fresh
					if err := s.Lookup(t.Context(), got.ID, got.Revision, nil, q); err != nil {
						t.Fatal(err)
					}
					got = mustJob(t, s)
					want := int32(4)
					if fresh {
						want = 7
					}
					if calls.Load() != want {
						t.Fatal("empty cache or retry bypass changed", calls.Load())
					}
					checkJapaneseRetainedReview(t, before, got)
				}
			} else if calls.Load() != 3 || got.Lookup.Store != "HK" || got.Lookup.Origin != collectionOrigin || !strings.Contains(got.Lookup.Failure, "US storefront") || !reflect.DeepEqual(got.Lookup.Candidates, before.Lookup.Candidates) || !reflect.DeepEqual(got.Lookup.Attempts, before.Lookup.Attempts) || got.SearchAttempt == nil || got.SearchAttempt.Status != "failed" || got.SearchAttempt.Failure != got.Lookup.Failure || !reflect.DeepEqual(got.SearchAttempt.Attempts, []LookupAttempt{{"JP", "empty"}, {"US", "failed"}, {"GB", "not attempted"}}) {
				t.Fatal("failure hid retained numeric identity or continued fallback", got.Lookup, got.SearchAttempt)
			}
		})
	}
}

func TestLookupJapaneseStaleOrCancelledFallback(t *testing.T) {
	for _, stop := range []string{"source", "numeric evidence", "retry-source", "cancel"} {
		t.Run(stop, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			started, release := make(chan struct{}), make(chan struct{})
			releaseResponse := sync.OnceFunc(func() { close(release) })
			defer releaseResponse()
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/lookup" {
					fmt.Fprint(w, collectionBody)
					return
				}
				if r.URL.Query().Get("country") == "US" {
					close(started)
					<-release
					if stop == "retry-source" {
						w.WriteHeader(503)
					}
				}
				fmt.Fprint(w, `{"results":[]}`)
			})
			before := collectionNullSelected(t, s, j)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				done <- s.Lookup(ctx, j.ID, before.Revision, nil, Query{Store: JapaneseStores, By: "artist", Fresh: true})
			}()
			<-started
			switch stop {
			case "source", "retry-source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "numeric evidence":
				collectionTextMutate(t, s, `json_remove(body,'$.Lookup.Collection')`)
			case "cancel":
				cancel()
			}
			snapshot := collectionTextState(t, s)
			releaseResponse()
			if err := <-done; err == nil || stop == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("late fallback accepted or cancellation lost", err)
			}
			if calls.Load() != 3 || !reflect.DeepEqual(snapshot, collectionTextState(t, s)) || snapshot.job.Query.Store != JapaneseStores {
				t.Fatal("late result replaced exact committed review or continued fallback")
			}
		})
	}
}

func TestLookupJapaneseNumericTransitionCapacity(t *testing.T) {
	for _, size := range []int{540000, 500000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			link := "https://music.apple.com/" + strings.Repeat("x", size)
			body := strings.Replace(collectionBody, `"trackName":`, `"trackViewUrl":"`+link+`","trackName":`, 1)
			starts := make(chan collectionTextSnapshot, 1)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/lookup" {
					fmt.Fprint(w, collectionBody)
					return
				}
				if r.URL.Query().Get("country") == "JP" {
					starts <- collectionTextState(t, s)
					fmt.Fprint(w, `{"results":[]}`)
					return
				}
				fmt.Fprint(w, body)
			})
			before := collectionNullSelected(t, s, j)
			err := s.Lookup(t.Context(), j.ID, before.Revision, nil, Query{Store: JapaneseStores, By: "artist"})
			start, after := <-starts, collectionTextState(t, s)
			checkJapaneseRetainedReview(t, before, after.job)
			if calls.Load() != 3 || start.job.Query.Store != JapaneseStores {
				t.Fatal("plan dispatched outside JP then US or lost committed query")
			}
			if size == 540000 {
				if err == nil || !strings.Contains(err.Error(), "524288") || !reflect.DeepEqual(start, after) {
					t.Fatal("oversized numeric-backed result changed committed review", err)
				}
				// A cached response cannot bypass the final numeric size guard.
				err = s.Lookup(t.Context(), j.ID, after.job.Revision, nil, Query{Store: JapaneseStores, By: "artist"})
				cached := collectionTextState(t, s)
				expected := after.job
				expected.Revision++
				if err == nil || calls.Load() != 3 || !reflect.DeepEqual(expected, cached.job) || !reflect.DeepEqual(after.history, cached.history) {
					t.Fatal("cached result bypassed numeric capacity or erased evidence", err)
				}
			} else if err != nil || after.job.Lookup.Origin != "" || after.job.Lookup.Store != "US" || after.job.Lookup.Candidates[0].TrackURL != link || len(after.raw) > MaxInitialRecordBytes || after.job.CandidateChosen(after.job.Lookup.Candidates[0]) {
				t.Fatal("bounded numeric-to-text result lost exact ordinary evidence or silently selected it", err)
			}
		})
	}
}

func TestLookupJapaneseStandaloneCountriesStaySingle(t *testing.T) {
	for _, country := range []string{"JP", "US", "GB"} {
		t.Run(country, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Query().Get("country") != country {
					t.Error("single storefront changed")
				}
				fmt.Fprint(w, `{"results":[]}`)
			})
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: country, By: "artist"}); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if calls.Load() != 1 || got.Lookup.Store != country || len(got.Lookup.Attempts) != 0 {
				t.Fatal("individual country became a guided plan")
			}
		})
	}
}
