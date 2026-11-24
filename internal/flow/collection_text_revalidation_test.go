package flow

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const collectionTextEvidenceBody = `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Wrapper album","artistName":"Album artist","trackCount":1},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Manual title","artistName":"Manual artist","collectionName":"Raw song album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":1000,"releaseDate":"2020-01-01T00:00:00Z","trackViewUrl":"https://music.apple.com/hk/album/song/20?i=30","collectionViewUrl":"https://music.apple.com/hk/album/song/20"}]}`

func TestCollectionTextRevalidationComparedEvidence(t *testing.T) {
	for _, change := range []struct {
		name, old, new string
		chosen         bool
	}{
		{"unchanged and rank hints", "", "", true},
		{"search has no wrapper authority", `"collectionName":"Wrapper album"`, `"collectionName":"Unobserved wrapper"`, true},
		{"title", `"trackName":"Manual title"`, `"trackName":"Changed title"`, false},
		{"artist", `"artistName":"Manual artist"`, `"artistName":"Changed artist"`, false},
		{"raw song album", `"collectionName":"Raw song album"`, `"collectionName":"Changed raw album"`, false},
		{"track link", `song/20?i=30`, `changed/20?i=30`, false},
		{"album link", `"collectionViewUrl":"https://music.apple.com/hk/album/song/20"`, `"collectionViewUrl":"https://music.apple.com/hk/album/changed/20"`, false},
		{"duration", `"trackTimeMillis":1000`, `"trackTimeMillis":1500`, false},
		{"disc", `"discNumber":1`, `"discNumber":2`, false},
		{"disc total", `"discCount":1`, `"discCount":2`, false},
		{"track", `"trackNumber":1`, `"trackNumber":2`, false},
		{"track total", `"trackCount":1,"trackTimeMillis"`, `"trackCount":2,"trackTimeMillis"`, false},
		{"release date", `2020-01-01T00:00:00Z`, `2021-01-01T00:00:00Z`, false},
		{"track identity", `"trackId":30`, `"trackId":31`, false},
		{"collection identity", `"trackId":30,"collectionId":20`, `"trackId":30,"collectionId":21`, false},
		{"storefront", "", "", false},
	} {
		t.Run(change.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				body := collectionTextEvidenceBody
				if r.URL.Path == "/search" {
					if r.URL.Query().Get("country") == "TW" && change.name != "storefront" {
						fmt.Fprint(w, `{"results":[]}`)
						return
					}
					if change.old != "" {
						body = strings.Replace(body, change.old, change.new, 1)
					}
				}
				fmt.Fprint(w, body)
			})
			before := collectionNullSelected(t, s, j)
			if !before.CandidateChosen(before.Lookup.Candidates[0]) {
				t.Fatal("initial numeric selection did not choose identical evidence")
			}
			if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
				t.Fatal(err)
			}
			got := mustJob(t, s)
			wantCalls := int32(3)
			if change.name == "storefront" {
				wantCalls = 2
			}
			if got.Lookup.Origin != "" || len(got.Lookup.Candidates) != 1 || calls.Load() != wantCalls {
				t.Fatal("fixture did not make a real numeric-to-Traditional transition")
			}
			c := got.Lookup.Candidates[0]
			if !c.TitleMatch && change.name == "unchanged and rank hints" {
				t.Fatal("fixture did not change rank-only evidence")
			}
			if got.CandidateChosen(c) != change.chosen {
				t.Errorf("Chosen must reflect exact comparable song evidence, not identifiers: %s", change.name)
			}
			if !reflect.DeepEqual(before.Selected, got.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, got.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, got.DraftITunesArtist) || !reflect.DeepEqual(before.Lookup.Collection, got.Lookup.Collection) {
				t.Fatal("search replaced prior selection, consent or numeric provenance")
			}
			if calls.Load() != wantCalls {
				t.Fatal("comparison automatically dispatched a provider call")
			}
		})
	}
}

