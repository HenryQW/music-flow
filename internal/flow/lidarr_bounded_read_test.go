package flow

import (
	"errors"
	"strings"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// An oversized saved report must be refused by size without SQLite loading
// the whole value. The connection length limit makes a whole-value load fail
// with "too big" instead of the size refusal.
func TestLidarrReportReadsCheckSizeFirst(t *testing.T) {
	for _, c := range []struct{ name, column, refusal string }{
		{"body", "body", "exceeds the size limit"},
		{"path", "path", "does not match its row path"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			recordReport(t, s, "/reported/synthetic.flac")
			big := strings.Repeat("a", 2<<20)
			if _, err := s.db.Exec("UPDATE lidarr_hints SET "+c.column+"=?", big); err != nil {
				t.Fatal(err)
			}
			conn, err := s.db.Conn(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, 1<<20); err != nil {
				t.Fatal(err)
			}
			conn.Close()

			err = s.holdInvalidLidarrReports()
			if !errors.Is(err, errScanHeld) || !strings.Contains(err.Error(), c.refusal) {
				t.Fatalf("scan admission: %v", err)
			}
			if err = s.LidarrAction(1, 1, "retry"); err == nil || strings.Contains(err.Error(), "too big") {
				t.Fatalf("action read: %v", err)
			}
			var n int
			if err = s.db.QueryRow("SELECT octet_length(" + c.column + ") FROM lidarr_hints WHERE id=1").Scan(&n); err != nil || n != len(big) {
				t.Fatalf("saved evidence changed: %d %v", n, err)
			}
		})
	}
}
