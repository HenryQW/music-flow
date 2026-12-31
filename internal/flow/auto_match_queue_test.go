package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func autoQueueJob(t *testing.T, s *Store, name string) Job {
	t.Helper()
	path := filepath.Join(s.InputPath, name)
	if err := os.WriteFile(path, []byte("synthetic "+name), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Source: name, SourceHash: hash, Proposed: metadata(), State: "review"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}
func autoQueueStatus(t *testing.T, s *Store, id int64) AutoMatchResult {
	t.Helper()
	result, err := s.AutoMatchStatus(id)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func autoQueueVisible(t *testing.T, s *Store) []int64 {
	t.Helper()
	var ids []int64
	_, _, err := s.VisitReviewPage(0, func(j ReviewListItem) { ids = append(ids, j.ID) })
	if err != nil {
		t.Fatal(err)
	}
	return ids
}
func TestAutoMatchPolicyDefaultMigration(t *testing.T) {
	for _, tc := range []struct {
		name         string
		enabled      bool
		revision     int64
		wantEnabled  bool
		wantRevision int64
	}{
		{"original default", false, 0, true, 1},
		{"explicit stop", false, 1, false, 1},
		{"later stop", false, 3, false, 3},
		{"explicit start", true, 2, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			if _, err := s.db.Exec("UPDATE auto_match_policy SET enabled=?,revision=? WHERE id=1", tc.enabled, tc.revision); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			defer func() { s.Close() }()
			for i := 0; i < 2; i++ {
				if enabled, revision, err := s.AutoMatchPolicy(); err != nil || enabled != tc.wantEnabled || revision != tc.wantRevision {
					t.Fatalf("enabled=%v revision=%d error=%v", enabled, revision, err)
				}
				if i == 0 && tc.name == "original default" {
					if err := s.SetAutoMatchEnabled(false, 0); !errors.Is(err, ErrAutoMatchPolicyChanged) {
						t.Fatalf("stale form changed migrated policy: %v", err)
					}
				}
				s.Close()
				s = reopen()
			}
		})
	}
}

func TestAutoQueueDurableRouting(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	first := autoQueueJob(t, s, "first.flac")
	second := autoQueueJob(t, s, "second.flac")
	approved := autoQueueJob(t, s, "approved.flac")
	approved.Approved = &Metadata{Tags: map[string][]string{}}
	if err := s.save(&approved); err != nil {
		t.Fatal(err)
	}
	if enabled, revision, err := s.AutoMatchPolicy(); err != nil || !enabled || revision != 0 {
		t.Fatalf("default enabled %v revision %d: %v", enabled, revision, err)
	}
	if got := autoQueueStatus(t, s, first.ID); got.Status != "pending" {
		t.Fatal(got)
	}
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, first.ID); got.Status != "pending" {
		t.Fatal(got)
	}
	if got := autoQueueVisible(t, s); len(got) != 1 || got[0] != approved.ID {
		t.Fatalf("pending visible: %v", got)
	}
	unfinished := func(want int) {
		t.Helper()
		if _, _, n, err := s.VisitReviewList(0, func(ReviewListItem) {}); err != nil || n != want {
			t.Fatalf("tracks still in matching: %d, want %d, %v", n, want, err)
		}
	}
	unfinished(2)
	if id, err := s.NextReviewID(context.Background(), 0); err != nil || id != approved.ID {
		t.Fatalf("next %d %v", id, err)
	}
	s.autoMatchSearch = func(_ context.Context, j Job) (AutoMatchResult, error) {
		if j.ID == first.ID {
			return AutoMatchResult{Status: "matched", Summary: "candidate", Song: &AutoMatchSong{ID: mbRecording, Rules: songRules}}, nil
		}
		return AutoMatchResult{Status: "exhausted"}, nil
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	unfinished(1)
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	unfinished(0)
	if got := autoQueueStatus(t, s, first.ID); got.Status != "matched" {
		t.Fatal(got)
	}
	if got := autoQueueStatus(t, s, second.ID); got.Status != "exhausted" {
		t.Fatal(got)
	}
	if got := autoQueueVisible(t, s); len(got) != 3 {
		t.Fatalf("completed hidden: %v", got)
	}
	saved, err := s.get(first.ID)
	if err != nil || saved.Approved != nil || saved.State != "review" {
		t.Fatalf("search changed approval: %+v %v", saved, err)
	}
	s.Close()
	s = reopen()
	if enabled, _, err := s.AutoMatchPolicy(); err != nil || !enabled {
		t.Fatalf("restart enabled %v %v", enabled, err)
	}
	if got := autoQueueStatus(t, s, first.ID); got.Status != "matched" {
		t.Fatal(got)
	}
	if got := autoQueueVisible(t, s); len(got) != 3 {
		t.Fatal(got)
	}
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	// The finished result stays readable while matching is off.
	if got := autoQueueStatus(t, s, first.ID); got.Status != "matched" {
		t.Fatal(got)
	}
	s.Close()
	s = reopen()
	if enabled, revision, err := s.AutoMatchPolicy(); err != nil || enabled || revision != 2 {
		t.Fatalf("restart after stop: enabled=%v revision=%d error=%v", enabled, revision, err)
	}
	if got := autoQueueVisible(t, s); len(got) != 3 {
		t.Fatalf("stopped review list: %v", got)
	}
	called := false
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		called = true
		return AutoMatchResult{}, nil
	}
	if err := s.autoMatchOne(t.Context()); err != nil || called {
		t.Fatalf("stopped matcher dispatched: called=%v error=%v", called, err)
	}
}

