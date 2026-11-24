package flow

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestFollowupReportIdentityHeld(t *testing.T) {
	for _, raw := range []string{
		`{"Revision":1,"State":"pending","ReportedPath":"/reported/other.flac","Prefix":"/reported","Relative":"other.flac"}`,
		`{"Revision":1,"State":"pending","ReportedPath":"/reported/one.flac","Prefix":"/reported","Relative":"other.flac"}`,
	} {
		t.Run(raw, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if _, err := s.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", "/reported/one.flac", raw); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); !errors.Is(err, errScanHeld) {
				t.Fatalf("invalid identity admitted: %v", err)
			}
			status, err := s.LidarrStatus()
			if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
				t.Fatalf("invalid identity not visible: %+v %v", status, err)
			}
			if err := s.LidarrAction(1, 1, "dismiss"); err == nil {
				t.Fatal("invalid identity dismissed")
			}
			_, preview, err := s.PreviewInvalidLidarrReport(1)
			if err != nil || preview == nil {
				t.Fatalf("invalid identity has no recovery: %v", err)
			}
		})
	}
}

func TestFollowupSignedReportIDs(t *testing.T) {
	for _, id := range []int64{-9, 0} {
		s, _ := testStore(t)
		if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(?,?,?)", id, "/reported/bad.flac", "{bad"); err != nil {
			t.Fatal(err)
		}
		_, preview, err := s.PreviewInvalidLidarrReport(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.AcknowledgeInvalidLidarrReport(preview, true); err != nil {
			t.Fatalf("id %d: %v", id, err)
		}
		s.Close()
	}
}

func TestFollowupRetryReservationAfterRedelivery(t *testing.T) {
	for _, manual := range []bool{false, true} {
		s, _ := testStore(t)
		recordReport(t, s, "/reported/Artist/Album/03 Track.flac")
		before := hintStatus(t, s).Hints[0]
		before.MissingRetries = 1
		before.MissingRetryDue = time.Now().UTC().Add(-time.Minute).Round(0)
		reserved := before
		reserved.MissingRetries++
		reserved.MissingRetryDue = time.Now().UTC().Add(time.Hour).Round(0)
		newer := reserved
		newer.Revision++
		if manual {
			newer.ManualRevision = newer.Revision
		}
		if err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, newer) }); err != nil {
			t.Fatal(err)
		}
		if err := s.releaseHeldReservation(before, reserved); err != nil {
			t.Fatal(err)
		}
		got := hintStatus(t, s).Hints[0]
		want := before
		if manual {
			want = reserved
		}
		if got.MissingRetries != want.MissingRetries || !got.MissingRetryDue.Equal(want.MissingRetryDue) {
			t.Fatalf("manual=%v: got %+v, want %+v", manual, got, want)
		}
		s.Close()
	}
}

func TestFollowupReportPaginationAcrossZero(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for id := -100; id <= 1; id++ {
		if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(?,?,?)", id, fmt.Sprintf("/reported/%d", id), "{bad"); err != nil {
			t.Fatal(err)
		}
	}
	first, next, err := s.InvalidLidarrReportsPage(nil)
	if err != nil || len(first) != 100 || next == nil || *next != -1 {
		t.Fatalf("first page %d %v %v", len(first), next, err)
	}
	second, next, err := s.InvalidLidarrReportsPage(next)
	if err != nil || len(second) != 2 || second[0].ID != 0 || second[1].ID != 1 || next != nil {
		t.Fatalf("second page %+v %v %v", second, next, err)
	}
}

func TestFollowupZeroIDRedelivery(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const reported = "/reported/Artist/Album/03 Track.flac"
	recordReport(t, s, reported)
	if _, err := s.db.Exec("UPDATE lidarr_hints SET id=0"); err != nil {
		t.Fatal(err)
	}
	recordReport(t, s, reported)
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM lidarr_hints WHERE id=0").Scan(&count); err != nil || count != 1 {
		t.Fatalf("zero ID lost: %d %v", count, err)
	}
}
