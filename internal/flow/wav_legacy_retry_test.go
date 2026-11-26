package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oldWAVProblem = "Only .flac, .m4a and .mp3 can be inspected. This file was not read or queued."

func TestWAVLegacyReportRetryAfterRestart(t *testing.T) {
	for _, codec := range []string{"pcm_s16le", "adpcm_ima_wav"} {
		t.Run(codec, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := filepath.Join(s.InputPath, "legacy.WAV")
			if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", codec, src); err != nil {
				t.Fatal(err)
			}
			beforeHash, err := fileHash(src)
			if err != nil {
				t.Fatal(err)
			}
			recordReport(t, s, "/reported/legacy.WAV")
			if _, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_set(body,'$.State','unsupported','$.Problem',?,'$.SourceChangeFailures',2,'$.SourceChangeProblem','saved source changes','$.FutureEvidence',json_object('keep',42))`, oldWAVProblem); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			old := hintStatus(t, s).Hints[0]
			if old.State != "unsupported" || old.Problem != oldWAVProblem {
				t.Fatal(old)
			}
			if err := s.drainLidarrHints(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := hintStatus(t, s).Hints[0]; got != old {
				t.Fatal("restart automatically changed old report", got)
			}
			if !old.CanRetry() {
				t.Fatal("old mapped WAV report cannot be retried")
			}
			if err := s.LidarrAction(old.ID, old.Revision, "retry"); err != nil {
				t.Fatal(err)
			}
			if err := s.LidarrAction(old.ID, old.Revision, "retry"); err == nil {
				t.Fatal("stale retry accepted")
			}
			pending := hintStatus(t, s).Hints[0]
			if pending.State != "pending" || pending.Revision != old.Revision+1 || pending.Prefix != old.Prefix || pending.Relative != old.Relative || pending.ReportedPath != old.ReportedPath || pending.Received != old.Received || pending.SourceChangeFailures != old.SourceChangeFailures || pending.SourceChangeProblem != old.SourceChangeProblem {
				t.Fatal("retry changed saved mapping or report", pending)
			}
			if err := s.drainLidarrHints(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := hintStatus(t, s).Hints[0]
			if codec == "pcm_s16le" {
				if got.State != "observed" {
					t.Fatal(got)
				}
				j := mustJob(t, s)
				if j.State != "review" || j.Approved != nil || j.Lookup != nil || j.AcoustID != nil {
					t.Fatal("retry bypassed review", j.State)
				}
			} else {
				if got.State != "error" || !strings.Contains(got.Problem, codec) {
					t.Fatal(got)
				}
				if jobs, err := s.List(); err != nil || len(jobs) != 0 {
					t.Fatal("unsupported codec admitted", err)
				}
			}
			var raw string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=?", old.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &fields); err != nil {
				t.Fatal(err)
			}
			var prior string
			if err := json.Unmarshal(fields["PriorUnsupportedProblem"], &prior); err != nil || prior != oldWAVProblem || string(fields["FutureEvidence"]) != `{"keep":42}` {
				t.Fatal("prior evidence lost", raw, err)
			}
			recordReport(t, s, "/reported/legacy.WAV")
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=?", old.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(raw), &fields); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(fields["PriorUnsupportedProblem"], &prior); err != nil || prior != oldWAVProblem || string(fields["FutureEvidence"]) != `{"keep":42}` {
				t.Fatal("redelivery lost prior evidence", raw, err)
			}
			afterHash, err := fileHash(src)
			if err != nil || beforeHash != afterHash {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestWAVLegacyRetryPreservesHoldsAndMapping(t *testing.T) {
	for _, tc := range []struct{ name, reported, mutation string }{
		{"cleanup", "/reported/a.wav", `json_set(body,'$.State','unsupported','$.Problem','old; remove private scan copy: retained evidence','$.InspectionFailure','remove private scan copy: retained evidence')`},
		{"old-cleanup", "/reported/a.wav", `json_set(body,'$.State','unsupported','$.Problem','old; remove private scan directory: retained evidence')`},
		{"source-hold", "/reported/a.wav", `json_set(body,'$.State','unsupported','$.SourceChangeFailures',4,'$.SourceChangeProblem','retained changes')`},
		{"missing-hold", "/reported/a.wav", `json_set(body,'$.State','unsupported','$.MissingRetries',3,'$.MissingExhausted',json('true'))`},
		{"other-format", "/reported/a.aiff", `body`},
		{"unmapped", "/other/a.wav", `body`},
		{"invalid-mapping", "/reported/a.wav", `json_set(body,'$.State','unsupported','$.Relative','../outside.wav')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			recordReport(t, s, tc.reported)
			if _, err := s.db.Exec("UPDATE lidarr_hints SET body=" + tc.mutation); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			h := hintStatus(t, s).Hints[0]
			var before, after string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=?", h.ID).Scan(&before); err != nil {
				t.Fatal(err)
			}
			if h.CanRetry() || s.LidarrAction(h.ID, h.Revision, "retry") == nil {
				t.Fatal("unsafe retry admitted", h)
			}
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=?", h.ID).Scan(&after); err != nil || before != after {
				t.Fatal("held evidence changed", err)
			}
		})
	}
}

