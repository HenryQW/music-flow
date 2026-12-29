package flow

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestPublicationWaitCancellationFailureAndPreflight(t *testing.T) {
	for _, scenario := range []string{"cancel", "failure", "retry", "collision", "held", "stale", "external", "duplicate", "malformed", "new-journal", "source-change", "source-column"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, first := retryFixture(t, false)
			defer s.Close()
			first.Pending = nil
			if err := s.save(&first); err != nil {
				t.Fatal(err)
			}
			m := *first.Approved
			m.Tags = maps.Clone(m.Tags)
			if scenario != "collision" {
				m.Tags["TITLE"] = []string{"Second synthetic track"}
			}
			second := Job{Source: "second.m4a", SourceHash: first.SourceHash, ApprovedSourceHash: first.SourceHash, Approved: &m, Profile: first.Profile}
			if scenario == "collision" {
				second.PublishedStem = filepath.Join("library", strings.TrimSuffix(first.Source, filepath.Ext(first.Source)))
			}
			data, err := s.input.ReadFile(first.Source)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.input.WriteFile(second.Source, data, 0600); err != nil {
				t.Fatal(err)
			}
			second.queue()
			if scenario == "retry" {
				second.Retry = &PublicationRetry{Count: 1, Due: time.Now().UTC().Add(-time.Second), Cause: "earlier stale handle"}
			}
			if err = s.save(&second); err != nil {
				t.Fatal(err)
			}
			inspect := inspectStaged
			entered := make(chan struct{})
			gate := make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			inspectStaged = func(path string) (Metadata, error) {
				metadata, err := inspect(path)
				if metadata.Value("TITLE") != "Second synthetic track" {
					select {
					case <-entered:
					default:
						close(entered)
					}
					<-gate
					if scenario == "retry" {
						return Metadata{}, syscall.ESTALE
					}
					if scenario != "cancel" && scenario != "collision" && scenario != "new-journal" && scenario != "source-change" && scenario != "source-column" {
						return Metadata{}, errors.New("synthetic identifier failure")
					}
				}
				return metadata, err
			}
			ctx, cancel := context.WithCancel(t.Context())
			results := make(chan error, 2)
			workers := 0
			defer func() {
				cancel()
				release()
				for range workers {
					select {
					case <-results:
					case <-time.After(10 * time.Second):
						t.Error("worker did not stop")
					}
				}
				inspectStaged = inspect
			}()
			workers++
			go func() { _, err := s.ProcessOne(t.Context()); results <- err }()
			select {
			case <-entered:
			case <-time.After(10 * time.Second):
				t.Fatal("first worker did not reach journal")
			}
			if scenario == "held" || scenario == "stale" || scenario == "external" || scenario == "duplicate" || scenario == "malformed" {
				s.mu.Lock()
				var e error
				switch scenario {
				case "held":
					var j Job
					j, e = s.get(first.ID)
					if e == nil {
						j.State = "held"
						e = s.save(&j)
					}
				case "stale":
					p := s.processing[first.ID]
					p.attempt++
					s.processing[first.ID] = p
				case "external":
					delete(s.processing, first.ID)
				case "duplicate", "malformed":
					var raw string
					e = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", first.ID).Scan(&raw)
					if e == nil {
						if scenario == "duplicate" {
							raw = strings.Replace(raw, `"Pending":`, `"Pending":null,"pending":`, 1)
						} else {
							raw = "{"
						}
						_, e = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, first.ID)
					}
				}
				s.mu.Unlock()
				if e != nil {
					t.Fatal(e)
				}
			}

			workers++
			go func() { _, err := s.ProcessOne(ctx); results <- err }()
			if scenario == "held" || scenario == "stale" || scenario == "external" || scenario == "duplicate" || scenario == "malformed" {
				var result error
				select {
				case result = <-results:
					workers--
				case <-time.After(10 * time.Second):
					t.Fatal("unsafe journal did not block")
				}
				j, e := s.Get(second.ID)
				blocked := j.State == "held" || (j.State == "queued" && (scenario == "external" || scenario == "duplicate" || scenario == "malformed"))
				if e != nil || !blocked || j.Pending != nil {
					t.Fatal("unsafe journal allowed waiter", j.State, e, result)
				}
				release()
				<-results
				workers--
				return
			}
			waitProcessing(t, func() bool { return processingStages(t, s)[second.ID] == "Waiting for publication" })
			before, err := os.ReadDir(filepath.Join(s.OutputPath, ".staging"))
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "new-journal" {
				s.mu.Lock()
				third, e := s.get(first.ID)
				if e == nil {
					third.ID = 0
					third.Source = "third.m4a"
					third.State = "held"
					e = s.save(&third)
				}
				s.mu.Unlock()
				if e != nil {
					t.Fatal(e)
				}
			}
			if scenario == "source-change" {
				if err := s.input.WriteFile(second.Source, []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "source-column" {
				s.mu.Lock()
				_, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", "externally-changed.m4a", second.ID)
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "cancel" {
				cancel()
				select {
				case err := <-results:
					workers--
					if err != nil {
						t.Fatal(err)
					}
				case <-time.After(10 * time.Second):
					t.Fatal("waiter ignored cancellation")
				}
				j, e := s.Get(second.ID)
				if e != nil || j.State != "queued" || j.Pending != nil {
					t.Fatal("cancelled waiter state", j.State, e)
				}
				release()
				if err := <-results; err != nil {
					t.Fatal(err)
				}
				workers--
			} else {
				release()
				var workerError error
				for range 2 {
					select {
					case err := <-results:
						workers--
						if err != nil {
							if scenario != "source-column" || workerError != nil {
								t.Fatal(err)
							}
							workerError = err
						}
					case <-time.After(10 * time.Second):
						t.Fatal("workers did not finish")
					}
				}
				j, e := s.Get(second.ID)
				if scenario == "source-column" {
					var column string
					if err := s.db.QueryRow("SELECT source FROM jobs WHERE id=?", second.ID).Scan(&column); err != nil {
						t.Fatal(err)
					}
					if e != nil || j.State == "published" || j.Pending != nil || column != "externally-changed.m4a" || workerError == nil || !strings.Contains(workerError.Error(), "job changed during processing; save refused") {
						t.Fatal("source-column change published or overwritten", j.State, column, e, workerError)
					}
				} else if scenario == "retry" {
					owner, ownerErr := s.Get(first.ID)
					if e != nil || j.State != "queued" || j.Pending != nil || j.Retry == nil || *j.Retry != *second.Retry || ownerErr != nil || owner.State != "queued" || owner.Pending == nil || owner.Retry == nil {
						t.Fatal("retry did not defer waiter", j.State, owner.State, e, ownerErr)
					}
				} else if e != nil || j.State != "held" || j.Pending != nil {
					t.Fatal("waiter failed to hold", j.State, e)
				}
				if scenario == "source-change" || scenario == "source-column" {
					outputs, err := filepath.Glob(filepath.Join(s.OutputPath, "library", "second.*"))
					if err != nil || len(outputs) != 0 {
						t.Fatal("changed source produced output", outputs, err)
					}
				}
				if scenario == "collision" && !strings.Contains(j.Message, "collision") {
					t.Fatal("preflight did not report collision", j.Message)
				}
			}
			after, err := os.ReadDir(filepath.Join(s.OutputPath, ".staging"))
			if err != nil || len(after) > len(before) {
				t.Fatal("waiting created extra staging directories", len(before), len(after), err)
			}
		})
	}
}

