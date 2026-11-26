package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const collectionBody = `{"resultCount":2,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album <observed>","artistName":"Album artist","trackCount":1},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Candidate <title>","artistName":"Candidate artist","collectionName":"Album <observed>","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000}]}`

func collectionJob(t *testing.T, s *Store) Job {
	t.Helper()
	putSource(t, s, "Album/one.m4a", releaseTags("1/1", "1/1", "Imported"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}
func discover(t *testing.T, s *Store, j Job, fresh bool) error {
	t.Helper()
	return s.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", "20", fresh)
}
func collectionProvider(t *testing.T, s *Store, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	s.Catalogue.Base = server.URL
	s.Catalogue.limit = 1000
}

func TestCollectionDiscoveryExplicitNativeLookupAndIsolation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionJob(t, s)
	original := j.Proposed
	src, _ := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	sentinel := filepath.Join(s.OutputPath, "unrelated.txt")
	if err := os.WriteFile(sentinel, []byte("unrelated output bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Draft = map[string]string{"TITLE": "Manual title", "ARTIST": "Manual artist"}
	j.DraftNote = "Keep independent identity note"
	j.Query = &Query{Store: "JP", By: "album"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/lookup" || r.URL.RawQuery != "country=HK&entity=song&id=20&limit=200" {
			t.Errorf("wrong native request: %s %s", r.Method, r.URL)
		}
		fmt.Fprint(w, collectionBody)
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if calls.Load() != 1 || len(got.Lookup.Candidates) != 1 || got.Selected != nil || got.Approved != nil || got.State != "review" || !reflect.DeepEqual(got.Query, j.Query) || !reflect.DeepEqual(got.Draft, j.Draft) || got.DraftNote != j.DraftNote || !reflect.DeepEqual(got.Proposed, original) {
		t.Fatal("discovery changed authority or lost draft", got)
	}
	if got.Lookup.CollectionID != 20 || got.Lookup.Store != "HK" || got.Lookup.Origin != collectionOrigin || got.Lookup.Collection.Status != "candidates observed; completeness not established" {
		t.Fatal(got.Lookup)
	}
	// Ordinary native revalidation remains separate; it can use only guarded cache.
	if err := s.Select(t.Context(), got.ID, got.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	got = mustJob(t, s)
	if got.Selected == nil || got.Selected.Origin != collectionOrigin || got.DraftITunesTitle != nil || got.DraftITunesArtist != nil || got.DraftTitle != nil || got.Approved != nil || calls.Load() != 1 {
		t.Fatal("selection granted field authority or bypassed cache")
	}
	selected := got.Selected
	// A saved request can reuse its cache, without selecting or changing decisions.
	if err := discover(t, s, got, false); err != nil {
		t.Fatal(err)
	}
	got = mustJob(t, s)
	if calls.Load() != 1 || !reflect.DeepEqual(got.Selected, selected) {
		t.Fatal("cache or selection changed")
	}
	saved := got
	s.Close()
	s = reopen()
	got = mustJob(t, s)
	if !reflect.DeepEqual(saved, got) {
		t.Fatal("restart changed observations")
	}
	after, _ := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	out, _ := os.ReadFile(sentinel)
	if string(src) != string(after) || string(out) != "unrelated output bytes" {
		t.Fatal("source/output bytes changed")
	}
	if ran, err := s.ProcessOne(t.Context()); err != nil || ran {
		t.Fatal("discovery queued work", err)
	}
}

func TestCollectionDiscoveryInvalidInputsNeverDispatch(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
	for _, raw := range []string{"", "0", "-1", "+20", "020", " 20", "20 ", "2e1", "20.0", "9223372036854775808", "https://music.apple.com/hk/album/x/20", "20?i=30", "２０"} {
		if err := s.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", raw, false); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, store := range []string{"", "hk", " HK", "simplified-chinese", "ZZ"} {
		if err := s.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), store, "20", false); err == nil {
			t.Errorf("accepted %q", store)
		}
	}
	if err := s.DiscoverCollection(t.Context(), j.ID, j.Revision, "stale", "HK", "20", false); err == nil {
		t.Fatal("stale evidence dispatched")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.DiscoverCollection(ctx, j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", "20", false); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if calls.Load() != 0 || !reflect.DeepEqual(j, mustJob(t, s)) {
		t.Fatal("invalid request changed job or dispatched")
	}
}

func TestCollectionDiscoveryOutcomesRetainEarlierEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	var body = collectionBody
	var status = 200
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(status); fmt.Fprint(w, body) })
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	// Keep independently saved decisions byte-for-byte on failed/empty requests.
	j.DraftITunesTitle = &ITunesTitleChoice{Selection: *j.Selected, Note: "Independent title", At: time.Now().UTC()}
	j.DraftITunesArtist = &ITunesArtistChoice{Selection: *j.Selected, Note: "Independent artist", At: time.Now().UTC()}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body, statusText string
		status                 int
		failed                 bool
		calls                  int
	}{
		{"refusal", "", "failed", 403, true, 1},
		{"unavailable", "", "failed", 503, true, 2},
		{"empty", `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Empty","artistName":"Credit","trackCount":0}]}`, "empty: earlier candidates retained", 200, false, 1},
		{"not listed", `{"resultCount":0,"results":[]}`, "not listed: earlier candidates retained", 200, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := mustJob(t, s)
			body, status = tc.body, tc.status
			start := calls.Load()
			err := discover(t, s, before, true)
			if (err != nil) != tc.failed {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if got.Lookup.Collection.Status != tc.statusText || calls.Load()-start != int32(tc.calls) || !reflect.DeepEqual(before.Lookup.Candidates, got.Lookup.Candidates) || !reflect.DeepEqual(before.Selected, got.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, got.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, got.DraftITunesArtist) {
				t.Fatal("failure replaced evidence", got.Lookup.Collection)
			}
			if tc.name == "not listed" {
				body = collectionBody
				if err := discover(t, s, got, false); err != nil {
					t.Fatal(err)
				}
				cached := mustJob(t, s)
				if calls.Load()-start != 1 || cached.Lookup.Collection.Status != tc.statusText || !reflect.DeepEqual(cached.Selected, before.Selected) || !reflect.DeepEqual(cached.Lookup.Candidates, before.Lookup.Candidates) {
					t.Fatal("empty cached response changed retained evidence or dispatched another request")
				}
				if err := s.Select(t.Context(), cached.ID, cached.Revision, nil, 30); err == nil {
					t.Fatal("selected a song when the collection was not returned")
				}
				if !reflect.DeepEqual(mustJob(t, s).Selected, before.Selected) {
					t.Fatal("failed selection changed the earlier selection")
				}
			}
		})
	}
	body, status = strings.Replace(collectionBody, `"trackCount":1`, `"trackCount":2`, 1), 200
	if err := discover(t, s, mustJob(t, s), true); err != nil {
		t.Fatal(err)
	}
	if got := mustJob(t, s); !strings.HasPrefix(got.Lookup.Collection.Status, "incomplete observed") || len(got.Lookup.Candidates) != 1 || !reflect.DeepEqual(got.Selected, j.Selected) || !reflect.DeepEqual(got.DraftITunesTitle, j.DraftITunesTitle) || !reflect.DeepEqual(got.DraftITunesArtist, j.DraftITunesArtist) {
		t.Fatal("incomplete listing hidden or separate decisions changed")
	}
}

