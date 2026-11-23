package flow

import (
	"context"
	"crypto/sha256"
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

// Only task-generated sources enter this helper. Verify native permission
// refusal, not just mode bits, and retain an independent byte/stat snapshot.
func unreadableAuditSource(t *testing.T, s *Store, j Job) func() {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Fatal("permission regressions require a non-root runtime")
	}
	path := filepath.Join(s.InputPath, j.Source)
	bytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(bytes)) != j.SourceHash {
		t.Fatal("published source snapshot does not match saved source")
	}
	if err = os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() {
		t.Fatal("source must remain present and regular", err)
	}
	check := func() {
		t.Helper()
		now, err := os.Lstat(path)
		if err != nil || !sameSource(before, now) || now.Mode() != before.Mode() {
			t.Fatal("audit altered unreadable source", err)
		}
		f, err := os.Open(path)
		if err == nil {
			f.Close()
			t.Fatal("native source read unexpectedly succeeded")
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatal("need actual source permission failure", err)
		}
		f, err = openRegular(s.input, j.Source)
		if err == nil {
			f.Close()
			t.Fatal("confined source read unexpectedly succeeded")
		}
		if !errors.Is(err, fs.ErrPermission) {
			t.Fatal("need confined permission failure", err)
		}
	}
	check()
	return func() {
		t.Helper()
		check()
		if err := os.Chmod(path, 0600); err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != string(bytes) {
			t.Fatal("source bytes changed", err)
		}
	}
}

func assertAuditOutputBytes(t *testing.T, s *Store, j Job, want map[string]string) {
	t.Helper()
	for _, file := range j.Owned {
		b, err := s.output.ReadFile(file.Path)
		bytes, exists := want[file.Path]
		if exists && (err != nil || string(b) != bytes) || !exists && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("audit changed output or recreated absence", file.Path, err)
		}
	}
}

func assertUnreadableSourceDiagnostic(t *testing.T, s *Store, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "SOURCE") || !strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "source is missing") {
		t.Error("actual SOURCE failure hidden or misclassified", err)
	}
	d := s.Discovery()
	if d.Outputs.State != "error" || d.Outputs.Errors != 1 || !strings.Contains(d.Outputs.Problem, "SOURCE") || !strings.Contains(d.Outputs.Problem, "permission denied") || strings.Contains(d.Outputs.Problem, "cannot establish source absence") {
		t.Error("independent SOURCE diagnostic inaccurate", d.Outputs)
	}
	if d.State != "error" || !strings.Contains(d.Problem, "permission denied") {
		t.Fatal("ordinary source traversal failure hidden", d)
	}
}

func assertAuditHold(t *testing.T, s *Store, j Job, before outputReviewSnapshot, path string) {
	t.Helper()
	got := mustJob(t, s)
	want := j
	want.State, want.Message, want.Revision = "held", got.Message, j.Revision+1
	if !reflect.DeepEqual(got, want) || !strings.Contains(got.Message, path) || !strings.Contains(got.Message, "Check outputs") || strings.Contains(got.Message, "permission") {
		t.Fatal("independent output discrepancy not narrowly held", got.State, got.Message)
	}
	after := snapshotOutputReview(t, s, j.ID)
	var old, now map[string]json.RawMessage
	if err := json.Unmarshal([]byte(before.Raw), &old); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(after.Raw), &now); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"State", "Message", "Revision"} {
		delete(old, key)
		delete(now, key)
	}
	if !reflect.DeepEqual(old, now) || !reflect.DeepEqual(before.Queued, after.Queued) || !reflect.DeepEqual(before.Changes, after.Changes) || len(after.History) != len(before.History)+1 || !reflect.DeepEqual(before.History, after.History[:len(before.History)]) {
		t.Fatal("hold changed protected raw data, queue or previous History")
	}
	last := after.History[len(before.History)]
	if last.State != "held" || last.Message != got.Message || last.SourceHash != j.SourceHash || !reflect.DeepEqual(last.Outputs, before.History[len(before.History)-1].Outputs) {
		t.Fatal("output hold changed History semantics", last)
	}
}

