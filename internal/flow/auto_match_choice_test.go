package flow

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func choiceRecording(n int, title, remark string, seconds int64) RecordingSearchResult {
	millis := seconds * 1000
	return RecordingSearchResult{ID: fmt.Sprintf("%08d-1111-4111-8111-111111111111", n), Title: title, Artist: "Artist", Disambiguation: remark, Millis: &millis}
}

// choiceStore saves one finished automatic search with these lists.
func choiceStore(t *testing.T, tags map[string][]string, searches ...AutoMatchSearch) (*Store, Job) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(s.Close)
	j := autoQueueJob(t, s, "choices.flac")
	for k, v := range tags {
		j.Proposed.Tags[k] = v
	}
	j.Duration = 200
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		result := AutoMatchResult{Status: "exhausted", Searches: searches, Names: map[string]string{}}
		for _, search := range searches {
			for _, c := range search.ITunes {
				result.Candidates = append(result.Candidates, itunesCandidateKey(search.Store, c))
			}
			for _, r := range search.Recordings {
				result.Candidates = append(result.Candidates, "MusicBrainz:"+r.ID)
			}
		}
		slices.Sort(result.Candidates)
		return result, nil
	}
	if err := s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, mustJob(t, s)
}

func choices(t *testing.T, s *Store, j Job) []AutoMatchChoice {
	t.Helper()
	result, err := s.AutoMatchStatus(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.AutoMatchChoices(t.Context(), j, result)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Same title and artist: only length, album and remark tell the songs apart.
func TestAutoMatchChoicesOrderAndDetails(t *testing.T) {
	song := func(track int64, album string, seconds int64) Candidate {
		return Candidate{TrackID: track, CollectionID: 7, Store: "US", Title: "Song", Artist: "Artist", Album: album, Millis: seconds * 1000}
	}
	video := choiceRecording(4, "Song", "", 230)
	video.Video = true
	near := choiceRecording(3, "Song", "", 201)
	near.Albums, near.MoreAlbums = []string{"First", "My album"}, 5
	unknown := choiceRecording(5, "Song", "demo", 0)
	unknown.Millis = nil
	searches := []AutoMatchSearch{
		{Provider: "iTunes", Store: "US", ITunes: []Candidate{song(1, "Best of", 260), song(2, "My album", 199)}},
		{Provider: "MusicBrainz", Recordings: []RecordingSearchResult{choiceRecording(1, "Song", "live, 2001", 290), choiceRecording(2, "Song", "remix", 205), near, video, unknown}},
	}
	describe := func(list []AutoMatchChoice) string {
		var lines []string
		for _, c := range list {
			lines = append(lines, fmt.Sprintf("%s|%s|%d|%s", c.Album, c.Remark, c.Millis/1000, c.Provider))
			if !c.Usable || c.Chosen || c.Title != "Song" || c.Artist != "Artist" {
				t.Errorf("%+v", c)
			}
		}
		return strings.Join(lines, "\n")
	}
	s, j := choiceStore(t, map[string][]string{"ALBUM": {"My album"}}, searches...)
	rest := "\n|remix|205|MusicBrainz\n|video|230|MusicBrainz\nBest of||260|iTunes US"
	if got, want := describe(choices(t, s, j)), "My album||201|MusicBrainz\nMy album||199|iTunes US"+rest+"\n|live, 2001|290|MusicBrainz\n|demo|0|MusicBrainz"; got != want {
		// Both nearest songs differ by one second, so their saved order decides.
		t.Errorf("order:\n%s\nwant:\n%s", got, want)
	}
	s, j = choiceStore(t, map[string][]string{"ALBUM": {"My concert"}, "TITLE": {"Song (Live)"}}, searches...)
	if got := describe(choices(t, s, j)); !strings.HasPrefix(got, "|live, 2001|290|MusicBrainz\n") {
		t.Errorf("a live file does not put the live version first:\n%s", got)
	}
	// The order is for a person: the result stays without a match.
	if got, err := s.AutoMatchStatus(j.ID); err != nil || got.Status != "exhausted" || !slices.IsSorted(got.Candidates) || j.Lookup != nil || j.RecordingSearch != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

// Each saved candidate can be used, also when another list is open in Review.
func TestUseAutoMatchCandidateOfAnotherList(t *testing.T) {
	first, second := choiceRecording(1, "Song", "", 200), choiceRecording(2, "Song", "live", 230)
	searches := []AutoMatchSearch{
		{Provider: "MusicBrainz", Title: "Song", Artist: "Artist", Recordings: []RecordingSearchResult{first}},
		{Provider: "MusicBrainz", Title: "Song", Artist: "Other spelling", Recordings: []RecordingSearchResult{second}},
	}
	s, j := choiceStore(t, nil, searches...)
	rev := j.Revision
	for i, want := range []RecordingSearchResult{first, second, first} {
		next, err := s.UseAutoMatchCandidate(t.Context(), j.ID, rev, "MusicBrainz:"+want.ID, map[string]string{"TITLE": fmt.Sprintf("Edit %d", i)})
		if err != nil {
			t.Fatal(i, err)
		}
		rev = next
		j = mustJob(t, s)
		o := j.RecordingObservation()
		if o == nil || o.Result.ID != want.ID || j.Draft["TITLE"] != fmt.Sprintf("Edit %d", i) || j.Approved != nil || j.State != "review" || j.RecordingSearch.Number != i+1 || rev != j.Revision {
			t.Fatalf("choice %d: %+v, draft %v", i, o, j.Draft)
		}
		for _, c := range choices(t, s, j) {
			if c.Chosen != (c.Key == "MusicBrainz:"+want.ID) || !c.Usable {
				t.Fatalf("choice %d: %+v", i, c)
			}
		}
	}
	if _, err := s.UseAutoMatchCandidate(t.Context(), j.ID, rev-1, "MusicBrainz:"+first.ID, nil); err == nil {
		t.Fatal("a stale page was accepted")
	}
	if _, err := s.UseAutoMatchCandidate(t.Context(), j.ID, rev, "MusicBrainz:"+choiceRecording(9, "", "", 1).ID, nil); err == nil {
		t.Fatal("a song that no search returned was accepted")
	}
	// Other tags need another search, so the old candidates give no action.
	j.Proposed.Tags["TITLE"] = []string{"Another"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UseAutoMatchCandidate(t.Context(), j.ID, j.Revision, "MusicBrainz:"+first.ID, nil); err == nil {
		t.Fatal("a candidate of other tags was accepted")
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UseAutoMatchCandidate(t.Context(), j.ID, j.Revision, "MusicBrainz:"+first.ID, nil); err == nil {
		t.Fatal("a candidate for a changed source was accepted")
	}
}

func TestUseAutoMatchCandidateOfITunes(t *testing.T) {
	song := func(track, collection int64) Candidate {
		return Candidate{TrackID: track, CollectionID: collection, Store: "US", Title: "Song", Artist: "Artist", Album: "Album", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 200000}
	}
	s, j := choiceStore(t, nil,
		AutoMatchSearch{Provider: "iTunes", Store: "US", ITunes: []Candidate{song(1, 5)}},
		AutoMatchSearch{Provider: "iTunes", Store: "US", ITunes: []Candidate{song(2, 6)}})
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		collection := r.URL.Query().Get("id")
		track := map[string]string{"5": "1", "6": "2"}[collection]
		return recordingSearchResponse(`{"results":[{"wrapperType":"collection","collectionId":` + collection + `,"collectionName":"Album","artistName":"Artist","trackCount":1},{"wrapperType":"track","kind":"song","trackId":` + track + `,"collectionId":` + collection + `,"trackName":"Song","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":200000}]}`), nil
	})
	for i, key := range []string{"iTunes:US:5:1", "iTunes:US:6:2"} {
		if _, err := s.UseAutoMatchCandidate(t.Context(), j.ID, j.Revision, key, nil); err != nil {
			t.Fatal(key, err)
		}
		j = mustJob(t, s)
		if j.Selected == nil || j.Selected.TrackID != int64(i+1) || j.Lookup.Candidates[0].TrackID != int64(i+1) {
			t.Fatalf("%s: %+v", key, j.Selected)
		}
		for _, c := range choices(t, s, j) {
			if c.Chosen != (c.Key == key) {
				t.Fatalf("%+v", c)
			}
		}
	}
}

// Two songs with one track number in a list cannot be told apart later.
func TestAutoMatchChoiceNeedsOneSong(t *testing.T) {
	twice := Candidate{TrackID: 1, CollectionID: 5, Store: "US", Title: "Song", Artist: "Artist"}
	other := twice
	other.CollectionID = 6
	s, j := choiceStore(t, nil, AutoMatchSearch{Provider: "iTunes", Store: "US", ITunes: []Candidate{twice, other}})
	for _, c := range choices(t, s, j) {
		if c.Usable {
			t.Fatalf("%+v", c)
		}
	}
}

func TestRecordingSearchReadsAlbumsAndVideo(t *testing.T) {
	const id = `"id":"11111111-1111-4111-8111-111111111111","title":"Song"`
	for body, want := range map[string]string{
		`"video":true,"releases":[{"title":"A"},{"title":"B"},{"title":"A"},{"title":"C"},{"title":"D"}]`: "true [A B C] 1",
		`"video":null`:                           "false [] 0",
		`"video":"odd","releases":{"title":1}`:   "false [] 0",
		`"releases":[{"title":7},{"title":"A"}]`: "false [A] 0",
	} {
		r, err := readRecordingSearch(t.Context(), []byte(`{"count":1,"offset":0,"recordings":[{`+id+`,`+body+`}]}`), "")
		if err != nil || len(r) != 1 || fmt.Sprint(r[0].Video, " ", r[0].Albums, " ", r[0].MoreAlbums) != want {
			t.Errorf("%s: %+v %v", body, r, err)
		}
	}
}

// Stopping the search must not hide what it already found.
func TestAutoMatchResultStaysWhenMatchingIsOff(t *testing.T) {
	s, j := choiceStore(t, nil, AutoMatchSearch{Provider: "MusicBrainz", Recordings: []RecordingSearchResult{choiceRecording(1, "Song", "", 200)}})
	_, revision, err := s.AutoMatchPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoMatchEnabled(false, revision); err != nil {
		t.Fatal(err)
	}
	if got := choices(t, s, j); len(got) != 1 || !got[0].Usable {
		t.Fatalf("saved candidates with matching off: %+v", got)
	}
	var state string
	if _, _, err := s.VisitReviewPage(0, func(item ReviewListItem) { state = item.MatchState }); err != nil || state != "exhausted" {
		t.Fatalf("Review list %q: %v", state, err)
	}
	if _, err := s.VisitJobsPage(0, func(_ Job, _, match string) { state = match }); err != nil || state != "exhausted" {
		t.Fatalf("Jobs list %q: %v", state, err)
	}
	// A check that a person asks for keeps the saved answers. Another title does not.
	j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, Failure: "synthetic"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if got := choices(t, s, j); len(got) != 1 || !got[0].Usable {
		t.Fatalf("saved candidates after a check: %+v", got)
	}
	// The lists follow, with a changed row and then with its saved summary.
	list := func(want string) {
		t.Helper()
		for range 2 {
			if _, _, err := s.VisitReviewPage(0, func(item ReviewListItem) { state = item.MatchState }); err != nil || state != want {
				t.Fatalf("Review list %q, want %q: %v", state, want, err)
			}
			if _, err := s.VisitJobsPage(0, func(_ Job, _, match string) { state = match }); err != nil || state != want {
				t.Fatalf("Jobs list %q, want %q: %v", state, want, err)
			}
			if _, _, _, err := s.VisitReviewList(0, func(ReviewListItem) {}); err != nil {
				t.Fatal(err)
			}
		}
	}
	list("exhausted")
	title := j.Proposed.Tags["TITLE"]
	j.Proposed.Tags["TITLE"] = []string{"Another"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AutoMatchStatus(j.ID); err != nil || got.Status != "" {
		t.Fatalf("%+v %v", got, err)
	}
	list("")
	j.Proposed.Tags["TITLE"] = title
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	// Another file at the same path: the old result does not fit, and nothing waits.
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AutoMatchStatus(j.ID); err != nil || got.Status != "" {
		t.Fatalf("%+v %v", got, err)
	}
}

// MusicBrainz lists many albums. The one of the file is not lost among them.
func TestCandidateNamesTheAlbumOfTheFile(t *testing.T) {
	const answer = `{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"Song","releases":[{"title":"A"},{"title":"B"},{"title":"C"},{"title":"D"},{"title":"測試專輯"}]}]}`
	list, err := readRecordingSearch(t.Context(), []byte(answer), "测试专辑")
	if err != nil {
		t.Fatal(err)
	}
	search := AutoMatchSearch{Provider: "MusicBrainz", Recordings: list}
	for album, want := range map[string]string{"测试专辑": "測試專輯 0", "Another": "A 4"} {
		s, j := choiceStore(t, map[string][]string{"ALBUM": {album}}, search)
		if got := choices(t, s, j); len(got) != 1 || fmt.Sprint(got[0].Album, " ", got[0].MoreAlbums) != want {
			t.Errorf("%s: %+v, want %s", album, got, want)
		}
	}
}

// Both choices can stand together, because some reviews need both. The approval
// takes the fields from neither: it keeps the iTunes one and drops the other.
func TestApprovalWithTwoChosenCandidates(t *testing.T) {
	r := choiceRecording(1, "Song", "", 200)
	song := Candidate{TrackID: 1, CollectionID: 5, Store: "US", Title: "Another title", Artist: "Artist", Album: "Album", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 200000}
	s, j := choiceStore(t, nil, AutoMatchSearch{Provider: "iTunes", Store: "US", ITunes: []Candidate{song}}, AutoMatchSearch{Provider: "MusicBrainz", Recordings: []RecordingSearchResult{r}})
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"results":[{"wrapperType":"collection","collectionId":5,"collectionName":"Album","artistName":"Artist","trackCount":1},{"wrapperType":"track","kind":"song","trackId":1,"collectionId":5,"trackName":"Another title","artistName":"Artist","collectionName":"Album","discNumber":1,"discCount":1,"trackNumber":1,"trackCount":1,"trackTimeMillis":200000}]}`), nil
	})
	for _, key := range []string{"iTunes:US:5:1", "MusicBrainz:" + r.ID} {
		if _, err := s.UseAutoMatchCandidate(t.Context(), j.ID, j.Revision, key, nil); err != nil {
			t.Fatal(key, err)
		}
		j = mustJob(t, s)
	}
	for _, c := range choices(t, s, j) {
		if !c.Chosen {
			t.Fatalf("%+v", c)
		}
	}
	m := metadata()
	if err := s.Approve(j.ID, j.Revision, m, "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	after := mustJob(t, s)
	if after.Approved.Value("TITLE") != m.Value("TITLE") || after.Selected == nil || after.Selected.TrackID != 1 || after.RecordingSearch != nil || after.AcceptedRecordingIdentity != nil || strings.Contains(after.Message, r.ID) {
		t.Fatalf("%+v", after)
	}
}