func TestCollectionDiscoveryRefusesAmbiguousAndNoncanonicalProviderData(t *testing.T) {
	cases := map[string]string{
		"duplicate track":   strings.Replace(collectionBody, `"resultCount":2`, `"resultCount":3`, 1),
		"duplicate wrapper": strings.Replace(collectionBody, `"collectionId":20`, `"collectionId":20,"CollectionID":21`, 1),
		"mixed identity":    strings.ReplaceAll(collectionBody, `"collectionId":20`, `"collectionId":21`),
		"numeric exponent":  strings.Replace(collectionBody, `"trackId":30`, `"trackId":3e1`, 1),
		"negative position": strings.Replace(collectionBody, `"discNumber":1`, `"discNumber":-1`, 1),
		"duplicate results": strings.TrimSuffix(collectionBody, "}") + `,"Results":[]}`,
		"invalid unicode":   strings.Replace(collectionBody, "Candidate <title>", `\ud800`, 1),
		"missing wrapper":   `{"results":[{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"artistName":"Artist","collectionName":"Album"}]}`,
	}
	var encoded struct{ Results []json.RawMessage }
	_ = json.Unmarshal([]byte(collectionBody), &encoded)
	dup := []json.RawMessage{encoded.Results[0], encoded.Results[1], encoded.Results[1]}
	b, _ := json.Marshal(map[string]any{"results": dup})
	cases["duplicate track"] = string(b)
	b, _ = json.Marshal(map[string]any{"results": []json.RawMessage{encoded.Results[0], encoded.Results[0], encoded.Results[1]}})
	cases["duplicate collection"] = string(b)
	cases["string identity"] = strings.Replace(collectionBody, `"trackId":30`, `"trackId":"30"`, 1)
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, body) })
			if err := discover(t, s, j, false); err == nil {
				t.Fatal("malformed data accepted")
			}
			got := mustJob(t, s)
			if got.Lookup.Collection.Status != "failed" || len(got.Lookup.Candidates) != 0 || got.Selected != nil || calls.Load() != 1 {
				t.Fatal("invalid response gained evidence")
			}
		})
	}
}

