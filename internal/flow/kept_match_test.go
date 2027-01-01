package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

// The checked release can give the song another title than the recording has. One
// of the two is enough, but a really different title must still warn.
func TestAutoMatchSongComparesTheReleaseTitle(t *testing.T) {
	const own = `{"id":"` + mbRecording + `","title":"合成曲 Synthetic Song","artist-credit":[{"name":"Alpha","joinphrase":""}]}`
	const live = `{"id":"` + mbRecording + `","title":"Song (Live)","artist-credit":[{"name":"Alpha","joinphrase":""}]}`
	for _, tc := range []struct {
		name, answer, track, file string
		artists                   []string
		state, match, warn        string
	}{
		{"another language", own, "Chanson fictive", "Chanson fictive", []string{"Alpha"}, matchFieldSame, "Chanson fictive", ""},
		{"without the second language", own, "合成曲", "合成曲", []string{"Alpha"}, matchFieldSame, "合成曲", ""},
		{"Traditional text", own, "測試樂章", "测试乐章", []string{"Alpha"}, matchFieldSame, "測試樂章", ""},
		{"the title of the recording", own, "Chanson fictive", "合成曲 Synthetic Song", []string{"Alpha"}, matchFieldSame, "合成曲 Synthetic Song", ""},
		{"guest only in the release title", own, "Chanson fictive (feat. Beta)", "Chanson fictive", []string{"Alpha", "Beta"}, matchFieldSimilar, "Chanson fictive (feat. Beta)", ""},
		// Counter-examples.
		{"another song", own, "Chanson fictive", "Something Else", []string{"Alpha"}, matchFieldDiffers, "合成曲 Synthetic Song", "title"},
		{"another number", own, "Chanson (No. 1)", "Chanson (No. 2)", []string{"Alpha"}, matchFieldDiffers, "合成曲 Synthetic Song", "title"},
		{"a part of the title", own, "Chanson fictive et longue", "Chanson", []string{"Alpha"}, matchFieldDiffers, "合成曲 Synthetic Song", "title"},
		{"another singer", own, "Chanson fictive", "Chanson fictive", []string{"Gamma"}, matchFieldSame, "Chanson fictive", "artist"},
		{"a live recording with a plain title", live, "Song", "Song", []string{"Alpha"}, matchFieldSimilar, "Song", "kind of recording"},
		{"a release title of another version", own, "Chanson (Instrumental)", "Chanson", []string{"Alpha"}, matchFieldSimilar, "Chanson (Instrumental)", "kind of recording"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {tc.file}, "ARTIST": tc.artists}}}
			song, err := compareSong(t.Context(), j, mbRecording, songAnswer(t, tc.answer), &Evidence{RecordingID: mbRecording, TrackTitle: tc.track})
			if err != nil {
				t.Fatal(err)
			}
			if f := song.Fields[0]; f.State != tc.state || f.Match != tc.match || strings.Join(song.Warnings(), " and ") != tc.warn || f.Other == "" {
				t.Fatalf("%+v, warnings %v", f, song.Warnings())
			}
		})
	}
}