func TestCollectionTextRevalidationOriginDirections(t *testing.T) {
	for _, tc := range []struct {
		name             string
		numeric, wrapper bool
		chosen           bool
	}{
		{"ordinary selection identical numeric list", true, false, true},
		{"numeric list still checks wrapper", true, true, false},
		{"ordinary selection unchanged search row", false, false, true},
		{"ordinary selection changed search row", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			var body atomic.Value
			body.Store(collectionTextEvidenceBody)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body.Load().(string)) })
			if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Selected.Origin != "" {
				t.Fatal("fixture is not an ordinary selection")
			}
			saved := *j.Selected
			if tc.numeric {
				if tc.wrapper {
					body.Store(strings.Replace(collectionTextEvidenceBody, `"collectionName":"Wrapper album"`, `"collectionName":"Changed wrapper"`, 1))
				}
				if err := discover(t, s, j, true); err != nil {
					t.Fatal(err)
				}
			} else {
				if !tc.chosen {
					body.Store(strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":"Different ordinary title"`, 1))
				}
				if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
					t.Fatal(err)
				}
			}
			j = mustJob(t, s)
			if j.CandidateChosen(j.Lookup.Candidates[0]) != tc.chosen {
				t.Fatal("chosen status did not match the current candidate evidence")
			}
			if !reflect.DeepEqual(j.Selected, &saved) || j.Approved != nil {
				t.Fatal("comparison changed the earlier selection or granted approval")
			}
		})
	}
}

func TestCollectionTextRevalidationActionAndApprovals(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			changed := strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title","artistName":"Manual artist"`, `"trackName":"Changed title","artistName":"Changed artist"`, 1)
			var response atomic.Value
			response.Store(collectionTextEvidenceBody)
			var status, nativeCalls atomic.Int32
			status.Store(200)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/search" {
					if r.URL.Query().Get("country") == "TW" {
						fmt.Fprint(w, `{"results":[]}`)
						return
					}
					fmt.Fprint(w, changed)
					return
				}
				nativeCalls.Add(1)
				w.WriteHeader(int(status.Load()))
				fmt.Fprint(w, response.Load().(string))
			})
			// Both ordinary and strict namespaces now contain older valid native evidence.
			if _, err := s.Catalogue.Album(t.Context(), "HK", 20, false); err != nil {
				t.Fatal(err)
			}
			before := collectionNullSelected(t, s, j)
			if nativeCalls.Load() != 2 {
				t.Fatal("fixture did not populate independent regular and strict caches")
			}
			if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
				t.Fatal(err)
			}
			current := mustJob(t, s)
			if current.CandidateChosen(current.Lookup.Candidates[0]) || nativeCalls.Load() != 2 {
				t.Fatal("changed row was chosen or automatically revalidated")
			}
			for _, failure := range []string{"refusal", "strict null"} {
				oldRevision := current.Revision
				if failure == "refusal" {
					status.Store(403)
				} else {
					status.Store(200)
					response.Store(strings.Replace(changed, `"trackCount":1`, `"trackCount":null`, 1))
				}
				calls := nativeCalls.Load()
				if err := s.Select(t.Context(), current.ID, current.Revision, nil, 30); err != nil {
					t.Fatal("provider failure did not use the ordinary retained-failure contract", err)
				}
				current = mustJob(t, s)
				if nativeCalls.Load() != calls+1 || current.Lookup.Failure == "" || !reflect.DeepEqual(before.Selected, current.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, current.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, current.DraftITunesArtist) || !reflect.DeepEqual(before.DraftResolution, current.DraftResolution) || !reflect.DeepEqual(before.DraftArtistResolution, current.DraftArtistResolution) {
					t.Fatal("explicit revalidation reused older cache or cleared prior choice/field decisions on failure", failure)
				}
				snapshot := collectionTextState(t, s)
				if err := s.Select(t.Context(), current.ID, oldRevision, nil, 30); err == nil {
					t.Fatal("stale selection was accepted")
				}
				if nativeCalls.Load() != calls+1 || !reflect.DeepEqual(snapshot, collectionTextState(t, s)) {
					t.Fatal("stale action dispatched or changed exact retained state")
				}
			}
			status.Store(200)
			response.Store(changed)
			calls := nativeCalls.Load()
			if err := s.Select(t.Context(), current.ID, current.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			current = mustJob(t, s)
			if nativeCalls.Load() != calls+1 || current.Selected.Title != "Changed title" || current.Selected.Artist != "Changed artist" || current.Selected.CollectionAlbum != "Raw song album" || current.Selected.Origin != "" || current.Selected.Integrity != "" || current.Lookup.CollectionSelectionIntegrity != "" || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil || current.State != "review" || !current.CandidateChosen(current.Lookup.Candidates[0]) || !reflect.DeepEqual(before.Lookup.Collection, current.Lookup.Collection) {
				t.Fatal("successful native revalidation did not independently refresh the exact text candidate")
			}
			order := strings.Join(s.Settings().Priority, "|")
			if err := s.ReviewITunesTitle(current.ID, current.Revision, nil, order, "New independent title evidence", true); err != nil {
				t.Fatal(err)
			}
			current = mustJob(t, s)
			if err := s.ReviewITunesArtist(current.ID, current.Revision, map[string]string{ArtistOrderField: order}, "New independent artist evidence", true); err != nil {
				t.Fatal(err)
			}
			current = mustJob(t, s)
			files := collectionTextState(t, s)
			if initial {
				current = prepareInitial(t, s, current, initialInput(current))
				number, err := s.PreviewInitial(revisions(current))
				if err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := s.Approve(current.ID, current.Revision, shownMetadata(current), "Separate source identity and processing evidence", false, false, false, true, 1); err != nil {
					t.Fatal(err)
				}
			}
			approved := collectionTextState(t, s)
			if approved.job.State != "queued" || approved.job.TitleResolution == nil || !reflect.DeepEqual(approved.job.TitleResolution.Collection, before.Lookup.Collection) || approved.job.Selected.Title != "Changed title" || approved.job.ITunesArtist == nil || approved.job.ITunesArtist.Note != "New independent artist evidence" || approved.source != files.source || approved.output != files.output {
				t.Fatal("approval lost independent text selection or exact numeric provenance")
			}
		})
	}
}

