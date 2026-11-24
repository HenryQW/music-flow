package flow

import (
	"bytes"
	"fmt"
	"testing"
)

func TestRecoveryAuditPastOldLimitsAndMigration(t *testing.T) {
	for _, tc := range []struct {
		name           string
		perTable, size int
	}{
		{"rows", 501, 7},
		{"bytes", 260, 32768},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			seed := bytes.Repeat([]byte{0, 0xff, 'x', 'y'}, (tc.size+3)/4)[:tc.size]
			for _, table := range []string{"scan_intent_acknowledgements", "lidarr_report_acknowledgements"} {
				var query string
				if table == "scan_intent_acknowledgements" {
					query = `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?) INSERT INTO scan_intent_acknowledgements(id,intent,at,actor,body) SELECT n,n,'old time','old actor',? FROM seq`
				} else {
					query = `WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?) INSERT INTO lidarr_report_acknowledgements(id,report,path,at,actor,body) SELECT n,n,'/old','old time','old actor',? FROM seq`
				}
				if _, err := s.db.Exec(query, tc.perTable, seed); err != nil {
					t.Fatal(err)
				}
			}
			// Recreate the old candidate's limits after seeding, as if an existing
			// database reached the limit before this version starts.
			for _, pair := range [][2]string{{"scan_acknowledgement_limit", "scan_intent_acknowledgements"}, {"lidarr_acknowledgement_limit", "lidarr_report_acknowledgements"}} {
				query := fmt.Sprintf(`CREATE TRIGGER %s BEFORE INSERT ON %s WHEN
				 (SELECT count(*) FROM scan_intent_acknowledgements)+(SELECT count(*) FROM lidarr_report_acknowledgements)>=1000 OR
				 (SELECT coalesce(sum(length(CAST(body AS BLOB))),0) FROM scan_intent_acknowledgements)+(SELECT coalesce(sum(length(CAST(body AS BLOB))),0) FROM lidarr_report_acknowledgements)+length(CAST(NEW.body AS BLOB))>16777216
				 BEGIN SELECT RAISE(ABORT,'old audit limit'); END`, pair[0], pair[1])
				if _, err := s.db.Exec(query); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec(`INSERT INTO scan_intent_acknowledgements(intent,at,actor,body) VALUES(900001,'now','test',x'01')`); err == nil {
				t.Fatal("old quota did not refuse")
			}
			if _, err := s.db.Exec(`INSERT INTO lidarr_report_acknowledgements(report,path,at,actor,body) VALUES(900001,'/new','now','test',x'01')`); err == nil {
				t.Fatal("old report quota did not refuse")
			}
			s.Close()
			s = reopen()
			checkOld := func() {
				t.Helper()
				for _, old := range []struct{ query, path string }{
					{`SELECT id,intent,'',at,actor,typeof(body),body FROM scan_intent_acknowledgements WHERE id<=? ORDER BY id`, ""},
					{`SELECT id,report,path,at,actor,typeof(body),body FROM lidarr_report_acknowledgements WHERE id<=? ORDER BY id`, "/old"},
				} {
					rows, err := s.db.Query(old.query, tc.perTable)
					if err != nil {
						t.Fatal(err)
					}
					n := 0
					for rows.Next() {
						var id, original int
						var path, at, actor, class string
						var body []byte
						if err := rows.Scan(&id, &original, &path, &at, &actor, &class, &body); err != nil {
							t.Fatal(err)
						}
						n++
						if id != n || original != n || path != old.path || at != "old time" || actor != "old actor" || class != "blob" || !bytes.Equal(body, seed) {
							t.Fatalf("old audit row %d changed", n)
						}
					}
					if err := rows.Err(); err != nil {
						t.Fatal(err)
					}
					rows.Close()
					if n != tc.perTable {
						t.Fatalf("old audit count: %d", n)
					}
				}
			}
			checkOld()
			intent := []byte{0, 255, 'i'}
			if _, err := s.db.Exec(`INSERT INTO scan_intents(id,body) VALUES(900001,?)`, intent); err != nil {
				t.Fatal(err)
			}
			_, ip, err := s.PreviewScanIntent(900001)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeScanPreview(ip, false); err == nil {
				t.Fatal("intent accepted without consent")
			}
			if _, err := s.db.Exec(`CREATE TRIGGER reject_test_scan BEFORE INSERT ON scan_intent_acknowledgements BEGIN SELECT RAISE(ABORT,'write failed'); END`); err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeScanPreview(ip, true); err == nil {
				t.Fatal("intent write failure hidden")
			}
			var got []byte
			if err := s.db.QueryRow(`SELECT body FROM scan_intents WHERE id=900001`).Scan(&got); err != nil || !bytes.Equal(got, intent) {
				t.Fatalf("intent failure lost evidence: %v", err)
			}
			var failedCount int
			if err := s.db.QueryRow(`SELECT count(*) FROM scan_intent_acknowledgements WHERE intent=900001`).Scan(&failedCount); err != nil || failedCount != 0 {
				t.Fatalf("failed intent acknowledgement created audit: %d %v", failedCount, err)
			}
			if _, err := s.db.Exec(`DROP TRIGGER reject_test_scan`); err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeScanPreview(ip, true); err != nil {
				t.Fatal(err)
			}
			if err := s.db.QueryRow(`SELECT body FROM scan_intent_acknowledgements WHERE intent=900001`).Scan(&got); err != nil || !bytes.Equal(got, intent) {
				t.Fatalf("intent audit: %v", err)
			}
			path, report := []byte{'/', 255}, []byte{'{', 0, 255}
			if _, err := s.db.Exec(`INSERT INTO lidarr_hints(id,path,body) VALUES(900001,?,?)`, path, report); err != nil {
				t.Fatal(err)
			}
			_, rp, err := s.PreviewInvalidLidarrReport(900001)
			if err != nil || rp == nil {
				t.Fatalf("report preview: %v", err)
			}
			if err := s.AcknowledgeInvalidLidarrReport(rp, false); err == nil {
				t.Fatal("report accepted without consent")
			}
			if _, err := s.db.Exec(`CREATE TRIGGER reject_test_report BEFORE INSERT ON lidarr_report_acknowledgements BEGIN SELECT RAISE(ABORT,'write failed'); END`); err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeInvalidLidarrReport(rp, true); err == nil {
				t.Fatal("report write failure hidden")
			}
			if err := s.db.QueryRow(`SELECT body FROM lidarr_hints WHERE id=900001`).Scan(&got); err != nil || !bytes.Equal(got, report) {
				t.Fatalf("report failure lost evidence: %v", err)
			}
			if err := s.db.QueryRow(`SELECT count(*) FROM lidarr_report_acknowledgements WHERE report=900001`).Scan(&failedCount); err != nil || failedCount != 0 {
				t.Fatalf("failed report acknowledgement created audit: %d %v", failedCount, err)
			}
			if _, err := s.db.Exec(`DROP TRIGGER reject_test_report`); err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeInvalidLidarrReport(rp, true); err != nil {
				t.Fatal(err)
			}
			var gotPath []byte
			var pathClass, bodyClass string
			if err := s.db.QueryRow(`SELECT typeof(path),typeof(body),path,body FROM lidarr_report_acknowledgements WHERE report=900001`).Scan(&pathClass, &bodyClass, &gotPath, &got); err != nil || pathClass != "blob" || bodyClass != "blob" || !bytes.Equal(gotPath, path) || !bytes.Equal(got, report) {
				t.Fatalf("report audit: %v", err)
			}
			s.Close()
			s = reopen()
			checkOld()
			if err := s.db.QueryRow(`SELECT body FROM scan_intent_acknowledgements WHERE intent=900001`).Scan(&got); err != nil || !bytes.Equal(got, intent) {
				t.Fatalf("intent after restart: %v", err)
			}
			if err := s.db.QueryRow(`SELECT path,body FROM lidarr_report_acknowledgements WHERE report=900001`).Scan(&gotPath, &got); err != nil || !bytes.Equal(gotPath, path) || !bytes.Equal(got, report) {
				t.Fatalf("report after restart: %v", err)
			}
			var remaining int
			if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM scan_intents WHERE id=900001)+(SELECT count(*) FROM lidarr_hints WHERE id=900001)+(SELECT count(*) FROM sqlite_master WHERE type='trigger' AND name IN ('scan_acknowledgement_limit','lidarr_acknowledgement_limit'))`).Scan(&remaining); err != nil || remaining != 0 {
				t.Fatalf("migration or retirement: %d %v", remaining, err)
			}

			nextIntent, err := s.createScanIntent("synthetic/next.flac", 0)
			if err != nil || nextIntent.id == 900001 {
				t.Fatalf("new intent: id=%d error=%v", nextIntent.id, err)
			}
			_, nextIP, err := s.PreviewScanIntent(nextIntent.id)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.AcknowledgeScanPreview(nextIP, true); err != nil {
				t.Fatal(err)
			}

			nextPath, nextReport := []byte{'/', 'n', 255}, []byte{'{', 'n', 0, 255}
			res, err := s.db.Exec(`INSERT INTO lidarr_hints(path,body) VALUES(?,?)`, nextPath, nextReport)
			if err != nil {
				t.Fatal(err)
			}
			nextReportID, err := res.LastInsertId()
			if err != nil || nextReportID == 900001 {
				t.Fatalf("new report: id=%d error=%v", nextReportID, err)
			}
			_, nextRP, err := s.PreviewInvalidLidarrReport(nextReportID)
			if err != nil || nextRP == nil {
				t.Fatalf("new report preview: %v", err)
			}
			if err := s.AcknowledgeInvalidLidarrReport(nextRP, true); err != nil {
				t.Fatal(err)
			}

			for _, audit := range []struct {
				table, field string
				oldID, newID int64
			}{
				{"scan_intent_acknowledgements", "intent", 900001, nextIntent.id},
				{"lidarr_report_acknowledgements", "report", 900001, nextReportID},
			} {
				var oldCount, newCount int
				var oldAuditID, newAuditID int64
				query := fmt.Sprintf(`SELECT count(*),coalesce(min(id),0) FROM %s WHERE %s=?`, audit.table, audit.field)
				if err := s.db.QueryRow(query, audit.oldID).Scan(&oldCount, &oldAuditID); err != nil {
					t.Fatal(err)
				}
				if err := s.db.QueryRow(query, audit.newID).Scan(&newCount, &newAuditID); err != nil {
					t.Fatal(err)
				}
				if oldCount != 1 || newCount != 1 || oldAuditID == newAuditID {
					t.Fatalf("%s audit identifiers/counts: %d/%d %d/%d", audit.table, oldAuditID, oldCount, newAuditID, newCount)
				}
			}
			if err := s.db.QueryRow(`SELECT body FROM scan_intent_acknowledgements WHERE intent=?`, nextIntent.id).Scan(&got); err != nil || !bytes.Equal(got, nextIntent.body) {
				t.Fatalf("new intent evidence: %v", err)
			}
			if err := s.db.QueryRow(`SELECT path,body FROM lidarr_report_acknowledgements WHERE report=?`, nextReportID).Scan(&gotPath, &got); err != nil || !bytes.Equal(gotPath, nextPath) || !bytes.Equal(got, nextReport) {
				t.Fatalf("new report evidence: %v", err)
			}
			if err := s.db.QueryRow(`SELECT body FROM scan_intent_acknowledgements WHERE intent=900001`).Scan(&got); err != nil || !bytes.Equal(got, intent) {
				t.Fatalf("old intent evidence changed: %v", err)
			}
			if err := s.db.QueryRow(`SELECT path,body FROM lidarr_report_acknowledgements WHERE report=900001`).Scan(&gotPath, &got); err != nil || !bytes.Equal(gotPath, path) || !bytes.Equal(got, report) {
				t.Fatalf("old report evidence changed: %v", err)
			}
			checkOld()
		})
	}
}
