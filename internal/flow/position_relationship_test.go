package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func positionReview(t *testing.T, s *Store) (Job, Job, *fakeMusicBrainz, ReleaseLayoutPage) {
	t.Helper()
	j, other, f := layoutReview(t, s)
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	return j, other, f, layoutPage(t, s, j)
}
func observePosition(s *Store, p ReleaseLayoutPage, index int) error {
	return s.ObservePositionRelationships(context.Background(), p.Release, p.Anchor, index, p.Positions[index].Token, true)
}
func waitPositionAttempt(t *testing.T, s *Store, p ReleaseLayoutPage, index, number int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		r, err := s.layoutRecord(p.Release)
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if r.Positions[index].Number == number {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("position attempt did not start")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPositionRelationshipsAbsentRepeatedAndIsolation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _, f := layoutReview(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	p := layoutPage(t, s, j)
	before, _ := s.List()
	output := filepath.Join(s.OutputPath, "external.txt")
	if err := os.WriteFile(output, []byte("unrelated output"), 0600); err != nil {
		t.Fatal(err)
	}
	var cache string
	if err := s.db.QueryRow("SELECT body FROM musicbrainz_cache LIMIT 1").Scan(&cache); err != nil {
		t.Fatal(err)
	}
	r := syntheticRelationships(t)
	r.Relations[0].Attributes = []string{"partial"}
	r.Relations[1].AttributeCredits = map[string]string{"assistant": "Exact <credit>"}
	offerRelationships(t, f, r, nil)
	calls := f.count()
	if p.Positions[1].Position.Local != 0 {
		t.Fatal("fixture has local member for absent position")
	}
	if err := s.ObservePositionRelationships(t.Context(), p.Release, p.Anchor, 1, p.Positions[1].Token, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err := s.ObservePositionRelationships(t.Context(), p.Release, p.Anchor, 1, p.Positions[0].Token, true); err == nil {
		t.Fatal("another position token accepted")
	}
	if f.count() != calls {
		t.Fatal("invalid request reached provider")
	}
	if err := observePosition(s, p, 1); err != nil {
		t.Fatal(err)
	}
	if err := observePosition(s, p, 1); err == nil {
		t.Fatal("repeated attempt accepted")
	}
	// A sibling form remains current, even though the same recording was observed.
	if err := observePosition(s, p, 0); err != nil {
		t.Fatal(err)
	}
	p = layoutPage(t, s, j)
	e := p.Record.Positions[1].Observation.Evidence
	if f.count() != calls+2 || e.Identity != (Evidence{}) || e.Work.Status != "unsupported" || e.Roles[0].Status != "unsupported" || e.Roles[1].Status != "unsupported" || e.Roles[1].Relations[0].AttributeCredits["assistant"] != "Exact <credit>" || p.Record.Positions[2].Observation != nil {
		t.Fatal("position inherited evidence, lost qualifiers or acquired identity", p.Record.Positions)
	}
	if !p.Record.Positions[1].Observation.At.After(p.Record.Preview.At) {
		t.Fatal("observation has no separate time")
	}
	after, _ := s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("position observation changed jobs or initial review")
	}
	var cacheAfter string
	if err := s.db.QueryRow("SELECT body FROM musicbrainz_cache LIMIT 1").Scan(&cacheAfter); err != nil || cacheAfter != cache {
		t.Fatal("position request changed title cache", err)
	}
	for _, m := range p.Binding.Members {
		h, err := fileHash(filepath.Join(s.InputPath, m.Source))
		if err != nil || h != m.SourceHash {
			t.Fatal("source changed", err)
		}
	}
	if raw, err := os.ReadFile(output); err != nil || string(raw) != "unrelated output" {
		t.Fatal("output changed", err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("position observation queued work", err)
	}
	s.Close()
	s = reopen()
	if kept := layoutPage(t, s, j); !reflect.DeepEqual(kept.Record, p.Record) {
		t.Fatal("restart lost observations")
	}
}

func TestPositionRelationshipsFailuresKeepEarlierObservation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _, f, p := positionReview(t, s)
	offerRelationships(t, f, syntheticRelationships(t), nil)
	if err := observePosition(s, p, 1); err != nil {
		t.Fatal(err)
	}
	original := layoutPage(t, s, j).Record.Positions[1].Observation
	for _, failure := range []string{"wrong target", "provider", "overflow", "history rollback", "record rollback", "cancelled"} {
		t.Run(failure, func(t *testing.T) {
			p = layoutPage(t, s, j)
			r := syntheticRelationships(t)
			if failure == "wrong target" {
				r.ID = mbOther
			}
			if failure == "overflow" {
				// Valid bounded strings, but too many encoded bytes to retain.
				r.Relations[1].AttributeValues = map[string]string{}
				for i := 0; i < 1500; i++ {
					r.Relations[1].AttributeValues[fmt.Sprint(i)] = strings.Repeat("x", 900)
				}
			}
			f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
				if failure == "provider" {
					w.WriteHeader(403)
				} else {
					json.NewEncoder(w).Encode(r)
				}
				return true
			})
			if failure == "history rollback" || failure == "record rollback" {
				trigger := `CREATE TRIGGER position_fail BEFORE INSERT ON history WHEN NEW.message LIKE '%saved UNAPPROVED relationships%' BEGIN SELECT RAISE(FAIL,'position history failure'); END`
				if failure == "record rollback" {
					trigger = `CREATE TRIGGER position_fail BEFORE UPDATE ON release_layouts WHEN json_extract(NEW.body,'$.Positions."1".Failure')='' BEGIN SELECT RAISE(FAIL,'position record failure'); END`
				}
				if _, err := s.db.Exec(trigger); err != nil {
					t.Fatal(err)
				}
				defer s.db.Exec("DROP TRIGGER position_fail")
			}
			ctx := t.Context()
			if failure == "cancelled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := s.ObservePositionRelationships(ctx, p.Release, p.Anchor, 1, p.Positions[1].Token, true)
			if err == nil || (failure == "overflow" && !strings.Contains(err.Error(), "1048576")) {
				t.Fatal("failed observation accepted or wrong overflow refusal", err)
			}
			kept := layoutPage(t, s, j).Record.Positions[1]
			if kept.Failure == "" || !reflect.DeepEqual(kept.Observation, original) {
				t.Fatal("failure erased earlier observation", kept)
			}
			events, err := s.History(j.ID)
			if err != nil || strings.Contains(events[len(events)-1].Message, "saved UNAPPROVED relationships") {
				t.Fatal("failed transaction committed success History", err)
			}
		})
	}
	// An interrupted layout keeps observations, but makes every position read-only.
	p = layoutPage(t, s, j)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.CaptureReleaseLayout(ctx, p.Release, p.Anchor, p.Record.Number, p.Token, true); err == nil {
		t.Fatal("cancelled layout succeeded")
	}
	s.Close()
	s = reopen()
	p = layoutPage(t, s, j)
	if p.Stale == "" || p.Positions[1].Token != "" || !reflect.DeepEqual(p.Record.Positions[1].Observation, original) {
		t.Fatal("failed layout did not retain read-only observations")
	}
	calls := f.count()
	if err := observePosition(s, p, 1); err == nil || f.count() != calls {
		t.Fatal("failed layout authorized position lookup")
	}
	s.MusicBrainz.Base, s.MusicBrainz.interval = f.URL, 0
	f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		encodeLayoutRelease(t, w, layoutRelease(t))
		return true
	})
	if err := captureLayout(s, p); err != nil {
		t.Fatal(err)
	}
	if len(layoutPage(t, s, j).Record.Positions) != 0 {
		t.Fatal("successful recapture retained earlier observations")
	}
}