func TestCollectionDiscoveryStaleAndCancelledBoundaries(t *testing.T) {
	for _, phase := range []string{"admission", "slot", "dispatch", "pacing", "retry", "response"} {
		for _, change := range []string{"source", "revision", "saved evidence", "cancel"} {
			t.Run(phase+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := collectionJob(t, s)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				mutate := func() {
					switch change {
					case "source":
						p := filepath.Join(s.InputPath, j.Source)
						b, _ := os.ReadFile(p)
						if err := os.WriteFile(p, append(b, 1), 0600); err != nil {
							t.Error(err)
						}
					case "revision":
						s.mu.Lock()
						current, _ := s.get(j.ID)
						current.DraftNote = "Concurrent decision"
						err := s.save(&current)
						s.mu.Unlock()
						if err != nil {
							t.Error(err)
						}
					case "saved evidence":
						if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.DraftNote','Unversioned changed evidence') WHERE id=?`, j.ID); err != nil {
							t.Error(err)
						}
					case "cancel":
						cancel()
					}
				}
				var calls atomic.Int32
				collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
					n := calls.Add(1)
					if phase == "retry" || phase == "response" {
						mutate()
					}
					if phase == "retry" && n == 1 {
						w.WriteHeader(503)
						return
					}
					fmt.Fprint(w, collectionBody)
				})
				if phase == "admission" {
					mutate()
				}
				if phase == "slot" {
					s.slots <- struct{}{}
					s.slots <- struct{}{}
				}
				if phase == "dispatch" {
					s.Catalogue.dispatch <- struct{}{}
				}
				if phase == "pacing" {
					s.Catalogue.limit = 1
					s.Catalogue.window = 400 * time.Millisecond
					s.Catalogue.calls = []time.Time{time.Now()}
				}
				result := make(chan error, 1)
				go func() {
					result <- s.DiscoverCollection(ctx, j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", "20", true)
				}()
				if phase == "slot" || phase == "dispatch" || phase == "pacing" {
					deadline := time.Now().Add(2 * time.Second)
					for {
						current, _ := s.Get(j.ID)
						if current.Lookup != nil && current.Lookup.Collection != nil {
							break
						}
						if time.Now().After(deadline) {
							t.Fatal("start did not become durable")
						}
						time.Sleep(time.Millisecond)
					}
					mutate()
					if phase == "slot" {
						<-s.slots
						<-s.slots
					}
					if phase == "dispatch" {
						<-s.Catalogue.dispatch
					}
				}
				select {
				case err := <-result:
					if err == nil {
						t.Fatal("stale/cancelled request succeeded")
					}
				case <-time.After(3 * time.Second):
					t.Fatal("request did not stop")
				}
				expected := int32(0)
				if phase == "response" || phase == "retry" {
					expected = 1
				}
				got := mustJob(t, s)
				if calls.Load() != expected || (got.Lookup != nil && len(got.Lookup.Candidates) > 0) || got.Selected != nil || got.Approved != nil {
					t.Fatal("stale dispatch or acceptance", calls.Load(), got.Lookup)
				}
			})
		}
	}
}