func TestCollectionTextRevalidationLateNativeResult(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionTextSentinel(t, s)
	changed := strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":"Changed title"`, 1)
	var late atomic.Bool
	arrived, release := make(chan struct{}, 1), make(chan struct{})
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			if r.URL.Query().Get("country") == "TW" {
				fmt.Fprint(w, `{"results":[]}`)
				return
			}
			fmt.Fprint(w, changed)
			return
		}
		if late.Load() {
			arrived <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			fmt.Fprint(w, changed)
			return
		}
		fmt.Fprint(w, collectionTextEvidenceBody)
	})
	before := collectionNullSelected(t, s, j)
	if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	current := mustJob(t, s)
	late.Store(true)
	result := make(chan error, 1)
	go func() { result <- s.Select(t.Context(), current.ID, current.Revision, nil, 30) }()
	select {
	case <-arrived:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("explicit valid native revalidation never reached the provider")
	}
	started := mustJob(t, s)
	if err := s.SaveDraft(started.ID, started.Revision, map[string]string{NoteField: "Independent edit while native request waits"}); err != nil {
		close(release)
		t.Fatal(err)
	}
	snapshot := collectionTextState(t, s)
	close(release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("late native result overwrote a newer review")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("late native result did not finish")
	}
	if !reflect.DeepEqual(snapshot, collectionTextState(t, s)) || !reflect.DeepEqual(before.Selected, snapshot.job.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, snapshot.job.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, snapshot.job.DraftITunesArtist) {
		t.Fatal("late result changed exact newer state or cleared prior choice/field evidence")
	}
}

func TestCollectionTextRevalidationNativeDiffersFromSearch(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var refresh atomic.Bool
	search := strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":"Search title"`, 1)
	native := strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":"Newer native title"`, 1)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			if r.URL.Query().Get("country") == "TW" {
				fmt.Fprint(w, `{"results":[]}`)
				return
			}
			fmt.Fprint(w, search)
			return
		}
		if refresh.Load() {
			fmt.Fprint(w, native)
			return
		}
		fmt.Fprint(w, collectionTextEvidenceBody)
	})
	before := collectionNullSelected(t, s, j)
	if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	refresh.Store(true)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(before.Selected, j.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, j.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, j.DraftITunesArtist) || !strings.Contains(j.Lookup.Failure, "release details differ from the displayed result") {
		t.Fatal("mismatched native response replaced the selected song or its independent reviews")
	}
	if j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("a different search row was marked chosen")
	}
}

