package flow

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLidarrActiveInspectionDismissal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("cleanup permission check requires a non-root user")
	}
	for _, outcome := range []string{"cleanup failure", "success", "cancellation"} {
		t.Run(outcome, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			source(t, s, "flac")
			const path = "/reported/Artist/Album/03 Track.flac"
			recordReport(t, s, path, "/reported/other.flac")
			initial := hintStatus(t, s).Hints
			entered, release := holdScanInspection(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- s.drainLidarrHints(ctx) }()
			waitFor(t, entered)
			defer release()

			// A later delivery keeps the same report ID while inspection runs.
			if outcome == "cleanup failure" {
				recordReport(t, s, path)
			}
			var active, other LidarrHint
			for _, h := range hintStatus(t, s).Hints {
				if h.ReportedPath == path {
					active = h
				} else {
					other = h
				}
			}
			if active.ID != initial[0].ID || (outcome == "cleanup failure" && active.Revision == initial[0].Revision) {
				t.Fatalf("unexpected report ID or revision: %+v", active)
			}
			if err := s.LidarrAction(other.ID, other.Revision, "dismiss"); err != nil {
				t.Errorf("unrelated report dismissal failed: %v", err)
			}
			if err := s.LidarrAction(active.ID, active.Revision, "dismiss"); err == nil {
				t.Error("active report dismissal succeeded before cleanup")
			}

			staging := filepath.Join(s.OutputPath, ".staging")
			if outcome == "cleanup failure" {
				if err := os.Chmod(staging, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(staging, 0700)
			}
			if outcome == "cancellation" {
				cancel()
			}
			release()
			if err := <-done; outcome == "cleanup failure" {
				if !errors.Is(err, errScanHeld) {
					t.Errorf("cleanup failure did not hold scan: %v", err)
				}
			} else if err != nil {
				t.Errorf("inspection failed: %v", err)
			}
			hints := hintStatus(t, s).Hints
			if len(hints) != 1 {
				t.Fatalf("active report was lost: %+v", hints)
			}
			got := hints[0]
			if outcome == "cleanup failure" && (got.State != "error" || !strings.Contains(got.InspectionFailure, "remove private scan directory")) {
				t.Errorf("cleanup failure was not persisted: %+v", got)
			}
			if outcome == "success" && got.State != "observed" {
				t.Errorf("successful inspection was not recorded: %+v", got)
			}
			if outcome == "cancellation" && got.State != "deferred" {
				t.Errorf("cancelled inspection was not deferred: %+v", got)
			}
			if outcome == "cleanup failure" {
				if err := s.LidarrAction(got.ID, got.Revision, "dismiss"); err == nil {
					t.Fatal("dismissed unresolved cleanup")
				}
				recovery, err := s.ScanRecovery()
				if err != nil || len(recovery.Intents) != 1 {
					t.Fatalf("recovery: %+v %v", recovery, err)
				}
				_, preview, err := s.PreviewScanIntent(recovery.Intents[0].ID)
				if err != nil {
					t.Fatal(err)
				}
				if err = s.AcknowledgeScanPreview(preview, true); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.LidarrAction(got.ID, got.Revision, "dismiss"); err != nil {
				t.Errorf("dismissal after inspection failed: %v", err)
			}
		})
	}
}
