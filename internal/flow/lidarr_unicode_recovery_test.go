package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestLidarrInvalidUnicodeEvidenceHeldAndRollback(t *testing.T) {
	for _, tc := range []struct{ name, key string }{
		{"unpaired surrogate", `\ud800`},
		{"invalid UTF-8", "bad\xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			const reported = "/reported/synthetic.flac"
			recordReport(t, s, reported)
			var raw, receipt string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if err := s.db.QueryRow("SELECT body FROM lidarr_receipt WHERE id=1").Scan(&receipt); err != nil {
				t.Fatal(err)
			}
			raw = strings.TrimSuffix(raw, "}") + `,"` + tc.key + `":{"preserve":42}}`
			if _, err := s.db.Exec("UPDATE lidarr_hints SET body=? WHERE id=1", raw); err != nil {
				t.Fatal(err)
			}
			report := LidarrReport{Event: "synthetic", Files: []LidarrFile{{ID: 2, Path: "/reported/new.flac"}, {ID: 1, Path: reported}}}
			if err := s.RecordLidarr(report, "/reported"); err == nil {
				t.Error("invalid Unicode update was accepted")
			}
			var after, afterReceipt string
			var count int
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&after); err != nil || after != raw {
				t.Errorf("original bytes changed: %q, %v", after, err)
			}
			if err := s.db.QueryRow("SELECT body FROM lidarr_receipt WHERE id=1").Scan(&afterReceipt); err != nil || afterReceipt != receipt {
				t.Errorf("receipt changed: %v", err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM lidarr_hints").Scan(&count); err != nil || count != 1 {
				t.Errorf("partial update not rolled back: %d %v", count, err)
			}
			status, err := s.LidarrStatus()
			if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
				t.Errorf("invalid report not visible: %+v %v", status, err)
			}
			if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
				t.Errorf("invalid report did not hold scans: %v", err)
			}
			list, _, err := s.InvalidLidarrReportsPage(nil)
			if err != nil || len(list) != 1 || list[0].ID != 1 {
				t.Errorf("invalid report missing from recovery: %+v %v", list, err)
			}
			view, preview, err := s.PreviewInvalidLidarrReport(1)
			if err != nil || preview == nil {
				t.Fatalf("invalid evidence has no preview: %v", err)
			}
			if view.Evidence != strconv.QuoteToASCII(raw) {
				t.Error("preview changed original bytes")
			}
			if err := s.AcknowledgeInvalidLidarrReport(preview, true); err != nil {
				t.Fatal(err)
			}
			var audited []byte
			if err := s.db.QueryRow("SELECT body FROM lidarr_report_acknowledgements WHERE report=1").Scan(&audited); err != nil || !bytes.Equal(audited, []byte(raw)) {
				t.Errorf("audit changed original bytes: %q %v", audited, err)
			}
		})
	}
}

func TestLidarrValidUnicodeUnknownFieldsSurviveUpdate(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	var raw string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	raw = strings.TrimSuffix(raw, "}") + `,"\ud83d\ude00":{"literal":"\\ud800"},"future":{"keep":1},"Future":{"keep":2}}`
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=? WHERE id=1", raw); err != nil {
		t.Fatal(err)
	}
	status, err := s.LidarrStatus()
	if err != nil || len(status.Hints) != 1 || status.Hints[0].Invalid {
		t.Fatalf("valid unknown fields held: %+v %v", status, err)
	}
	recordReport(t, s, "/reported/synthetic.flac")
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &got); err != nil || string(got["😀"]) != `{"literal":"\\ud800"}` || string(got["future"]) != `{"keep":1}` || string(got["Future"]) != `{"keep":2}` {
		t.Fatalf("valid unknown field lost: %s %v", raw, err)
	}
}

func TestLidarrAmbiguousFieldsHoldValidReport(t *testing.T) {
	for _, tc := range []struct{ name, fields string }{
		{"exact unknown duplicate", `,"future":1,"future":2`},
		{"escaped unknown duplicate", `,"future":1,"fut\u0075re":2`},
		{"known case alias", `,"state":"error"`},
		{"known Unicode alias", `,"\u017ftate":"error"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			const reported = "/reported/synthetic.flac"
			recordReport(t, s, reported)
			var raw string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			raw = strings.TrimSuffix(raw, "}") + tc.fields + "}"
			if _, err := s.db.Exec("UPDATE lidarr_hints SET body=? WHERE id=1", raw); err != nil {
				t.Fatal(err)
			}
			status, err := s.LidarrStatus()
			if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
				t.Fatalf("ambiguous report not held: %+v %v", status, err)
			}
			if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
				t.Errorf("ambiguous report did not hold scans: %v", err)
			}
			if err := s.RecordLidarr(LidarrReport{Event: "synthetic", Files: []LidarrFile{{ID: 1, Path: reported}}}, "/reported"); err == nil {
				t.Error("ambiguous report update was accepted")
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&after); err != nil || after != raw {
				t.Errorf("original evidence changed: %q %v", after, err)
			}
		})
	}
}