func TestOrdinaryChangedCandidateRechecksWithoutLosingChoices(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionTextSentinel(t, s)
	changed := strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":"Changed title"`, 1)
	var searchChanged atomic.Bool
	var nativeMode, nativeCalls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search" {
			if searchChanged.Load() {
				fmt.Fprint(w, changed)
			} else {
				fmt.Fprint(w, collectionTextEvidenceBody)
			}
			return
		}
		nativeCalls.Add(1)
		switch nativeMode.Load() {
		case 1:
			w.WriteHeader(http.StatusForbidden)
		case 2:
			fmt.Fprint(w, changed)
		case 3:
			fmt.Fprint(w, strings.Replace(changed, `"results":[`, `"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Other wrapper","artistName":"Other artist","trackCount":1},`, 1))
		default:
			fmt.Fprint(w, collectionTextEvidenceBody)
		}
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent title", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent artist", true); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	files := collectionTextState(t, s)
	searchChanged.Store(true)
	if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	current := mustJob(t, s)
	if current.CandidateChosen(current.Lookup.Candidates[0]) || nativeCalls.Load() != 1 {
		t.Fatal("changed ordinary row was chosen or automatically rechecked")
	}
	for _, mode := range []int32{1, 0, 3} {
		nativeMode.Store(mode)
		calls := nativeCalls.Load()
		if err := s.Select(t.Context(), current.ID, current.Revision, nil, 30); err != nil {
			t.Fatal(err)
		}
		current = mustJob(t, s)
		if nativeCalls.Load() != calls+1 || current.Lookup.Failure == "" || !reflect.DeepEqual(before.Selected, current.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, current.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, current.DraftITunesArtist) {
			t.Fatalf("mode %d reused stale release evidence or lost saved decisions", mode)
		}
		if mode == 0 && !strings.Contains(current.Lookup.Failure, "release details differ from the displayed result") {
			t.Fatal("mismatched release evidence did not explain the refusal", current.Lookup.Failure)
		}
	}
	nativeMode.Store(2)
	if err := s.Select(t.Context(), current.ID, current.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	current = mustJob(t, s)
	if !current.CandidateChosen(current.Lookup.Candidates[0]) || current.Selected.Title != "Changed title" || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil {
		t.Fatal("successful explicit recheck did not replace selection and require fresh field reviews")
	}
	after := collectionTextState(t, s)
	if after.source != files.source || after.output != files.output {
		t.Fatal("candidate recheck changed source or unrelated output")
	}
}

func TestOrdinarySelectionWithoutUniqueEvidenceRechecks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var refuse atomic.Bool
	var nativeCalls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" {
			nativeCalls.Add(1)
			if refuse.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		fmt.Fprint(w, collectionTextEvidenceBody)
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Independent title", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Independent artist", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.Selected.UniqueTrack = false // A saved earlier selection without unique-track evidence.
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	refuse.Store(true)
	if err := s.Select(t.Context(), before.ID, before.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	after := mustJob(t, s)
	if nativeCalls.Load() != 2 || after.Lookup.Failure == "" || !reflect.DeepEqual(before.Selected, after.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, after.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, after.DraftITunesArtist) || after.Approved != nil {
		t.Fatal("missing unique-track evidence reused a cached release or lost the saved reviews")
	}
}

