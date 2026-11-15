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
		{"legacy ordinary identifiers stay chosen", false, false, true},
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
			if tc.numeric {
				if tc.wrapper {
					body.Store(strings.Replace(collectionTextEvidenceBody, `"collectionName":"Wrapper album"`, `"collectionName":"Changed wrapper"`, 1))
				}
				if err := discover(t, s, j, true); err != nil {
					t.Fatal(err)
				}
			} else {
				body.Store(strings.Replace(collectionTextEvidenceBody, `"trackName":"Manual title"`, `"trackName":"Different ordinary title"`, 1))
				if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist", Fresh: true}); err != nil {
					t.Fatal(err)
				}
			}
			j = mustJob(t, s)
			if j.CandidateChosen(j.Lookup.Candidates[0]) != tc.chosen {
				t.Fatal("numeric evidence comparison or legacy identifier behavior changed")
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
			if nativeCalls.Load() != calls+1 || current.Selected.Title != "Changed title" || current.Selected.Artist != "Changed artist" || current.Selected.CollectionAlbum != "Raw song album" || current.Selected.Origin != collectionOrigin || current.DraftITunesTitle != nil || current.DraftITunesArtist != nil || current.Approved != nil || current.State != "review" || !current.CandidateChosen(current.Lookup.Candidates[0]) || !reflect.DeepEqual(before.Lookup.Collection, current.Lookup.Collection) {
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
	if j.Selected.Title != "Newer native title" || j.DraftITunesTitle != nil || j.DraftITunesArtist != nil {
		t.Fatal("native response did not update evidence separately from field consent")
	}
	if j.CandidateChosen(j.Lookup.Candidates[0]) {
		t.Fatal("a successful native response with different song text reverted to identifier-only Chosen")
	}
}