// The release and the recording can name two numbers or parts. That is another
// song, so a file that agrees with the release still warns. A title in another
// language is no contradiction.
func TestAutoMatchSongKeepsTheWarningAboutAnotherPart(t *testing.T) {
	for _, tc := range []struct{ release, recording, warn string }{
		{"Nocturne No. 1", "Nocturne No. 2", "title"},
		{"Nocturne Op. 9 No. 1", "Nocturne Op. 1 No. 9", "title"},
		{"Song II", "Song III", "title"},
		{"Song II", "Song", "title"},
		{"Song Ⅱ", "Song I", "title"},
		{"Song, Part 2", "Song", "title"},
		{"Song, Part One", "Song, Part Two", "title"},
		{"Song (Side A)", "Song (Side B)", "title"},
		{"合成曲（下）", "合成曲", "title"},
		{"合成曲（下）", "合成曲（上）", "title"},
		{"合成曲 上集", "合成曲 下集", "title"},
		{"夜曲第一号", "Nocturne No. 2", "title"},
		{"Song II", "Song (Album Version)", "title"},
		{"Song, Part 2", "Song (2009 Remaster)", "title"},
		{"Song 2", "Song - Remastered 2011", "title"},
		{"Song II (Live)", "Song", "title"},
		{"Suite No. 1: I. Prelude", "Suite No. 1: II. Prelude", "title"},
		{"Suite: V. Finale", "Suite: I. Finale", "title"},
		{"Song Part I Again", "Song Part V Again", "title"},
		{"Song Pt. One", "Song Pt. Two", "title"},
		{"Song Vol. A", "Song Vol. B", "title"},
		{"Song Part Eleven", "Song Part Twelve", "title"},
		{"Song Two", "Song One", "title"},
		{"合成曲（其二）", "合成曲（其一）", "title"},
		{"合成曲二", "合成曲一", "title"},
		{"合成曲（贰）", "合成曲（壹）", "title"},
		{"合成曲下", "合成曲上", "title"},
		{"夜曲 作品9 第1号", "Nocturne Op. 9 No. 2", "title"},
		{"故事 二", "Story 3", "title"},
		{"故事二", "Story 3", "title"},
		{"故事 二 (Live)", "Story 3 (Live)", "title"},
		{"故事 下", "Story 1", "title"},
		{"Song (Part 2)", "Song", "title"},
		{"Song, Part 2", "Song, Vol. 2", "title"},
		{"七年", "8 Years", "title"},
		{"七年", "Eight Years", "title"},
		{"故事 二", "Story Three", "title"},
		{"故事二 (Live)", "Story Three (Live)", "title"},
		{"夏天一九九二", "Summer 1993", "title"},
		{"Song II", "Song - Finale - Remastered 2011", "title"},
		{"Song - Finale", "Song II", "title"},
		// The same part, or no part to compare.
		{"十年", "Ten Years", ""},
		{"二十一年", "Twenty-One Years", ""},
		{"一年", "365 Days", ""},
		{"几十年", "20 Years", ""},
		{"故事 二", "Story Two", ""},
		{"第二次", "The First One", ""},
		{"故事 二", "Twenty Two", ""},
		{"合成曲 - Finale", "Song II", ""},
		{"Song - Finale", "Song", ""},
		{"Song Two", "Song 2", ""},
		{"夏天一九九二", "夏天1992", ""},
		{"星期三", "星期五", "title"},
		{"张三", "Someone 5", "title"}, // too many, but "故事二" looks the same
		{"星期三", "Wednesday 5AM", ""},
		{"黑色周五", "Black Friday 13", ""},
		{"故事 二", "Story 2", ""},
		{"第一章", "Chapter 1", ""},
		{"第二号", "No. 2", ""},
		{"故事二", "Story, Part II", ""},
		{"故事 二", "Story", ""},
		{"夏天一九九二", "Summer 1992", ""},
		{"Song, Part II", "Song, Part 2", ""},
		{"Song Vol. 1", "Song Volume 1", ""},
		{"夜曲 第2号", "Nocturne No. 2", ""},
		{"合成曲（二）", "Song II", ""},
		{"合成曲（下）", "Song (Part 2)", ""},
		{"交响曲 作品9 第2号", "Symphony Op. 9 No. 2", ""},
		{"夜曲", "Nocturne", ""},
		{"钢琴奏鸣曲第14号", "Piano Sonata Op. 27 No. 2", ""},
		{"第一百零一次", "101st Time", ""},
		{"10,000 Hours", "10000 Hours", ""},
		{"Song (1999)", "Song", ""},
		{"唯一", "Only 7", ""},
		{"天下", "World 1", ""},
		{"Song One", "Song 1", ""},
		{"七年", "7 Years", ""},
		{"你和我", "You and I", ""},
		{"合成曲", "Song (2009 Remaster)", ""},
		{"合成曲", "Song 2 (feat. Crew 7)", "list of singers"},
	} {
		j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {tc.release}, "ARTIST": {"Alpha"}}}}
		var r mbSong
		r.Title = tc.recording
		r.Credit = append(r.Credit, mbSongCredit{Name: "Alpha"})
		song, err := compareSong(t.Context(), j, mbRecording, r, &Evidence{RecordingID: mbRecording, TrackTitle: tc.release})
		if err != nil {
			t.Fatal(err)
		}
		// The title of the release in the field answers nothing here.
		j.Draft = map[string]string{"TITLE": tc.release}
		if got := strings.Join(song.Warnings(), " and "); got != tc.warn || j.MatchWarning(song) != tc.warn {
			t.Errorf("release %q, recording %q: %q and %q, want %q, %+v", tc.release, tc.recording, got, j.MatchWarning(song), tc.warn, song.Fields[0])
		}
	}
}

// matchedQueue is one track with a saved match that warns about its title.
func matchedQueue(t *testing.T) (*Store, Job, *AutoMatchResult, *int) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(func() { s.Close() })
	j := autoQueueJob(t, s, "sample.flac")
	next, searches := &AutoMatchResult{Status: "matched", Song: &AutoMatchSong{ID: mbRecording, Rules: songRules, Fields: []AutoMatchField{{Name: "Title", File: "File title", Match: "Match title", State: matchFieldDiffers}}}}, new(int)
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		*searches++
		if next.Status == "" {
			return AutoMatchResult{}, errors.New("provider unavailable")
		}
		return *next, nil
	}
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" {
		t.Fatalf("%+v", got)
	}
	return s, j, next, searches
}

func (s *Store) setSavedMatch(id int64, path string, value any) error {
	_, err := s.db.Exec("UPDATE auto_match_results SET body=CAST(json_set(CAST(body AS TEXT),?,json(?)) AS BLOB) WHERE job=?", path, fmt.Sprint(value), id)
	return err
}

