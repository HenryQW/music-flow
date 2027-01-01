package flow

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// saveMatch gives a track a saved search result, as the matcher does.
func saveMatch(t *testing.T, s *Store, j Job, status string, stopped bool, result AutoMatchResult) {
	t.Helper()
	witness, err := s.automationFileWitness(j.Source)
	if err != nil {
		t.Fatal(err)
	}
	result.Status = status
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("INSERT OR REPLACE INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness) VALUES(?,?,?,?,1,0,?,?)", j.ID, autoMatchToken(j), status, body, stopped, witness); err != nil {
		t.Fatal(err)
	}
}

// songLibrary has each state and each reason, with other numbers for each.
func songLibrary(t *testing.T, s *Store) {
	t.Helper()
	plain := &AutoMatchSong{ID: "plain", Rules: songRules, Fields: []AutoMatchField{{Name: "Title", File: "合成曲", Match: "合成曲", State: matchFieldSame}}}
	other := &AutoMatchSong{ID: "other", Rules: songRules, Fields: []AutoMatchField{{Name: "Title", File: "合成曲", Match: "別の曲", State: matchFieldDiffers}}}
	make := func(n int, name string, after func(*Job)) {
		for i := range n {
			j := autoQueueJob(t, s, fmt.Sprintf("%s-%d.flac", name, i))
			if after != nil {
				after(&j)
			}
		}
	}
	result := func(status string, stopped bool, r AutoMatchResult) func(*Job) {
		return func(j *Job) {
			if r.Song != nil {
				r.SourceHash = j.SourceHash
			}
			saveMatch(t, s, *j, status, stopped, r)
		}
	}
	change := func(edit func(*Job)) func(*Job) {
		return func(j *Job) {
			edit(j)
			if err := s.save(j); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, state := range []string{"held", "failed", "active", "queued", "published", "skipped", "replaced"} {
		make(i+1, state, change(func(j *Job) { j.State = state }))
	}
	make(2, "new", nil)
	make(1, "retry", result("retry", false, AutoMatchResult{Summary: "Again later."}))
	make(3, "ready", result("matched", false, AutoMatchResult{Song: plain}))
	blank := change(func(j *Job) { j.Proposed.Tags["DISCNUMBER"] = nil })
	make(2, "value", func(j *Job) { blank(j); result("matched", false, AutoMatchResult{Song: plain})(j) })
	make(1, "check", func(j *Job) {
		change(func(j *Job) { j.ReviewSteps.InspectRelease = true })(j)
		result("matched", false, AutoMatchResult{Song: plain})(j)
	})
	make(1, "several", result("matched", false, AutoMatchResult{Song: plain, Candidates: []string{"iTunes:US:7:1", "iTunes:US:7:2"}}))
	make(1, "kept", result("kept", false, AutoMatchResult{Song: plain, Kept: "a new search"}))
	make(2, "differs", result("matched", false, AutoMatchResult{Song: other}))
	make(4, "none", result("exhausted", false, AutoMatchResult{}))
	make(2, "stopped", result("retry", true, AutoMatchResult{Summary: "No answer."}))
	make(1, "failed-again", result("kept", false, AutoMatchResult{Song: plain, Failed: "No answer."}))
	make(1, "changed", result("kept", false, AutoMatchResult{Song: plain, Changed: true}))
	make(1, "refused", func(j *Job) {
		change(func(j *Job) { j.setRefusal("plain", true) })(j)
		result("matched", false, AutoMatchResult{Song: plain})(j)
	})
	batch := change(func(j *Job) {
		j.InitialReview = &InitialReview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, At: time.Now().UTC()}
	})
	make(1, "batch", batch)
	make(1, "batch-differs", func(j *Job) {
		batch(j)
		result("matched", false, AutoMatchResult{Song: other})(j)
	})
	make(1, "approved-before", change(func(j *Job) { m := metadata(); j.Approved = &m }))
	// The tags changed after this match. It stays readable while matching is off.
	make(1, "edited", func(j *Job) {
		result("matched", false, AutoMatchResult{Song: plain})(j)
		change(func(j *Job) { j.Proposed.Tags["TITLE"] = []string{"New title"} })(j)
	})
	make(1, "too-large", func(j *Job) {
		var body string
		if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, editionBodyDigest(body)); err != nil {
			t.Fatal(err)
		}
	})
	for i, body := range damagedRecords {
		damage(t, s, autoQueueJob(t, s, fmt.Sprintf("damaged-%d.flac", i)), body)
	}
}

