package flow

import (
	"errors"
	"strings"
	"testing"
)

func TestReviewInvalidLidarrStateHeld(t *testing.T) {
	for _, raw := range []string{`{}`, `{"State":"future"}`} {
		t.Run(raw, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			recordReport(t, s, "/reported/synthetic.flac")
			if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", raw); err != nil {
				t.Fatal(err)
			}
			status, err := s.LidarrStatus()
			if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
				t.Fatalf("invalid report not visible as held: %+v %v", status, err)
			}
			if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
				t.Fatalf("invalid report did not hold scan: %v", err)
			}
		})
	}
}

func TestReviewOversizedReportHeld(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	raw := `{"State":"pending","FutureEvidence":"` + strings.Repeat("x", 70<<10) + `"}`
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", raw); err != nil {
		t.Fatal(err)
	}
	status, err := s.LidarrStatus()
	if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
		t.Fatalf("oversized report not held: %+v %v", status, err)
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
		t.Fatalf("oversized report did not hold scan: %v", err)
	}
}

func TestReviewMalformedReportAuditedRecovery(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	const raw = `{broken`
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", raw); err != nil {
		t.Fatal(err)
	}
	view, preview, err := s.PreviewInvalidLidarrReport(1)
	if err != nil || view.Evidence != `"{broken"` || preview == nil {
		t.Fatalf("preview: %+v %v", view, err)
	}
	if err := s.AcknowledgeInvalidLidarrReport(preview, true); err != nil {
		t.Fatal(err)
	}
	var saved []byte
	if err := s.db.QueryRow("SELECT body FROM lidarr_report_acknowledgements").Scan(&saved); err != nil || string(saved) != raw {
		t.Fatalf("audit: %q %v", saved, err)
	}
	if err := s.holdInvalidLidarrReports(); err != nil {
		t.Fatalf("hold not released: %v", err)
	}
}

func TestReviewMalformedReportCannotBeAcknowledgedDuringIntent(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body='{bad'"); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewInvalidLidarrReport(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO scan_intents(body) VALUES(?)", []byte("unknown intent")); err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeInvalidLidarrReport(preview, true); !errors.Is(err, errScanHeld) {
		t.Fatalf("intent did not hold report acknowledgement: %v", err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM lidarr_hints").Scan(&count); err != nil || count != 1 {
		t.Fatalf("report lost: %d %v", count, err)
	}
}

func TestReviewMalformedReportChangedAfterPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body='{one'"); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewInvalidLidarrReport(1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body='{two'"); err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeInvalidLidarrReport(preview, true); err == nil {
		t.Fatal("changed report acknowledged")
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints").Scan(&raw); err != nil || raw != "{two" {
		t.Fatalf("changed evidence lost: %q %v", raw, err)
	}
}

func TestReviewMissingRetryIntentAdmissionFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const rel = "Artist/Album/03 Track.flac"
	recordReport(t, s, "/reported/"+rel)
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	source(t, s, "flac")
	h := hintStatus(t, s).Hints[0]
	makeMissingRetryDue(t, s, h)
	before := hintStatus(t, s).Hints[0]
	old := newScanOperation
	newScanOperation = func() (string, error) { return "", errors.New("synthetic random failure") }
	defer func() { newScanOperation = old }()
	if err := s.drainLidarrHints(t.Context()); !errors.Is(err, errScanNotInspected) {
		t.Fatalf("expected admission failure: %v", err)
	}
	after := hintStatus(t, s).Hints[0]
	if after.MissingRetries != before.MissingRetries || !after.MissingRetryDue.Equal(before.MissingRetryDue) {
		t.Fatalf("retry consumed: before %+v after %+v", before, after)
	}
}

func TestReportPreviewAfterBoundedIntentRead(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	path := "/" + strings.Repeat("p", 8190)
	body := strings.Repeat("x", lidarrHintBodyLimit)
	if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(1,?,?)", path, body); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanRecovery(); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewInvalidLidarrReport(1)
	if err != nil || preview == nil {
		t.Fatalf("bounded report preview after intent read: %v", err)
	}
}