func runQueue(t *testing.T, s *Store, times int) {
	t.Helper()
	for range times {
		if _, err := s.db.Exec("UPDATE auto_match_results SET due=0"); err != nil {
			t.Fatal(err)
		}
		for range 3 { // One call can only read the changed jobs. A failed search waits.
			if err := s.autoMatchOne(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func listedReview(t *testing.T, s *Store) (items []ReviewListItem) {
	t.Helper()
	if _, _, err := s.VisitReviewPage(0, func(item ReviewListItem) { items = append(items, item) }); err != nil {
		t.Fatal(err)
	}
	return items
}

// requireKept checks what a person sees of an earlier match: its page and its row.
func requireKept(t *testing.T, s *Store, j Job, changed bool, failed, state string) {
	t.Helper()
	got := autoQueueStatus(t, s, j.ID)
	if got.Status != "kept" || got.Song == nil || j.MatchWarning(got.Song) != "title" || got.Changed != changed || (got.Failed != "") != (failed != "") || !strings.Contains(got.Failed, failed) || failed == "" && got.Kept == "" {
		t.Fatalf("%+v", got)
	}
	if list := listedReview(t, s); len(list) != 1 || list[0].MatchDiffers != "title" || list[0].MatchState != state {
		t.Fatalf("Review list: %+v", list)
	}
	if id, err := s.NextReviewID(t.Context(), 0); err != nil || id != j.ID {
		t.Fatalf("next review %d %v", id, err)
	}
}

// restoreCopy replaces a source with a copy of the same bytes, as a restored
// backup does.
func restoreCopy(t *testing.T, s *Store, j Job) {
	t.Helper()
	path := filepath.Join(s.InputPath, j.Source)
	body, err := os.ReadFile(path)
	if err == nil {
		err = os.WriteFile(path+".copy", body, 0600)
	}
	if err == nil {
		err = os.Rename(path+".copy", path)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// The same bytes keep the candidates of a search without a match, also while
// matching is off. Other bytes start a new search.
func TestAutoMatchKeepsTheCandidatesOfARestoredFile(t *testing.T) {
	for _, on := range []bool{true, false} {
		s, _ := testStore(t)
		defer s.Close()
		j, searches := autoQueueJob(t, s, "sample.flac"), 0
		s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
			searches++
			return AutoMatchResult{Status: "exhausted", Candidates: []string{fmt.Sprint("candidate ", searches)}}, nil
		}
		if err := s.SetAutoMatchEnabled(true, 0); err != nil {
			t.Fatal(err)
		}
		runQueue(t, s, 1)
		if !on {
			if err := s.SetAutoMatchEnabled(false, 1); err != nil {
				t.Fatal(err)
			}
		}
		restoreCopy(t, s, j)
		autoQueueStatus(t, s, j.ID) // A person opens the track before the check.
		runQueue(t, s, 1)
		if got := autoQueueStatus(t, s, j.ID); got.Status != "exhausted" || !slices.Equal(got.Candidates, []string{"candidate 1"}) || searches != 1 {
			t.Fatalf("matching %v: %d searches, %+v", on, searches, got)
		}
		path := filepath.Join(s.InputPath, j.Source)
		if err := os.Rename(path, path+".away"); err != nil { // such as a share that is not mounted
			t.Fatal(err)
		}
		autoQueueStatus(t, s, j.ID)
		runQueue(t, s, 1)
		if err := os.Rename(path+".away", path); err != nil {
			t.Fatal(err)
		}
		autoQueueStatus(t, s, j.ID)
		runQueue(t, s, 1)
		if got := autoQueueStatus(t, s, j.ID); got.Status != "exhausted" || searches != 1 {
			t.Fatalf("matching %v, file away and back: %d searches, %+v", on, searches, got)
		}
		if err := os.WriteFile(path, []byte("other content"), 0600); err != nil {
			t.Fatal(err)
		}
		autoQueueStatus(t, s, j.ID)
		runQueue(t, s, 1)
		if got := autoQueueStatus(t, s, j.ID); len(got.Candidates) != 0 {
			t.Fatalf("matching %v: candidates of other content: %+v", on, got)
		}
	}
}

// One visit of the list is enough after a restored backup: no track needs a visit.
func TestReviewListChecksRestoredFiles(t *testing.T) {
	s, first, _, searches := matchedQueue(t)
	second := autoQueueJob(t, s, "second.flac")
	runQueue(t, s, 1)
	want := listedReview(t, s)
	if len(want) != 2 || want[0].MatchState != "matched" || want[1].MatchState != "matched" {
		t.Fatalf("%+v", want)
	}
	restoreCopy(t, s, first)
	restoreCopy(t, s, second)
	if got := listedReview(t, s); got[0].MatchState != "kept" || got[1].MatchState != "kept" {
		t.Fatalf("the list trusts a file that nobody compared: %+v", got)
	}
	runQueue(t, s, 1)
	if got := listedReview(t, s); !reflect.DeepEqual(got, want) || *searches != 2 {
		t.Fatalf("%d searches, %+v", *searches, got)
	}
}

// Songs and Review say the same of a match, also when the file cannot be read, and
// while matching is off.
func TestSongsHasTheMatchStateOfReview(t *testing.T) {
	s, j, _, _ := matchedQueue(t)
	songs := func() (got string) {
		t.Helper()
		if _, _, _, err := s.VisitSongs(t.Context(), 0, JobFilter{}, func(_ Job, _, match, _, reason string) { got = match + " " + reason }); err != nil {
			t.Fatal(err)
		}
		return got
	}
	same := func(when, want string) {
		t.Helper()
		list := listedReview(t, s)
		if len(list) != 1 || list[0].MatchState != want || songs() != want+" "+list[0].Reason {
			t.Errorf("%s: Songs has %q, Review has %+v", when, songs(), list)
		}
	}
	same("matched", "matched")
	if err := os.Remove(filepath.Join(s.InputPath, j.Source)); err != nil {
		t.Fatal(err)
	}
	same("without the file", "kept")
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	same("without the file, matching off", "kept")
}

// A file without read permission keeps its match, also while matching is off.
func TestAutoMatchIsCurrentWhenTheFileIsReadableAgain(t *testing.T) {
	s, j, _, searches := matchedQueue(t)
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(path); err == nil {
		f.Close()
		t.Skip("this user can read each file")
	}
	requireKept(t, s, j, false, "", "kept")
	runQueue(t, s, 1)
	requireKept(t, s, j, false, "", "kept")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	listedReview(t, s)
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" || got.Kept+got.Failed != "" || *searches != 1 {
		t.Fatalf("%d searches, %+v", *searches, got)
	}
}

// Many new tracks delay the comparison of saved matches, but do not stop it.
func TestAutoMatchTakesASavedMatchBetweenNewTracks(t *testing.T) {
	s, saved, _, _ := matchedQueue(t)
	if err := s.setSavedMatch(saved.ID, "$.Song.Rules", songRules-1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(staleSongs); err != nil {
		t.Fatal(err)
	}
	for i := range newBeforeKept + 3 {
		autoQueueJob(t, s, fmt.Sprintf("new %d.flac", i))
	}
	var order []int64
	answer := s.autoMatchSearch
	s.autoMatchSearch = func(ctx context.Context, j Job) (AutoMatchResult, error) {
		order = append(order, j.ID)
		return answer(ctx, j)
	}
	s.autoMatchNew = 0
	for range newBeforeKept + 8 {
		if err := s.autoMatchOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(order) != newBeforeKept+4 || slices.Index(order, saved.ID) != newBeforeKept {
		t.Fatalf("order %v, the saved match is track %d", order, saved.ID)
	}
}

// After an update, the comparison of all saved matches can take long. A new
// track, and a match that a person asked for, do not wait for it.
func TestAutoMatchTakesANewTrackFirst(t *testing.T) {
	s, saved, _, _ := matchedQueue(t)
	other := autoQueueJob(t, s, "other.flac")
	runQueue(t, s, 1)
	if err := s.setSavedMatch(saved.ID, "$.Song.Rules", songRules-1); err != nil {
		t.Fatal(err)
	}
	if err := s.setSavedMatch(other.ID, "$.Song.Rules", songRules-1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(staleSongs); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE auto_match_results SET due=due-60"); err != nil {
		t.Fatal(err)
	}
	fresh := autoQueueJob(t, s, "new.flac")
	var order []int64
	answer := s.autoMatchSearch
	s.autoMatchSearch = func(ctx context.Context, j Job) (AutoMatchResult, error) {
		order = append(order, j.ID)
		return answer(ctx, j)
	}
	if err := s.compareMatchAgain(other.ID); err != nil {
		t.Fatal(err)
	}
	for range 6 {
		if err := s.autoMatchOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if want := []int64{other.ID, fresh.ID, saved.ID}; !slices.Equal(order, want) {
		t.Fatalf("order %v, want %v", order, want)
	}
}

// A search that ended after three attempts starts again on request.
func TestSearchMatchAgain(t *testing.T) {
	s, j, next, searches := matchedQueue(t)
	if err := s.compareMatchAgain(j.ID); err != nil {
		t.Fatal(err)
	}
	*next = AutoMatchResult{}
	runQueue(t, s, 4)
	if got := autoQueueStatus(t, s, j.ID); !got.Stopped || *searches != 4 {
		t.Fatalf("%d searches, %+v", *searches, got)
	}
	*next = AutoMatchResult{Status: "exhausted"}
	if err := s.SearchMatchAgain(j.ID, j.Revision, map[string]string{"TITLE": "Typed"}); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Stopped {
		t.Fatalf("%+v", got)
	}
	if err := s.SearchMatchAgain(j.ID, j.Revision+1, nil); err == nil {
		t.Fatal("a running search was started again")
	}
	if err := s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "exhausted" || *searches != 5 {
		t.Fatalf("%d searches, %+v", *searches, got)
	}
	if saved, err := s.Get(j.ID); err != nil || saved.Draft["TITLE"] != "Typed" {
		t.Fatalf("%+v %v", saved.Draft, err)
	}
}

// A copy or a restore gives the same bytes another time and inode. The match
// stays, and the same bytes need no new search, also while matching is off.
func TestAutoMatchStaysWhenOnlyTheFileStateChanged(t *testing.T) {
	for _, on := range []bool{true, false} {
		s, j, next, searches := matchedQueue(t)
		if !on {
			if err := s.SetAutoMatchEnabled(false, 1); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chtimes(filepath.Join(s.InputPath, j.Source), time.Unix(1, 0), time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
		*next = AutoMatchResult{}
		requireKept(t, s, j, false, "", "kept")
		runQueue(t, s, 1)
		if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" || got.Kept+got.Failed != "" || *searches != 1 {
			t.Fatalf("%d searches, %+v", *searches, got)
		}
	}
}

// While matching is off, the check still says what it found.
func TestAutoMatchNamesOtherContentWhileMatchingIsOff(t *testing.T) {
	s, j, _, _ := matchedQueue(t)
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("other content"), 0600); err != nil {
		t.Fatal(err)
	}
	s.autoMatchChanged = true // as after a scan, without a visit
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "kept" || !got.Changed {
		t.Fatalf("%+v", got)
	}
}

// Other bytes: the earlier match stays readable, but it says that it is no proof.
func TestAutoMatchOfOtherContentIsNoProof(t *testing.T) {
	s, j, next, _ := matchedQueue(t)
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.WriteFile(path, []byte("other content"), 0600); err != nil {
		t.Fatal(err)
	}
	*next = AutoMatchResult{}
	requireKept(t, s, j, false, "", "kept") // Nobody compared the content yet.
	runQueue(t, s, 1)
	requireKept(t, s, j, true, "since its last scan", "interrupted")
	runQueue(t, s, 3)
	requireKept(t, s, j, true, "three attempts", "interrupted")

	// A scan accepts the new content, and the next search fails too.
	hash, err := fileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	j.SourceHash = hash
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "kept" || !got.Changed {
		t.Fatalf("before the search: %+v", got)
	}
	runQueue(t, s, 1)
	requireKept(t, s, j, true, "provider unavailable", "interrupted")
	*next = AutoMatchResult{Status: "exhausted"}
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "exhausted" || got.Song != nil || got.Changed {
		t.Fatalf("a finished search did not replace the match: %+v", got)
	}
}

// The attempts end while the file is away. When its bytes are back, the match is
// current again without a change in Settings.
func TestAutoMatchStartsAgainWhenTheFileIsBack(t *testing.T) {
	s, j, next, searches := matchedQueue(t)
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
	*next = AutoMatchResult{}
	requireKept(t, s, j, false, "", "kept")
	runQueue(t, s, 4)
	requireKept(t, s, j, false, "three attempts", "interrupted")
	if err := os.Rename(path+".away", path); err != nil {
		t.Fatal(err)
	}
	requireKept(t, s, j, false, "", "kept") // A search waits now.
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" || got.Failed != "" || *searches != 1 {
		t.Fatalf("%d searches, %+v", *searches, got)
	}
}

// With matching off, the list must show the same match as the page.
func TestReviewListShowsAnEarlierMatchWhileMatchingIsOff(t *testing.T) {
	s, j, _, _ := matchedQueue(t)
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now(), ReleaseID: "release"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	requireKept(t, s, j, false, "", "kept")
	requireKept(t, s, j, false, "", "kept") // now from the saved list
}

// A new check can change only the title that the release gives the song. The
// saved comparison used the old title, so the match is compared again.
func TestAutoMatchComparesANewReleaseTitle(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	mb := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = mb.URL, 0
	src := source(t, s, "mp3")
	ids := map[string][]string{"MUSICBRAINZ_ALBUMID": {mbReleaseID}, "MUSICBRAINZ_RELEASETRACKID": {mbTrack}, "MUSICBRAINZ_TRACKID": {mbRecording}}
	if err := taglib.WriteTags(src, ids, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	check := func(title string) {
		t.Helper()
		mb.set("title", title)
		j := mustJob(t, s)
		if err := s.CheckMusicBrainz(t.Context(), j.ID, j.Revision, nil, true); err != nil {
			t.Fatal(err)
		}
		if j = mustJob(t, s); j.MusicBrainz.TrackTitle != title {
			t.Fatalf("checked title %q", j.MusicBrainz.TrackTitle)
		}
	}
	check("First title")
	id, searches := mustJob(t, s).ID, 0
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		searches++
		return AutoMatchResult{Status: "matched", Song: &AutoMatchSong{ID: mbRecording, Rules: songRules}}, nil
	}
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		title, status string
		searches      int
	}{{"First title", "matched", 1}, {"Second title", "kept", 2}} {
		runQueue(t, s, 1)
		check(step.title)
		if got := autoQueueStatus(t, s, id); got.Status != step.status {
			t.Fatalf("after %q: %+v", step.title, got)
		}
		runQueue(t, s, 1)
		if got := autoQueueStatus(t, s, id); got.Status != "matched" || searches != step.searches {
			t.Fatalf("after %q: %d searches, %+v", step.title, searches, got)
		}
	}
}

// A shortened list of singers must not answer the warning about all of them.
func TestAutoMatchKeepsOnlyWholeLists(t *testing.T) {
	list := make([]string, autoMatchArtistLimit+1)
	for i := range list {
		list[i] = fmt.Sprint("Singer ", i)
	}
	field := func(names []string) AutoMatchField {
		r := AutoMatchResult{Song: &AutoMatchSong{ID: mbRecording, Fields: []AutoMatchField{{Name: "Artist", Match: "All", State: matchFieldSimilar, Note: "Not in the file", Missing: names, Values: names}}}}
		return r.shortened().Song.Fields[0]
	}
	if f := field(list); f.Missing != nil || f.Values != nil {
		t.Fatalf("%+v", f)
	}
	if f := field([]string{"Alpha", strings.Repeat("long ", 1000)}); f.Missing != nil {
		t.Fatal("a cut name can be added")
	}
	if f := field(list[1:]); len(f.Missing) != autoMatchArtistLimit {
		t.Fatalf("%+v", f)
	}
	song := &AutoMatchSong{ID: mbRecording, Fields: []AutoMatchField{field(list)}}
	if j := (Job{Draft: map[string]string{"ARTIST": strings.Join(list[:16], "\n")}}); j.MatchWarning(song) == "" {
		t.Fatal("a part of the singers answers the warning")
	}
}

// The fields can hold the singers one by one, or the other title of the match.
func TestReviewFieldsAnswerAMatchWarning(t *testing.T) {
	song := &AutoMatchSong{ID: mbRecording, Fields: []AutoMatchField{
		{Name: "Title", File: "File", Match: "Own title", State: matchFieldDiffers, Values: []string{"Own title", "Release title"}},
		{Name: "Artist", File: "Gamma", Match: "Alpha & Beta", State: matchFieldDiffers, Values: []string{"Alpha", "Beta"}}}}
	for _, tc := range []struct{ title, artist, want string }{
		{"Release title", "Beta\nAlpha", ""}, {"own title", "Alpha & Beta", ""},
		{"Release title", "Alpha", "artist"}, {"Another", "Alpha\nBeta", "title"}, {"Release title", "Alpha\nBeta\nGamma", "artist"},
	} {
		if got := (Job{Draft: map[string]string{"TITLE": tc.title, "ARTIST": tc.artist}}).MatchWarning(song); got != tc.want {
			t.Errorf("%q, %q: %q, want %q", tc.title, tc.artist, got, tc.want)
		}
	}
}

// The same plain title does not say that the match is a live version.
func TestReviewKeepsTheWarningAboutTheKind(t *testing.T) {
	const live = `{"id":"` + mbRecording + `","title":"Song","disambiguation":"live, 2001","artist-credit":[{"name":"Alpha","joinphrase":""}]}`
	j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"song"}, "ARTIST": {"Alpha"}}}}
	song, err := compareSong(t.Context(), j, mbRecording, songAnswer(t, live), nil)
	if err != nil {
		t.Fatal(err)
	}
	for title, want := range map[string]string{"Song": "kind of recording", "Song (Live)": "", "Another (Live)": "kind of recording",
		"Song (No. 2) (Live)": "kind of recording", "Song (No. 2 Live)": "kind of recording"} {
		j.Draft = map[string]string{"TITLE": title}
		if got := j.MatchWarning(song); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
}

// A guest that only the title of the match names is a part of its singers.
func TestReviewFieldsNeedTheGuestOfTheTitle(t *testing.T) {
	const answer = `{"id":"` + mbRecording + `","title":"Song (feat. Beta)","artist-credit":[{"name":"Alpha","joinphrase":""}]}`
	for file, wants := range map[string]map[string]string{
		"Alpha": {"ALPHA": "list of singers", "Alpha\nBeta": ""},
		"Gamma": {"Alpha": "artist", "Alpha\nBeta": ""},
	} {
		j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {file}}}}
		song, err := compareSong(t.Context(), j, mbRecording, songAnswer(t, answer), nil)
		if err != nil {
			t.Fatal(err)
		}
		for artist, want := range wants {
			j.Draft = map[string]string{"ARTIST": artist}
			if got := j.MatchWarning(song); got != want {
				t.Errorf("%s, %q: %q, want %q, %+v", file, artist, got, want, song.Fields[1])
			}
		}
	}
}