func TestAutoQueueRetriesAndFairness(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	first := autoQueueJob(t, s, "first.flac")
	second := autoQueueJob(t, s, "second.flac")
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	var calls []int64
	s.autoMatchSearch = func(_ context.Context, j Job) (AutoMatchResult, error) {
		calls = append(calls, j.ID)
		if j.ID == first.ID {
			return AutoMatchResult{}, errors.New("provider unavailable")
		}
		return AutoMatchResult{Status: "exhausted"}, nil
	}
	for i := 0; i < 2; i++ {
		if err := s.autoMatchOne(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || calls[0] != first.ID || calls[1] != second.ID {
		t.Fatalf("starvation: %v", calls)
	}
	if got := autoQueueStatus(t, s, first.ID); got.Status != "retry" || !strings.Contains(got.Summary, "provider unavailable") {
		t.Fatal(got)
	}
	if _, history, _, err := s.AutoMatchHistory(first.ID, 0); err != nil || len(history) != 0 {
		t.Fatalf("retry saved completed history: %+v %v", history, err)
	}
	if got := autoQueueVisible(t, s); len(got) != 1 || got[0] != second.ID {
		t.Fatalf("retry visible: %v", got)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.db.Exec("UPDATE auto_match_results SET due=0 WHERE job=?", first.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.autoMatchOne(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := autoQueueStatus(t, s, first.ID); got.Status != "retry" || !strings.Contains(got.Summary, "three attempts") {
		t.Fatal(got)
	}
	if got := autoQueueVisible(t, s); len(got) != 2 {
		t.Fatalf("failed search hidden: %v", got)
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 4 {
		t.Fatalf("unbounded retries: %v", calls)
	}
	if err := s.SetAutoMatchEnabled(false, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoMatchEnabled(true, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.autoMatchOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 5 || calls[4] != first.ID {
		t.Fatal("restart did not retry just the interrupted search", calls)
	}
}

func TestAutoQueueStaleAndCancellation(t *testing.T) {
	for _, scenario := range []string{"disable", "exclude", "revision", "source", "source column", "capacity hold"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := autoQueueJob(t, s, "sample.flac")
			if err := s.SetAutoMatchEnabled(true, 0); err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			release := make(chan struct{})
			finished := make(chan error, 1)
			s.autoMatchSearch = func(ctx context.Context, _ Job) (AutoMatchResult, error) {
				close(started)
				select {
				case <-ctx.Done():
					return AutoMatchResult{}, ctx.Err()
				case <-release:
					return AutoMatchResult{Status: "matched"}, nil
				}
			}
			go func() { finished <- s.autoMatchOne(context.Background()) }()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("search did not start")
			}
			// Store operations remain usable while the provider is blocked.
			switch scenario {
			case "disable":
				if err := s.SetAutoMatchEnabled(false, 1); err != nil {
					t.Fatal(err)
				}
			case "exclude":
				if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"TITLE": {ExcludeMatch: true}}, nil); err != nil {
					t.Fatal(err)
				}
			case "revision":
				j.Message = "human correction"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			case "source column":
				if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", "renamed.flac", j.ID); err != nil {
					t.Fatal(err)
				}
			case "capacity hold":
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, "test"); err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario != "exclude" {
				close(release)
			} else {
				defer close(release)
			}
			select {
			case err := <-finished:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("search did not finish")
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM auto_match_results WHERE job=?", j.ID).Scan(&count); err != nil || count != 0 {
				t.Fatal(fmt.Sprint("stale result saved ", count, " ", err))
			}
			if err := s.db.QueryRow("SELECT count(*) FROM auto_match_history WHERE lifetime=(SELECT id FROM job_lifetimes WHERE job=?)", j.ID).Scan(&count); err != nil || count != 0 {
				t.Fatal(fmt.Sprint("stale history saved ", count, " ", err))
			}
			if scenario == "disable" {
				if err := s.SetAutoMatchEnabled(true, 2); err != nil {
					t.Fatal(err)
				}
			}
			want := "pending"
			if scenario == "source column" {
				want = ""
			}
			if got := autoQueueStatus(t, s, j.ID); got.Status != want {
				t.Fatal(got)
			}
		})
	}
}

func TestAutoQueueMissingSourceStopsAsRetry(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "missing.flac")
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.InputPath, j.Source)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := s.db.Exec("UPDATE auto_match_results SET due=0 WHERE job=?", j.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.autoMatchOne(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "retry" || !strings.Contains(got.Summary, "three attempts") {
		t.Fatal(got)
	}
	if got := autoQueueVisible(t, s); len(got) != 1 {
		t.Fatal(got)
	}
}

func TestAutoQueueSkipsCorruptProjection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "older.flac")
	if _, err := s.db.Exec("INSERT INTO jobs(source,body) VALUES(?,?)", "corrupt.flac", "{"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) { return AutoMatchResult{Status: "exhausted"}, nil }
	for i := 0; i < 3; i++ {
		if err := s.autoMatchOne(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "exhausted" {
		t.Fatal(got)
	}
}

func TestAutoQueueInvalidatesChangedCompletedSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "sample.flac")
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) { return AutoMatchResult{Status: "matched"}, nil }
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("replaced source"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" {
		t.Fatal(got)
	}
	if err := s.autoMatchOne(context.Background()); err != nil { // It reads the content.
		t.Fatal(err)
	}
	if got := autoQueueVisible(t, s); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestAutoQueueTokenTracksOnlyMatchingInputs(t *testing.T) {
	j := Job{Source: "source.flac", SourceHash: "hash", Duration: 123, Proposed: metadata()}
	j.Proposed.Tags["TITLE"] = []string{"title"}
	j.Proposed.Tags["ARTIST"] = []string{"artist"}
	j.MusicBrainz = &Evidence{SourceHash: "hash", At: time.Now(), ReleaseID: "release"}
	j.AcoustID = &Fingerprint{SourceHash: "hash", At: time.Now(), Results: []Match{{Score: .9, Recordings: []string{"recording"}}}}
	j.SearchVariantPreview = &SearchVariantPreview{Source: j.Source, SourceHash: j.SourceHash, Fields: map[string]ChineseTitlePreview{"TITLE": {Original: "title", LanguageEvidence: "Chinese"}}}
	original := autoMatchToken(j)
	j.DraftNote = "unrelated draft"
	j.Message = "note"
	j.Revision++
	j.MusicBrainz.Accepted = true
	j.AcoustID.Accepted = true
	j.Proposed.Verified = map[string]Verification{"anything": {}}
	if got := autoMatchToken(j); got != original {
		t.Fatal("unrelated notes or confirmations changed the token")
	}
	for name, change := range map[string]func(*Job){
		"source":     func(j *Job) { j.SourceHash = "new" },
		"duration":   func(j *Job) { j.Duration++ },
		"tag":        func(j *Job) { j.Proposed.Tags["TITLE"] = []string{"new"} },
		"identifier": func(j *Job) { j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{"new"} },
		"language":   func(j *Job) { j.Proposed.Tags["LANGUAGE"] = []string{"zh"} },
		"hint": func(j *Job) {
			j.SearchVariantPreview.Fields["TITLE"] = ChineseTitlePreview{Original: "title", LanguageEvidence: ""}
		},
		"audio":     func(j *Job) { j.AcoustID.Results[0].Score = .2 },
		"catalogue": func(j *Job) { j.MusicBrainz.ReleaseID = "new" },
	} {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			var changed Job
			if err := json.Unmarshal(b, &changed); err != nil {
				t.Fatal(err)
			}
			change(&changed)
			if autoMatchToken(changed) == original {
				t.Fatal("matching input did not change token")
			}
		})
	}
}

