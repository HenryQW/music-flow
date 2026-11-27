package flow

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Publication retires every old path absent from the new set. A journal that
// lost its new entries or its prior ownership must hold before any file moves.
func TestRecoveryRefusesIncompleteJournal(t *testing.T) {
	for _, fault := range []string{"empty-new", "missing-old", "unowned-file", "external-marker"} {
		t.Run(fault, func(t *testing.T) {
			s, _, j := recoveryFixture(t, true)
			defer s.Close()
			if fault == "empty-new" {
				j.Pending.New = []NewFile{}
			} else {
				// Clean staged audio passes the identifier check and reaches publication.
				stage := j.Pending.New[0].Stage
				data := audio(t, metadata().Tags)
				if e := s.output.WriteFile(stage, []byte(data), 0600); e != nil {
					t.Fatal(e)
				}
				j.Pending.New[0].Hash = digestText(data)
				j.Pending.Old = slices.Clone(j.Owned)
				switch fault {
				case "missing-old":
					j.Pending.Old = j.Pending.Old[:1]
				case "unowned-file":
					j.Pending.Old = append(j.Pending.Old, OwnedFile{Path: "library/unrelated", Hash: digestText("keep unrelated bytes")})
				case "external-marker":
					j.Pending.Old[0].External = false
				}
			}
			j.State = "queued"
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			if e := s.SetSettings(0, false); e != nil {
				t.Fatal(e)
			}
			before := recoveryFiles(t, s)
			if _, e := s.ProcessOne(context.Background()); e != nil {
				t.Fatal(e)
			}
			got := mustJob(t, s)
			if got.State != "held" || got.Pending == nil || !reflect.DeepEqual(got.Owned, j.Owned) {
				t.Fatalf("incomplete journal published: %s %s", got.State, got.Message)
			}
			if !reflect.DeepEqual(recoveryFiles(t, s), before) {
				t.Fatal("incomplete journal changed published or staged files")
			}
		})
	}
}

// Sparse padding exercises the staged audio limit without encoding four hours of audio.
func TestOversizedStagedAudioDoesNotBlockQueue(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatalf("scan %d: %v", n, err)
	}
	approve := func(j Job) {
		t.Helper()
		if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic listening check.", false, false, false, true, j.Profile); err != nil {
			t.Fatal(err)
		}
	}
	first := mustJob(t, s)
	approve(first)
	var oversized bool
	ctx := context.WithValue(t.Context(), hashObservationKey{}, func(root *os.Root, path string, _ fs.FileInfo) {
		if root != s.input || path != first.Source || oversized {
			return
		}
		// The source recheck follows the completed render and precedes staging.
		stages, err := filepath.Glob(filepath.Join(s.OutputPath, ".staging", "job-*", "audio.*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(stages) == 1 {
			if err = os.Truncate(stages[0], maxScanFileBytes+1); err != nil {
				t.Fatal(err)
			}
			oversized = true
		}
	})
	if ran, err := s.ProcessOne(ctx); !ran || err != nil {
		t.Fatalf("process %v: %v", ran, err)
	}
	got := mustJob(t, s)
	if !oversized || got.State != "held" || got.Pending != nil || len(got.Owned) != 0 || !strings.Contains(got.Message, "512 MiB") {
		t.Fatalf("oversized stage: state=%s pending=%v message=%s", got.State, got.Pending != nil, got.Message)
	}
	data, err := s.input.ReadFile(first.Source)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.input.WriteFile("second.flac", data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	second, err := s.sourceJob("second.flac")
	if err != nil {
		t.Fatal(err)
	}
	approve(second)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("next job ran=%v: %v", ran, err)
	}
	second, err = s.Get(second.ID)
	if err != nil || second.State != "published" {
		t.Fatalf("next job: %s %s: %v", second.State, second.Message, err)
	}
}