func TestCollectionDiscoveryChangedEvidenceBlocksSelectionAndBothApprovals(t *testing.T) {
	for _, field := range []string{"candidate", "selection", "source"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := collectionJob(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			j = prepareInitial(t, s, j, initialInput(j))
			preview, err := s.PreviewInitial(revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			switch field {
			case "candidate":
				_, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Lookup.Candidates[0].Artist','Changed') WHERE id=?`, j.ID)
			case "selection":
				_, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Selected.Artist','Changed') WHERE id=?`, j.ID)
			case "source":
				p := filepath.Join(s.InputPath, j.Source)
				b, _ := os.ReadFile(p)
				err = os.WriteFile(p, append(b, 1), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			before := mustJob(t, s)
			history, _ := s.History(j.ID)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
			for _, action := range []func() error{
				func() error { return s.Select(t.Context(), before.ID, before.Revision, nil, 30) },
				func() error {
					return s.Approve(before.ID, before.Revision, before.Proposed, "Independent material", false, false, false, true, before.Profile)
				},
				func() error {
					return s.PrepareInitial(before.ID, before.Revision, before.SourceHash, s.Settings().Priority, initialInput(before), true)
				},
				func() error { return s.ApplyInitial(preview, true) },
			} {
				if err := action(); err == nil {
					t.Fatal("changed evidence passed action")
				}
			}
			afterHistory, _ := s.History(j.ID)
			if calls.Load() != 1 || !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, afterHistory) {
				t.Fatal("refusal dispatched or changed state")
			}
			var retained int
			if err := s.db.QueryRow("SELECT count(*) FROM initial_previews WHERE id=?", preview).Scan(&retained); err != nil || retained != 1 {
				t.Fatal("preview changed", err)
			}
		})
	}
}

func TestCollectionDiscoveryAtomicStartAndResult(t *testing.T) {
	for _, phase := range []string{"start", "result"} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(phase+"/"+table, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := collectionJob(t, s)
				var before Job
				var history []Event
				fail := func() {
					op := "UPDATE"
					if table == "history" {
						op = "INSERT"
					}
					if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_collection BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'synthetic collection failure'); END", op, table)); err != nil {
						t.Fatal(err)
					}
				}
				var calls atomic.Int32
				collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if phase == "result" {
						before = mustJob(t, s)
						history, _ = s.History(j.ID)
						fail()
					}
					fmt.Fprint(w, collectionBody)
				})
				if phase == "start" {
					before = j
					history, _ = s.History(j.ID)
					fail()
				}
				if err := discover(t, s, j, false); err == nil || !strings.Contains(err.Error(), "synthetic collection failure") {
					t.Fatal(err)
				}
				afterHistory, _ := s.History(j.ID)
				if !reflect.DeepEqual(before, mustJob(t, s)) || !reflect.DeepEqual(history, afterHistory) {
					t.Fatal("job/History rollback failed")
				}
				expected := int32(0)
				if phase == "result" {
					expected = 1
				}
				if calls.Load() != expected {
					t.Fatal("wrong dispatch count")
				}
			})
		}
	}
}

func TestCollectionDiscoveryBothApprovalBoundariesAndLateResults(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("initial=%t", initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Selected != nil || j.Shown("TITLE") != "Imported" {
				t.Fatal("discovery proposed provider field")
			}
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				preview, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(preview, false); err == nil {
					t.Fatal("missing final consent accepted")
				}
				if err = s.ApplyInitial(preview, true); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err == nil {
					t.Fatal("candidate supplied identity evidence")
				}
				if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate identity evidence", false, false, false, false, j.Profile); err == nil {
					t.Fatal("candidate supplied completed-import consent")
				}
				if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate identity evidence", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
			}
			got := mustJob(t, s)
			if got.Approved == nil || got.Approved.Value("TITLE") != "Imported" || got.State != "queued" || got.AcceptedRecordingIdentity != nil || got.Release != nil || got.ITunesTitle != nil || got.ITunesArtist != nil {
				t.Fatal("discovery supplied authority")
			}
			if err := discover(t, s, got, true); err == nil {
				t.Fatal("approved source dispatched")
			}
		})
	}
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("late/initial=%t", initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			var approved Job
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				current := mustJob(t, s)
				if initial {
					current = prepareInitial(t, s, current, initialInput(current))
					preview, err := s.PreviewInitial(revisions(current))
					if err != nil {
						t.Error(err)
						return
					}
					if err = s.ApplyInitial(preview, true); err != nil {
						t.Error(err)
						return
					}
				} else {
					if err := s.Approve(current.ID, current.Revision, current.Proposed, "Separate identity", false, false, false, true, current.Profile); err != nil {
						t.Error(err)
						return
					}
				}
				approved = mustJob(t, s)
				fmt.Fprint(w, collectionBody)
			})
			if err := discover(t, s, j, false); err == nil {
				t.Fatal("late result accepted")
			}
			if approved.Approved == nil || !reflect.DeepEqual(approved, mustJob(t, s)) {
				t.Fatal("late result rewrote approval")
			}
		})
	}
}