func TestAutoQueueInconsistentProjectionDoesNotStarve(t *testing.T) {
	for _, mismatch := range []string{"id", "source"} {
		t.Run(mismatch, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			bad := autoQueueJob(t, s, "bad.flac")
			good := autoQueueJob(t, s, "good.flac")
			if mismatch == "id" {
				bad.ID += 1000
			} else {
				bad.Source = "wrong.flac"
			}
			body, err := json.Marshal(bad)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE source=?", body, "bad.flac"); err != nil {
				t.Fatal(err)
			}
			if err := s.SetAutoMatchEnabled(true, 0); err != nil {
				t.Fatal(err)
			}
			var calls []int64
			s.autoMatchSearch = func(_ context.Context, j Job) (AutoMatchResult, error) {
				calls = append(calls, j.ID)
				return AutoMatchResult{Status: "exhausted"}, nil
			}
			for i := 0; i < 3; i++ {
				if err := s.autoMatchOne(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if len(calls) != 1 || calls[0] != good.ID {
				t.Fatalf("calls: %v", calls)
			}
		})
	}
}

func TestAutoQueueTimeoutRetainsReturnedEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "sample.flac")
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		return AutoMatchResult{Attempts: []string{"completed attempt"}, Candidates: []string{"MusicBrainz:recording"}}, context.DeadlineExceeded
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	result := autoQueueStatus(t, s, j.ID)
	if result.Status != "retry" || len(result.Attempts) != 1 || len(result.Candidates) != 1 {
		t.Fatalf("lost partial evidence: %+v", result)
	}
}