// A credited name with a sign in it is one artist, so the button must add it whole.
func TestAutoMatchSongNamesWholeMissingSingers(t *testing.T) {
	const answer = `{"id":"` + mbRecording + `","title":"Song","artist-credit":[{"name":"Alpha","joinphrase":" feat. "},{"name":"Red, Green & Blue","joinphrase":""},{"name":"X/Y","joinphrase":""}]}`
	for _, tc := range []struct{ artists, want []string }{
		{[]string{"Alpha"}, []string{"Red, Green & Blue", "X/Y"}},
		{[]string{"Alpha", "Red, Green & Blue"}, []string{"X/Y"}},
		{[]string{"Alpha", "Red", "Green"}, []string{"Blue", "X/Y"}},
	} {
		j := Job{Proposed: Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": tc.artists}}}
		song, err := compareSong(t.Context(), j, mbRecording, songAnswer(t, answer), nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := song.Fields[1].Missing; !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.artists, got, tc.want)
		}
	}
}

// New evidence starts a new search. A failure of that search loses no match.
func TestAutoMatchStaysWhenTheNextSearchFails(t *testing.T) {
	s, j, next, _ := matchedQueue(t)
	j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now(), ReleaseID: "release"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "kept" || got.Changed || got.Kept == "" {
		t.Fatalf("before the search: %+v", got)
	}
	*next = AutoMatchResult{}
	runQueue(t, s, 1)
	requireKept(t, s, j, false, "provider unavailable", "interrupted")
	runQueue(t, s, 3)
	requireKept(t, s, j, false, "three attempts", "interrupted")
	*next = AutoMatchResult{Status: "matched", Song: &AutoMatchSong{ID: mbOther, Rules: songRules}}
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoMatchEnabled(true, 2); err != nil {
		t.Fatal(err)
	}
	runQueue(t, s, 1)
	if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" || got.Song.ID != mbOther || got.Failed != "" {
		t.Fatalf("%+v", got)
	}
	// A field that a person keeps out of the search ends the match.
	*next = AutoMatchResult{}
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": {ExcludeMatch: true}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" || got.Song != nil {
		t.Fatalf("%+v", got)
	}
}