func TestCollectionDiscoveryRestartKeepsIncompleteAttemptAndPriorSelection(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := collectionJob(t, s)
	entered, release := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > 1 {
			close(entered)
			<-release
		}
		fmt.Fprint(w, collectionBody)
	})
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	original := s
	result := make(chan error, 1)
	go func() {
		result <- original.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), "HK", "20", true)
	}()
	<-entered
	started := mustJob(t, s)
	s.Close()
	s = reopen()
	restored := mustJob(t, s)
	close(release)
	if err := <-result; err == nil {
		t.Fatal("old instance saved late result")
	}
	if !strings.HasPrefix(restored.Lookup.Collection.Status, "incomplete:") || !reflect.DeepEqual(started, restored) || !reflect.DeepEqual(restored.Selected, j.Selected) || !reflect.DeepEqual(restored.Lookup.Candidates, j.Lookup.Candidates) || !reflect.DeepEqual(restored, mustJob(t, s)) {
		t.Fatal("restart hid interruption or replaced evidence")
	}
}

func TestCollectionDiscoveryBoundsAndStrictCache(t *testing.T) {
	t.Run("result bound", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := collectionJob(t, s)
		var raw struct{ Results []json.RawMessage }
		_ = json.Unmarshal([]byte(collectionBody), &raw)
		entries := []json.RawMessage{raw.Results[0]}
		for n := 0; n < 201; n++ {
			entries = append(entries, json.RawMessage(strings.Replace(string(raw.Results[1]), `"trackId":30`, fmt.Sprintf(`"trackId":%d`, n+1), 1)))
		}
		b, _ := json.Marshal(map[string]any{"results": entries})
		collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { w.Write(b) })
		if err := discover(t, s, j, false); err == nil {
			t.Fatal("excess songs accepted")
		}
	})
	t.Run("legacy cache cannot supply guarded evidence", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := collectionJob(t, s)
		var raw struct{ Results []itunesResult }
		_ = json.Unmarshal([]byte(collectionBody), &raw)
		if err := keep(s.db, "itunes_cache", "/lookup?"+albumQuery("HK", 20).Encode(), time.Now(), time.Hour, raw.Results); err != nil {
			t.Fatal(err)
		}
		var calls atomic.Int32
		collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(403) })
		if err := discover(t, s, j, false); err == nil || calls.Load() != 1 {
			t.Fatal("permissive cache granted discovery", err)
		}
		collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
		if err := discover(t, s, mustJob(t, s), false); err != nil || calls.Load() != 2 {
			t.Fatal("failure was cached", err)
		}
	})
	t.Run("projected saved bytes", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := collectionJob(t, s)
		j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-2000)}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		var raw struct{ Results []json.RawMessage }
		_ = json.Unmarshal([]byte(collectionBody), &raw)
		entries := []json.RawMessage{raw.Results[0]}
		for n := 1; n <= 20; n++ {
			entries = append(entries, json.RawMessage(strings.Replace(string(raw.Results[1]), `"trackId":30`, fmt.Sprintf(`"trackId":%d`, n), 1)))
		}
		b, _ := json.Marshal(map[string]any{"results": entries})
		collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { w.Write(b) })
		if err := discover(t, s, j, true); err == nil {
			t.Fatal("oversized projected job accepted")
		}
		got := mustJob(t, s)
		if got.Lookup == nil || got.Lookup.Collection.Status != "failed" || len(got.Lookup.Candidates) != 0 || !reflect.DeepEqual(got.Proposed, j.Proposed) {
			t.Fatal("overflow erased state or hid attempt")
		}
	})
}

func TestCollectionDiscoveryCanonicalIdentifierExtremes(t *testing.T) {
	for _, id := range []string{"1", "9223372036854775807"} {
		t.Run(id, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.RequestURI() != "/lookup?country=GB&entity=song&id="+id+"&limit=200" {
					t.Error(r.URL)
				}
				fmt.Fprint(w, strings.ReplaceAll(collectionBody, `"collectionId":20`, `"collectionId":`+id))
			})
			if err := s.DiscoverCollection(t.Context(), j.ID, j.Revision, j.CollectionDiscoveryToken(), "GB", id, false); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			if calls.Load() != 1 || fmt.Sprint(got.Lookup.CollectionID) != id || got.Lookup.Store != "GB" || fmt.Sprint(got.Lookup.Candidates[0].CollectionID) != id {
				t.Fatal("exact identifier/storefront lost")
			}
		})
	}
}