func TestAutoQueueChangedSourceHasNoReadyLabel(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "sample.flac")
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) { return AutoMatchResult{Status: "matched"}, nil }
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("different content"), 0600); err != nil {
		t.Fatal(err)
	}
	var state string
	_, _, err := s.VisitReviewPage(0, func(item ReviewListItem) {
		if item.ID == j.ID {
			state = item.MatchState
		}
	})
	if err != nil || state == "matched" || state == "exhausted" {
		t.Fatalf("review state %q: %v", state, err)
	}
	_, err = s.VisitJobsPage(0, func(job Job, stage, match string) {
		if job.ID == j.ID {
			state = match
		}
	})
	if err != nil || state == "matched" || state == "exhausted" {
		t.Fatalf("jobs state %q: %v", state, err)
	}
	id, err := s.NextReviewID(context.Background(), 0)
	if err != nil || id != j.ID {
		t.Fatalf("ordinary review navigation %d: %v", id, err)
	}
	if result := autoQueueStatus(t, s, j.ID); result.Status != "pending" {
		t.Fatalf("stale result: %+v", result)
	}
}

func TestAutoQueueDoesNotBlockPublishingLane(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	autoQueueJob(t, s, "search.flac")
	queued := Job{Source: "queued.flac", State: "queued"}
	if err := s.save(&queued); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	s.autoMatchSearch = func(ctx context.Context, _ Job) (AutoMatchResult, error) {
		close(started)
		<-ctx.Done()
		return AutoMatchResult{}, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("automatic match did not start")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		got, err := s.get(queued.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State == "review" && strings.Contains(got.Message, "no saved approval") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("publication worker did not process its queued job while the provider was blocked")
}

func TestAutoQueueKeepsResultAcrossUnrelatedEdits(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := autoQueueJob(t, s, "sample.flac")
	if err := s.SetAutoMatchEnabled(true, 0); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.autoMatchSearch = func(context.Context, Job) (AutoMatchResult, error) {
		calls++
		return AutoMatchResult{Status: "matched"}, nil
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	j.DraftNote = "another note"
	j.Proposed.Verified = map[string]Verification{"anything": {}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "matched" {
		t.Fatalf("result lost: %+v", got)
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("unrelated edit reran matching: %d", calls)
	}
	j.Proposed.Tags["TITLE"] = []string{"changed title"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if got := autoQueueStatus(t, s, j.ID); got.Status != "pending" {
		t.Fatalf("stale result: %+v", got)
	}
	if err := s.autoMatchOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("matching input did not rerun: %d", calls)
	}
}
