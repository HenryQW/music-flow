package flow

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestReportRecoveryStorageClassesAndExactBytes(t *testing.T) {
	for _, field := range []string{"path", "body"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			path, body := []byte{'/', 'a', 0xff}, []byte{'{', 0, 0xff}
			if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(1,?,?)", path, body); err != nil {
				t.Fatal(err)
			}
			view, preview, err := s.PreviewInvalidLidarrReport(1)
			if err != nil || preview == nil {
				t.Fatalf("preview: %v", err)
			}
			if !strings.Contains(view.Path, `\xff`) {
				t.Errorf("path does not show exact bytes: %q", view.Path)
			}
			if _, err := s.db.Exec("UPDATE lidarr_hints SET " + field + "=CAST(" + field + " AS TEXT) WHERE id=1"); err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeInvalidLidarrReport(preview, true); err == nil {
				t.Fatal("accepted storage-class change")
			}
			_, preview, err = s.PreviewInvalidLidarrReport(1)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeInvalidLidarrReport(preview, true); err != nil {
				t.Fatal(err)
			}
			var pathClass, bodyClass string
			var gotPath, gotBody []byte
			if err := s.db.QueryRow("SELECT typeof(path),typeof(body),path,body FROM lidarr_report_acknowledgements").Scan(&pathClass, &bodyClass, &gotPath, &gotBody); err != nil {
				t.Fatal(err)
			}
			expectedPath, expectedBody := "blob", "blob"
			if field == "path" {
				expectedPath = "text"
			} else {
				expectedBody = "text"
			}
			if pathClass != expectedPath || bodyClass != expectedBody || !bytes.Equal(gotPath, path) || !bytes.Equal(gotBody, body) {
				t.Fatalf("audit changed evidence: %s %s %x %x", pathClass, bodyClass, gotPath, gotBody)
			}
		})
	}
}

func TestReportRecoveryLimitsEveryConnection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(1,'/synthetic','{bad')"); err != nil {
		t.Fatal(err)
	}
	check := func(name string, operation func() error) {
		t.Helper()
		s.scanRecoveryDB.SetMaxIdleConns(0)
		s.scanRecoveryDB.SetMaxIdleConns(1)
		if err := operation(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		conn, err := s.scanRecoveryDB.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		limit, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, -1)
		if err != nil || limit != scanIntentSQLiteLimit {
			t.Errorf("%s limit: %d %v", name, limit, err)
		}
	}
	check("list", func() error { _, _, err := s.InvalidLidarrReportsPage(nil); return err })
	var preview *InvalidLidarrReportPreview
	check("preview", func() error { var err error; _, preview, err = s.PreviewInvalidLidarrReport(1); return err })
	check("acknowledge", func() error { return s.AcknowledgeInvalidLidarrReport(preview, true) })
}

func TestReportRecoveryMaximumRowAudits(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	path := "/" + strings.Repeat("p", 8191)
	body := strings.Repeat("x", lidarrHintBodyLimit)
	if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(1,?,?)", path, body); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanRecovery(); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewInvalidLidarrReport(1)
	if err != nil || preview == nil {
		t.Fatalf("preview: %v", err)
	}
	if err := s.AcknowledgeInvalidLidarrReport(preview, true); err != nil {
		t.Fatalf("maximum audit row: %v", err)
	}
	var gotPath string
	var gotBody []byte
	if err := s.db.QueryRow("SELECT path,body FROM lidarr_report_acknowledgements").Scan(&gotPath, &gotBody); err != nil || gotPath != path || string(gotBody) != body {
		t.Fatalf("audit evidence: %v", err)
	}
}

func TestReportRecoveryLargeRowDoesNotHideLater(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO lidarr_hints(id,path,body) VALUES(1,'/large',zeroblob(8388608)),(2,'/later','{bad')"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanRecovery(); err != nil {
		t.Fatal(err)
	}
	list, _, err := s.InvalidLidarrReportsPage(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != 1 || list[1].ID != 2 {
		t.Fatalf("later report hidden: %+v", list)
	}
	_, preview, err := s.PreviewInvalidLidarrReport(2)
	if err != nil || preview == nil {
		t.Fatalf("later report preview: %v", err)
	}
}

func TestReportUpdateRejectsOversizedMerge(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	var raw string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var h LidarrHint
	if err := decodeLidarrHint(raw, &h); err != nil {
		t.Fatal(err)
	}
	h.ID = 1
	raw = strings.TrimSuffix(raw, "}") + fmt.Sprintf(",\"future\":\"%s\"}", strings.Repeat("x", lidarrHintBodyLimit-len(raw)-20))
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=? WHERE id=1", raw); err != nil {
		t.Fatal(err)
	}
	h.Problem = strings.Repeat("a", 100)
	err := s.update(func(tx *sql.Tx) error { return putLidarrHint(tx, h) })
	if err == nil {
		t.Fatal("oversized merge accepted")
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&after); err != nil || after != raw {
		t.Fatalf("original evidence changed: %v", err)
	}
}