func TestPositionRelationshipsSourceAndMembershipRaces(t *testing.T) {
	for _, change := range []string{"source", "membership", "identity"} {
		for _, when := range []string{"before", "slot", "paced", "retry", "response"} {
			t.Run(change+"/"+when, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, other, f, p := positionReview(t, s)
				mutate := func() {
					switch change {
					case "source":
						if err := os.WriteFile(filepath.Join(s.InputPath, other.Source), []byte("changed synthetic source"), 0600); err != nil {
							t.Error(err)
						}
					case "membership":
						if err := s.Leave(other.ID, other.Revision); err != nil {
							t.Error(err)
						}
					case "identity":
						if err := s.ReviewTitle(j.ID, j.Revision, form(j), "New separate identity", true); err != nil {
							t.Error(err)
						}
					}
				}
				calls := f.count()
				f.respond(func(w http.ResponseWriter, _ *http.Request) bool {
					mutate()
					if when == "retry" {
						w.WriteHeader(500)
					} else {
						json.NewEncoder(w).Encode(syntheticRelationships(t))
					}
					return true
				})
				var err error
				switch when {
				case "before":
					mutate()
					err = observePosition(s, p, 1)
				case "slot", "paced":
					if when == "slot" {
						s.slots <- struct{}{}
						s.slots <- struct{}{}
					} else {
						s.MusicBrainz.mu.Lock()
						s.MusicBrainz.next = time.Now().Add(250 * time.Millisecond)
						s.MusicBrainz.mu.Unlock()
					}
					done := make(chan error, 1)
					go func() { done <- observePosition(s, p, 1) }()
					waitPositionAttempt(t, s, p, 1, 1)
					mutate()
					if when == "slot" {
						<-s.slots
						<-s.slots
					}
					err = <-done
				default:
					err = observePosition(s, p, 1)
				}
				if err == nil {
					t.Fatal("stale request accepted")
				}
				want := calls
				if when == "retry" || when == "response" {
					want++
				}
				if f.count() != want {
					t.Fatal("stale request sent after wait/retry", f.count(), want)
				}
				after, err := s.ReleaseLayoutPreview(p.Release, p.Anchor)
				if err != nil || after.Record.Positions[1].Observation != nil {
					t.Fatal("stale result committed", err)
				}
			})
		}
	}
}

