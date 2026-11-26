package flow

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestWAVLegacyRedeliveryPreservesEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, problem string
		held          bool
	}{
		{"old-cleanup", "old; remove private scan directory: retained evidence", true},
		{"unsupported", oldWAVProblem, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := filepath.Join(s.InputPath, "legacy.wav")
			if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "pcm_s16le", src); err != nil {
				t.Fatal(err)
			}
			before, err := fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			recordReport(t, s, "/reported/legacy.wav")
			if _, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_set(body,'$.State','unsupported','$.Problem',?,'$.FutureEvidence',json_object('keep',42))`, tc.problem); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			old := hintStatus(t, s).Hints[0]
			recordReport(t, s, "/reported/legacy.wav")
			got := hintStatus(t, s).Hints[0]
			if got.ID != old.ID || got.Revision != old.Revision+1 || got.Prefix != old.Prefix || got.Relative != old.Relative || got.ReportedPath != old.ReportedPath {
				t.Fatal("redelivery changed identity or mapping", got)
			}
			if err := s.LidarrAction(old.ID, old.Revision, "retry"); err == nil {
				t.Fatal("stale manual decision accepted")
			}
			if tc.held {
				if got.State != "error" || got.Problem != tc.problem || got.InspectionFailure != tc.problem {
					t.Fatal("redelivery lost cleanup hold", got)
				}
			} else if got.State != "pending" || got.PriorUnsupportedProblem != tc.problem {
				t.Fatal("redelivery lost unsupported evidence", got)
			}
			if err := s.drainLidarrHints(t.Context()); err != nil {
				t.Fatal(err)
			}
			got = hintStatus(t, s).Hints[0]
			if tc.held {
				if got.State != "error" || got.InspectionFailure != tc.problem {
					t.Fatal("drain lost cleanup hold", got)
				}
				if jobs, err := s.List(); err != nil || len(jobs) != 0 {
					t.Fatal("held report created job", jobs, err)
				}
			} else {
				if got.State != "observed" || got.PriorUnsupportedProblem != tc.problem {
					t.Fatal("inspection lost unsupported evidence", got)
				}
				job := mustJob(t, s)
				if job.State != "review" || job.Approved != nil || job.Lookup != nil || job.AcoustID != nil {
					t.Fatal("redelivery bypassed review", job.State)
				}
			}
			var raw string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=?", old.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &fields); err != nil || string(fields["FutureEvidence"]) != `{"keep":42}` {
				t.Fatal("unknown evidence lost", raw, err)
			}
			after, err := fileHash(src)
			if err != nil || before != after {
				t.Fatal("source changed", err)
			}
		})
	}
}