func TestDiscoveryOutputUnreadableSourceIntegrity(t *testing.T) {
	for _, state := range []string{"published", "skipped"} {
		for _, change := range []string{"unchanged", "audio", "lyric"} {
			t.Run(state+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := outputAuditPublication(t, s, state == "skipped")
				bytes := outputBytes(t, s, j)
				for _, file := range j.Owned {
					if fmt.Sprintf("%x", sha256.Sum256([]byte(bytes[file.Path]))) != file.Hash {
						t.Fatal("independent published output snapshot mismatch")
					}
				}
				checkSource := unreadableAuditSource(t, s, j)
				// Every control begins with two inert real permission-error scans.
				before := snapshotOutputReview(t, s, j.ID)
				for range 2 {
					n, err := s.Scan(t.Context())
					if n != 0 {
						t.Fatal("unreadable source counted as changed", n)
					}
					assertUnreadableSourceDiagnostic(t, s, err)
					if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
						t.Fatal("source error alone changed exact job/History/queue")
					}
					assertAuditOutputBytes(t, s, j, bytes)
				}
				if change == "unchanged" {
					checkSource()
					return
				}
				path := j.Owned[0].Path
				if change == "audio" {
					bytes[path] = "independently edited synthetic audio"
					if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					path = j.Owned[1].Path
					if err := s.output.Remove(path); err != nil {
						t.Fatal(err)
					}
					delete(bytes, path)
				}
				n, err := s.Scan(t.Context())
				if n != 0 {
					t.Fatal("output hold counted as changed source", n)
				}
				assertUnreadableSourceDiagnostic(t, s, err)
				assertAuditHold(t, s, j, before, path)
				held := snapshotOutputReview(t, s, j.ID)
				for range 2 {
					_, err := s.Scan(t.Context())
					if err == nil || !strings.Contains(err.Error(), "permission denied") {
						t.Fatal("surviving source failure hidden", err)
					}
					if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, held) {
						t.Fatal("unchanged hold churned raw job/History/queue")
					}
				}
				assertAuditOutputBytes(t, s, j, bytes)
				checkSource()
			})
		}
	}
}

func TestDiscoveryOutputUnreadableSourceInterleavings(t *testing.T) {
	for _, change := range []string{"source-readable", "source-absent", "source-replaced", "source-symlink", "restore-audio", "missing-reappears", "revision", "queued", "active", "pending", "raw", "ownership", "cancel"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			sourceBytes, err := s.input.ReadFile(j.Source)
			if err != nil {
				t.Fatal(err)
			}
			checkSource := unreadableAuditSource(t, s, j)
			if change == "missing-reappears" {
				if err := s.output.Remove(j.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
				delete(bytes, j.Owned[0].Path)
			} else {
				bytes[j.Owned[0].Path] = "external audio bytes"
				if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
					t.Fatal(err)
				}
			}
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := snapshotOutputReview(t, s, j.ID)
			entered := false
			// The lyric read occurs after actual audio evidence, outside the job lock.
			ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() {
				entered = true
				switch change {
				case "source-readable":
					if err := os.Chmod(filepath.Join(s.InputPath, j.Source), 0600); err != nil {
						t.Error(err)
					}
				case "source-absent", "source-replaced", "source-symlink":
					if err := s.input.Rename(j.Source, j.Source+".original"); err != nil {
						t.Error(err)
					}
					if change == "source-replaced" {
						if err := s.input.WriteFile(j.Source, sourceBytes, 0000); err != nil {
							t.Error(err)
						}
					}
					if change == "source-symlink" {
						if err := s.input.Symlink("missing", j.Source); err != nil {
							t.Error(err)
						}
					}
					t.Cleanup(func() { _ = os.Chmod(filepath.Join(s.InputPath, j.Source+".original"), 0600) })
				case "restore-audio", "missing-reappears":
					bytes[j.Owned[0].Path] = "later different output bytes"
					if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
						t.Error(err)
					}
				case "revision", "queued", "active", "pending":
					s.mu.Lock()
					switch change {
					case "revision":
						j.Message = "concurrent reviewed decision"
					case "queued", "active":
						j.State = change
					case "pending":
						j.Pending = &Journal{Directory: ".staging/concurrent", Old: j.Owned}
					}
					err := s.save(&j)
					s.mu.Unlock()
					if err != nil {
						t.Error(err)
					}
				case "raw", "ownership":
					query := "UPDATE jobs SET body=json_set(body,'$.FutureDecision','concurrent opaque decision') WHERE id=?"
					if change == "ownership" {
						query = "UPDATE jobs SET body=json_set(body,'$.Owned[0].External',json('true')) WHERE id=?"
					}
					s.mu.Lock()
					_, err := s.db.Exec(query, j.ID)
					s.mu.Unlock()
					if err != nil {
						t.Error(err)
					}
				case "cancel":
					cancel()
				}
				want = snapshotOutputReview(t, s, j.ID)
			}}
			err = s.scanAbsentOutputPass(ctx)
			if !entered || err == nil {
				t.Fatal("later real read did not discard stale/cancelled evidence", entered, err)
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost", err)
			}
			if change != "cancel" && !strings.Contains(err.Error(), "SOURCE") {
				t.Fatal("original source diagnostic lost on discard", err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, want) {
				t.Fatal("discard overwrote exact raw decision/History/queue")
			}
			assertAuditOutputBytes(t, s, j, bytes)
			if !strings.HasPrefix(change, "source-") {
				checkSource()
			} else {
				path := j.Source
				if change != "source-readable" {
					path += ".original"
					if err := os.Chmod(filepath.Join(s.InputPath, path), 0600); err != nil {
						t.Fatal(err)
					}
				}
				b, err := s.input.ReadFile(path)
				if err != nil || string(b) != string(sourceBytes) {
					t.Fatal("original source bytes lost", err)
				}
			}
		})
	}
}