func TestNumericCandidateRecheckRejectsChangedWrapper(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var body atomic.Value
	body.Store(collectionTextEvidenceBody)
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprint(w, body.Load().(string))
	})
	before := collectionNullSelected(t, s, j)
	displayed := strings.Replace(collectionTextEvidenceBody, `"collectionName":"Wrapper album"`, `"collectionName":"Displayed wrapper"`, 1)
	body.Store(displayed)
	if err := discover(t, s, before, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("changed numeric wrapper was marked chosen")
	}
	body.Store(strings.Replace(displayed, `"collectionName":"Displayed wrapper"`, `"collectionName":"Later wrapper"`, 1))
	previousCalls := calls.Load()
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if calls.Load() != previousCalls+1 || !strings.Contains(j.Lookup.Failure, "release details differ from the displayed result") || !reflect.DeepEqual(before.Selected, j.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, j.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, j.DraftITunesArtist) {
		t.Fatal("later wrapper replaced the displayed evidence or cleared separate reviews")
	}
	body.Store(displayed)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !j.CandidateChosen(j.Lookup.Candidates[0]) || j.Selected.Album != "Displayed wrapper" || j.DraftITunesTitle != nil || j.DraftITunesArtist != nil || j.Approved != nil {
		t.Fatal("matching numeric recheck did not replace the selection for separate field reviews")
	}
}

func TestNumericCandidateSelectionRejectsChangedDisplayedEvidence(t *testing.T) {
	for _, change := range []string{"song", "wrapper"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			j.Proposed.Tags["TRACKNUMBER"] = []string{"1/2"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			const original = `{"resultCount":3,"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Wrapper album","artistName":"Album artist","trackCount":2},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Manual title","artistName":"Manual artist","collectionName":"Song album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":2,"trackTimeMillis":1000},{"wrapperType":"track","kind":"song","trackId":31,"collectionId":20,"trackName":"Other title","artistName":"Other artist","collectionName":"Song album","discNumber":1,"discCount":1,"trackNumber":2,"trackCount":2,"trackTimeMillis":1000}]}`
			var body atomic.Value
			body.Store(original)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				fmt.Fprint(w, body.Load().(string))
			})
			before := collectionNullSelected(t, s, j)
			if err := s.Catalogue.ForgetAlbum("HK", 20); err != nil {
				t.Fatal(err)
			}
			if change == "song" {
				body.Store(strings.Replace(original, `"trackName":"Other title"`, `"trackName":"Unseen title"`, 1))
			} else {
				body.Store(strings.Replace(original, `"collectionName":"Wrapper album"`, `"collectionName":"Unseen wrapper"`, 1))
			}
			previousCalls := calls.Load()
			if err := s.Select(t.Context(), before.ID, before.Revision, nil, 31); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if calls.Load() != previousCalls+1 || !strings.Contains(j.Lookup.Failure, "release details differ from the displayed result") || !reflect.DeepEqual(before.Selected, j.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, j.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, j.DraftITunesArtist) {
				t.Fatal("changed numeric evidence replaced the selected track or its separate reviews")
			}
			body.Store(original)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 31); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Selected.TrackID != 31 || j.DraftITunesTitle != nil || j.DraftITunesArtist != nil || j.Approved != nil {
				t.Fatal("matching explicit choice did not replace the track for separate review")
			}
		})
	}
}

func TestFirstTextCandidateRejectsDifferentReleaseSong(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		body := collectionTextEvidenceBody
		if r.URL.Path == "/lookup" {
			body = strings.Replace(body, `"trackName":"Manual title"`, `"trackName":"Unseen release title"`, 1)
		}
		fmt.Fprint(w, body)
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected != nil || j.Approved != nil || !strings.Contains(j.Lookup.Failure, "release details differ from the displayed result") {
		t.Fatal("first selection accepted song evidence that was not displayed")
	}
}

func TestTextSelectionAfterNumericUsesDisplayedOrigin(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var changed atomic.Bool
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		body := collectionTextEvidenceBody
		if changed.Load() {
			body = strings.Replace(body, `"trackId":30`, `"trackId":31`, 1)
			body = strings.Replace(body, `?i=30`, `?i=31`, 1)
		}
		fmt.Fprint(w, body)
	})
	before := collectionNullSelected(t, s, j)
	changed.Store(true)
	if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Lookup.Origin != "" || len(j.Lookup.Candidates) != 1 || j.Lookup.Candidates[0].TrackID != 31 {
		t.Fatal("fixture did not create an ordinary search after a numeric selection")
	}
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 31); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected == nil || j.Selected.TrackID != 31 || j.Selected.Origin != "" || j.Selected.Integrity != "" || !strings.Contains(j.Message, "Candidate chosen from the saved search") {
		t.Fatal("selection did not identify the displayed text-search origin:", j.Message)
	}
	if j.Lookup.Collection == nil {
		t.Fatal("earlier numeric collection evidence was lost")
	}
	if err := j.checkCollectionEvidence(); err != nil {
		t.Fatal("numeric integrity was not retained:", err)
	}
}

