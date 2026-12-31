package flow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// candidateQueue is one track whose search without a match gave one candidate.
// partial makes the search one of three attempts that did not finish.
func candidateQueue(t *testing.T, partial bool) (s *Store, j Job, network *bool, searches *int) {
	t.Helper()
	s, _ = testStore(t)
	t.Cleanup(func() { s.Close() })
	j = autoQueueJob(t, s, "sample.flac")
	network, searches = new(true), new(int)
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		*searches++
		failed := AutoMatchSearch{Provider: "iTunes", Failure: "provider unavailable"}
		if !*network {
			return AutoMatchResult{Searches: []AutoMatchSearch{failed}}, errors.New("provider unavailable")
		}
		key := "MusicBrainz:" + mbRecording
		r := AutoMatchResult{Status: "exhausted", Candidates: []string{key}, Names: map[string]string{key: "Song"},
			Searches: []AutoMatchSearch{{Provider: "MusicBrainz", Title: "Song", Recordings: []RecordingSearchResult{{ID: mbRecording, Title: "Song", Artist: "Alpha"}}}}}
		if partial {
			r.Searches = append(r.Searches, failed)
			return r, errors.New("provider unavailable")
		}
		return r, nil
	}
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	runQueue(t, s, 3)
	requireCandidate(t, s, j, map[bool]string{true: "retry", false: "exhausted"}[partial])
	return s, j, network, searches
}

// requireCandidate checks that Review shows the candidate and can use it.
func requireCandidate(t *testing.T, s *Store, j Job, status string) AutoMatchResult {
	t.Helper()
	got := autoQueueStatus(t, s, j.ID)
	choices, err := s.AutoMatchChoices(t.Context(), j, got)
	if err != nil || got.Status != status || len(choices) != 1 || !choices[0].Usable || choices[0].Title != "Song" {
		t.Fatalf("%+v, choices %+v, %v", got, choices, err)
	}
	return got
}

// scanned gives the file other content, as a person does, and scans it.
func scanned(t *testing.T, s *Store, j *Job, content []byte) {
	t.Helper()
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	j.SourceHash = hash
	if err = s.save(j); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.autoMatchChanged = true
	s.mu.Unlock()
	runQueue(t, s, 3)
}

// A file changes and its earlier bytes come back. The saved match and the saved
// candidates are current again without a provider.
func TestAutoMatchIsCurrentWhenTheContentIsBack(t *testing.T) {
	for _, on := range []bool{true, false} {
		s, j, next, searches := matchedQueue(t)
		*next = AutoMatchResult{} // no network
		c, k, network, asked := candidateQueue(t, false)
		*network = false
		for _, queue := range []*Store{s, c} {
			if !on {
				if err := queue.SetAutoMatchEnabled(false, 1); err != nil {
					t.Fatal(err)
				}
			}
		}
		for range 2 {
			first := *searches + *asked
			scanned(t, s, &j, []byte("other content"))
			if got := autoQueueStatus(t, s, j.ID); got.Status != "kept" || !got.Changed {
				t.Fatalf("matching %v: %+v", on, got)
			}
			scanned(t, c, &k, []byte("other content"))
			if got := autoQueueStatus(t, c, k.ID); len(got.Candidates) != 0 || got.Changed {
				t.Fatalf("matching %v: candidates of other content: %+v", on, got)
			}
			if !on && *searches+*asked != first {
				t.Fatal("a search ran with matching off")
			}
			scanned(t, s, &j, []byte("synthetic sample.flac"))
			if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" || got.Changed || got.Kept+got.Failed != "" {
				t.Fatalf("matching %v: %+v", on, got)
			}
			scanned(t, c, &k, []byte("synthetic sample.flac"))
			requireCandidate(t, c, k, "exhausted")
		}
	}
}

// A search of the other content that finishes, with a match or without one, ends
// nothing for the earlier content.
func TestAutoMatchKeepsCandidatesOfOtherContent(t *testing.T) {
	for _, on := range []bool{true, false} {
		for _, status := range []string{"exhausted", "matched"} {
			s, j, network, _ := candidateQueue(t, false)
			search := s.autoMatchSearch
			s.autoMatchSearch = func(ctx context.Context, k Job) (AutoMatchResult, error) {
				if k.SourceHash == j.SourceHash {
					return search(ctx, k)
				}
				return AutoMatchResult{Status: status, Song: map[string]*AutoMatchSong{"matched": {ID: mbOther, Rules: songRules}}[status]}, nil
			}
			k := j
			scanned(t, s, &k, []byte("other content"))
			if got := autoQueueStatus(t, s, j.ID); got.Status != status || len(got.Candidates) != 0 {
				t.Fatalf("%+v", got)
			}
			*network = false
			if !on {
				if err := s.SetAutoMatchEnabled(false, 1); err != nil {
					t.Fatal(err)
				}
			}
			scanned(t, s, &k, []byte("synthetic sample.flac"))
			requireCandidate(t, s, k, "exhausted")
			// The other way round, also when a search runs and fails.
			s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
				return AutoMatchResult{}, errors.New("provider unavailable")
			}
			for range 2 {
				scanned(t, s, &k, []byte("other content"))
				if got := autoQueueStatus(t, s, j.ID); got.Status != status || (got.Song != nil) != (status == "matched") || len(got.Candidates) != 0 || got.Changed {
					t.Fatalf("matching %v, %s: %+v", on, status, got)
				}
				scanned(t, s, &k, []byte("synthetic sample.flac"))
				requireCandidate(t, s, k, "exhausted")
			}
		}
	}
}

