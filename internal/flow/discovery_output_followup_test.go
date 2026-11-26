package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDiscoveryOutputFollowupSourceReplacement(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	for _, state := range []string{"absent", "denied"} {
		for _, target := range []string{"root", "parent"} {
			t.Run(state+"/"+target, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := outputAuditPublication(t, s, false)
				sourcePath := filepath.Join(s.InputPath, j.Source)
				sourceBytes, err := os.ReadFile(sourcePath)
				if err != nil {
					t.Fatal(err)
				}
				outputs := outputBytes(t, s, j)
				if state == "absent" {
					if err := os.Remove(sourcePath); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Chmod(sourcePath, 0000); err != nil {
					t.Fatal(err)
				}
				if err := s.output.Remove(j.Owned[0].Path); err != nil {
					t.Fatal(err)
				}
				delete(outputs, j.Owned[0].Path)
				original := s.InputPath
				rel := j.Source
				if target == "parent" {
					original = filepath.Dir(sourcePath)
					rel = filepath.Base(sourcePath)
				}
				fresh := original + ".replacement"
				if err := os.MkdirAll(filepath.Join(fresh, filepath.Dir(rel)), 0700); err != nil {
					t.Fatal(err)
				}
				replacement := []byte("readable replacement synthetic source")
				if target == "parent" && state == "denied" {
					if err := os.Link(sourcePath, filepath.Join(fresh, rel)); err != nil {
						t.Fatal(err)
					}
				} else if target != "parent" || state != "absent" {
					if err := os.WriteFile(filepath.Join(fresh, rel), replacement, 0600); err != nil {
						t.Fatal(err)
					}
				}
				before := snapshotOutputReview(t, s, j.ID)
				entered := false
				ctx := &outputPassContext{Context: t.Context(), target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() {
					entered = true
					if err := os.Rename(original, original+".original"); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(fresh, original); err != nil {
						t.Fatal(err)
					}
				}}
				err = s.scanAbsentOutput(ctx, j, before.Raw)
				if !entered || err == nil || !strings.Contains(err.Error(), "discarded") {
					t.Errorf("replacement admitted stale source: %v %v", entered, err)
				}
				if state == "denied" && !errors.Is(err, fs.ErrPermission) {
					t.Error("source denial diagnostic lost", err)
				}
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Error("stale source changed job, history or queue")
				}
				if target == "root" {
					got, readErr := os.ReadFile(filepath.Join(original, rel))
					if readErr != nil || string(got) != string(replacement) {
						t.Error("replacement bytes changed", readErr)
					}
				} else if state == "absent" {
					if _, err := os.Stat(filepath.Join(original, rel)); !errors.Is(err, fs.ErrNotExist) {
						t.Error("replacement absence changed", err)
					}
				} else {
					info, err := os.Stat(filepath.Join(original, rel))
					if err != nil || info.Mode().Perm() != 0000 {
						t.Error("replacement denial changed", err)
					}
				}
				if err := os.Rename(original, fresh); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(original+".original", original); err != nil {
					t.Fatal(err)
				}
				if state == "denied" {
					if err := os.Chmod(sourcePath, 0600); err != nil {
						t.Fatal(err)
					}
					got, err := os.ReadFile(sourcePath)
					if err != nil || string(got) != string(sourceBytes) {
						t.Error("source bytes changed", err)
					}
				} else if _, err := os.Stat(sourcePath); !errors.Is(err, fs.ErrNotExist) {
					t.Error("absent source reappeared", err)
				}
				assertAuditOutputBytes(t, s, j, outputs)
			})
		}
	}
}

type followupOutputFailureContext struct {
	context.Context
	calls  int
	action func()
}

func (c *followupOutputFailureContext) Err() error {
	pc, _, _, _ := runtime.Caller(1)
	if f := runtime.FuncForPC(pc); f != nil && strings.HasSuffix(f.Name(), ".(*Store).absentOutputEvidence") {
		c.calls++
		if c.calls == 3 {
			c.action()
		}
	}
	return c.Context.Err()
}

func TestDiscoveryOutputFollowupHashAndDirectoryErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	p := filepath.Join(s.OutputPath, j.Owned[0].Path)
	original, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(p, p+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(p)+".original", p); err != nil {
		t.Fatal(err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	entered := false
	ctx := &followupOutputFailureContext{Context: t.Context(), action: func() {
		entered = true
		if err := os.Chmod(s.OutputPath, 0000); err != nil {
			t.Fatal(err)
		}
	}}
	evidence, err := s.absentOutputEvidence(ctx, j.Owned[:1])
	if err := os.Chmod(s.OutputPath, 0700); err != nil {
		t.Fatal(err)
	}
	if !entered || evidence != nil || !errors.Is(err, unix.ELOOP) || !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "output directory changed") {
		t.Errorf("lost file or directory error, or claimed unproven change: entered=%v evidence=%v err=%v", entered, evidence, err)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Error("error changed saved job, history or queue")
	}
	got, readErr := os.ReadFile(p + ".original")
	if readErr != nil || string(got) != string(original) {
		t.Error("output bytes changed", readErr)
	}
}