var damagedRecords = []string{`{"ID":%d,"State":"review","Attempt":"invalid"}`, `{"ID":9%d,"State":"published"}`, `{`}

func damage(t *testing.T, s *Store, j Job, body string) {
	t.Helper()
	if strings.Contains(body, "%d") {
		body = fmt.Sprintf(body, j.ID)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", body, j.ID); err != nil {
		t.Fatal(err)
	}
}

// songList reads all pages of a list.
func songList(t *testing.T, s *Store, filter JobFilter) (ids []int64, matching int, counts SongCounts) {
	t.Helper()
	for at := int64(0); ; {
		next, n, c, err := s.VisitSongs(t.Context(), at, filter, func(j Job, _, _, state, reason string) {
			ids = append(ids, j.ID)
			if !filter.selects(songPlace{state: state, reason: reason}) {
				t.Errorf("%+v shows job %d in state %s, reason %s", filter, j.ID, state, reason)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if matching, counts = n, c; next == 0 {
			return ids, matching, counts
		}
		at = next
	}
}

func TestSongCountsAreTheListsBehindThem(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	songLibrary(t, s)
	want := map[bool]SongCounts{
		true: {Total: 58, States: map[string]int{"held": 5, "failed": 2, "active": 3, "queued": 4, "published": 5, "skipped": 6, "replaced": 7, StateSearching: 4, "review": 22},
			Reasons: map[string]int{ReasonReady: 4, ReasonValue: 2, ReasonDiffers: 3, ReasonManual: 8, ReasonStopped: 4, ReasonBatch: 1}},
		// Nothing searches now, and a search that did not finish has no result.
		false: {Total: 58, States: map[string]int{"held": 5, "failed": 2, "active": 3, "queued": 4, "published": 5, "skipped": 6, "replaced": 7, "review": 26},
			Reasons: map[string]int{ReasonReady: 5, ReasonValue: 2, ReasonDiffers: 3, ReasonManual: 14, ReasonStopped: 1, ReasonBatch: 1}},
	}
	check := func(enabled bool) {
		t.Helper()
		counts, err := s.SongCounts()
		if err != nil || counts.Total != want[enabled].Total || !maps.Equal(counts.States, want[enabled].States) || !maps.Equal(counts.Reasons, want[enabled].Reasons) {
			t.Fatalf("matching %t: %+v, %v", enabled, counts, err)
		}
		sum := 0
		for state, n := range counts.States {
			ids, matching, _ := songList(t, s, JobFilter{State: state})
			if len(ids) != n || matching != n {
				t.Errorf("matching %t, %s: number %d, list %d of %d", enabled, state, n, len(ids), matching)
			}
			sum += n
		}
		for _, reason := range ReviewReasons {
			ids, matching, _ := songList(t, s, JobFilter{State: "review", Reason: reason})
			if n := counts.Reasons[reason]; len(ids) != n || matching != n {
				t.Errorf("matching %t, %s: number %d, list %d of %d", enabled, reason, n, len(ids), matching)
			}
		}
		// A text that each song has does not change a list or a number.
		for _, state := range append(slices.Collect(maps.Keys(counts.States)), "", StateWork, StateSearching) {
			all, _, _ := songList(t, s, JobFilter{State: state})
			ids, matching, with := songList(t, s, JobFilter{State: state, Text: ".flac"})
			if !slices.Equal(ids, all) || matching != len(all) || !maps.Equal(with.States, counts.States) || !maps.Equal(with.Reasons, counts.Reasons) {
				t.Errorf("matching %t, %s with a text: %d songs of %d, counts %+v", enabled, state, len(ids), len(all), with)
			}
		}
		if ids, _, _ := songList(t, s, JobFilter{State: StateWork}); len(ids) != counts.States["active"]+counts.States["queued"] {
			t.Errorf("work: %d songs", len(ids))
		}
		if ids, _, _ := songList(t, s, JobFilter{}); len(ids) != counts.Total || sum != counts.Total {
			t.Errorf("%d songs, %d in all states, %d in the list", counts.Total, sum, len(ids))
		}
		// The Review page counts by its own rules.
		groups := map[string]int{}
		_, total, matching, warned, err := s.VisitReviewWarnings(0, false, func(item ReviewListItem) {
			if !item.Damaged {
				groups[item.Reason]++
			}
		})
		if err != nil || total != counts.Review || total != counts.States["review"] || warned != counts.Reasons[ReasonDiffers] || matching != counts.States[StateSearching] {
			t.Errorf("matching %t: Review shows %d, searches %d, warns %d, %v; the counts are %+v", enabled, total, matching, warned, err, counts)
		}
		if !maps.Equal(groups, counts.Reasons) {
			t.Errorf("matching %t: Review groups %v, reasons %v", enabled, groups, counts.Reasons)
		}
		if n, err := s.ReviewTotal(); err != nil || n != counts.Review {
			t.Errorf("matching %t: the navigation shows %d of %d, %v", enabled, n, counts.Review, err)
		}
		if next, err := s.NextReviewID(t.Context(), 0); err != nil || next != counts.NextReview {
			t.Errorf("next review %d, %d, %v", next, counts.NextReview, err)
		}
	}
	check(true)
	_, revision, err := s.AutoMatchPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetAutoMatchEnabled(false, revision); err != nil {
		t.Fatal(err)
	}
	check(false)
	// The same numbers come from the records themselves, without the cache.
	if _, err = s.db.Exec("UPDATE review_list SET waiting=NULL, item=NULL, warning=NULL, song=NULL, several=NULL, needs=NULL"); err != nil {
		t.Fatal(err)
	}
	if _, unread, err := s.cachedReviewTotal(); err != nil || !unread {
		t.Fatalf("an empty cache gives a number: %t, %v", unread, err)
	}
	s.mu.Lock()
	places, err := readSongPlaces(s.db)
	s.mu.Unlock()
	if got := countSongs(places); err != nil || !maps.Equal(got.Reasons, want[false].Reasons) || !maps.Equal(got.States, want[false].States) {
		t.Fatalf("without the cache: %+v, %v", got, err)
	}
	s.Close()
	s = reopen() // A start builds the cache again, and queues the interrupted work.
	want[false].States["queued"] += want[false].States["active"]
	delete(want[false].States, "active")
	check(false)
}

func TestDamagedRecordIsOnHoldForThePages(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	waiting := autoQueueJob(t, s, "waiting.flac")
	want := map[int64]string{}
	for i, body := range damagedRecords {
		j := autoQueueJob(t, s, fmt.Sprintf("damaged-%d.flac", i))
		damage(t, s, j, body)
		want[j.ID] = j.Source
	}
	if err := s.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"", "damaged"} {
		got := map[int64]string{}
		if _, _, _, err := s.VisitSongs(t.Context(), 0, JobFilter{State: "held", Text: text}, func(j Job, _, _, state, reason string) {
			got[j.ID] = j.Source
			if !j.Damaged || j.State != "held" || state != "held" || reason != "" || j.Message != DamagedMessage {
				t.Errorf("text %q: %+v in state %s, reason %s", text, j, state, reason)
			}
		}); err != nil || !maps.Equal(got, want) {
			t.Errorf("text %q: %v, %v", text, got, err)
		}
	}
	for at, damaged := range map[int64]map[int64]string{0: want, waiting.ID: {}} {
		got, listed := map[int64]string{}, []int64{}
		_, total, matching, warned, err := s.VisitReviewWarnings(at, false, func(item ReviewListItem) {
			if item.Damaged {
				got[item.ID] = item.Source
			} else {
				listed = append(listed, item.ID)
			}
		})
		if err != nil || !maps.Equal(got, damaged) || !slices.Equal(listed, []int64{waiting.ID}) || total != 1 || matching != 0 || warned != 0 {
			t.Errorf("Review from %d: damaged %v, songs %v, numbers %d, %d, %d, %v", at, got, listed, total, matching, warned, err)
		}
	}
	if id, err := s.NextReviewID(t.Context(), 0); err != nil || id != waiting.ID {
		t.Errorf("next review %d, %v", id, err)
	}
	if err := s.VisitJobs(func(Job, string) {}); err == nil {
		t.Error("VisitJobs hides a damaged record")
	}
	if _, err := s.VisitJobsPage(0, func(Job, string, string) {}); err == nil {
		t.Error("VisitJobsPage hides a damaged record")
	}
}

// A list and its number stay equal while other work changes the songs.
func TestSongCountsStayTheListDuringChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for i := range 60 {
		j := Job{Source: fmt.Sprintf("%d.flac", i), SourceHash: "h", State: "queued", Proposed: metadata()}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		states := []string{"queued", "published", "failed", "review", "skipped"}
		for i := 0; ; i++ {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.State',?) WHERE id=?", states[i%len(states)], i%60+1); err != nil {
				done <- err
				return
			}
		}
	}()
	seen := map[int]bool{}
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		for _, state := range []string{"queued", "published", "failed", "review"} {
			ids, matching, counts := songList(t, s, JobFilter{State: state})
			sum := 0
			for _, n := range counts.States {
				sum += n
			}
			if len(ids) != matching || matching != counts.States[state] || sum != 60 || counts.Total != 60 {
				t.Fatalf("%s: %d songs, number %d, counts %+v", state, len(ids), matching, counts)
			}
			seen[matching] = true
		}
	}
	close(stop)
	if err := <-done; err != nil || len(seen) < 2 {
		t.Fatalf("no change during the reads: %v, %v", seen, err)
	}
}