func TestFirstTextCandidateAcceptsUnspecifiedOptionalFields(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	withoutOptional := strings.NewReplacer(
		`"trackName":"Manual title"`, `"trackName":""`,
		`"discNumber":1`, `"discNumber":0`,
		`"discCount":1`, `"discCount":0`,
		`"trackNumber":1`, `"trackNumber":0`,
		`"trackCount":1,"trackTimeMillis"`, `"trackCount":0,"trackTimeMillis"`,
		`"trackTimeMillis":1000`, `"trackTimeMillis":0`,
		`"trackViewUrl":"https://music.apple.com/hk/album/song/20?i=30"`, `"trackViewUrl":""`,
		`"collectionViewUrl":"https://music.apple.com/hk/album/song/20"`, `"collectionViewUrl":""`,
		`"releaseDate":"2020-01-01T00:00:00Z"`, `"releaseDate":""`,
	).Replace(collectionTextEvidenceBody)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		body := collectionTextEvidenceBody
		if r.URL.Path == "/search" {
			body = withoutOptional
		}
		fmt.Fprint(w, body)
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected == nil || !j.CandidateChosen(j.Lookup.Candidates[0]) || j.Approved != nil {
		t.Fatal("missing search fields blocked a compatible release selection:", j.Lookup.Failure)
	}
}

func TestDifferentOrdinaryCandidateRejectsAmbiguousRelease(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var changed atomic.Bool
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		body := collectionTextEvidenceBody
		if changed.Load() {
			body = strings.ReplaceAll(body, `"collectionId":20`, `"collectionId":21`)
			body = strings.Replace(body, `"trackId":30`, `"trackId":31`, 1)
			body = strings.Replace(body, `?i=30`, `?i=31`, 1)
			if r.URL.Path == "/lookup" {
				body = strings.Replace(body, `{"wrapperType":"track"`, `{"wrapperType":"collection","collectionId":21,"collectionName":"Second wrapper","artistName":"Album artist","trackCount":1},{"wrapperType":"track"`, 1)
			}
		}
		fmt.Fprint(w, body)
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ReviewITunesTitle(j.ID, j.Revision, nil, order, "Original title evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ReviewITunesArtist(j.ID, j.Revision, map[string]string{ArtistOrderField: order}, "Original artist evidence", true); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	changed.Store(true)
	if err := s.Lookup(t.Context(), before.ID, before.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 31); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !strings.Contains(j.Lookup.Failure, "ambiguous") || !reflect.DeepEqual(before.Selected, j.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, j.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, j.DraftITunesArtist) {
		t.Fatal("ambiguous replacement changed the selected track or its separate reviews:", j.Lookup.Failure)
	}
}

func TestFirstTextSelectionRejectsAmbiguousRelease(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		body := collectionTextEvidenceBody
		if r.URL.Path == "/lookup" {
			body = strings.Replace(body, `{"wrapperType":"track"`, `{"wrapperType":"collection","collectionId":20,"collectionName":"Second wrapper","artistName":"Album artist","trackCount":1},{"wrapperType":"track"`, 1)
		}
		fmt.Fprint(w, body)
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected != nil || j.Approved != nil || !strings.Contains(j.Lookup.Failure, "ambiguous") {
		t.Fatal("first selection accepted an ambiguous collection wrapper:", j.Lookup.Failure)
	}
}

func TestSuccessfulSelectionSupersedesEarlierFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var refused, failSearch atomic.Bool
	refused.Store(true)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if (r.URL.Path == "/lookup" && refused.Load()) || (r.URL.Path == "/search" && failSearch.Load()) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, collectionTextEvidenceBody)
	})
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	failure := j.Lookup.Failure
	if status, _ := j.itunesAttempt(); status != "failed" || !strings.Contains(failure, "403") {
		t.Fatal("fixture did not record the refused selection:", status, failure)
	}
	refused.Store(false)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	status, detail := j.itunesAttempt()
	if j.Selected == nil || status != "succeeded" || detail != "" || j.Lookup.Failure != failure || j.Approved != nil {
		t.Fatal("successful retry did not supersede the earlier recorded failure:", status, detail)
	}
	failSearch.Store(true)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	status, detail = j.itunesAttempt()
	if status != "failed" || !strings.Contains(detail, "403") || j.Selected == nil || j.Approved != nil {
		t.Fatal("a later failed search did not supersede the successful selection:", status, detail)
	}
	// Historical failures can lack a timestamp. A separate numeric attempt
	// does not prove whether that failure happened before or after it.
	lookup := *j.Lookup
	lookup.FailedAt = time.Time{}
	lookup.Failure = "Historical provider failure without a timestamp"
	lookup.Collection = &CollectionAttempt{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Store: "HK", ID: 20, At: j.Selected.At.Add(time.Second), Status: "candidates observed; completeness not established"}
	lookup.CollectionIntegrity = lookup.Collection.reference()
	j.Lookup = &lookup
	if err := j.checkCollectionEvidence(); err != nil {
		t.Fatal(err)
	}
	outcome := j.resolveTitles([]string{"iTunes"}, j.Shown).Outcomes[0]
	if outcome.Attempt != "failed" || outcome.Failure != lookup.Failure {
		t.Fatal("un-timed failure was hidden by the separate numeric attempt:", outcome.Attempt, outcome.Failure)
	}
}