func TestDiscoveryOutputUnreadableSourceSaveFailures(t *testing.T) {
	for _, failure := range []string{"job", "history", "progress"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			checkSource := unreadableAuditSource(t, s, j)
			if err := s.output.Remove(j.Owned[1].Path); err != nil {
				t.Fatal(err)
			}
			delete(bytes, j.Owned[1].Path)
			before := snapshotOutputReview(t, s, j.ID)
			trigger := "CREATE TRIGGER refuse_unreadable_hold BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT,'synthetic job failure'); END"
			if failure == "history" {
				trigger = "CREATE TRIGGER refuse_unreadable_hold BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic History failure'); END"
			}
			if failure == "progress" {
				trigger = "CREATE TRIGGER refuse_unreadable_hold BEFORE UPDATE ON discovery WHEN json_extract(NEW.body,'$.Outputs.Cursor')>0 BEGIN SELECT RAISE(ABORT,'synthetic progress failure'); END"
			}
			if _, err := s.db.Exec(trigger); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				_, err := s.Scan(t.Context())
				if err == nil || !strings.Contains(err.Error(), "synthetic") || !strings.Contains(err.Error(), "permission denied") {
					t.Fatal("save/source failure hidden", err)
				}
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("failed save changed raw job/History/queue")
				}
				assertAuditOutputBytes(t, s, j, bytes)
			}
			if _, err := s.db.Exec("DROP TRIGGER refuse_unreadable_hold"); err != nil {
				t.Fatal(err)
			}
			_, err := s.Scan(t.Context())
			assertUnreadableSourceDiagnostic(t, s, err)
			assertAuditHold(t, s, j, before, j.Owned[1].Path)
			assertAuditOutputBytes(t, s, j, bytes)
			checkSource()
		})
	}
}

