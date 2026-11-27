package flow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSourceIntegrityHoldsPreviousOutput(t *testing.T) {
	for _, name := range []string{"track.m4a", "changed missing collision.m4a", "different.m4a", "oversized.m4a", "cancelled.m4a"} {
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "m4a")
			if e := os.Rename(src, filepath.Join(s.InputPath, name)); e != nil {
				t.Fatal(e)
			}
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			old := j
			if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
			switch name {
			case "different.m4a":
				if e := s.input.WriteFile(name, []byte("unapproved source"), 0600); e != nil {
					t.Fatal(e)
				}
			case "oversized.m4a":
				if e := os.Truncate(filepath.Join(s.InputPath, name), (512<<20)+1); e != nil {
					t.Fatal(e)
				}
			default:
				if e := s.input.Remove(name); e != nil {
					t.Fatal(e)
				}
			}
			ctx := t.Context()
			if name == "cancelled.m4a" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if ran, e := s.ProcessOne(ctx); !ran || e != nil {
				t.Fatalf("ran=%v error=%v", ran, e)
			}
			j = mustJob(t, s)
			if name == "cancelled.m4a" {
				// Cancellation now stops the earlier owned-output hash. The
				// next live attempt must still hold the actual missing source.
				if j.State != "queued" || j.Pending != nil || !reflect.DeepEqual(j.Owned, old.Owned) || !reflect.DeepEqual(j.Approved, old.Approved) {
					t.Fatal("early shutdown changed approval, ownership or journal")
				}
				if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
					t.Fatal("fresh source check did not run", ran, e)
				}
				j = mustJob(t, s)
			}
			if j.State != "held" || j.Pending != nil || !strings.HasPrefix(j.Message, "Source copy: ") ||
				!reflect.DeepEqual(j.Owned, old.Owned) || !reflect.DeepEqual(j.Approved, old.Approved) {
				t.Fatalf("source integrity failure changed state, approval or ownership: %+v", j)
			}
			if name == "cancelled.m4a" {
				_, cause := rootHash(s.input, name)
				if cause == nil || !strings.Contains(j.Message, cause.Error()) {
					t.Fatalf("cancellation lost the missing-source cause: %s", j.Message)
				}
			}
			message := j.Message
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.State != "held" || j.Message != message || s.Action(j.ID, j.Revision, "retry") == nil {
				t.Fatal("restart or retry released a source integrity hold")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatalf("source integrity hold ran after restart: ran=%v error=%v", ran, e)
			}
			if e := checkOwned(s.output, old.Owned); e != nil {
				t.Fatal("previous output changed:", e)
			}
		})
	}
}

func TestTechnicalDiagnosticKeepsFailedJournal(t *testing.T) {
	for _, fault := range []string{"inspection", "snapshot-read"} {
		t.Run(fault, func(t *testing.T) {
			s, _, j := recoveryFixture(t, true)
			defer s.Close()
			before := recoveryFiles(t, s)
			want := "changed missing collision.m4a"
			if fault == "inspection" {
				defer func(f func(string) (Metadata, error)) { inspectStaged = f }(inspectStaged)
				inspectStaged = func(string) (Metadata, error) {
					return Metadata{}, fmt.Errorf("technical inspection failed: %w", &os.PathError{Op: "read", Path: want, Err: os.ErrPermission})
				}
			} else {
				if e := s.output.Close(); e != nil {
					t.Fatal(e)
				}
				want = "closed"
			}
			if e := s.SetSettings(0, false); e != nil {
				t.Fatal(e)
			}
			if e := s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			got := runJob(t, s)
			if got.State != "failed" || !strings.Contains(got.Message, want) || !reflect.DeepEqual(got.Pending, j.Pending) || !reflect.DeepEqual(got.Owned, j.Owned) {
				t.Fatalf("technical diagnostic changed classification or journal: %+v", got)
			}
			if !reflect.DeepEqual(recoveryFiles(t, s), before) {
				t.Fatal("technical failure changed source, output or journal files")
			}
		})
	}
}

func TestUnsafePublicationPathsHold(t *testing.T) {
	for _, kind := range []string{"escape", "parent-link", "parent-file", "file-link", "directory"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			outside := filepath.Join(t.TempDir(), "track.m4a")
			if e := os.WriteFile(outside, []byte("unrelated bytes"), 0600); e != nil {
				t.Fatal(e)
			}
			path := "library/track.m4a"
			var e error
			switch kind {
			case "escape":
				path = outside
			case "parent-link":
				e = s.output.Symlink(filepath.Dir(outside), "library/linked")
				path = "library/linked/track.m4a"
			case "parent-file":
				e = s.output.WriteFile("library/parent", []byte("unrelated bytes"), 0600)
				path = "library/parent/track.m4a"
			case "file-link":
				e = s.output.Symlink(outside, path)
			case "directory":
				e = s.output.Mkdir(path, 0700)
			}
			if e != nil {
				t.Fatal(e)
			}
			m := metadata()
			if e = s.output.MkdirAll(".staging/job", 0700); e != nil {
				t.Fatal(e)
			}
			stage := ".staging/job/audio.m4a"
			data := audio(t, m.Tags)
			if e = s.output.WriteFile(stage, []byte(data), 0600); e != nil {
				t.Fatal(e)
			}
			journal := &Journal{Directory: ".staging/job", New: []NewFile{{Path: path, Stage: stage, Hash: digestText(data)}}}
			var hold safetyHold
			if e = preflight(s.output, *journal); !errors.As(e, &hold) {
				t.Fatalf("unsafe preflight was not held: %v", e)
			}
			const sourceName, sourceBytes = "track.m4a", "approved synthetic source"
			if e = s.input.WriteFile(sourceName, []byte(sourceBytes), 0600); e != nil {
				t.Fatal(e)
			}
			sourceHash := digestText(sourceBytes)
			j := Job{Source: sourceName, SourceHash: sourceHash, ApprovedSourceHash: sourceHash, Approved: &m, State: "queued", Pending: journal}
			if e = s.save(&j); e != nil {
				t.Fatal(e)
			}
			before := recoveryFiles(t, s)
			got := runJob(t, s)
			if got.State != "held" || !reflect.DeepEqual(got.Pending, journal) {
				t.Fatalf("unsafe publication was not held: %s %s", got.State, got.Message)
			}
			if !reflect.DeepEqual(recoveryFiles(t, s), before) {
				t.Fatal("unsafe publication changed files")
			}
			if b, e := os.ReadFile(outside); e != nil || string(b) != "unrelated bytes" {
				t.Fatal("unsafe publication changed outside bytes:", e)
			}
		})
	}
}