// Many later searches that did not finish must not make a shown candidate useless.
func TestAutoMatchCanUseCandidatesAfterManyFailures(t *testing.T) {
	for _, found := range []int{0, 1} {
		s, j, _, _ := candidateQueue(t, false)
		j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now(), ReleaseID: "release"}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
			r := AutoMatchResult{Searches: []AutoMatchSearch{{Provider: "iTunes"}, {Provider: "MusicBrainz", Failure: "provider unavailable"}}}
			if found > 0 {
				r.Candidates = []string{"iTunes:US:1:2"}
			}
			return r, errors.New("provider unavailable")
		}
		for range 10 {
			if _, err := s.db.Exec("UPDATE auto_match_results SET stopped=0"); err != nil {
				t.Fatal(err)
			}
			runQueue(t, s, 1)
		}
		requireCandidate(t, s, j, "retry")
	}
}

// The scan can come after the check of the content, or not at all.
func TestAutoMatchKeepsCandidatesWithoutAScan(t *testing.T) {
	s, j, _, searches := candidateQueue(t, false)
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other content"), 0600); err != nil {
		t.Fatal(err)
	}
	autoQueueStatus(t, s, j.ID)
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "" || len(got.Candidates) != 0 {
		t.Fatalf("candidates of other content: %+v", got)
	}
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	autoQueueStatus(t, s, j.ID) // A person opens the track.
	runQueue(t, s, 1)
	if requireCandidate(t, s, j, "exhausted"); *searches != 1 {
		t.Fatalf("%d searches", *searches)
	}
}

// A search that fails replaces no candidates: not those of a finished search, and
// not those that an interrupted one gave.
func TestAutoMatchKeepsCandidatesWhenTheNextSearchFails(t *testing.T) {
	for _, partial := range []bool{true, false} {
		s, j, network, searches := candidateQueue(t, partial)
		*network = false
		if partial { // the file has a new state, so the search starts again
			if err := os.Chtimes(filepath.Join(s.InputPath, j.Source), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
				t.Fatal(err)
			}
			if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" || got.Stopped || !got.Waiting || len(got.Candidates) != 1 {
				t.Fatalf("before the search: %+v", got)
			}
		} else { // new evidence starts a new search
			j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now(), ReleaseID: "release"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
		}
		before := *searches
		for i := range 3 {
			runQueue(t, s, 1)
			got := requireCandidate(t, s, j, "retry")
			if !got.Earlier || got.Stopped != (i == 2) || *searches != before+i+1 {
				t.Fatalf("partial %v, attempt %d: %d searches, %+v", partial, i, *searches-before, got)
			}
		}
		// With matching off, and after a new start of the app, they are still there.
		if err := s.SetAutoMatchEnabled(false, 1); err != nil {
			t.Fatal(err)
		}
		requireCandidate(t, s, j, "retry")
		if err := s.SetAutoMatchEnabled(true, 2); err != nil {
			t.Fatal(err)
		}
		*network = true
		runQueue(t, s, 1)
		if got := requireCandidate(t, s, j, map[bool]string{true: "retry", false: "exhausted"}[partial]); got.Earlier {
			t.Fatalf("the page calls new candidates earlier ones: %+v", got)
		}
	}
}

// Two lists for one content are one, and a row keeps those of three contents.
func TestAutoMatchLimitsSavedCandidates(t *testing.T) {
	var saved []AutoMatchResult
	for _, inputs := range []string{"a", "b", "c", "b", "d"} {
		saved = AutoMatchResult{Status: "exhausted", Inputs: inputs, Candidates: []string{inputs}, Saved: saved}.lists()
	}
	saved = AutoMatchResult{Status: "retry", Inputs: "b", Candidates: []string{"part"}, Saved: saved}.lists()
	var got []string
	for _, v := range saved {
		got = append(append(got, v.Inputs), v.Candidates...)
		if v.Saved != nil {
			t.Fatal("a saved list holds other lists")
		}
	}
	if want := []string{"d", "d", "b", "b", "c", "c"}; !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

// After "Search again" the page must not say that the search ended.
func TestSearchMatchAgainSaysThatASearchWaits(t *testing.T) {
	s, j, network, _ := candidateQueue(t, true)
	*network = false
	if got := autoQueueStatus(t, s, j.ID); !got.Stopped || got.Waiting {
		t.Fatalf("%+v", got)
	}
	if err := s.SearchMatchAgain(j.ID, j.Revision, nil); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" || !got.Waiting || got.Stopped || got.Summary != "" || len(got.Candidates) != 1 {
		t.Fatalf("%+v", got)
	}

	s, j, next, _ := matchedQueue(t)
	if err := s.compareMatchAgain(j.ID); err != nil {
		t.Fatal(err)
	}
	*next = AutoMatchResult{}
	runQueue(t, s, 3)
	requireKept(t, s, j, false, "three attempts", "interrupted")
	if err := s.SearchMatchAgain(j.ID, j.Revision, nil); err != nil {
		t.Fatal(err)
	}
	j.Revision++
	requireKept(t, s, j, false, "", "kept")
	if got := autoQueueStatus(t, s, j.ID); !got.Waiting {
		t.Fatalf("%+v", got)
	}
}