func TestWAVLegacyRetryKeepsScanIntentHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	recordReport(t, s, "/reported/a.wav")
	if _, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_set(body,'$.State','unsupported','$.Problem',?)`, oldWAVProblem); err != nil {
		t.Fatal(err)
	}
	h := hintStatus(t, s).Hints[0]
	intent, err := s.createScanIntent(h.Relative, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := s.createScanDirectory(intent)
	if err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(dir, "source.wav")
	if err := os.WriteFile(evidence, []byte("retained synthetic evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	h = hintStatus(t, s).Hints[0]
	if err := s.LidarrAction(h.ID, h.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	pending := hintStatus(t, s).Hints[0]
	recordReport(t, s, "/reported/a.wav")
	redelivered := hintStatus(t, s).Hints[0]
	if redelivered.State != "pending" || redelivered.ManualRevision != pending.ManualRevision || redelivered.PriorUnsupportedProblem != oldWAVProblem {
		t.Fatal("redelivery changed manual decision or prior evidence", redelivered)
	}
	pending = redelivered
	if err := s.drainLidarrHints(t.Context()); err == nil {
		t.Fatal("unresolved scan intent did not hold retry")
	}
	if got := hintStatus(t, s).Hints[0]; got != pending {
		t.Fatal("held report changed", got)
	}
	var saved []byte
	if err := s.db.QueryRow("SELECT body FROM scan_intents WHERE id=?", intent.id).Scan(&saved); err != nil || string(saved) != string(intent.body) {
		t.Fatal("scan intent evidence changed", err)
	}
	data, err := os.ReadFile(evidence)
	if err != nil || string(data) != "retained synthetic evidence" {
		t.Fatal("staging evidence changed", err)
	}
}

func TestWAVRejects32BitPCM(t *testing.T) {
	for _, codec := range []string{"pcm_s32le", "pcm_f32le"} {
		t.Run(codec, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := filepath.Join(s.InputPath, "bad.wav")
			if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", codec, src); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			recordReport(t, s, "/reported/bad.wav")
			if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), codec) {
				t.Fatal("scan did not report the unsupported codec", err)
			}
			h := hintStatus(t, s).Hints[0]
			if h.State != "error" || !strings.Contains(h.Problem, codec) {
				t.Fatal("missing codec refusal", h)
			}
			if jobs, err := s.List(); err != nil || len(jobs) != 0 {
				t.Fatal("unsupported source admitted", err)
			}
			after, err := os.ReadFile(src)
			if err != nil || string(before) != string(after) {
				t.Fatal("source changed", err)
			}
		})
	}
}
