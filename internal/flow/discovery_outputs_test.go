package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func outputAuditPublication(t *testing.T, s *Store, skipped bool) Job {
	t.Helper()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || len(j.Owned) != 2 {
		t.Fatal("synthetic publication needs owned audio and lyrics", j.State, j.Message, j.Owned)
	}
	if skipped {
		if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
	}
	return j
}

func absentSourcePublication(t *testing.T, s *Store, skipped bool) Job {
	t.Helper()
	j := outputAuditPublication(t, s, skipped)
	if err := s.input.Remove(j.Source); err != nil {
		t.Fatal(err)
	}
	return j
}

func outputBytes(t *testing.T, s *Store, j Job) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, f := range j.Owned {
		b, err := s.output.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		out[f.Path] = string(b)
	}
	return out
}

func jobHistory(t *testing.T, s *Store, id int64) []Event {
	t.Helper()
	h, err := s.History(id)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestDiscoveryPresentSourceRechecksSuspectOutput(t *testing.T) {
	for _, change := range []string{"restored edit", "restored deletion", "restored audio with missing lyrics", "source changes during output recheck"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			suspect, lyric := j.Owned[1].Path, j.Owned[1].Path
			if change == "restored audio with missing lyrics" {
				suspect = j.Owned[0].Path
				if err := s.output.Remove(lyric); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := s.output.ReadFile(suspect)
			if err != nil {
				t.Fatal(err)
			}
			if change == "restored deletion" {
				err = s.output.Remove(suspect)
			} else {
				err = s.output.WriteFile(suspect, []byte("external edit"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			history := jobHistory(t, s, j.ID)
			originalDigest := digest
			defer func() { digest = originalDigest }()
			sourceReads, lyricReads := 0, 0
			digest = func(r io.Reader) (string, error) {
				if cr, ok := r.(contextReader); ok {
					if f := hashReaderFile(cr.r); f != nil {
						switch f.Name() {
						case j.Source:
							sourceReads++
							if sourceReads == 2 && change != "source changes during output recheck" {
								if err := s.output.WriteFile(suspect, saved, 0600); err != nil {
									t.Fatal(err)
								}
							}
						case lyric:
							lyricReads++
							if lyricReads == 2 && change == "source changes during output recheck" {
								if !s.mu.TryLock() {
									t.Fatal("output recheck holds the store lock during hashing")
								}
								s.mu.Unlock()
								if err := s.input.WriteFile(j.Source, []byte("new synthetic source"), 0600); err != nil {
									t.Fatal(err)
								}
							}
						}
					}
				}
				return originalDigest(r)
			}
			_, err = s.scanFile(t.Context(), j.Source, filepath.Ext(j.Source))
			if change == "source changes during output recheck" {
				if !errors.Is(err, errSourceChangedBeforeSave) {
					t.Fatal("scan missed a source change during the output recheck", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if change == "restored audio with missing lyrics" {
				got := mustJob(t, s)
				if got.State != "held" || !strings.Contains(got.Message, lyric) {
					t.Fatal("restored audio hid missing lyrics", got.State, got.Message)
				}
				return
			}
			if !reflect.DeepEqual(j, mustJob(t, s)) || !reflect.DeepEqual(history, jobHistory(t, s, j.ID)) {
				t.Fatal("stale evidence changed the job or History")
			}
		})
	}
}

func TestDiscoveryAbsentSourceOutputIntegrity(t *testing.T) {
	for _, state := range []string{"published", "skipped"} {
		for _, change := range []string{"audio", "lyric"} {
			t.Run(state+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				before := absentSourcePublication(t, s, state == "skipped")
				bytes := outputBytes(t, s, before)
				history := jobHistory(t, s, before.ID)
				// Source disappearance alone must be entirely inert, without reopening.
				for range 2 {
					if n, err := s.Scan(t.Context()); n != 0 || err != nil {
						t.Fatal(n, err)
					}
					if got := mustJob(t, s); !reflect.DeepEqual(got, before) {
						t.Fatal("missing source changed job", got)
					}
					if !reflect.DeepEqual(jobHistory(t, s, before.ID), history) || !reflect.DeepEqual(outputBytes(t, s, before), bytes) {
						t.Fatal("missing source changed history or output")
					}
				}
				if change == "audio" {
					bytes[before.Owned[0].Path] = "external audio bytes"
					if err := s.output.WriteFile(before.Owned[0].Path, []byte("external audio bytes"), 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := s.output.Remove(before.Owned[1].Path); err != nil {
						t.Fatal(err)
					}
					delete(bytes, before.Owned[1].Path)
				}
				if n, err := s.Scan(t.Context()); n != 0 || err != nil {
					t.Fatal(n, err)
				}
				got := mustJob(t, s)
				if got.State != "held" || !strings.Contains(got.Message, "Check outputs") {
					t.Fatalf("source-absent owned %s discrepancy not held with recovery guidance: state=%s message=%q", change, got.State, got.Message)
				}
				want := before
				want.State, want.Message, want.Revision = got.State, got.Message, before.Revision+1
				if !reflect.DeepEqual(got, want) {
					t.Fatal("hold changed more than state/message/revision", got)
				}
				afterHistory := jobHistory(t, s, got.ID)
				if len(afterHistory) != len(history)+1 || !reflect.DeepEqual(afterHistory[:len(history)], history) {
					t.Fatal("hold did not append exactly one History event")
				}
				last := afterHistory[len(history)]
				if last.State != "held" || last.Message != got.Message || last.SourceHash != before.SourceHash || last.Attempt != before.Attempt || !reflect.DeepEqual(last.Outputs, history[len(history)-1].Outputs) {
					t.Fatal("hold changed History semantics", last)
				}
				for range 2 {
					if _, err := s.Scan(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				if !reflect.DeepEqual(got, mustJob(t, s)) || !reflect.DeepEqual(afterHistory, jobHistory(t, s, got.ID)) {
					t.Fatal("unchanged hold churned job or History")
				}
				for _, f := range before.Owned {
					b, err := s.output.ReadFile(f.Path)
					want, exists := bytes[f.Path]
					if exists && (err != nil || string(b) != want) || !exists && !errors.Is(err, fs.ErrNotExist) {
						t.Fatal("scan modified output or recreated missing lyrics", f.Path, err)
					}
				}
				if _, err := s.input.Lstat(before.Source); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("scan recreated source", err)
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatal("scan queued work", ran, err)
				}
			})
		}
	}
}

// Small durable records exercise scheduling without encoding hundreds of copies.
// The real-action regression above covers approval and publication semantics.
func savedOutputOwner(t *testing.T, s *Store, number int) Job {
	t.Helper()
	p := fmt.Sprintf("library/owner-%04d.m4a", number)
	if err := s.output.WriteFile(p, []byte("saved synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	m := metadata()
	j := Job{Source: fmt.Sprintf(".absent/source-%04d.flac", number), SourceHash: "saved source version", State: "published", Approved: &m, ApprovedSourceHash: "saved source version", Owned: []OwnedFile{{Path: p, Hash: digestText("saved synthetic output")}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestDiscoveryOutputPaginationFairnessAndRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	var jobs []Job
	for i := range 205 {
		jobs = append(jobs, savedOutputOwner(t, s, i))
	}
	// An unsafe first source is not proof of absence and must not starve later owners.
	if err := s.input.MkdirAll(".absent", 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.input.Symlink("missing", jobs[0].Source); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 0 || err == nil || !strings.Contains(err.Error(), "cannot establish source absence") {
		t.Fatal("bounded output evidence error not exposed", n, err)
	}
	d := s.Discovery()
	if d.Cursor != "" || d.State != "complete" || d.Outputs.Cursor != jobs[99].ID || d.Outputs.Through != jobs[204].ID || d.Outputs.Visited != 100 || d.Outputs.Errors != 1 || d.Outputs.State != "partial" {
		t.Fatalf("output progress altered source cursor or lost its own bounds: %+v", d)
	}
	// Emulate a stop immediately after a durable admission. Open must retain
	// that position, not restart at the first failing owner.
	d.Outputs.State = "running"
	if err := s.saveDiscovery(d); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if got := s.Discovery(); got.Outputs.State != "partial" || got.Outputs.Cursor != jobs[99].ID || got.Outputs.Through != jobs[204].ID {
		t.Fatal("output cursor lost on restart", got.Outputs)
	}
	late := savedOutputOwner(t, s, 999)
	if err := s.output.Remove(jobs[200].Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	if err := s.output.Remove(late.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "cannot establish source absence") {
		t.Fatal(err)
	}
	if got := s.Discovery().Outputs; got.Cursor != jobs[199].ID || got.Through != jobs[204].ID || got.Visited != 200 {
		t.Fatal("later arrivals extended the fixed cycle or lost continuation", got)
	}
	if got, _ := s.Get(jobs[200].ID); got.State != "published" {
		t.Fatal("pass exceeded its row bound")
	}
	if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "cannot establish source absence") {
		t.Fatal("cycle did not end with retained earlier evidence error", err)
	}
	if got, _ := s.Get(jobs[200].ID); got.State != "held" {
		t.Fatal("later missing owner starved", got)
	}
	if got := s.Discovery().Outputs; got.Cursor != 0 || got.Through != 0 || got.Visited != 205 || got.State != "error" {
		t.Fatal("completed cycle did not wrap", got)
	}
	if got, _ := s.Get(late.ID); got.State != "published" {
		t.Fatal("new arrival entered an earlier cycle")
	}
	// Each subsequent cycle retries the early error, but later arrivals still progress.
	for range 3 {
		_, _ = s.Scan(t.Context())
	}
	if got, _ := s.Get(late.ID); got.State != "held" {
		t.Fatal("new arrival starved after wrap", got)
	}
}

func snapshotOutputEvidence(t *testing.T, s *Store, j Job) (string, absentOutputEvidence) {
	t.Helper()
	s.mu.Lock()
	var raw string
	err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// Holding the store lock here proves the evidence reader does not need it.
	s.mu.Lock()
	evidence, err := s.absentOutputEvidence(t.Context(), j.Owned)
	s.mu.Unlock()
	if err != nil || evidence == nil {
		t.Fatal("need actual discrepancy evidence", err)
	}
	return raw, *evidence
}

func TestDiscoveryOutputDiscardsInterleavedChanges(t *testing.T) {
	for _, change := range []string{"revision", "queued", "active", "pending", "ownership", "unversioned", "source", "output", "missing-reappears", "cancelled"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedOutputOwner(t, s, 1)
			if change == "missing-reappears" {
				if err := s.output.Remove(j.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
			} else if err := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); err != nil {
				t.Fatal(err)
			}
			raw, evidence := snapshotOutputEvidence(t, s, j)
			// A real witness passes the source checks, so each case reaches its own recheck.
			source, err := s.outputSourceCheck(t.Context(), j.Source)
			if err != nil || source.state != outputSourceAbsent {
				t.Fatal("synthetic source is not absent", source.state, err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			// These deterministic changes happen after real evidence reads and
			// before the same finalizer that Scan calls. No sleeps or test hooks.
			switch change {
			case "revision", "queued", "active", "pending":
				s.mu.Lock()
				switch change {
				case "revision":
					j.Release = &Membership{ID: 42, Note: "Concurrent membership"}
				case "queued", "active":
					j.State = change
				case "pending":
					j.Pending = &Journal{Directory: ".staging/saved", Old: j.Owned}
				}
				err := s.save(&j)
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			case "ownership", "unversioned":
				s.mu.Lock()
				query := "UPDATE jobs SET body=json_set(body,'$.Owned[0].External',json('true')) WHERE id=?"
				if change == "unversioned" {
					query = "UPDATE jobs SET body=json_set(body,'$.FutureDecision','retain exactly') WHERE id=?"
				}
				_, err := s.db.Exec(query, j.ID)
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := s.input.MkdirAll(".absent", 0700); err != nil {
					t.Fatal(err)
				}
				if err := s.input.WriteFile(j.Source, []byte("reappeared source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output", "missing-reappears":
				if err := s.output.WriteFile(j.Owned[0].Path, []byte("new concurrent bytes"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			var want string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&want); err != nil {
				t.Fatal(err)
			}
			history := jobHistory(t, s, j.ID)
			// Keep the original snapshot revision, including for changed-state cases.
			original, err := decodeJob(j.ID, raw)
			if err != nil {
				t.Fatal(err)
			}
			err = s.holdAbsentOutput(ctx, original, raw, source, evidence)
			if err == nil {
				t.Fatal("stale or cancelled evidence was accepted")
			}
			if (change == "output" || change == "missing-reappears") && strings.Contains(err.Error(), "source") {
				t.Fatal("refused by the source check instead of the owned output recheck:", err)
			}
			var got string
			if err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&got); err != nil || got != want || !reflect.DeepEqual(history, jobHistory(t, s, j.ID)) {
				t.Fatal("discard overwrote concurrent data or History", err)
			}
		})
	}
}

func TestDiscoveryOutputBusyAndCancelledScansAreInert(t *testing.T) {
	for _, state := range []string{"queued", "active", "pending", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedOutputOwner(t, s, 1)
			if state == "pending" {
				j.Pending = &Journal{Directory: ".staging/saved", Old: j.Owned}
			} else if state != "cancelled" {
				j.State = state
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if err := s.output.Remove(j.Owned[0].Path); err != nil {
				t.Fatal(err)
			}
			history := jobHistory(t, s, j.ID)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if state == "cancelled" {
				cancel()
			}
			_, err := s.Scan(ctx)
			if state == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation not reported", err)
			}
			if state != "cancelled" && err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(j, mustJob(t, s)) || !reflect.DeepEqual(history, jobHistory(t, s, j.ID)) {
				t.Fatal("scan changed busy or cancelled job")
			}
		})
	}
}

func TestDiscoveryOutputSaveFailuresAreAtomic(t *testing.T) {
	for _, failure := range []string{"job", "history", "progress"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedOutputOwner(t, s, 1)
			if err := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); err != nil {
				t.Fatal(err)
			}
			history := jobHistory(t, s, j.ID)
			trigger := "CREATE TRIGGER refuse_hold BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT,'synthetic job failure'); END"
			if failure == "history" {
				trigger = "CREATE TRIGGER refuse_hold BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic History failure'); END"
			} else if failure == "progress" {
				trigger = "CREATE TRIGGER refuse_hold BEFORE UPDATE ON discovery WHEN json_extract(NEW.body,'$.Outputs.Cursor')>0 BEGIN SELECT RAISE(ABORT,'synthetic progress failure'); END"
			}
			if _, err := s.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "synthetic") {
				t.Fatal("save failure hidden", err)
			}
			if !reflect.DeepEqual(j, mustJob(t, s)) || !reflect.DeepEqual(history, jobHistory(t, s, j.ID)) {
				t.Fatal("failed hold partially saved job or History")
			}
			if got := s.Discovery().Outputs; got.State != "error" || !strings.Contains(got.Problem, "synthetic") || failure == "progress" && got.Cursor != 0 {
				t.Fatal("save failure not visible or failed admission advanced cursor", got)
			}
			if b, err := s.output.ReadFile(j.Owned[0].Path); err != nil || string(b) != "external edit" {
				t.Fatal("failed save changed output", err)
			}
			if _, err := s.db.Exec("DROP TRIGGER refuse_hold"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := mustJob(t, s); got.State != "held" || got.Revision != j.Revision+1 || len(jobHistory(t, s, j.ID)) != len(history)+1 {
				t.Fatal("later pass did not recover failed save", got)
			}
		})
	}
}

func TestDiscoveryOutputEvidenceErrorsAreNotEdits(t *testing.T) {
	for _, failure := range []string{"output-symlink", "output-unreadable", "output-size", "source-symlink", "source-unreadable", "source-parent-file"} {
		t.Run(failure, func(t *testing.T) {
			if strings.Contains(failure, "unreadable") && os.Geteuid() == 0 {
				t.Skip("run focused suite as a non-root user to exercise permission errors")
			}
			s, _ := testStore(t)
			defer s.Close()
			j := savedOutputOwner(t, s, 1)
			history := jobHistory(t, s, j.ID)
			// A source read error alone is not output-change evidence. The
			// real-publication permission tests cover independent discrepancies.
			if failure != "source-unreadable" {
				if err := s.output.WriteFile(j.Owned[0].Path, []byte("external bytes"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch failure {
			case "output-symlink":
				if err := s.output.Remove(j.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
				if err := s.output.Symlink("absent", j.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
			case "output-unreadable":
				p := filepath.Join(s.OutputPath, j.Owned[0].Path)
				if err := os.Chmod(p, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(p, 0600) })
			case "output-size":
				if err := os.Truncate(filepath.Join(s.OutputPath, j.Owned[0].Path), 513<<20); err != nil {
					t.Fatal(err)
				}
			case "source-symlink", "source-unreadable":
				if err := s.input.MkdirAll(".absent", 0700); err != nil {
					t.Fatal(err)
				}
				if failure == "source-symlink" {
					if err := s.input.Symlink("missing", j.Source); err != nil {
						t.Fatal(err)
					}
				} else {
					if err := s.input.WriteFile(j.Source, []byte("present but unreadable source"), 0000); err != nil {
						t.Fatal(err)
					}
					p := filepath.Join(s.InputPath, j.Source)
					t.Cleanup(func() { _ = os.Chmod(p, 0600) })
				}
			case "source-parent-file":
				if err := s.input.WriteFile(".absent", []byte("not a source directory"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "owned output check") {
				t.Fatal("evidence error hidden", err)
			}
			if !reflect.DeepEqual(j, mustJob(t, s)) || !reflect.DeepEqual(history, jobHistory(t, s, j.ID)) {
				t.Fatal("unreadable or unsafe evidence falsely claimed an edit")
			}
			o := s.Discovery().Outputs
			if o.State != "error" || o.Errors != 1 || o.Problem == "" || strings.Contains(o.Problem, "owned output changed or is missing") {
				t.Fatal("evidence diagnostic not truthful", o)
			}
		})
	}
}

func TestDiscoveryOutputChangingAndCancelledReadsHaveNoEvidence(t *testing.T) {
	for _, change := range []string{"write", "cancel"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedOutputOwner(t, s, 1)
			if err := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); err != nil {
				t.Fatal(err)
			}
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[0].Path), action: func() {
				if change == "cancel" {
					cancel()
				} else if err := s.output.WriteFile(j.Owned[0].Path, []byte("changed during real hash"), 0600); err != nil {
					t.Error(err)
				}
			}}
			evidence, err := s.absentOutputEvidence(ctx, j.Owned)
			if evidence != nil || err == nil {
				t.Fatal("unstable or cancelled read produced edit evidence", evidence, err)
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("read cancellation lost", err)
			}
			if change == "write" && !strings.Contains(err.Error(), "changed during scan") {
				t.Fatal("read did not detect actual concurrent write", err)
			}
		})
	}
}

func TestDiscoveryOutputHoldPreservesOpaqueData(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedOutputOwner(t, s, 1)
	// These raw values must survive a hold, not enter a whole-job typed rewrite.
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FutureDecision',json('{"large":9007199254740993,"nested":["keep"]}'),'$.Release',json('{"ID":42,"Note":"accepted release","Future":"opaque"}'),'$.Approved.Future',json('[1,2,3]'),'$.Owned[0].External',json('true')) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	var before string
	if err := s.db.QueryRow("SELECT json_remove(body,'$.State','$.Message','$.Revision') FROM jobs WHERE id=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := s.output.Remove(j.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	var after string
	if err := s.db.QueryRow("SELECT json_remove(body,'$.State','$.Message','$.Revision') FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after || mustJob(t, s).State != "held" {
		t.Fatal("hold rewrote approval, external ownership or opaque release data")
	}
}

// Observe the real open descriptor at contextReader's cancellation boundary.
// This lets the complete audit pass coordinate an action after its durable
// admission and snapshot, while hashing outside the store lock.
type outputPassContext struct {
	context.Context
	target string
	once   sync.Once
	action func()
}

func (c *outputPassContext) Err() error {
	entries, _ := os.ReadDir("/proc/self/fd")
	for _, entry := range entries {
		p, _ := os.Readlink("/proc/self/fd/" + entry.Name())
		if p == c.target {
			c.once.Do(c.action)
			break
		}
	}
	return c.Context.Err()
}

func TestDiscoveryOutputInterruptedAdmissionMakesProgress(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	early := savedOutputOwner(t, s, 1)
	late := savedOutputOwner(t, s, 2)
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, early.Owned[0].Path), action: cancel}
	if err := s.scanAbsentOutputPass(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal("real hash cancellation was not exposed", err)
	}
	o := s.Discovery().Outputs
	if o.Cursor != early.ID || o.Through != late.ID || o.Visited != 1 || o.State != "partial" {
		t.Fatal("interrupted admission did not retain durable progress", o)
	}
	if got, _ := s.Get(early.ID); !reflect.DeepEqual(got, early) {
		t.Fatal("cancelled read changed early owner")
	}
	s.Close()
	s = reopen()
	// Create the discrepancy only after reopening, so startup cannot detect it.
	if err := s.output.Remove(late.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	_, _ = s.Scan(t.Context()) // The cycle truthfully retains the earlier cancellation error.
	if got, _ := s.Get(late.ID); got.State != "held" {
		t.Fatal("restart reattempted the interrupted owner instead of reaching the next", got)
	}
	if o = s.Discovery().Outputs; o.Visited != 2 || o.Through != 0 {
		t.Fatal("continuation lost or repeated admitted rows", o)
	}
}

func TestDiscoveryOutputPassDiscardsConcurrentQueueDecision(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedOutputOwner(t, s, 1)
	if err := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); err != nil {
		t.Fatal(err)
	}
	var want Job
	var history []Event
	ctx := &outputPassContext{Context: t.Context(), target: filepath.Join(s.OutputPath, j.Owned[0].Path), action: func() {
		// This acquires the store lock during the real hash, proving the hash
		// does not hold it. Save a competing queue decision before finalization.
		s.mu.Lock()
		j.State = "queued"
		err := s.save(&j)
		s.mu.Unlock()
		if err != nil {
			t.Error(err)
		}
		want = j
		history = jobHistory(t, s, j.ID)
	}}
	if err := s.scanAbsentOutputPass(ctx); err == nil || !strings.Contains(err.Error(), "track changed") {
		t.Fatal("real pass accepted stale discrepancy evidence", err)
	}
	if !reflect.DeepEqual(want, mustJob(t, s)) || !reflect.DeepEqual(history, jobHistory(t, s, j.ID)) {
		t.Fatal("real pass overwrote concurrent queue or History")
	}
}

func TestDiscoveryOutputMissingLyricAfterUnreadableAudio(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as a non-root user for a real permission failure")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := absentSourcePublication(t, s, false)
	before := outputBytes(t, s, j)
	history := jobHistory(t, s, j.ID)
	audio := filepath.Join(s.OutputPath, j.Owned[0].Path)
	if err := os.Chmod(audio, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(audio, 0600) })
	if err := s.output.Remove(j.Owned[1].Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err == nil || !errors.Is(err, fs.ErrPermission) && !strings.Contains(err.Error(), "permission denied") {
		t.Fatal("unreadable audio diagnostic hidden", err)
	}
	got := mustJob(t, s)
	if got.State != "held" || !strings.Contains(got.Message, j.Owned[1].Path) || !strings.Contains(got.Message, "Check outputs") {
		t.Fatal("earlier unreadable audio hid the independently missing lyric", got.State, got.Message)
	}
	want := j
	want.State, want.Message, want.Revision = got.State, got.Message, j.Revision+1
	if !reflect.DeepEqual(got, want) || len(jobHistory(t, s, j.ID)) != len(history)+1 {
		t.Fatal("independent missing-output hold changed protected job data or History")
	}
	if err := os.Chmod(audio, 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := s.output.ReadFile(j.Owned[0].Path); err != nil || string(b) != before[j.Owned[0].Path] {
		t.Fatal("unreadable audio bytes changed", err)
	}
	if _, err := s.output.Lstat(j.Owned[1].Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("scan recreated missing lyric", err)
	}
}
