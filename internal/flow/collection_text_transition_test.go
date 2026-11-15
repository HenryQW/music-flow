package flow

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These checks use opaque bytes and known synthetic duration, not media tools.
type collectionTextSnapshot struct {
	job            Job
	raw            string
	history        []Event
	preview        string
	source, output string
}

func collectionTextState(t *testing.T, s *Store) collectionTextSnapshot {
	t.Helper()
	j := mustJob(t, s)
	var raw, preview string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT coalesce(group_concat(body), '') FROM initial_previews").Scan(&preview); err != nil {
		t.Fatal(err)
	}
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(filepath.Join(s.OutputPath, "text-transition-sentinel.bin"))
	if err != nil {
		t.Fatal(err)
	}
	return collectionTextSnapshot{j, raw, history, preview, string(source), string(output)}
}
func collectionTextSentinel(t *testing.T, s *Store) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.OutputPath, "text-transition-sentinel.bin"), []byte("unchanged opaque output"), 0600); err != nil {
		t.Fatal(err)
	}
}
func collectionTextMutate(t *testing.T, s *Store, expression string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE jobs SET body=" + expression); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionTextTransitionAdmission(t *testing.T) {
	mutations := []struct{ name, expression string }{
		{"valid", ""},
		{"candidate changed", `json_set(body,'$.Lookup.Candidates[0].Artist','Corrupted')`},
		{"candidates removed", `json_remove(body,'$.Lookup.Candidates')`},
		{"attempt changed", `json_set(body,'$.Lookup.Collection.ID',21)`},
		{"attempt removed", `json_remove(body,'$.Lookup.Collection')`},
		{"attempt and seal removed", `json_remove(body,'$.Lookup.Collection','$.Lookup.CollectionIntegrity')`},
		{"title snapshot changed", `json_set(body,'$.DraftResolution.Outcomes[0].ITunes.Selection.Artist','Corrupted')`},
		{"artist snapshot changed", `json_set(body,'$.DraftArtistResolution.Outcomes[0].ITunes.Selection.Artist','Corrupted')`},
		{"selection changed", `json_set(body,'$.Selected.Artist','Corrupted')`},
		{"selection removed", `json_remove(body,'$.Selected')`},
		{"lookup removed", `json_remove(body,'$.Lookup')`},
	}
	for _, action := range []string{"search", "title", "artist", "approve", "prepare"} {
		for _, mutation := range mutations {
			t.Run(action+"/"+mutation.name, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := collectionNullReview(t, s)
				collectionTextSentinel(t, s)
				var calls atomic.Int32
				collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
				j = collectionNullSelected(t, s, j)
				if mutation.expression != "" {
					collectionTextMutate(t, s, mutation.expression)
				}
				before := collectionTextState(t, s)
				order := strings.Join(s.Settings().Priority, "|")
				var err error
				switch action {
				case "search":
					err = s.Lookup(t.Context(), j.ID, j.Revision, map[string]string{NoteField: "Uncommitted search edit"}, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true})
				case "title":
					err = s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent replacement title decision", true)
				case "artist":
					err = s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent replacement artist decision", true)
				case "approve":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent source identity and processing evidence", false, false, false, true, 1)
				case "prepare":
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				}
				if mutation.expression == "" {
					if err != nil {
						t.Fatal("valid operation control refused", err)
					}
					return
				}
				if err == nil {
					t.Error("changed or missing numeric evidence was accepted")
				}
				if calls.Load() != 1 || !reflect.DeepEqual(before, collectionTextState(t, s)) {
					t.Fatal("rejection dispatched or changed exact job, queue, History, preview or files")
				}
			})
		}
	}
}

func TestCollectionTextTransitionRemovedUnreviewedSelection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionTextSentinel(t, s)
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
	if j.DraftITunesTitle != nil || j.DraftITunesArtist != nil {
		t.Fatal("fixture already granted field consent")
	}
	collectionTextMutate(t, s, `json_remove(body,'$.Selected')`)
	before := collectionTextState(t, s)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err == nil {
		t.Error("missing numeric selection was silently converted to an unselected search")
	}
	if calls.Load() != 1 || !reflect.DeepEqual(before, collectionTextState(t, s)) {
		t.Fatal("removed numeric selection dispatched or was overwritten")
	}
}