func TestDiscoveryOutputUnreadableSourceOutputErrors(t *testing.T) {
	for _, change := range []string{"unreadable-only", "unreadable-audio-missing-lyric", "changed-audio-unreadable-lyric", "changing-audio"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			bytes := outputBytes(t, s, j)
			checkSource := unreadableAuditSource(t, s, j)
			before := snapshotOutputReview(t, s, j.ID)
			unreadable := j.Owned[0].Path
			if change == "changed-audio-unreadable-lyric" {
				bytes[j.Owned[0].Path] = "external synthetic audio"
				if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
					t.Fatal(err)
				}
				unreadable = j.Owned[1].Path
			}
			if change == "unreadable-audio-missing-lyric" {
				if err := s.output.Remove(j.Owned[1].Path); err != nil {
					t.Fatal(err)
				}
				delete(bytes, j.Owned[1].Path)
			}
			if change == "changing-audio" {
				entered := false
				ctx := &outputPassContext{Context: t.Context(), target: filepath.Join(s.OutputPath, j.Owned[0].Path), action: func() {
					entered = true
					bytes[j.Owned[0].Path] = "actual write during owned audio hash"
					if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
						t.Error(err)
					}
				}}
				err := s.scanAbsentOutputPass(ctx)
				if !entered || err == nil || !strings.Contains(err.Error(), "changed during scan") || !strings.Contains(err.Error(), "SOURCE") {
					t.Fatal("unstable output or source failure hidden", entered, err)
				}
			} else {
				path := filepath.Join(s.OutputPath, unreadable)
				if err := os.Chmod(path, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
				if f, err := os.Open(path); err == nil {
					f.Close()
					t.Fatal("output is not genuinely unreadable")
				} else if !errors.Is(err, fs.ErrPermission) {
					t.Fatal(err)
				}
				_, err := s.Scan(t.Context())
				assertUnreadableSourceDiagnostic(t, s, err)
				if !strings.Contains(err.Error(), "cannot assess owned output") || !strings.Contains(err.Error(), unreadable) {
					t.Fatal("separate output read diagnostic hidden", err)
				}
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if change == "unreadable-only" || change == "changing-audio" {
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("read failure alone caused false output hold")
				}
			} else {
				path := j.Owned[0].Path
				if change == "unreadable-audio-missing-lyric" {
					path = j.Owned[1].Path
				}
				assertAuditHold(t, s, j, before, path)
			}
			assertAuditOutputBytes(t, s, j, bytes)
			checkSource()
		})
	}
}

func TestDiscoveryOutputUnreadableSourceOwnershipGuards(t *testing.T) {
	for _, invalid := range []string{"hash", "path", "unicode", "duplicate"} {
		for _, index := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/%d", invalid, index), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := outputAuditPublication(t, s, false)
				bytes := outputBytes(t, s, j)
				checkSource := unreadableAuditSource(t, s, j)
				// Keep unrelated raw evidence, including an integer beyond float precision.
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FutureDecision',json('{"large":9007199254740993}')) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
				key := fmt.Sprintf("$.Owned[%d].Hash", index)
				value := "invalid saved digest"
				if invalid == "path" {
					key = fmt.Sprintf("$.Owned[%d].Path", index)
					value = "library/../unsafe.m4a"
				}
				if invalid == "unicode" || invalid == "duplicate" {
					var raw string
					if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
						t.Fatal(err)
					}
					path, _ := json.Marshal(j.Owned[index].Path)
					needle := `"Path":` + string(path)
					replacement := `"Path":"library/bad\ud800.m4a"`
					if invalid == "duplicate" {
						replacement = needle + `,"pAtH":` + string(path)
					}
					raw = strings.Replace(raw, needle, replacement, 1)
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
						t.Fatal(err)
					}
				} else if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,?,?) WHERE id=?", key, value, j.ID); err != nil {
					t.Fatal(err)
				}
				missing := j.Owned[1-index].Path
				if err := s.output.Remove(missing); err != nil {
					t.Fatal(err)
				}
				delete(bytes, missing)
				before := snapshotOutputReview(t, s, j.ID)
				for range 2 {
					_, err := s.Scan(t.Context())
					assertUnreadableSourceDiagnostic(t, s, err)
					if !strings.Contains(err.Error(), "saved ownership evidence") {
						t.Fatal("whole-set ownership error hidden by source error", err)
					}
					if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
						t.Fatal("invalid complete set allowed false hold/raw/History/queue change")
					}
				}
				assertAuditOutputBytes(t, s, j, bytes)
				checkSource()
			})
		}
	}
}