// A person can take the missing singer, correct a field or refuse the match.
// Each of these answers the warning, and a refusal can be taken back.
func TestReviewAnswersAMatchWarning(t *testing.T) {
	s, j, next, _ := matchedQueue(t)
	*next = AutoMatchResult{Status: "matched", Song: &AutoMatchSong{ID: mbRecording, Rules: songRules, Fields: []AutoMatchField{
		{Name: "Title", File: "Song", Match: "Song", State: matchFieldSame},
		{Name: "Artist", File: "Alpha", Match: "Alpha feat. Beta", State: matchFieldSimilar, Note: "Not in the file: Beta", Missing: []string{"Beta"}}}}}
	j.Proposed.Tags["ARTIST"] = []string{"Alpha"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	runQueue(t, s, 1)
	warned := func(want int) {
		t.Helper()
		ids := 0
		_, total, _, count, err := s.VisitReviewWarnings(0, true, func(ReviewListItem) { ids++ })
		if err != nil || total != want || count != want || ids != want {
			t.Fatalf("filter: %d tracks, total %d, count %d, want %d, %v", ids, total, count, want, err)
		}
		if len(listedReview(t, s)) != 1 {
			t.Fatal("the full list lost the track")
		}
	}
	current := func() Job {
		t.Helper()
		k, err := s.Get(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	warned(1)
	if err := s.RefuseMatch(j.ID, j.Revision, nil, mbOther, true); err == nil {
		t.Fatal("a match that the page does not show was refused")
	}
	if err := s.RefuseMatch(j.ID, j.Revision, nil, mbRecording, true); err != nil {
		t.Fatal(err)
	}
	warned(0)
	if list := listedReview(t, s); list[0].MatchState != "refused" {
		t.Fatalf("a refused match waits for approval: %+v", list)
	}
	j = current()
	if len(j.Draft) != 0 || autoQueueStatus(t, s, j.ID).Status != "matched" {
		t.Fatalf("a refusal changed the fields: %v", j.Draft)
	}
	if err := s.RefuseMatch(j.ID, j.Revision, nil, mbRecording, false); err != nil {
		t.Fatal(err)
	}
	warned(1)
	j = current()
	if err := s.UseMatchSingers(j.ID, j.Revision, map[string]string{"ARTIST": "Alpha", "TITLE": "Edited"}, mbRecording); err != nil {
		t.Fatal(err)
	}
	j = current()
	if j.Draft["ARTIST"] != "Alpha\nBeta" || j.Draft["TITLE"] != "Edited" || j.State != "review" || j.Approved != nil {
		t.Fatalf("%+v", j.Draft)
	}
	warned(0)
	if err := s.UseMatchSingers(j.ID, j.Revision, nil, mbRecording); err == nil {
		t.Fatal("the singer was added again")
	}
	// A field that lost the singer of the file still differs from the match.
	if err := s.SaveDraft(j.ID, j.Revision, map[string]string{"ARTIST": "Beta"}); err != nil {
		t.Fatal(err)
	}
	warned(1)
	j = current()
	// A published track costs the list nothing, and its warning does not count.
	published := j
	published.State = "published"
	if err := s.save(&published); err != nil {
		t.Fatal(err)
	}
	if _, total, _, count, err := s.VisitReviewWarnings(0, false, func(ReviewListItem) {}); err != nil || total != 0 || count != 0 {
		t.Fatalf("a published track counts: %d %d %v", total, count, err)
	}
	published.State = "review"
	if err := s.save(&published); err != nil {
		t.Fatal(err)
	}
	j = current()
	// A page that was open before the content changed cannot add a singer.
	if err := s.setSavedMatch(j.ID, "$.Changed", true); err != nil {
		t.Fatal(err)
	}
	if err := s.UseMatchSingers(j.ID, j.Revision, map[string]string{"ARTIST": "Alpha"}, mbRecording); err == nil || !strings.Contains(err.Error(), "reload") {
		t.Fatalf("a singer came from a match of other content: %v", err)
	}
	// The refusal belongs to one content of the file.
	j.RefusedMatches = []RefusedMatch{{Recording: mbRecording, SourceHash: "other"}}
	if j.MatchRefused(next.Song) {
		t.Fatal("a refusal of other content counts")
	}
}

// A person can refuse one match after the other. Each refusal stays for this
// content, until the person takes that one back.
func TestReviewKeepsEachRefusal(t *testing.T) {
	s, j, next, _ := matchedQueue(t)
	first, second := *next, *next
	second.Song = &AutoMatchSong{ID: mbOther, Rules: songRules, Fields: next.Song.Fields}
	show := func(result AutoMatchResult) {
		t.Helper()
		body, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("UPDATE auto_match_results SET body=? WHERE job=?", body, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	decide := func(recording string, refuse bool) {
		t.Helper()
		if err := s.RefuseMatch(j.ID, j.Revision, nil, recording, refuse); err != nil {
			t.Fatal(err)
		}
		var err error
		if j, err = s.Get(j.ID); err != nil {
			t.Fatal(err)
		}
	}
	warned := func() string {
		t.Helper()
		_, _, _, count, err := s.VisitReviewWarnings(0, false, func(ReviewListItem) {})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(count)
	}
	stops := func() bool {
		t.Helper()
		return strings.Contains(s.exclusionsRule(t.Context(), j, nil, nil).Reason, "refusal of the match")
	}
	show(first)
	decide(mbRecording, true)
	show(second)
	if warned() != "1" {
		t.Fatal("the refusal of one match counts for another one")
	}
	decide(mbOther, true)
	show(first)
	if warned() != "0" || !j.MatchRefused(first.Song) || !j.MatchRefused(second.Song) {
		t.Fatalf("the second refusal removed the first one: %v", j.RefusedRecordings())
	}
	decide(mbOther, false)
	if !j.MatchRefused(first.Song) || j.MatchRefused(second.Song) || !stops() {
		t.Fatalf("automatic intake can approve a track with a refused match: %v", j.RefusedRecordings())
	}
	// The first version of the app reads only the field of the newest one.
	if j.RefusedMatch == nil || len(j.RefusedMatches) != 0 {
		t.Fatalf("%+v %+v", j.RefusedMatch, j.RefusedMatches)
	}
	show(second)
	decide(mbOther, true)
	if !j.MatchRefused(first.Song) || !j.MatchRefused(second.Song) || j.RefusedMatch.Recording != mbOther {
		t.Fatalf("a refusal of the earlier version is lost: %v", j.RefusedRecordings())
	}
	decide(mbRecording, false)
	decide(mbOther, false)
	if stops() || j.RefusedMatch != nil {
		t.Fatalf("a refusal stays: %+v", j.RefusedMatches)
	}
}

// Only the tags of the file give identifiers to a track. A match adds none, and
// an approval after a refusal publishes none without a verification.
func TestRefusedMatchGivesNoIdentifiers(t *testing.T) {
	for _, own := range []bool{false, true} {
		s, j, next, _ := matchedQueue(t)
		if own {
			for key, id := range map[string]string{"MUSICBRAINZ_TRACKID": mbRecording, "MUSICBRAINZ_ALBUMID": mbOther, "MUSICBRAINZ_RELEASETRACKID": mbOther} {
				j.Proposed.Tags[key] = []string{id}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			runQueue(t, s, 1)
		}
		if err := s.RefuseMatch(j.ID, j.Revision, nil, next.Song.ID, true); err != nil {
			t.Fatal(err)
		}
		j, err := s.Get(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		names, named := j.FileIdentifiers(next.Song.ID)
		if named != own || own != (len(names) == 3) || !own && len(names) != 0 {
			t.Fatalf("own %v: %v %v", own, names, named)
		}
		if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, 0); err != nil {
			t.Fatal(err)
		}
		if j, err = s.Get(j.ID); err != nil {
			t.Fatal(err)
		}
		for key := range j.Approved.Tags {
			if f, ok := identifierFamily(key); ok && !own {
				t.Fatalf("the refused match gave %s", f.name)
			}
		}
		for key := range j.Approved.Published() {
			if f, ok := identifierFamily(key); ok {
				t.Fatalf("%s goes into the listening copy without a verification", f.name)
			}
		}
	}
}

// Another process can hold the database. The page then compares the matches
// itself, with the same result.
func TestMatchWarningsWithoutTheirCache(t *testing.T) {
	s, j, _, _ := matchedQueue(t)
	visit := func() string {
		t.Helper()
		var row ReviewListItem
		_, total, _, warned, err := s.VisitReviewWarnings(0, true, func(item ReviewListItem) { row = item })
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(total, warned, row.ID, row.MatchDiffers)
	}
	want := fmt.Sprint(1, 1, j.ID, "title")
	if got := visit(); got != want {
		t.Fatal(got)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER keep_empty BEFORE UPDATE OF warning ON review_list WHEN NEW.warning IS NOT NULL BEGIN SELECT RAISE(IGNORE); END; UPDATE review_list SET warning=NULL,song=NULL`); err != nil {
		t.Fatal(err)
	}
	if got := visit(); got != want {
		t.Fatal(got)
	}
}

// The list that "Use this" opens has the order and the comparison of the first
// list, and it does not offer songs of other singers beside it.
func TestOpenListsAgreeWithTheFirstList(t *testing.T) {
	found := []Candidate{
		{Store: "HK", CollectionID: 1, TrackID: 1, Title: "測試樂章", Artist: "另一位歌手", Album: "丙", Millis: 200000},
		{Store: "HK", CollectionID: 2, TrackID: 2, Title: "测试乐章", Artist: "合成乐队", Album: "甲", Millis: 230000},
		{Store: "HK", CollectionID: 3, TrackID: 3, Title: "測試樂章", Artist: "合成樂隊", Album: "乙", Millis: 201000},
		{Store: "HK", CollectionID: 4, TrackID: 4, Title: "別的歌", Artist: "合成樂隊", Album: "丁", Millis: 200000},
	}
	s, j := choiceStore(t, map[string][]string{"TITLE": {"测试乐章"}, "ARTIST": {"合成乐队"}}, AutoMatchSearch{Provider: "iTunes", Store: "HK", ITunes: found})
	j.Duration = 200
	var first []string
	result := autoQueueStatus(t, s, j.ID)
	result.Candidates = []string{itunesCandidateKey("HK", found[1]), itunesCandidateKey("HK", found[2])}
	list, err := s.AutoMatchChoices(t.Context(), j, result)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		first = append(first, c.Album+c.TitleState+c.ArtistState)
	}
	j.openSavedITunes(AutoMatchSearch{Store: "HK", ITunes: slices.Clone(found)}, time.Now())
	names := func(list []OpenChoice) (out []string) {
		for _, c := range list {
			out = append(out, c.Album+c.TitleState+c.ArtistState)
		}
		return out
	}
	open := j.OpenITunes(t.Context())
	if want := []string{"乙samesame", "甲samesame"}; !slices.Equal(first, want) || !slices.Equal(names(open.Near), want) || open.Releases != 2 {
		t.Fatalf("first %q, open %q, %d releases", first, names(open.Near), open.Releases)
	}
	if got := names(open.Others); !slices.Equal(got, []string{"丙samediffers", "丁differssame"}) {
		t.Fatalf("others %q", got)
	}
	// A chosen song stays in sight.
	j.Selected = &Selection{SourceHash: j.SourceHash, At: time.Now(), UniqueTrack: true, Candidate: found[0]}
	if open = j.OpenITunes(t.Context()); len(open.Near) != 3 || len(open.Others) != 1 {
		t.Fatalf("near %q others %q", names(open.Near), names(open.Others))
	}
	// A search with other terms than the fields has nothing near: it shows all.
	j.Selected, j.Draft = nil, map[string]string{"TITLE": "Unrelated"}
	if open = j.OpenITunes(t.Context()); len(open.Near) != 4 || len(open.Others) != 0 {
		t.Fatalf("near %q others %q", names(open.Near), names(open.Others))
	}
}