func TestPositionRelationshipsConcurrentAttemptsAndSiblings(t *testing.T) {
	for _, kind := range []string{"sibling", "newer", "layout"} {
		for _, fail := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fail-%t", kind, fail), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, _, f, p := positionReview(t, s)
				entered, release := make(chan struct{}), make(chan struct{})
				var calls atomic.Int32
				f.respond(func(w http.ResponseWriter, req *http.Request) bool {
					if calls.Add(1) == 1 {
						close(entered)
						<-release
						if fail {
							w.WriteHeader(403)
							return true
						}
					}
					if strings.Contains(req.URL.Path, "/release/") {
						encodeLayoutRelease(t, w, layoutRelease(t))
					} else {
						json.NewEncoder(w).Encode(syntheticRelationships(t))
					}
					return true
				})
				first, second := make(chan error, 1), make(chan error, 1)
				go func() { first <- observePosition(s, p, 1) }()
				<-entered
				newPage := layoutPage(t, s, j)
				index := 1
				if kind == "layout" {
					go func() { second <- captureLayout(s, newPage) }()
					deadline := time.Now().Add(3 * time.Second)
					for layoutPage(t, s, j).Record.Number == p.Record.Number {
						if time.Now().After(deadline) {
							t.Fatal("layout did not start")
						}
						time.Sleep(time.Millisecond)
					}
				} else {
					if kind == "sibling" {
						index = 2
					}
					go func() { second <- observePosition(s, newPage, index) }()
					waitPositionAttempt(t, s, p, index, newPage.Record.Positions[index].Number+1)
				}
				close(release)
				err := <-first
				if (err != nil) != (fail || kind != "sibling") {
					t.Fatal("late attempt result", err)
				}
				if err := <-second; err != nil {
					t.Fatal("current attempt failed", err)
				}
				kept := layoutPage(t, s, j).Record
				if kind == "layout" {
					if len(kept.Positions) != 0 {
						t.Fatal("late position result survived recapture")
					}
				} else if kept.Positions[index].Observation == nil || kept.Positions[index].Failure != "" {
					t.Fatal("late result overwrote newer/sibling result", kept.Positions)
				} else if kind == "sibling" && ((kept.Positions[1].Observation != nil) == fail || (kept.Positions[1].Failure != "") != fail) {
					t.Fatal("sibling commit erased earlier result", kept.Positions)
				}
			})
		}
	}
}