// Only the primary draft and the two candidate choices can return. An inspection
// or a consent from the earlier review must not return with them.
func TestScanRestoresManualReview(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	path := source(t, s, "flac")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	scan := func() Job {
		t.Helper()
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		return mustJob(t, s)
	}
	j := scan()
	c := Candidate{Store: "US", TrackID: 3, CollectionID: 9, Title: "Synthetic", Artist: "Artist"}
	j.Lookup = &Lookup{SourceHash: j.SourceHash, Store: c.Store, Candidates: []Candidate{c}}
	j.Selected = &Selection{Candidate: c, SourceHash: j.SourceHash, UniqueTrack: true, At: time.Now().UTC()}
	r := choiceRecording(1, "Synthetic", "", 1)
	j.openSavedRecordings(AutoMatchSearch{Title: r.Title, Artist: r.Artist, Recordings: []RecordingSearchResult{r}}, time.Now().UTC())
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+r.ID, map[string]string{"TITLE": "My edit", NoteField: "My note"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.RecordingSearch.Selected.Inspection = RecordingInspection{Number: 1, Status: "failed"}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	other := append(slices.Clone(original), 0)
	if err = os.WriteFile(path, other, 0600); err != nil {
		t.Fatal(err)
	}
	k := scan()
	if k.SourceHash == j.SourceHash || k.Draft != nil || k.DraftNote != "" || k.Selected != nil || k.RecordingSearch != nil {
		t.Fatal("the new content used the old review")
	}
	if err = s.SavePrimaryDraft(k.ID, k.Revision, k.SourceHash, map[string]string{"TITLE": "Second edit"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if err = os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	// Fail the last write. Both drafts and all History must survive.
	before, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("CREATE TRIGGER refuse_event BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'stop'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.scanFile(t.Context(), j.Source, ".flac"); err == nil {
		t.Fatal("history write did not fail")
	}
	if _, err = s.db.Exec("DROP TRIGGER refuse_event"); err != nil {
		t.Fatal(err)
	}
	if events, err := s.History(j.ID); err != nil || len(events) != len(before) || mustJob(t, s).Draft["TITLE"] != "Second edit" {
		t.Fatal("a failed scan changed the review", err)
	}
	got := scan()
	o := got.RecordingObservation()
	if !strings.Contains(k.Message, "release inspection was cleared") || !strings.Contains(got.Message, "Inspect the release again") || !strings.Contains(got.Message, "Restored the MusicBrainz choice") || !strings.Contains(got.Message, "Restored the iTunes choice") {
		t.Errorf("missing review details: %q, %q", k.Message, got.Message)
	}
	if got.Draft["TITLE"] != "My edit" || got.DraftNote != "My note" || got.Selection() == nil || !got.Selected.Is(c) || o == nil || o.Result.ID != r.ID || o.Inspection.Number != 0 || got.Approved != nil || got.State != "review" {
		t.Fatal("the restored file lost its draft or choices, or regained an inspection or approval")
	}
	if err = os.WriteFile(path, other, 0600); err != nil {
		t.Fatal(err)
	}
	if got = scan(); got.Draft["TITLE"] != "Second edit" || got.Selected != nil || got.RecordingSearch != nil {
		t.Fatal("the second file lost its own review")
	}
}

func TestSearchMatchAgainRollsBackDraftOnFailure(t *testing.T) {
	s, j, _, _ := candidateQueue(t, true)
	if _, err := s.db.Exec("CREATE TRIGGER refuse_restart BEFORE UPDATE ON auto_match_results BEGIN SELECT RAISE(ABORT, 'stop'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.SearchMatchAgain(j.ID, j.Revision, map[string]string{"TITLE": "Unsaved"}); err == nil {
		t.Fatal("restart did not fail")
	}
	if got := mustJob(t, s); got.Revision != j.Revision || got.Draft != nil || !autoQueueStatus(t, s, j.ID).Stopped {
		t.Fatal("failed restart changed the draft or the search")
	}
}