// TestLargeLibraryReads measures the reads of the Overview and of the Songs list.
// It runs only on request: MUSIC_FLOW_LARGE_LIBRARY=20000.
func TestLargeLibraryReads(t *testing.T) {
	var size int
	if fmt.Sscan(os.Getenv("MUSIC_FLOW_LARGE_LIBRARY"), &size); size == 0 {
		t.Skip("set MUSIC_FLOW_LARGE_LIBRARY to the number of songs")
	}
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	fillLargeLibrary(t, s, size)
	measure := func(name string, read func() error) {
		t.Helper()
		var took []time.Duration
		for range 15 {
			start := time.Now()
			if err := read(); err != nil {
				t.Fatal(err)
			}
			took = append(took, time.Since(start))
		}
		slices.Sort(took)
		t.Logf("%-28s middle %6.1f ms, slowest %6.1f ms", name, took[7].Seconds()*1000, took[14].Seconds()*1000)
	}
	reads := func() {
		t.Helper()
		start := time.Now()
		counts, err := s.SongCounts()
		if err != nil || counts.Total != size {
			t.Fatal(counts, err)
		}
		t.Logf("first counts after a start: %.0f ms, %+v", time.Since(start).Seconds()*1000, counts)
		measure("counts", func() error { _, err := s.SongCounts(); return err })
		measure("navigation", func() error { _, err := s.ReviewTotal(); return err })
		for _, filter := range []JobFilter{{}, {State: "review"}, {State: "review", Reason: ReasonDiffers}, {State: "published"}, {State: "held"}, {Text: "Song 77"},
			{State: "failed", Text: "Song 77"}, {State: "review", Text: "Song 77"}, {State: StateSearching, Text: "Song 77"}, {State: "published", Text: "Song 77"}, {State: StateWork, Text: "Song 77"}, {State: "held", Text: "Song 77"}, {Lyrics: true}} {
			measure(fmt.Sprintf("list %s %s %s", filter.State, filter.Reason, filter.Text), func() error {
				_, _, _, err := s.VisitSongs(t.Context(), 0, filter, func(Job, string, string, string, string) {})
				return err
			})
		}
		measure("publication block", func() error { _, err := s.PublicationBlock(); return err })
		measure("Review page", func() error { _, _, _, _, err := s.VisitReviewWarnings(0, false, func(ReviewListItem) {}); return err })
	}
	s.Close()
	s = reopen()
	reads()
	saves := func(name string, page func() error) {
		t.Helper()
		stop, done := make(chan bool), make(chan bool)
		go func() {
			defer close(done)
			// An open page reads the numbers again at most every two seconds.
			for tick := time.NewTicker(2 * time.Second); page != nil; {
				if err := page(); err != nil {
					t.Error(err)
				}
				select {
				case <-tick.C:
				case <-stop:
					return
				}
			}
		}()
		j, err := s.Get(1)
		if err != nil {
			t.Fatal(err)
		}
		n, slowest, start := 0, time.Duration(0), time.Now()
		for ; time.Since(start) < 8*time.Second; n++ {
			one := time.Now()
			s.mu.Lock()
			err := s.save(&j)
			s.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			slowest = max(slowest, time.Since(one))
		}
		close(stop)
		<-done
		t.Logf("%-28s %6.0f saves in a second, slowest %5.1f ms", name, float64(n)/8, slowest.Seconds()*1000)
	}
	saves("no page", nil)
	saves("Overview open", func() error { _, err := s.SongCounts(); return err })
	saves("Songs open", func() error {
		_, _, _, err := s.VisitSongs(t.Context(), 0, JobFilter{}, func(Job, string, string, string, string) {})
		return err
	})
}

