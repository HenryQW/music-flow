package flow

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math"
	"runtime"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestScanIntentAfterMaximumAcknowledgement(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	raw := []byte{0, 255, 'x'}
	if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(?, ?)", int64(math.MaxInt64), raw); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewScanIntent(math.MaxInt64)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcknowledgeScanPreview(preview, true); err != nil {
		t.Fatal(err)
	}
	i, err := s.createScanIntent("synthetic", 0)
	if err != nil {
		t.Fatalf("create after maximum acknowledgement: %v", err)
	}
	if i.id == 0 || i.id == math.MaxInt64 {
		t.Fatalf("invalid or audited intent ID: %d", i.id)
	}
	var kind string
	var audited []byte
	if err := s.db.QueryRow("SELECT typeof(body), body FROM scan_intent_acknowledgements WHERE intent=?", int64(math.MaxInt64)).Scan(&kind, &audited); err != nil || kind != "blob" || !bytes.Equal(audited, raw) {
		t.Fatalf("audit class %q bytes %x: %v", kind, audited, err)
	}
	if _, err := s.createScanIntent("other", 0); err == nil {
		t.Fatal("created a second unresolved intent")
	}
	if err := s.retireScanIntent(i); err != nil {
		t.Fatal(err)
	}
}

func TestScanIntentAllocationCollisionsAndFailures(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO scan_intent_acknowledgements(intent, at, actor, body) VALUES(7, 'time', 'actor', ?)", []byte{0, 255}); err != nil {
		t.Fatal(err)
	}
	original := newScanIntentID
	defer func() { newScanIntentID = original }()
	ids := []int64{0, 7, 8}
	newScanIntentID = func() (int64, error) {
		id := ids[0]
		ids = ids[1:]
		return id, nil
	}
	i, err := s.createScanIntent("synthetic", 0)
	if err != nil || i.id != 8 {
		t.Fatalf("collision retry: ID %d, %v", i.id, err)
	}
	if err := s.retireScanIntent(i); err != nil {
		t.Fatal(err)
	}
	newScanIntentID = func() (int64, error) { return 7, nil }
	if _, err := s.createScanIntent("synthetic", 0); err == nil {
		t.Fatal("exhausted audited IDs succeeded")
	}
	newScanIntentID = func() (int64, error) { return 0, errors.New("synthetic random failure") }
	if _, err := s.createScanIntent("synthetic", 0); err == nil {
		t.Fatal("random failure was hidden")
	}
	newScanIntentID = func() (int64, error) { return 8, nil }
	if _, err := s.db.Exec(`CREATE TRIGGER reject_new_intent BEFORE INSERT ON scan_intents BEGIN SELECT RAISE(ABORT, 'synthetic insert failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.createScanIntent("synthetic", 0); err == nil {
		t.Fatal("insert failure was hidden")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM scan_intents").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed allocation left an intent: %d %v", count, err)
	}
	var audited []byte
	if err := s.db.QueryRow("SELECT body FROM scan_intent_acknowledgements WHERE intent=7").Scan(&audited); err != nil || !bytes.Equal(audited, []byte{0, 255}) {
		t.Fatalf("audit changed: %x %v", audited, err)
	}
}

func TestScanIntentConcurrentCreationHasOneOwner(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.db.SetMaxOpenConns(2)
	type result struct {
		i   scanIntent
		err error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for range 2 {
		go func() {
			<-start
			i, err := s.createScanIntent("synthetic", 0)
			results <- result{i, err}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if (a.err == nil) == (b.err == nil) {
		t.Fatalf("expected one owner: %v, %v", a.err, b.err)
	}
	winner := a
	if winner.err != nil {
		winner = b
	}
	var count int
	var id int64
	var body []byte
	if err := s.db.QueryRow("SELECT count(*), id, body FROM scan_intents").Scan(&count, &id, &body); err != nil || count != 1 || id != winner.i.id || !bytes.Equal(body, winner.i.body) {
		t.Fatalf("owner mismatch: count %d ID %d: %v", count, id, err)
	}
}

func TestScanRecoveryZeroIDCanBeAcknowledged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(0, ?)", []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	v, p, err := s.PreviewScanIntent(0)
	if err != nil {
		t.Fatal(err)
	}
	if v.Active {
		t.Fatal("zero intent is incorrectly active")
	}
	if err := s.AcknowledgeScanPreview(p, true); err != nil {
		t.Fatal(err)
	}
}

func TestScanRecoveryUnsupportedBodiesStayHeld(t *testing.T) {
	for _, tc := range []struct {
		name string
		body any
	}{
		{"oversized", bytes.Repeat([]byte{'x'}, 65537)},
		{"text", "synthetic"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(-1, ?)", tc.body); err != nil {
				t.Fatal(err)
			}
			list, err := s.ScanRecovery()
			if err != nil || len(list.Intents) != 1 {
				t.Fatalf("list: %+v %v", list, err)
			}
			if _, p, err := s.PreviewScanIntent(-1); err == nil || p != nil {
				t.Fatal("unsupported body was offered for acknowledgement")
			}
			if err := s.scanHold(); err == nil {
				t.Fatal("unsupported body did not hold scans")
			}
		})
	}
}

func TestScanRecoveryRejectsStorageClassChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(-2, ?)", []byte("same")); err != nil {
		t.Fatal(err)
	}
	_, p, err := s.PreviewScanIntent(-2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE scan_intents SET body=? WHERE id=-2", "same"); err != nil {
		t.Fatal(err)
	}
	if err = s.AcknowledgeScanPreview(p, true); err == nil {
		t.Fatal("accepted a changed SQLite storage class")
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM scan_intents WHERE id=-2").Scan(&count); err != nil || count != 1 {
		t.Fatalf("intent lost: %d %v", count, err)
	}
}

func TestScanRecoveryBoundaryPagesAndAudit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	raw := make([]byte, scanIntentBodyLimit)
	for i := range raw {
		raw[i] = byte(i)
	}
	if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(-9, ?)", raw); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewScanIntent(-9)
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for offset := 0; offset < len(raw); offset += scanIntentEvidenceLimit {
		v, err := s.ViewScanIntentPreview(preview, offset)
		if err != nil {
			t.Fatal(err)
		}
		page, err := hex.DecodeString(v.HexPage)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) > scanIntentEvidenceLimit {
			t.Fatalf("page has %d bytes", len(page))
		}
		got = append(got, page...)
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("pages did not expose the exact source bytes")
	}
	for _, offset := range []int{-1, 1, len(raw), len(raw) + 2048} {
		if _, err := s.ViewScanIntentPreview(preview, offset); err == nil {
			t.Fatalf("accepted offset %d", offset)
		}
	}
	if err := s.AcknowledgeScanPreview(preview, true); err != nil {
		t.Fatal(err)
	}
	var audited []byte
	var kind string
	if err := s.db.QueryRow("SELECT typeof(body), body FROM scan_intent_acknowledgements WHERE intent=-9").Scan(&kind, &audited); err != nil || kind != "blob" || !bytes.Equal(audited, raw) {
		t.Fatalf("audit class %q bytes %d: %v", kind, len(audited), err)
	}
}

func TestScanRecoveryRollbackOnAuditFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(-7, ?)", []byte{0, 255}); err != nil {
		t.Fatal(err)
	}
	_, preview, err := s.PreviewScanIntent(-7)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER reject_scan_audit BEFORE INSERT ON scan_intent_acknowledgements BEGIN SELECT RAISE(ABORT, 'synthetic audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err = s.AcknowledgeScanPreview(preview, true); err == nil {
		t.Fatal("audit failure was hidden")
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM scan_intents WHERE id=-7").Scan(&count); err != nil || count != 1 {
		t.Fatalf("intent lost: %d %v", count, err)
	}
}

func TestScanRecoveryLargeRecordKeepsReportHeld(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(-8, zeroblob(8388608))"); err != nil {
		t.Fatal(err)
	}
	// A large body must not be copied when an identifier page is read.
	_, _ = s.ScanRecovery()
	runtime.GC()
	var listBefore, listAfter runtime.MemStats
	runtime.ReadMemStats(&listBefore)
	list, err := s.ScanRecovery()
	runtime.ReadMemStats(&listAfter)
	if err != nil || len(list.Intents) != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if allocated := listAfter.TotalAlloc - listBefore.TotalAlloc; allocated >= 2<<20 {
		t.Fatalf("list allocated %d bytes for an 8 MiB record", allocated)
	}
	conn, err := s.recoveryConn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	limit, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, -1)
	conn.Close()
	if err != nil || limit != scanIntentSQLiteLimit {
		t.Fatalf("SQLite length limit %d: %v", limit, err)
	}
	// Warm the query before measuring allocations in the driver and SQLite.
	_, _, _ = s.PreviewScanIntent(-8)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, p, err := s.PreviewScanIntent(-8); err == nil || p != nil {
		t.Fatal("large body was offered")
	}
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated >= 2<<20 {
		t.Fatalf("guarded read allocated %d bytes for an 8 MiB record", allocated)
	}
	if err := s.scanIntentNamesReport(42); err == nil {
		t.Fatal("large body did not hold report")
	}
	if err := s.scanHold(); err == nil {
		t.Fatal("large body did not hold scans")
	}
}

func TestScanRecoveryPageUsesZeroCursor(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for id := int64(-99); id <= 1; id++ {
		if _, err := s.db.Exec("INSERT INTO scan_intents(id, body) VALUES(?, ?)", id, []byte("synthetic")); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.ScanRecoveryPage(nil)
	if err != nil || len(first.Intents) != 100 || !first.HasNext || first.NextAfter != 0 {
		t.Fatalf("first page: %+v %v", first, err)
	}
	second, err := s.ScanRecoveryPage(&first.NextAfter)
	if err != nil || len(second.Intents) != 1 || second.Intents[0].ID != 1 || second.HasNext {
		t.Fatalf("second page: %+v %v", second, err)
	}
}