func TestCollectionTextTransitionWaitAndLateResult(t *testing.T) {
	cases := []struct {
		name, wait, mutation string
		status               int
	}{
		{"slot candidates removed", "slot", `json_remove(body,'$.Lookup.Candidates')`, 200},
		{"dispatch attempt removed", "dispatch", `json_remove(body,'$.Lookup.Collection')`, 200},
		{"pacing selection removed", "pacing", `json_remove(body,'$.Selected')`, 200},
		{"late success candidates changed", "response", `json_set(body,'$.Lookup.Candidates[0].Artist','Externally changed')`, 200},
		{"late success all numeric records removed", "response", `json_remove(body,'$.Lookup','$.Selected','$.DraftITunesTitle','$.DraftITunesArtist','$.DraftResolution','$.DraftArtistResolution')`, 200},
		{"late refusal attempt removed", "response", `json_remove(body,'$.Lookup.Collection')`, 403},
		{"late failure lookup removed", "response", `json_remove(body,'$.Lookup')`, 503},
		{"retry otherwise valid state changed", "response", `json_set(body,'$.DraftNote','Independent external edit')`, 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			arrived, release := make(chan struct{}, 1), make(chan struct{})
			releaseResponse := sync.OnceFunc(func() { close(release) })
			defer releaseResponse()
			var textCalls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/lookup" {
					fmt.Fprint(w, collectionBody)
					return
				}
				if textCalls.Add(1) == 1 && tc.wait == "response" {
					arrived <- struct{}{}
					<-release
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, collectionBody)
			})
			j = collectionNullSelected(t, s, j)
			if tc.wait == "slot" {
				s.slots <- struct{}{}
				s.slots <- struct{}{}
			}
			if tc.wait == "dispatch" {
				s.Catalogue.dispatch <- struct{}{}
			}
			if tc.wait == "pacing" {
				s.Catalogue.mu.Lock()
				s.Catalogue.limit, s.Catalogue.window = 1, 200*time.Millisecond
				// Keep wait's clock read blocked until dispatch is demonstrably held.
			}
			result := make(chan error, 1)
			go func() {
				result <- s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true})
			}()
			deadline := time.Now().Add(3 * time.Second)
			for mustJob(t, s).Revision == j.Revision && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if mustJob(t, s).Revision != j.Revision+1 {
				t.Fatal("lookup did not commit its valid start")
			}
			if tc.wait == "pacing" {
				for len(s.Catalogue.dispatch) != 1 && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				s.Catalogue.calls = []time.Time{time.Now()}
				s.Catalogue.mu.Unlock()
				if len(s.Catalogue.dispatch) != 1 {
					t.Fatal("lookup did not enter provider pacing")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if tc.wait == "response" {
				select {
				case <-arrived:
				case <-time.After(3 * time.Second):
					releaseResponse()
					t.Fatal("otherwise valid search never reached the fake provider")
				}
			}
			started := collectionTextState(t, s)
			collectionTextMutate(t, s, tc.mutation)
			changed := collectionTextState(t, s)
			if changed.job.Revision != started.job.Revision || changed.job.SourceHash != started.job.SourceHash {
				t.Fatal("fixture changed the ordinary revision/source guard")
			}
			switch tc.wait {
			case "slot":
				<-s.slots
				<-s.slots
			case "dispatch":
				<-s.Catalogue.dispatch
			case "response":
				releaseResponse()
			}
			select {
			case err := <-result:
				if err == nil {
					t.Error("late search accepted an externally changed numeric review")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("late lookup did not finish")
			}
			wantCalls := int32(0)
			if tc.wait == "response" {
				wantCalls = 1
			}
			if textCalls.Load() != wantCalls || !reflect.DeepEqual(changed, collectionTextState(t, s)) {
				t.Fatal("waiting/late result dispatched again or erased externally mutated job, queue, History, preview or files", textCalls.Load())
			}
		})
	}
}

