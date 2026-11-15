package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDiscoveryOutputLongPermissionDiagnostics(t *testing.T) {
	for _, failure := range []string{"permission-only", "output", "history", "output-and-history"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			// Move only this task's generated fixture. The same approved bytes now
			// occupy a genuine long saved source path, not a fabricated error string.
			parts := []string{".source<script>&" + strings.Repeat("s", 180)}
			for range 5 {
				parts = append(parts, strings.Repeat("p", 200))
			}
			parts = append(parts, "source.flac")
			rel := filepath.Join(parts...)
			if len(rel) < 1024 {
				t.Fatal("need a valid long source path")
			}
			if err := s.input.MkdirAll(filepath.Dir(rel), 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.input.Rename(j.Source, rel); err != nil {
				t.Fatal(err)
			}
			j.Source = rel
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			bytes := outputBytes(t, s, j)
			checkSource := unreadableAuditSource(t, s, j)
			outputFailure := failure == "output" || failure == "output-and-history"
			historyFailure := failure == "history" || failure == "output-and-history"
			if outputFailure {
				audio := filepath.Join(s.OutputPath, j.Owned[0].Path)
				if err := os.Chmod(audio, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(audio, 0600) })
				if f, err := os.Open(audio); err == nil {
					f.Close()
					t.Fatal("output must genuinely deny reads")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatal(err)
				}
			}
			if historyFailure {
				if err := s.output.Remove(j.Owned[1].Path); err != nil {
					t.Fatal(err)
				}
				delete(bytes, j.Owned[1].Path)
				if _, err := s.db.Exec("CREATE TRIGGER refuse_long_history BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic distinct History save failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			for range 2 {
				n, err := s.Scan(t.Context())
				if n != 0 || err == nil {
					t.Fatal("expected actual source failure", n, err)
				}
				problem := s.Discovery().Outputs.Problem
				for _, message := range []string{err.Error(), problem} {
					if !strings.Contains(message, "SOURCE") || !strings.Contains(message, "permission denied") {
						t.Error("actual SOURCE cause lost", message)
					}
					if outputFailure && (!strings.Contains(message, "OUTPUT") || !strings.Contains(message, "cannot assess owned output") || !strings.Contains(message, j.Owned[0].Path)) {
						t.Error("distinct OUTPUT failure lost", message)
					}
					if historyFailure && (!strings.Contains(message, "SAVE") || !strings.Contains(message, "synthetic distinct History save failure")) {
						t.Error("distinct History SAVE failure lost", message)
					}
					if !outputFailure && strings.Contains(message, "OUTPUT:") || !historyFailure && strings.Contains(message, "SAVE:") {
						t.Error("invented independent failure", message)
					}
				}
				if !errors.Is(err, fs.ErrPermission) {
					t.Error("Scan lost original source/output permission error chain")
				}
				if historyFailure {
					var sqliteError interface{ Code() int }
					if !errors.As(err, &sqliteError) {
						t.Error("Scan lost native database save error chain")
					}
				}
				if len(problem) > 1024 {
					t.Error("persisted audit diagnostic exceeds its bound", len(problem))
				}
				var raw string
				if err := s.db.QueryRow("SELECT body FROM discovery WHERE id=1").Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var saved discoveryRecord
				if err := json.Unmarshal([]byte(raw), &saved); err != nil {
					t.Fatal(err)
				}
				if saved.Outputs.Problem != problem {
					t.Fatal("diagnostic was not durable")
				}
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("read/save failure changed exact raw job/History/queue")
				}
			}
			if outputFailure {
				if err := os.Chmod(filepath.Join(s.OutputPath, j.Owned[0].Path), 0600); err != nil {
					t.Fatal(err)
				}
			}
			assertAuditOutputBytes(t, s, j, bytes)
			checkSource()
		})
	}
}

func TestDiscoveryOutputPermissionDiagnosticDoesNotRepeat(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	checkSource := unreadableAuditSource(t, s, j)
	before := snapshotOutputReview(t, s, j.ID)
	for range 2 {
		err := s.scanAbsentOutputPass(t.Context())
		if err == nil || !errors.Is(err, fs.ErrPermission) {
			t.Error("permission-only audit lost cause", err)
		}
		problem := s.Discovery().Outputs.Problem
		if strings.Count(problem, "SOURCE") != 1 || strings.Count(problem, j.Source) != 1 || strings.Contains(problem, "OUTPUT:") || strings.Contains(problem, "SAVE:") {
			t.Error("permission-only diagnostic repeats path/role or invents failure", problem)
		}
		if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
			t.Fatal("repeated permission-only audit churned job/History/queue")
		}
	}
	checkSource()
}