func TestJournaledWorkerCannotWait(t *testing.T) {
	s, _, job := retryFixture(t, false)
	defer s.Close()
	s.mu.Lock()
	err := s.waitForPublication(t.Context(), &job)
	s.mu.Unlock()
	var held safetyHold
	if !errors.As(err, &held) {
		t.Fatal("journaled worker was allowed to wait", err)
	}
}

func TestPublicationWaitRechecksNewJournalAfterWake(t *testing.T) {
	s, _, owner := retryFixture(t, false)
	defer s.Close()
	owner.State = "active"
	owner.Attempt++
	if err := s.save(&owner); err != nil {
		t.Fatal(err)
	}
	waiter := owner
	waiter.ID = 0
	waiter.Source = "waiter.m4a"
	waiter.Pending = nil
	if err := s.save(&waiter); err != nil {
		t.Fatal(err)
	}
	var ownerRaw string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", owner.ID).Scan(&ownerRaw); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", waiter.ID).Scan(&waiter.observedBody); err != nil {
		t.Fatal(err)
	}
	live := &publicationAttempt{done: make(chan struct{}), journalBody: ownerRaw}
	s.processing = map[int64]processingStage{
		owner.ID:  {attempt: owner.Attempt, publication: live},
		waiter.ID: {attempt: waiter.Attempt, publication: &publicationAttempt{done: make(chan struct{})}},
	}
	started := make(chan struct{})
	result := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		s.mu.Lock()
		close(started)
		err := s.waitForPublication(ctx, &waiter)
		s.mu.Unlock()
		result <- err
	}()
	<-started
	s.mu.Lock()
	select {
	case err := <-result:
		s.mu.Unlock()
		t.Fatal("wait did not block", err)
	default:
	}
	third := owner
	third.ID = 0
	third.Source = "third.m4a"
	third.State = "held"
	err := s.save(&third)
	if err == nil {
		owner.Pending = nil
		owner.State = "published"
		err = s.save(&owner)
	}
	if err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	live.succeeded = true
	close(live.done)
	s.mu.Unlock()
	select {
	case err := <-result:
		var held safetyHold
		if !errors.As(err, &held) || !strings.Contains(err.Error(), "interrupted publication journal") {
			t.Fatal("new journal was not held after wake", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("wait did not resume")
	}
}

// A journal added after the last in-memory guard must still prevent a save.
func TestWorkerJournalSaveRechecksGuardUnderWriterLock(t *testing.T) {
	s, _, original := retryFixture(t, false)
	defer s.Close()
	journal := original.Pending
	original.Pending = nil
	if err := s.save(&original); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	worker, err := s.reserveJob()
	s.mu.Unlock()
	if err != nil || worker == nil || worker.State != "active" {
		t.Fatal("reserve worker", worker, err)
	}
	other := original
	other.ID = 0
	other.Source = "other.m4a"
	other.State = "held"
	other.Pending = journal
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	worker.Pending = journal
	s.mu.Lock()
	err = s.saveWorkerJournal(worker)
	s.mu.Unlock()
	var held safetyHold
	if !errors.As(err, &held) {
		t.Fatal("writer lock did not recheck journal guard", err)
	}
	saved, err := s.Get(worker.ID)
	if err != nil || saved.State != "active" || saved.Pending != nil {
		t.Fatal("journal saved despite blocker", saved.State, err)
	}
}

func TestPublicationWaitRetryWakeEvidence(t *testing.T) {
	for _, scenario := range []string{"saved", "replaced", "unsaved", "cleared", "retried", "completed", "finishing"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, owner := retryFixture(t, false)
			defer s.Close()
			owner.State = "active"
			owner.Attempt++
			if err := s.save(&owner); err != nil {
				t.Fatal(err)
			}
			waiter := owner
			waiter.ID, waiter.Source, waiter.Pending = 0, "waiter.m4a", nil
			if err := s.save(&waiter); err != nil {
				t.Fatal(err)
			}
			var ownerRaw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", owner.ID).Scan(&ownerRaw); err != nil {
				t.Fatal(err)
			}
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", waiter.ID).Scan(&waiter.observedBody); err != nil {
				t.Fatal(err)
			}
			live := &publicationAttempt{done: make(chan struct{}), journalBody: ownerRaw}
			s.processing = map[int64]processingStage{
				owner.ID:  {attempt: owner.Attempt, publication: live},
				waiter.ID: {attempt: waiter.Attempt, publication: &publicationAttempt{done: make(chan struct{})}},
			}
			result := make(chan error, 1)
			go func() {
				s.mu.Lock()
				err := s.waitForPublication(t.Context(), &waiter)
				s.mu.Unlock()
				result <- err
			}()
			waitProcessing(t, func() bool { return processingStages(t, s)[waiter.ID] == "Waiting for publication" })
			s.mu.Lock()
			owner.State = "queued"
			owner.Retry = &PublicationRetry{Count: 1, Cause: "stale handle", Due: time.Now().UTC().Add(5 * time.Second)}
			if err := s.save(&owner); err != nil {
				s.mu.Unlock()
				t.Fatal(err)
			}
			if scenario != "unsaved" {
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", owner.ID).Scan(&live.retryBody); err != nil {
					s.mu.Unlock()
					t.Fatal(err)
				}
			}
			if scenario == "replaced" || scenario == "completed" || scenario == "finishing" || scenario == "cleared" || scenario == "retried" {
				switch scenario {
				case "replaced":
					owner.Message = "changed by another writer"
				case "retried":
					owner.Retry = &PublicationRetry{Count: 2, Cause: "second stale handle", Due: time.Now().UTC().Add(15 * time.Second)}
				default:
					owner.State, owner.Pending, owner.Retry = "published", nil, nil
				}
				if err := s.save(&owner); err != nil {
					s.mu.Unlock()
					t.Fatal(err)
				}
				if scenario == "completed" {
					live.next = &publicationAttempt{succeeded: true}
				} else if scenario == "finishing" {
					live.next = &publicationAttempt{done: make(chan struct{}), journalBody: "active retry bytes"}
					s.processing[owner.ID] = processingStage{attempt: owner.Attempt + 1, publication: live.next}
				} else if scenario == "retried" {
					var nextRaw string
					if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", owner.ID).Scan(&nextRaw); err != nil {
						s.mu.Unlock()
						t.Fatal(err)
					}
					live.next = &publicationAttempt{retryBody: nextRaw}
				}
			}
			if scenario != "finishing" {
				delete(s.processing, owner.ID)
			}
			close(live.done)
			s.mu.Unlock()
			if scenario == "finishing" {
				waitProcessing(t, func() bool { return processingStages(t, s)[waiter.ID] == "Waiting for retry completion" })
				s.finishPublicationAttempt(owner.ID, owner.Attempt+1, live.next, true)
			}
			select {
			case err := <-result:
				var deferred publicationRetryDeferred
				var held safetyHold
				switch scenario {
				case "saved", "retried":
					if !errors.As(err, &deferred) {
						t.Fatal("saved retry was not deferred", err)
					}
				case "replaced", "unsaved", "cleared":
					if !errors.As(err, &held) {
						t.Fatal("unproven retry was not held", err)
					}
				case "completed", "finishing":
					if err != nil {
						t.Fatal("completed retry blocked waiter", err)
					}
				}
			case <-time.After(10 * time.Second):
				t.Fatal("waiter did not wake")
			}
		})
	}
}