func TestCollectionDiscoveryKeepsTitleSearchOriginOnEmptyAndFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	var status = 200
	body := collectionBody
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status); fmt.Fprint(w, body) })
	if err := s.Lookup(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": "Manual title"}, Query{Store: "JP", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	for _, failed := range []bool{false, true} {
		if failed {
			status = 403
		} else {
			body = `{"results":[{"wrapperType":"collection","collectionId":20,"artistName":"Empty artist","collectionName":"Empty album","trackCount":0}]}`
		}
		if err := discover(t, s, j, true); (err != nil) != failed {
			t.Fatal(err)
		}
		got := mustJob(t, s)
		if got.Lookup.Origin != "" || got.Lookup.CollectionID != 0 || got.Lookup.Store != "JP" || got.Lookup.By != "artist" || !reflect.DeepEqual(got.Lookup.Candidates, j.Lookup.Candidates) || !reflect.DeepEqual(got.Selected, j.Selected) || !reflect.DeepEqual(got.Query, j.Query) || !reflect.DeepEqual(got.Draft, j.Draft) {
			t.Fatal("numeric attempt relabelled or replaced title-search evidence")
		}
		j = got
	}
}

func TestCollectionDiscoveryPreservesIndependentFieldDecisionsAndManualValues(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("initial=%t", initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionJob(t, s)
			j.Draft = map[string]string{"TITLE": "Manual title", "ARTIST": "Manual artist"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			order := strings.Join(s.Settings().Priority, "|")
			if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title", false); err == nil {
				t.Fatal("title consent supplied by discovery")
			}
			if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent original title", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			draft := map[string]string{ArtistOrderField: order}
			if err := s.ReviewITunesArtist(j.ID, j.Revision, draft, "Independent original artist", false); err == nil {
				t.Fatal("artist consent supplied by title")
			}
			if err := s.ReviewITunesArtist(j.ID, j.Revision, draft, "Independent original artist", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			title, artist := j.DraftITunesTitle, j.DraftITunesArtist
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if !reflect.DeepEqual(title, j.DraftITunesTitle) || !reflect.DeepEqual(artist, j.DraftITunesArtist) || j.Shown("TITLE") != "Manual title" || j.Shown("ARTIST") != "Manual artist" {
				t.Fatal("discovery changed independent decisions")
			}
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				preview, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(preview, true); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity evidence", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
			}
			got := mustJob(t, s)
			var retainedTitle *ITunesTitleChoice
			for _, outcome := range got.TitleResolution.Outcomes {
				if outcome.Source == "iTunes" {
					retainedTitle = outcome.ITunes
				}
			}
			// Existing approval retains a nonwinning iTunes title in the resolution,
			// not in the winning-title authority slot.
			if got.Approved.Value("TITLE") != "Manual title" || got.Approved.Value("ARTIST") != "Manual artist" || got.FieldSources["TITLE"] != "manual" || got.FieldSources["ARTIST"] != "manual" || !reflect.DeepEqual(title, retainedTitle) || !reflect.DeepEqual(artist, got.ITunesArtist) {
				t.Fatal("approval lost independent evidence/manual authority")
			}
		})
	}
}

func TestCollectionDiscoveryDifferentIdentityKeepsEarlierApprovalAndOutput(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionJob(t, s)
	earlier := Metadata{Tags: cloneTags(j.Proposed.Tags)}
	earlier.Tags["TITLE"] = []string{"Earlier approved title"}
	j.Approved, j.ApprovedSourceHash, j.NewIdentity = &earlier, "earlier approved source", j.SourceHash
	j.ApprovalNote = "Earlier independent identity"
	output := filepath.Join(s.OutputPath, "earlier.flac")
	if err := os.WriteFile(output, []byte("synthetic earlier output bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(output)
	if err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "earlier.flac", Hash: hash}}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	if err = discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	bytes, _ := os.ReadFile(output)
	if !reflect.DeepEqual(j.Approved, got.Approved) || j.ApprovedSourceHash != got.ApprovedSourceHash || j.ApprovalNote != got.ApprovalNote || !reflect.DeepEqual(j.Owned, got.Owned) || j.Profile != got.Profile || got.State != "review" || got.Selected != nil || string(bytes) != "synthetic earlier output bytes" {
		t.Fatal("observation changed earlier approved state/files")
	}
	if ran, err := s.ProcessOne(t.Context()); err != nil || ran {
		t.Fatal("observation queued replacement", err)
	}
}