func TestCollectionTextTransitionApprovalProvenance(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, failure := range []bool{false, true} {
			t.Run(fmt.Sprintf("initial=%t/failure=%t", initial, failure), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := collectionNullReview(t, s)
				collectionTextSentinel(t, s)
				countries := make(chan string, 3)
				collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/lookup" {
						fmt.Fprint(w, collectionBody)
						return
					}
					countries <- r.URL.Query().Get("country")
					if r.URL.Query().Get("term") != "Manual title Manual artist" {
						t.Errorf("search changed literal text: %s", r.URL)
					}
					if failure {
						w.WriteHeader(403)
						return
					}
					if r.URL.Query().Get("country") == "TW" {
						fmt.Fprint(w, `{"results":[]}`)
						return
					}
					fmt.Fprint(w, strings.Replace(collectionBody, `"trackId":30`, `"trackId":31`, 1))
				})
				before := collectionNullSelected(t, s, j)
				files := collectionTextState(t, s)
				if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
					t.Fatal("valid numeric-to-text transition refused", err)
				}
				got := mustJob(t, s)
				var stores []string
				for len(countries) > 0 {
					stores = append(stores, <-countries)
				}
				if !reflect.DeepEqual(before.Lookup.Collection, got.Lookup.Collection) || before.Lookup.CollectionIntegrity != got.Lookup.CollectionIntegrity || !reflect.DeepEqual(before.Selected, got.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, got.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, got.DraftITunesArtist) || !reflect.DeepEqual(before.DraftResolution, got.DraftResolution) || !reflect.DeepEqual(before.DraftArtistResolution, got.DraftArtistResolution) || got.Approved != nil || got.State != "review" || got.Pending != nil {
					t.Fatal("text search lost numeric attempt, selection, field decisions or unapproved state")
				}
				if failure {
					if !reflect.DeepEqual(stores, []string{"TW"}) || got.Lookup.Failure == "" || !reflect.DeepEqual(got.Lookup.Candidates, before.Lookup.Candidates) || got.Lookup.Origin != collectionOrigin || got.Lookup.Integrity != before.Lookup.Integrity {
						t.Fatal("provider refusal erased numeric candidates or silently fell back")
					}
				} else {
					if !reflect.DeepEqual(stores, []string{"TW", "HK"}) || got.Lookup.Store != "HK" || got.Lookup.Origin != "" || got.Lookup.Integrity != "" || got.Lookup.CollectionID != 0 || len(got.Lookup.Candidates) != 1 || got.Lookup.Candidates[0].TrackID != 31 || !reflect.DeepEqual(got.Lookup.Attempts, []LookupAttempt{{"TW", "empty"}, {"HK", "candidates returned"}, {"CN", "not attempted"}}) {
						t.Fatal("successful Traditional search retained numeric list authority or wrong fallback", got.Lookup)
					}
				}
				order := strings.Join(s.Settings().Priority, "|")
				if err := s.ResolveTitles(got.ID, got.Revision, nil, order); err != nil {
					t.Fatal(err)
				}
				got = mustJob(t, s)
				if _, err := s.ResolveArtists(got.ID, got.Revision, nil, order); err != nil {
					t.Fatal(err)
				}
				got = mustJob(t, s)
				if initial {
					got = prepareInitial(t, s, got, initialInput(got))
					number, err := s.PreviewInitial(revisions(got))
					if err != nil {
						t.Fatal(err)
					}
					if err := s.ApplyInitial(number, true); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := s.Approve(got.ID, got.Revision, shownMetadata(got), "Independent source identity and processing evidence", false, false, false, true, 1); err != nil {
						t.Fatal(err)
					}
				}
				approved := collectionTextState(t, s)
				if approved.job.State != "queued" || approved.job.Approved == nil || approved.job.TitleResolution == nil || !reflect.DeepEqual(approved.job.TitleResolution.Collection, before.Lookup.Collection) || approved.job.TitleResolution.CollectionIntegrity != before.Lookup.CollectionIntegrity || !reflect.DeepEqual(approved.job.Selected, before.Selected) || approved.source != files.source || approved.output != files.output {
					t.Fatal("explicit approval lost exact numeric provenance or changed source/output")
				}
				attempt := "succeeded"
				if failure {
					attempt = "failed"
				}
				if approved.job.TitleResolution.Outcomes[0].Attempt != attempt {
					t.Fatal("approved text outcome is not truthful", approved.job.TitleResolution.Outcomes)
				}
			})
		}
	}
}

func TestCollectionTextTransitionFrozenInitial(t *testing.T) {
	for _, expression := range []string{`json_remove(body,'$.Lookup.Candidates')`, `json_remove(body,'$.Lookup.Collection')`, `json_remove(body,'$.Selected')`, `json_remove(body,'$.Lookup')`} {
		t.Run(expression, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
			j = collectionNullSelected(t, s, j)
			j = prepareInitial(t, s, j, initialInput(j))
			number, err := s.PreviewInitial(revisions(j))
			if err != nil {
				t.Fatal("valid initial control could not preview", err)
			}
			collectionTextMutate(t, s, expression)
			before := collectionTextState(t, s)
			if err := s.ApplyInitial(number, true); err == nil {
				t.Error("initial apply accepted missing numeric evidence")
			}
			if calls.Load() != 1 || !reflect.DeepEqual(before, collectionTextState(t, s)) {
				t.Fatal("initial refusal changed exact job, queue, History, preview or files")
			}
		})
	}
}