func TestOutputAuditCancellationPreservesObservedErrors(t *testing.T) {
	prior := errors.New("earlier output error")
	parent := errors.New("parent check failed")
	closeCause := errors.New("close failed")
	closeErr := scanHashCloseError{closeCause}
	unobserved := errors.New("unobserved error")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name     string
		observed []error
		want     []error
	}{
		{"first parent", []error{prior, parent}, []error{prior, parent}},
		{"hash close and missing", []error{prior, errors.Join(fs.ErrNotExist, closeErr)}, []error{prior, fs.ErrNotExist, closeCause}},
		{"final parent", []error{prior, closeErr, parent}, []error{prior, closeCause, parent}},
		{"cancellation alone", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := outputAuditCancellation(ctx.Err(), tc.observed...)
			if !errors.Is(got, context.Canceled) {
				t.Errorf("cancellation lost: %v", got)
			}
			for _, cause := range tc.want {
				if !errors.Is(got, cause) {
					t.Errorf("observed cause %v lost: %v", cause, got)
				}
			}
			if errors.Is(got, unobserved) {
				t.Error("invented an unobserved error")
			}
			if len(tc.observed) == 0 && got.Error() != context.Canceled.Error() {
				t.Errorf("unexpected diagnostic: %v", got)
			}
		})
	}
	if got := outputAuditCancellation(context.Background().Err(), prior); got != nil {
		t.Errorf("uncancelled context returned an error: %v", got)
	}
}

func TestDiscoveryOutputCancellationDiscardsEvidence(t *testing.T) {
	for _, first := range []string{"unreadable", "missing"} {
		t.Run(first, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			source, err := s.input.ReadFile(j.Source)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.OutputPath, j.Owned[0].Path)
			firstBytes, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			secondBytes, err := s.output.ReadFile(j.Owned[1].Path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path, path+".original"); err != nil {
				t.Fatal(err)
			}
			if first == "unreadable" {
				if err := os.Symlink(filepath.Base(path)+".original", path); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			entered := false
			ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() { entered = true; cancel() }}
			evidence, err := s.absentOutputEvidence(ctx, j.Owned)
			if !entered || evidence != nil || !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation retained evidence: %v, %v, %v", entered, evidence, err)
			}
			if first == "unreadable" && !errors.Is(err, unix.ELOOP) {
				t.Errorf("earlier file error lost: %v", err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
				t.Error("cancellation changed job, history or queue")
			}
			if got, err := os.ReadFile(path + ".original"); err != nil || string(got) != string(firstBytes) {
				t.Error("first output bytes changed", err)
			}
			if got, err := s.output.ReadFile(j.Owned[1].Path); err != nil || string(got) != string(secondBytes) {
				t.Error("second output bytes changed", err)
			}
			if got, err := s.input.ReadFile(j.Source); err != nil || string(got) != string(source) {
				t.Error("source bytes changed", err)
			}
		})
	}
}

func TestDiscoveryOutputCancellationPreservesMultipleErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	s, _ := testStore(t)
	defer s.Close()
	j := outputAuditPublication(t, s, false)
	source, err := s.input.ReadFile(j.Source)
	if err != nil {
		t.Fatal(err)
	}
	outputs := outputBytes(t, s, j)
	third := j.Owned[1]
	third.Path += ".extra"
	if err := s.output.WriteFile(third.Path, []byte(outputs[j.Owned[1].Path]), 0600); err != nil {
		t.Fatal(err)
	}
	outputs[third.Path] = outputs[j.Owned[1].Path]
	j.Owned = append(j.Owned, third)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.input.Rename(j.Source, j.Source+".original"); err != nil {
		t.Fatal(err)
	}
	firstPath := filepath.Join(s.OutputPath, j.Owned[0].Path)
	if err := os.Rename(firstPath, firstPath+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(firstPath)+".original", firstPath); err != nil {
		t.Fatal(err)
	}
	secondPath := filepath.Join(s.OutputPath, j.Owned[1].Path)
	if err := os.Chmod(secondPath, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secondPath, 0600) })
	before := snapshotOutputReview(t, s, j.ID)
	base, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := false
	ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, third.Path), action: func() { entered = true; cancel() }}
	err = s.scanAbsentOutput(ctx, j, before.Raw)
	if !entered || !errors.Is(err, context.Canceled) || !errors.Is(err, unix.ELOOP) || !errors.Is(err, fs.ErrPermission) {
		t.Errorf("cancellation lost observed errors: entered=%v err=%v", entered, err)
	}
	if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
		t.Error("cancellation changed job, history or queue")
	}
	if got, err := os.ReadFile(firstPath + ".original"); err != nil || string(got) != outputs[j.Owned[0].Path] {
		t.Error("first output changed", err)
	}
	if err := os.Chmod(secondPath, 0600); err != nil {
		t.Fatal(err)
	}
	for _, file := range j.Owned[1:] {
		if got, err := s.output.ReadFile(file.Path); err != nil || string(got) != outputs[file.Path] {
			t.Error("output changed", file.Path, err)
		}
	}
	if got, err := s.input.ReadFile(j.Source + ".original"); err != nil || string(got) != string(source) {
		t.Error("source changed", err)
	}
}

func TestOutputAuditDiagnosticsAreBounded(t *testing.T) {
	var got outputAuditDiagnostics
	causes := make([]error, maxOutputAuditDiagnostics+2)
	for i := range causes {
		causes[i] = fmt.Errorf("output error %d", i)
		got.add(causes[i])
	}
	for _, cause := range causes[:maxOutputAuditDiagnostics] {
		if !errors.Is(got.result, cause) {
			t.Errorf("lost retained cause: %v", cause)
		}
	}
	if !errors.Is(got.result, errOutputAuditDiagnosticsOmitted) {
		t.Error("missing diagnostic truncation signal")
	}
	for _, cause := range causes[maxOutputAuditDiagnostics:] {
		if errors.Is(got.result, cause) {
			t.Errorf("retained error beyond limit: %v", cause)
		}
	}
}