func TestDiscoveryOutputUnreadableSourceInaccessibleParentRemainsUnknown(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	bytes := outputBytes(t, s, j)
	sourceBytes, err := s.input.ReadFile(j.Source)
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Fatal("permission regressions require a non-root runtime")
	}
	parent := filepath.Join(s.InputPath, filepath.Dir(j.Source))
	if err := os.Chmod(parent, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	if _, err := os.Lstat(filepath.Join(s.InputPath, j.Source)); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("source parent is not genuinely inaccessible", err)
	}
	if source, err := s.outputSourceCheck(t.Context(), j.Source); source.state != outputSourceBlocked || source.witness == nil || !errors.Is(err, fs.ErrPermission) {
		t.Fatal("source state should remain blocked and unknown", source.state, err)
	}
	if err := s.output.Remove(j.Owned[1].Path); err != nil {
		t.Fatal(err)
	}
	delete(bytes, j.Owned[1].Path)
	before := snapshotOutputReview(t, s, j.ID)
	_, err = s.Scan(t.Context())
	if err == nil || !strings.Contains(err.Error(), "SOURCE") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatal("source error not visible", err)
	}
	assertAuditHold(t, s, j, before, j.Owned[1].Path)
	assertAuditOutputBytes(t, s, j, bytes)
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	b, err := s.input.ReadFile(j.Source)
	if err != nil || string(b) != string(sourceBytes) {
		t.Fatal("inaccessible source bytes changed", err)
	}
}

