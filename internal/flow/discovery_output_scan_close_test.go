package flow

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"strings"
	"testing"
)

func TestClassifyScannedOutputCloseFailure(t *testing.T) {
	file := OwnedFile{Path: "album/track.m4a", Hash: "saved hash"}
	closeCause := errors.New("close failed")
	closeErr := scanHashCloseError{closeCause}
	for _, err := range []error{closeErr, errors.Join(fs.ErrNotExist, context.Canceled, fmt.Errorf("wrapped: %w", closeErr))} {
		hold, inconclusive := classifyScannedOutput(file, "", err)
		if hold != nil || !errors.Is(inconclusive, closeCause) {
			t.Errorf("close failure must be inconclusive: hold=%v err=%v", hold, inconclusive)
		}
		if errors.Is(err, context.Canceled) && (!errors.Is(inconclusive, context.Canceled) || !errors.Is(inconclusive, fs.ErrNotExist)) {
			t.Errorf("lost joined error causes: %v", inconclusive)
		}
	}
	if hold, inconclusive := classifyScannedOutput(file, "", fs.ErrNotExist); !errors.Is(hold, fs.ErrNotExist) || inconclusive != nil {
		t.Errorf("missing output must keep its hold: %v, %v", hold, inconclusive)
	}
	if hold, inconclusive := classifyScannedOutput(file, "different hash", nil); hold == nil || !strings.Contains(hold.Error(), file.Path) || inconclusive != nil {
		t.Errorf("changed output must keep its hold: %v, %v", hold, inconclusive)
	}
	if hold, inconclusive := classifyScannedOutput(file, file.Hash, nil); hold != nil || inconclusive != nil {
		t.Errorf("unchanged output must remain clear: %v, %v", hold, inconclusive)
	}
}

func TestDiscoverySourceScanOwnedOutput(t *testing.T) {
	for _, change := range []string{"unchanged", "missing", "modified"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := outputAuditPublication(t, s, false)
			source, err := s.input.ReadFile(j.Source)
			if err != nil {
				t.Fatal(err)
			}
			outputs := outputBytes(t, s, j)
			path := j.Owned[0].Path
			switch change {
			case "missing":
				if err := s.output.Remove(path); err != nil {
					t.Fatal(err)
				}
				delete(outputs, path)
			case "modified":
				outputs[path] = "synthetic external change"
				if err := s.output.WriteFile(path, []byte(outputs[path]), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			if _, err := s.scanFile(t.Context(), j.Source, ".flac"); err != nil {
				t.Fatal(err)
			}
			if change == "unchanged" {
				if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
					t.Fatal("unchanged output changed job, history or queue")
				}
			} else if got, err := s.sourceJob(j.Source); err != nil || got.State != "held" {
				t.Fatalf("%s output did not hold: %v %v", change, got.State, err)
			}
			if got, err := s.input.ReadFile(j.Source); err != nil || string(got) != string(source) {
				t.Fatal("source bytes changed", err)
			}
			assertAuditOutputBytes(t, s, j, outputs)
		})
	}
}