func TestNumericCandidateRequiresExactObservedSong(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	var body atomic.Value
	body.Store(collectionTextEvidenceBody)
	collectionProvider(t, s, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body.Load().(string)) })
	before := collectionNullSelected(t, s, j)
	body.Store(strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":""`, 1))
	if err := discover(t, s, before, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Lookup.Origin != collectionOrigin || j.Lookup.Candidates[0].Title != "" || j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("a numeric row with missing title was marked as the earlier complete selection")
	}
	body.Store(collectionTextEvidenceBody)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !strings.Contains(j.Lookup.Failure, "differ") || !reflect.DeepEqual(j.Selected, before.Selected) || !reflect.DeepEqual(j.DraftITunesTitle, before.DraftITunesTitle) || !reflect.DeepEqual(j.DraftITunesArtist, before.DraftITunesArtist) {
		t.Fatal("a different numeric confirmation replaced the saved selection or reviews:", j.Lookup.Failure)
	}
}

func TestTextSelectionWithNumericHistoryStaysWithinLimit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionTextSentinel(t, s)
	var first atomic.Bool
	first.Store(true)
	link := "https://music.apple.com/" + strings.Repeat("x", MaxInitialRecordBytes)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lookup" && first.Load() {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body := collectionTextEvidenceBody
		if r.URL.Path == "/search" {
			body = strings.Replace(body, `"trackViewUrl":"https://music.apple.com/hk/album/song/20?i=30"`, `"trackViewUrl":""`, 1)
		} else {
			body = strings.Replace(body, `"trackViewUrl":"https://music.apple.com/hk/album/song/20?i=30"`, `"trackViewUrl":"`+link+`"`, 1)
		}
		fmt.Fprint(w, body)
	})
	if err := discover(t, s, j, false); err == nil {
		t.Fatal("fixture did not record the refused numeric attempt")
	}
	j = mustJob(t, s)
	if j.Lookup.Collection == nil || j.Lookup.Collection.Status != "failed" {
		t.Fatal("numeric failure was not retained")
	}
	first.Store(false)
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	err := s.Select(t.Context(), before.ID, before.Revision, nil, 30)
	after := collectionTextState(t, s)
	if err == nil || after.job.Selected != nil || after.job.Approved != nil || len(after.raw) > MaxInitialRecordBytes || !reflect.DeepEqual(before.Lookup.Collection, after.job.Lookup.Collection) {
		t.Fatal("oversized text selection with retained numeric evidence was saved:", err)
	}
}