func TestDiscoveryOutputReadableSourceStaysWithOrdinaryDiscovery(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	bytes := outputBytes(t, s, j)
	// A permission failure would expose any accidental output read by this pass.
	path := filepath.Join(s.OutputPath, j.Owned[0].Path)
	if os.Geteuid() == 0 {
		t.Fatal("permission regressions require a non-root runtime")
	}
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	before := snapshotOutputReview(t, s, j.ID)
	if err := s.scanAbsentOutputPass(t.Context()); err != nil {
		t.Fatal("independent pass assessed readable source output", err)
	}
	if o := s.Discovery().Outputs; o.Errors != 0 || o.State != "complete" {
		t.Fatal("readable source entered independent check", o)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("readable-source audit changed job/History/queue")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	assertAuditOutputBytes(t, s, j, bytes)
}

func TestDiscoveryOutputDeniedAncestorIntegrity(t *testing.T) {
	for _, state := range []string{"published", "skipped"} {
		for _, change := range []string{"missing", "changed", "intact"} {
			t.Run(state+"/"+change, func(t *testing.T) {
				if os.Geteuid() == 0 {
					t.Fatal("non-root required")
				}
				s, _ := testStore(t)
				defer s.Close()
				j := outputAuditPublication(t, s, state == "skipped")
				sourcePath := filepath.Join(s.InputPath, j.Source)
				sourceBytes, err := os.ReadFile(sourcePath)
				if err != nil {
					t.Fatal(err)
				}
				parent := filepath.Dir(sourcePath)
				if err := os.Chmod(parent, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
				if f, err := openRegular(s.input, j.Source); !errors.Is(err, fs.ErrPermission) {
					if f != nil {
						f.Close()
					}
					t.Fatal("need real permission error", err)
				}
				bytes := outputBytes(t, s, j)
				path := j.Owned[0].Path
				switch change {
				case "missing":
					if err := s.output.Remove(path); err != nil {
						t.Fatal(err)
					}
					delete(bytes, path)
				case "changed":
					bytes[path] = "synthetic external edit"
					if err := s.output.WriteFile(path, []byte(bytes[path]), 0600); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FutureDecision',json('{"large":9007199254740993}')) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
				before := snapshotOutputReview(t, s, j.ID)
				_, err = s.Scan(t.Context())
				assertUnreadableSourceDiagnostic(t, s, err)
				if change == "intact" {
					if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
						t.Fatal("intact output changed job")
					}
				} else {
					assertAuditHold(t, s, j, before, path)
				}
				assertAuditOutputBytes(t, s, j, bytes)
				if err := os.Chmod(parent, 0700); err != nil {
					t.Fatal(err)
				}
				after, err := os.ReadFile(sourcePath)
				if err != nil || string(after) != string(sourceBytes) {
					t.Fatal("source bytes changed", err)
				}
			})
		}
	}
}

func TestDiscoveryOutputDeniedAncestorInterleavings(t *testing.T) {
	for _, change := range []string{"source-readable", "ancestor-replaced", "ancestor-symlink", "upper-parent-changed", "output", "raw", "queued", "ownership", "cancel"} {
		t.Run(change, func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Fatal("non-root required")
			}
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			sourcePath := filepath.Join(s.InputPath, j.Source)
			parent := filepath.Dir(sourcePath)
			sourceBytes, err := os.ReadFile(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(parent, 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0700); _ = os.Chmod(parent+".original", 0700) })
			bytes := outputBytes(t, s, j)
			bytes[j.Owned[0].Path] = "synthetic external edit"
			if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
				t.Fatal(err)
			}
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := snapshotOutputReview(t, s, j.ID)
			entered := false
			ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() {
				entered = true
				switch change {
				case "source-readable":
					if err := os.Chmod(parent, 0700); err != nil {
						t.Error(err)
					}
				case "ancestor-replaced", "ancestor-symlink":
					if err := os.Rename(parent, parent+".original"); err != nil {
						t.Error(err)
					}
					if change == "ancestor-replaced" {
						if err := os.Mkdir(parent, 0000); err != nil {
							t.Error(err)
						}
					} else if err := os.Symlink("Album.original", parent); err != nil {
						t.Error(err)
					}
				case "upper-parent-changed":
					if err := os.Chmod(filepath.Dir(parent), 0711); err != nil {
						t.Error(err)
					}
				case "output":
					bytes[j.Owned[0].Path] = "a later synthetic edit"
					if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
						t.Error(err)
					}
				case "raw", "queued", "ownership":
					query := `UPDATE jobs SET body=json_set(body,'$.FutureDecision','concurrent') WHERE id=?`
					if change == "queued" {
						query = `UPDATE jobs SET body=json_set(body,'$.State','queued') WHERE id=?`
					}
					if change == "ownership" {
						query = `UPDATE jobs SET body=json_set(body,'$.Owned[0].External',json('true')) WHERE id=?`
					}
					s.mu.Lock()
					_, err := s.db.Exec(query, j.ID)
					s.mu.Unlock()
					if err != nil {
						t.Error(err)
					}
				case "cancel":
					cancel()
				}
				want = snapshotOutputReview(t, s, j.ID)
			}}
			err = s.scanAbsentOutputPass(ctx)
			if !entered || err == nil || !strings.Contains(err.Error(), "SOURCE") {
				t.Fatal("stale evidence or source diagnostic lost", entered, err)
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost", err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, want) {
				t.Fatal("stale hold changed protected records")
			}
			assertAuditOutputBytes(t, s, j, bytes)
			if change == "ancestor-replaced" || change == "ancestor-symlink" {
				parent += ".original"
			}
			if err := os.Chmod(parent, 0700); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(filepath.Join(parent, filepath.Base(sourcePath)))
			if err != nil || string(after) != string(sourceBytes) {
				t.Fatal("source bytes changed", err)
			}
		})
	}
}

func TestDiscoveryOutputDeniedAncestorMalformedOwnership(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	parent := filepath.Dir(filepath.Join(s.InputPath, j.Source))
	if err := os.Chmod(parent, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	bytes := outputBytes(t, s, j)
	if err := s.output.Remove(j.Owned[0].Path); err != nil {
		t.Fatal(err)
	}
	delete(bytes, j.Owned[0].Path)
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Owned[0].Hash','bad') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	_, err := s.Scan(t.Context())
	if err == nil || !strings.Contains(err.Error(), "SOURCE") || !strings.Contains(err.Error(), "OUTPUT") {
		t.Fatal("missing source or ownership diagnostic", err)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Fatal("malformed ownership changed protected records")
	}
	assertAuditOutputBytes(t, s, j, bytes)
}