// fillLargeLibrary saves invented songs. Half of them wait in Review, each with a
// saved search result of the usual size.
func fillLargeLibrary(t *testing.T, s *Store, size int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.InputPath, "one.flac"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	witness, err := s.automationFileWitness("one.flac")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	states := []string{"review", "published", "review", "published", "review", "queued", "review", "skipped", "review", "failed"}
	for i := 1; i <= size; i++ {
		m := metadata()
		m.Tags["TITLE"] = []string{fmt.Sprintf("Song %d", i)}
		j := Job{ID: int64(i), Revision: 1, Source: fmt.Sprintf("Artist %d/Album %d/%d.flac", i%400, i%1500, i), SourceHash: fmt.Sprintf("%064d", i), Duration: 200, State: states[i%len(states)], Proposed: m}
		if j.State == "published" {
			j.Approved, j.ApprovedSourceHash = &m, j.SourceHash
		}
		body, err := json.Marshal(j)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, string(body)); err != nil {
			t.Fatal(err)
		}
		if j.State != "review" {
			continue
		}
		r := AutoMatchResult{Status: "matched", SourceHash: j.SourceHash, Song: &AutoMatchSong{ID: fmt.Sprint(i), Rules: songRules, Fields: []AutoMatchField{{Name: "Title", File: "a", Match: "a", State: matchFieldSame}}}}
		switch i % 8 {
		case 0:
			r.Song.Fields[0].State, r.Song.Fields[0].Match = matchFieldDiffers, "b"
		case 2:
			r = AutoMatchResult{Status: "exhausted"}
		case 4:
			r.Status, r.Failed = "kept", "No answer."
		case 6:
			r.Status, r.Kept = "kept", "a new search"
		}
		for k := range 12 {
			r.Attempts = append(r.Attempts, fmt.Sprintf("Invented search %d for a title and an artist name, without an answer that fits this song.", k))
		}
		if body, err = json.Marshal(r); err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("INSERT INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness) VALUES(?,?,?,?,1,0,0,?)", j.ID, autoMatchToken(j), r.Status, body, witness); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