// Use the actual publication, native permission refusal, transactional History
// failure and bounded scan pass. Only the later compact rows are scheduling data.
func TestDiscoveryOutputDiagnosticContinuation(t *testing.T) {
	for _, failure := range []string{"output", "history", "output-and-history", "row-query", "remaining-query"} {
		t.Run(failure, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := outputAuditPublication(t, s, false)
			parts := []string{".source<script>&" + strings.Repeat("s", 180)}
			for range 5 {
				parts = append(parts, strings.Repeat("p", 200))
			}
			parts = append(parts, "source.flac")
			rel := filepath.Join(parts...)
			if err := s.input.MkdirAll(filepath.Dir(rel), 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.input.Rename(j.Source, rel); err != nil {
				t.Fatal(err)
			}
			j.Source = rel
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			sourcePath := filepath.Join(s.InputPath, j.Source)
			sourceBytes, err := os.ReadFile(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			if os.Geteuid() == 0 {
				t.Fatal("continuation regression requires real non-root permission refusal")
			}
			if err := os.Chmod(sourcePath, 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(sourcePath, 0600) })
			if f, err := os.Open(sourcePath); err == nil {
				f.Close()
				t.Fatal("source must genuinely deny reads")
			} else if !errors.Is(err, fs.ErrPermission) {
				t.Fatal(err)
			}
			sourceInfo, err := os.Lstat(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			bytes := outputBytes(t, s, j)
			outputFailure := failure != "history"
			historyFailure := failure != "output"
			audio := filepath.Join(s.OutputPath, j.Owned[0].Path)
			if outputFailure {
				if err := os.Chmod(audio, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(audio, 0600) })
				if f, err := os.Open(audio); err == nil {
					f.Close()
					t.Fatal("output must genuinely deny reads")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatal(err)
				}
			}
			if historyFailure {
				if err := s.output.Remove(j.Owned[1].Path); err != nil {
					t.Fatal(err)
				}
			}
			jobs := []Job{j}
			for i := range 204 {
				jobs = append(jobs, savedOutputOwner(t, s, i))
			}
			if historyFailure {
				if _, err := s.db.Exec("CREATE TRIGGER refuse_continuation_history BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic distinct continuation History failure'); END"); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			err = s.scanAbsentOutputPass(t.Context())
			var pathError *os.PathError
			if !errors.Is(err, fs.ErrPermission) || !errors.As(err, &pathError) {
				t.Fatal("current row lost live native permission cause", err)
			}
			var sqliteError interface{ Code() int }
			if historyFailure && !errors.As(err, &sqliteError) {
				t.Fatal("current row lost live native History cause", err)
			}
			o := assertOutputContinuationSaved(t, s)
			if o.State != "partial" || o.Cursor != jobs[99].ID || o.Through != jobs[204].ID || o.Visited != 100 || o.Errors != 1 {
				t.Fatal("first evidence error changed row admission", o)
			}
			rowProblem := o.Problem
			for _, message := range []string{rowProblem, err.Error()} {
				if !strings.Contains(message, fmt.Sprintf("owned output check job %d:", j.ID)) || !strings.Contains(message, "SOURCE:") || !strings.Contains(message, "permission denied") {
					t.Error("job-specific SOURCE evidence missing", message)
				}
				if outputFailure && (!strings.Contains(message, "OUTPUT:") || !strings.Contains(message, j.Owned[0].Path)) {
					t.Error("distinct OUTPUT evidence missing", message)
				}
				if historyFailure && (!strings.Contains(message, "SAVE:") || !strings.Contains(message, "synthetic distinct continuation History failure")) {
					t.Error("distinct History evidence missing", message)
				}
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("failed evidence/save changed exact raw job, History or queue")
			}
			// Restore only generated output fixtures before Open's independent
			// startup integrity check. The saved audit error must still survive.
			if outputFailure {
				if err := os.Chmod(audio, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if historyFailure {
				if _, err := s.output.Lstat(j.Owned[1].Path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("failed History save recreated lyric", err)
				}
				if err := s.output.WriteFile(j.Owned[1].Path, []byte(bytes[j.Owned[1].Path]), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec("DROP TRIGGER refuse_continuation_history"); err != nil {
					t.Fatal(err)
				}
			}
			assertAuditOutputBytes(t, s, j, bytes)
			s.Close()
			s = reopen()
			if got := assertOutputContinuationSaved(t, s); !reflect.DeepEqual(got, o) {
				t.Fatal("first page lost on reopen", got)
			}
			// Startup acknowledges durable job-change marks without queueing work.
			before.Changes = nil
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Fatal("reopen changed raw job, History or queue beyond acknowledged marks")
			}
			if strings.HasSuffix(failure, "query") {
				target := jobs[100]
				wantVisited := 101
				if failure == "remaining-query" {
					target, wantVisited = jobs[199], 200
				}
				// Rename only the generated database table during a real hash.
				// This fails the next row query or the final EXISTS, not a mock.
				ctx := &outputPassContext{Context: t.Context(), target: filepath.Join(s.OutputPath, target.Owned[0].Path), action: func() {
					if _, err := s.db.Exec("ALTER TABLE jobs RENAME TO interrupted_jobs"); err != nil {
						t.Fatal(err)
					}
				}}
				err = s.scanAbsentOutputPass(ctx)
				if _, restoreErr := s.db.Exec("ALTER TABLE interrupted_jobs RENAME TO jobs"); restoreErr != nil {
					t.Fatal(restoreErr)
				}
				sqliteError = nil
				if !errors.As(err, &sqliteError) || !strings.Contains(err.Error(), "no such table: jobs") {
					t.Fatal("query interruption lost its native cause", err)
				}
				o = assertOutputContinuationSaved(t, s)
				if o.Visited != wantVisited || o.Cursor != jobs[wantVisited-1].ID || o.Errors != 1 || o.Through != jobs[204].ID || o.State != "partial" {
					t.Fatal("query interruption lost admitted position", o)
				}
				for _, message := range []string{o.Problem, err.Error()} {
					if !strings.Contains(message, rowProblem) || !strings.Contains(message, "SCAN:") || !strings.Contains(message, "no such table: jobs") {
						t.Error("query interruption replaced earlier row evidence", message)
					}
				}
				s.Close()
				s = reopen()
				if got := assertOutputContinuationSaved(t, s); !reflect.DeepEqual(got, o) {
					t.Fatal("query interruption lost on reopen", got)
				}
			}
			var interrupted string
			for range 2 {
				prior := s.Discovery().Outputs
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				err = s.scanAbsentOutputPass(ctx)
				o = assertOutputContinuationSaved(t, s)
				if !errors.Is(err, context.Canceled) || errors.Is(err, fs.ErrPermission) || errors.As(err, &pathError) || errors.As(err, &sqliteError) {
					t.Error("restored row must be text-only; current cancellation must remain live", err)
				}
				if o.Cursor != prior.Cursor || o.Through != prior.Through || o.Visited != prior.Visited || o.Errors != 1 || o.State != "partial" {
					t.Fatal("cancellation before admission changed progress", o)
				}
				for _, message := range []string{o.Problem, err.Error()} {
					if !strings.Contains(message, rowProblem) || strings.Count(message, "SCAN: context canceled") != 1 || strings.Contains(message, "no such table") {
						t.Error("current cancellation must retain earlier distinct causes without accumulating SCAN", message)
					}
				}
				if interrupted != "" && o.Problem != interrupted {
					t.Error("repeated interruption accumulated diagnostics", o.Problem)
				}
				interrupted = o.Problem
				s.Close()
				s = reopen()
				if got := assertOutputContinuationSaved(t, s); !reflect.DeepEqual(got, o) {
					t.Fatal("cancelled continuation lost after reopen", got)
				}
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("interruption changed exact raw job, History or queue")
				}
			}
			late := savedOutputOwner(t, s, 999)
			// The new arrival deliberately changes the global job-change view.
			// Keep a fresh baseline for subsequent preservation checks.
			before = snapshotOutputReview(t, s, j.ID)
			// A new current row error must supersede the restored one truthfully.
			if err := s.input.MkdirAll(".absent", 0700); err != nil {
				t.Fatal(err)
			}
			if err := s.input.Symlink("missing", jobs[201].Source); err != nil {
				t.Fatal(err)
			}
			for _, owner := range []Job{jobs[204], late} {
				if err := s.output.Remove(owner.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
			}
			for s.Discovery().Outputs.Through != 0 {
				prior := s.Discovery().Outputs
				err = s.scanAbsentOutputPass(t.Context())
				o = assertOutputContinuationSaved(t, s)
				wantVisited := min(prior.Visited+100, 205)
				if err == nil || o.Visited != wantVisited || strings.Contains(o.Problem, "SCAN:") || strings.Contains(err.Error(), "SCAN:") {
					t.Fatal("healthy continuation lost errors, fairness or transient reset", o, err)
				}
				if wantVisited < 205 && (o.Cursor != jobs[wantVisited-1].ID || o.Through != jobs[204].ID || o.Problem != rowProblem) {
					t.Fatal("healthy page lost prior row or frozen boundary", o)
				}
			}
			if o.State != "error" || o.Errors != 2 || o.Cursor != 0 {
				t.Fatal("completed error cycle did not wrap", o)
			}
			for _, message := range []string{o.Problem, err.Error()} {
				if !strings.Contains(message, fmt.Sprintf("owned output check job %d:", jobs[201].ID)) || !strings.Contains(message, "cannot establish source absence") || strings.Contains(message, "permission denied") || strings.Contains(message, "History failure") || strings.Contains(message, "OUTPUT:") || strings.Contains(message, "SAVE:") {
					t.Error("later row did not truthfully supersede old evidence", message)
				}
			}
			if got, _ := s.Get(jobs[204].ID); got.State != "held" {
				t.Fatal("interrupted earlier error starved later owner", got)
			}
			if got, _ := s.Get(late.ID); got.State != "published" {
				t.Fatal("new arrival entered earlier cycle", got)
			}
			got := snapshotOutputReview(t, s, j.ID)
			// Later legitimate holds add their own job-change marks, not queued work.
			got.Changes, before.Changes = nil, nil
			if !reflect.DeepEqual(got, before) {
				t.Fatal("continuation changed earlier raw job, History or queue")
			}
			now, err := os.Lstat(sourcePath)
			if err != nil || !sameSource(sourceInfo, now) || now.Mode() != sourceInfo.Mode() {
				t.Fatal("continuation changed source witness", err)
			}
			if err := os.Chmod(sourcePath, 0600); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(sourcePath); err != nil || string(got) != string(sourceBytes) {
				t.Fatal("continuation changed source bytes", err)
			}
			if outputFailure {
				if err := os.Chmod(audio, 0600); err != nil {
					t.Fatal(err)
				}
			}
			assertAuditOutputBytes(t, s, j, bytes)
			if err := s.input.Remove(jobs[201].Source); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				if err := s.scanAbsentOutputPass(t.Context()); err != nil {
					t.Fatal("new cycle retained old errors", err)
				}
				o = assertOutputContinuationSaved(t, s)
				if o.Errors != 0 || o.Problem != "" {
					t.Fatal("new cycle retained prior row or interruption", o)
				}
			}
			if o.State != "complete" || o.Visited != 206 || o.Cursor != 0 || o.Through != 0 {
				t.Fatal("new cycle lost bounded completion", o)
			}
			if got, _ := s.Get(late.ID); got.State != "held" {
				t.Fatal("new arrival starved after wrap", got)
			}
		})
	}
}

func assertOutputContinuationSaved(t *testing.T, s *Store) OutputDiscovery {
	t.Helper()
	o := s.Discovery().Outputs
	if len(o.Problem) > 1024 {
		t.Error("continuation diagnostic exceeds 1024 bytes", len(o.Problem))
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM discovery WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var record discoveryRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(record.Outputs, o) {
		t.Fatal("continuation diagnostic/progress is not durable", o, record.Outputs)
	}
	return o
}

func TestDiscoveryOutputDiagnosticLegacyContinuation(t *testing.T) {
	for _, state := range []string{"partial", "running", "error"} {
		for _, earlier := range []string{"none", "row", "long-row"} {
			t.Run(state+"/"+earlier, func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				first := savedOutputOwner(t, s, 1)
				last := savedOutputOwner(t, s, 2)
				// Legacy text is opaque, even when a saved filename or native
				// message contains label-like text. Never parse it into roles.
				legacy := "owned output check job 42: SOURCE: saved SCAN: filename\nSAVE: earlier native cause"
				if earlier == "long-row" {
					legacy = "owned output check job 42: SOURCE: saved SCAN: filename " + strings.Repeat("界", 300) + " SAVE: earlier native cause"
				}
				d := s.Discovery()
				d.Outputs = OutputDiscovery{State: state, Cursor: first.ID, Through: last.ID, Visited: 1, Errors: 1, Problem: legacy}
				if earlier == "none" {
					d.Outputs.Errors, d.Outputs.Problem = 0, "SCAN: old interruption only"
				}
				if err := s.saveDiscovery(d); err != nil {
					t.Fatal(err)
				}
				s.Close()
				s = reopen()
				var interrupted string
				for range 2 {
					ctx, cancel := context.WithCancel(t.Context())
					cancel()
					err := s.scanAbsentOutputPass(ctx)
					o := assertOutputContinuationSaved(t, s)
					if !errors.Is(err, context.Canceled) || o.State != "partial" || o.Cursor != first.ID || o.Through != last.ID || o.Visited != 1 || o.Errors != d.Outputs.Errors {
						t.Fatal("legacy interruption changed progress or lost live cancellation", o, err)
					}
					for _, message := range []string{o.Problem, err.Error()} {
						if strings.Count(message, "SCAN: context canceled") != 1 || strings.Contains(message, "old interruption only") {
							t.Error("legacy interruption became row evidence or accumulated", message)
						}
						if earlier != "none" && (!strings.Contains(message, "owned output check job 42: SOURCE: saved SCAN: filename") || !strings.Contains(message, "SAVE: earlier native cause")) {
							t.Error("opaque legacy row text lost", message)
						}
					}
					if interrupted != "" && o.Problem != interrupted {
						t.Error("legacy SCAN text accumulated across reopen", o.Problem)
					}
					interrupted = o.Problem
					s.Close()
					s = reopen()
					if got := assertOutputContinuationSaved(t, s); !reflect.DeepEqual(got, o) {
						t.Fatal("legacy diagnostic not durable", got)
					}
				}
				err := s.scanAbsentOutputPass(t.Context())
				o := assertOutputContinuationSaved(t, s)
				if earlier == "none" {
					if err != nil || o.Problem != "" || o.State != "complete" {
						t.Fatal("legacy transient became a row error", o, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), legacy) || o.Problem != legacy || o.State != "error" {
					t.Fatal("healthy continuation did not restore exact opaque legacy row text", o, err)
				}
				if err := s.scanAbsentOutputPass(t.Context()); err != nil {
					t.Fatal("legacy error survived cycle reset", err)
				}
				if o := assertOutputContinuationSaved(t, s); o.Problem != "" || o.Errors != 0 || o.State != "complete" {
					t.Fatal("legacy diagnostic survived reset", o)
				}
			})
		}
	}
}

func TestDiscoveryOutputDiagnosticCurrentCancellation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := outputAuditPublication(t, s, false)
	checkSource := unreadableAuditSource(t, s, j)
	before := snapshotOutputReview(t, s, j.ID)
	bytes := outputBytes(t, s, j)
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: cancel}
	err := s.scanAbsentOutputPass(ctx)
	var pathError *os.PathError
	if !errors.Is(err, context.Canceled) || !errors.Is(err, fs.ErrPermission) || !errors.As(err, &pathError) {
		t.Fatal("current interruption lost the live source error or cancellation", err)
	}
	o := assertOutputContinuationSaved(t, s)
	for _, message := range []string{o.Problem, err.Error()} {
		if !strings.Contains(message, fmt.Sprintf("owned output check job %d:", j.ID)) || !strings.Contains(message, "SOURCE:") || !strings.Contains(message, "permission denied") || !strings.Contains(message, "OUTPUT: context canceled") || strings.Count(message, "SCAN: context canceled") != 1 {
			t.Error("current row and interruption did not remain independent", message)
		}
	}
	if o.Errors != 1 || o.Visited != 1 || o.Cursor != j.ID || o.Through != j.ID || o.State != "partial" {
		t.Fatal("current cancellation changed durable admission", o)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("current cancellation changed raw job, History or queue")
	}
	assertAuditOutputBytes(t, s, j, bytes)
	checkSource()
	s.Close()
	s = reopen()
	if got := assertOutputContinuationSaved(t, s); !reflect.DeepEqual(got, o) {
		t.Fatal("current interrupted diagnostic lost on reopen", got)
	}
	// A healthy continuation must clear only SCAN. The cancelled row's actual
	// OUTPUT error remains the latest row evidence, now text-only.
	err = s.scanAbsentOutputPass(t.Context())
	o = assertOutputContinuationSaved(t, s)
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, fs.ErrPermission) || errors.As(err, &pathError) || strings.Contains(o.Problem, "SCAN:") || !strings.Contains(o.Problem, "OUTPUT: context canceled") || o.State != "error" {
		t.Fatal("restored row error was misclassified as a transient or native cause", o, err)
	}
}
