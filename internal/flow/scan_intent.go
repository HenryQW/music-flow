package flow

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// A scan intent is committed before its private scan directory exists and is
// retired only after the copy and directory are removed and synchronized. Any
// remaining intent holds every scan until startup removes its own unchanged copy
// or an administrator acknowledges it.
// Intents are inserted and deleted, never updated. Acknowledgement keeps all
// staging entries; it records the exact stored bytes instead.

const (
	scanIntentVersion       = 1
	scanIntentBodyLimit     = 64 << 10
	scanIntentEvidenceLimit = 2048
	scanIntentListLimit     = 100
	scanIntentSQLiteLimit   = scanIntentBodyLimit + 8192 + 8192
	// The product has one shared administrator session, not personal identities.
	scanIntentActor = "authenticated administrator session"
)

// errScanHeld stops the current traversal and Lidarr draining.
var errScanHeld = errors.New("scans are held until each unresolved private scan copy is reviewed and acknowledged in Scan recovery")

// errScanNotInspected marks a file that a held scan did not inspect.
var errScanNotInspected = errors.New("file was not inspected")

// errScanNoCopyCreated identifies a known directory creation failure whose
// intent was retired. The report can record that failure without a hold.
var errScanNoCopyCreated = errors.New("private scan directory was not created")

var errScanRecoveryBusy = errors.New("a scan is running; acknowledge after it stops")

type scanIntentRecord struct {
	Version   int
	Operation string
	Staging   string
	Source    string
	Report    int64 `json:",omitempty"`
	Created   time.Time
}

type scanIntent struct {
	id   int64
	body []byte
	name string
}

// newScanOperation is replaced only by a test that forces a name collision.
var newScanOperation = func() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// Generate a positive ID because zero denotes no active scan in memory.
var newScanIntentID = func() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b[:]) & (1<<63 - 1)), nil
}

// createScanIntentTables adds both tables in one transaction and checks the
// columns that recovery relies on, also when the tables already exist.
func (s *Store) createScanIntentTables() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS scan_intents(id INTEGER PRIMARY KEY AUTOINCREMENT, body BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS scan_intent_acknowledgements(id INTEGER PRIMARY KEY AUTOINCREMENT, intent INTEGER NOT NULL UNIQUE, at TEXT NOT NULL, actor TEXT NOT NULL, body BLOB NOT NULL)`,
		`SELECT id, body FROM scan_intents WHERE 0`,
		`SELECT id, intent, at, actor, body FROM scan_intent_acknowledgements WHERE 0`,
	} {
		if _, err = tx.Exec(q); err != nil {
			return fmt.Errorf("scan intent schema: %w", err)
		}
	}
	return tx.Commit()
}

// scanReadError separates a failed database read from a hold.
type scanReadError struct{ error }

func (e scanReadError) Unwrap() error { return e.error }

// scanHold refuses a scan while any intent exists or cannot be checked.
func (s *Store) scanHold() error {
	var held bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM scan_intents)").Scan(&held); err != nil {
		return scanReadError{fmt.Errorf("cannot check private scan intents: %w; %w", err, errScanHeld)}
	}
	if held {
		return errScanHeld
	}
	return nil
}

// Validate reports once at pass admission, not once per source file.
func (s *Store) holdInvalidLidarrReports() error {
	rows, err := s.db.Query("SELECT " + lidarrPathRead + ", " + lidarrBodyRead + " FROM lidarr_hints LIMIT 1001")
	if err != nil {
		return scanReadError{errors.Join(errScanHeld, err)}
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > LidarrHintLimit {
			return fmt.Errorf("saved Lidarr report count exceeds the limit; %w", errScanHeld)
		}
		var raw, rowPath string
		var hint LidarrHint
		if err := rows.Scan(&rowPath, &raw); err != nil {
			return scanReadError{errors.Join(errScanHeld, err)}
		}
		if err := decodeLidarrHint(raw, &hint); err != nil {
			return fmt.Errorf("saved Lidarr report is invalid: %w; %w", err, errScanHeld)
		}
		if hint.ReportedPath != rowPath {
			return fmt.Errorf("saved Lidarr report does not match its row path; %w", errScanHeld)
		}
	}
	if err := rows.Err(); err != nil {
		return scanReadError{errors.Join(errScanHeld, err)}
	}
	return nil
}

// createScanIntent commits the intent only when no other intent exists. A
// failed or uncertain commit must not be followed by directory creation.
func (s *Store) createScanIntent(source string, report int64) (scanIntent, error) {
	op, err := newScanOperation()
	if err != nil {
		return scanIntent{}, err
	}
	name := "scan-" + op
	body, err := json.Marshal(scanIntentRecord{Version: scanIntentVersion, Operation: op, Staging: name, Source: source, Report: report, Created: time.Now().UTC()})
	if err == nil && len(body) > scanIntentBodyLimit {
		err = errors.New("private scan intent exceeds its size limit")
	}
	if err != nil {
		return scanIntent{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return scanIntent{}, err
	}
	defer tx.Rollback()
	// Acquire the writer lock before checking either table. This also serializes
	// concurrent creation and acknowledgement on other database connections.
	if _, err = tx.Exec("DELETE FROM scan_intents WHERE 0"); err != nil {
		return scanIntent{}, fmt.Errorf("lock private scan intent: %w", err)
	}
	var held bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM scan_intents)").Scan(&held); err != nil {
		return scanIntent{}, fmt.Errorf("check private scan intents: %w", err)
	}
	if held {
		return scanIntent{}, errScanHeld
	}
	for attempt := 0; attempt < 8; attempt++ {
		id, err := newScanIntentID()
		if err != nil {
			return scanIntent{}, fmt.Errorf("generate private scan intent ID: %w", err)
		}
		if id <= 0 {
			continue
		}
		res, err := tx.Exec(`INSERT INTO scan_intents(id, body)
			SELECT ?, ? WHERE NOT EXISTS(SELECT 1 FROM scan_intent_acknowledgements WHERE intent=?)`, id, body, id)
		if err != nil {
			return scanIntent{}, fmt.Errorf("insert private scan intent: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return scanIntent{}, fmt.Errorf("check private scan intent insertion: %w", err)
		}
		if n == 0 {
			continue // An audited ID must never identify a new intent.
		}
		if n != 1 {
			return scanIntent{}, errors.New("unexpected private scan intent insertion count")
		}
		if err = tx.Commit(); err != nil {
			return scanIntent{}, fmt.Errorf("commit private scan intent; its outcome is uncertain: %w", err)
		}
		return scanIntent{id: id, body: body, name: name}, nil
	}
	return scanIntent{}, errors.New("cannot allocate a unique private scan intent ID after 8 attempts")
}

// createdNothing lists the creation errors that prove no directory entry was
// made, so the intent can be retired without leaving evidence behind. Every
// other error, including a name collision and any unknown or input/output
// error, keeps the intent, because an entry may exist and is not ours.
func createdNothing(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case syscall.ENOENT, syscall.ENOTDIR, syscall.EACCES, syscall.EPERM, syscall.EROFS, syscall.ENOSPC, syscall.EDQUOT, syscall.ENAMETOOLONG:
		return true
	}
	return false
}

// createScanDirectory creates the exact named directory exclusively. A
// collision or an uncertain failure keeps the intent as a hold and removes
// nothing, because the existing entry is not ours.
func (s *Store) createScanDirectory(i scanIntent) (string, error) {
	e := s.output.Mkdir(path.Join(".staging", i.name), 0700)
	if e == nil {
		return filepath.Join(s.OutputPath, ".staging", i.name), nil
	}
	create := fmt.Errorf("create private scan directory: %w", e)
	if createdNothing(e) {
		// Nothing was created, so retiring the exact intent leaves no
		// unowned evidence. A failed retirement has an uncertain outcome.
		if retire := s.retireScanIntent(i); retire == nil {
			return "", errors.Join(errScanNotInspected, errScanNoCopyCreated, create)
		}
	}
	logScanCopyHold(i.name, e)
	return "", errors.Join(errScanNotInspected, errScanHeld, create)
}

// cleanupScanCopy removes the copy, synchronizes the scan directory, removes
// it, synchronizes staging and only then retires the exact intent. Errors
// before retirement, including unsupported synchronization, keep the intent.
// Removal reports whether a removal step failed. Unexpected entries make
// the directory removal fail; they are never removed.
func (s *Store) cleanupScanCopy(i scanIntent, snapshot string, created *os.File) (removal bool, err error) {
	rel := path.Join(".staging", i.name)
	if created != nil {
		if e := removeCreated(filepath.Join(s.OutputPath, rel, snapshot), created); e != nil {
			return true, scanCleanupError{fmt.Errorf("remove private scan copy: %w", e)}
		}
	}
	if e := syncDir(s.output, rel); e != nil {
		return false, scanCleanupError{fmt.Errorf("synchronize private scan directory: %w", e)}
	}
	if e := s.output.Remove(rel); e != nil {
		return true, scanCleanupError{fmt.Errorf("remove private scan directory: %w", e)}
	}
	if e := syncDir(s.output, ".staging"); e != nil {
		return false, scanCleanupError{fmt.Errorf("synchronize private staging: %w", e)}
	}
	if e := s.retireScanIntent(i); e != nil {
		return false, scanCleanupError{fmt.Errorf("retire private scan intent: %w", e)}
	}
	return false, nil
}

// retireScanIntent deletes only the exact stored bytes. A database error can
// leave the deletion outcome uncertain; no replacement record is written.
func (s *Store) retireScanIntent(i scanIntent) error {
	res, e := s.db.Exec("DELETE FROM scan_intents WHERE id=? AND body=?", i.id, i.body)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e == nil && n != 1 {
		e = errors.New("the stored intent changed before retirement")
	}
	return e
}

// Log only the generated name and a system error, never source paths.
func logScanCopyHold(name string, err error) {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		log.Printf("private scan copy %s is held for Scan recovery: %v", name, errno)
	} else {
		log.Printf("private scan copy %s is held for Scan recovery", name)
	}
}

// decodeScanIntent accepts only the exact bytes that this version writes.
// Other bytes, including case variants and unknown fields, are unidentified.
func decodeScanIntent(raw []byte) (scanIntentRecord, bool) {
	var r scanIntentRecord
	if json.Unmarshal(raw, &r) != nil {
		return scanIntentRecord{}, false
	}
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(canonical, raw) || r.Version != scanIntentVersion || r.Report < 0 || r.Staging != "scan-"+r.Operation || len(r.Operation) != 32 {
		return scanIntentRecord{}, false
	}
	if op, err := hex.DecodeString(r.Operation); err != nil || hex.EncodeToString(op) != r.Operation {
		return scanIntentRecord{}, false
	}
	return r, true
}

// ScanIntent is the bounded evidence of one stored intent. Digest covers the
// complete stored bytes; Evidence shows at most scanIntentEvidenceLimit bytes.
type ScanIntent struct {
	ID                          int64
	Digest                      string
	Size                        int
	Evidence                    string
	Quoted, Truncated           bool
	Valid                       bool
	Staging, Source             string
	Report                      int64
	Created                     time.Time
	Active                      bool
	HexPage                     string
	Offset, End, Previous, Next int
	HasPrevious, HasNext        bool
}

type ScanRecovery struct {
	Intents           []ScanIntent
	Total             int
	After, NextAfter  int64
	HasAfter, HasNext bool
}

// Use a separate connection so a stalled application operation does not
// occupy recovery's connection. Each connection has bounded SQLite lock waits.
func (s *Store) openScanRecoveryDB(filename string) error {
	// The main connection has already set the file's persistent journal mode.
	var err error
	s.scanRecoveryDB, err = sql.Open("sqlite", sqliteDSN(filename, 1000, false))
	if err != nil {
		return err
	}
	s.scanRecoveryDB.SetMaxOpenConns(1)
	return nil
}

// recoveryConn applies SQLite's limit to the exact connection used for reads.
// The allowance covers SQLite record headers and audit metadata. Errors are
// safe holds; never retry an operation without this limit.
func (s *Store) recoveryConn(ctx context.Context) (*sql.Conn, error) {
	conn, err := s.scanRecoveryDB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err = sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, scanIntentSQLiteLimit); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// guardedIntentBody is evaluated by SQLite before a body reaches the driver.
// Only blobs with a bounded byte length can be previewed and acknowledged.
const guardedIntentBody = `SELECT typeof(body), CASE WHEN typeof(body)='blob' AND length(body)<=65536 THEN 1 ELSE 0 END, CASE WHEN typeof(body)='blob' AND length(body)<=65536 THEN body END FROM scan_intents WHERE id=?`

var errScanIntentUnsupported = errors.New("this record is larger than 64 KiB or has an unsupported SQLite storage class; scans remain held and offline investigation is required")

func readGuardedIntent(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) ([]byte, error) {
	var kind string
	var supported bool
	var raw []byte
	if err := q.QueryRowContext(ctx, guardedIntentBody, id).Scan(&kind, &supported, &raw); err != nil {
		return nil, err
	}
	if kind != "blob" || !supported {
		return nil, errScanIntentUnsupported
	}
	return raw, nil
}

// ScanRecovery lists the first page of IDs, without reading bodies or staging.
func (s *Store) ScanRecovery() (ScanRecovery, error) {
	return s.ScanRecoveryPage(nil)
}

// ScanRecoveryPage starts strictly after the supplied ID, if any.
func (s *Store) ScanRecoveryPage(after *int64) (ScanRecovery, error) {
	var r ScanRecovery
	if after != nil {
		r.After, r.HasAfter = *after, true
	}
	active := s.activeScanIntent.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := s.recoveryConn(ctx)
	if err != nil {
		return r, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return r, err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM scan_intents").Scan(&r.Total); err != nil {
		return r, err
	}
	query := "SELECT id FROM scan_intents ORDER BY id LIMIT ?"
	args := []any{scanIntentListLimit + 1}
	if after != nil {
		query = "SELECT id FROM scan_intents WHERE id > ? ORDER BY id LIMIT ?"
		args = []any{*after, scanIntentListLimit + 1}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return r, err
		}
		if len(r.Intents) == scanIntentListLimit {
			r.HasNext = true
			break
		}
		r.Intents = append(r.Intents, ScanIntent{ID: id, Active: active != 0 && id == active})
	}
	if r.HasNext {
		r.NextAfter = r.Intents[len(r.Intents)-1].ID
	}
	return r, rows.Err()
}

// viewScanIntent derives the digest and the displayed evidence from the same
// bytes, so the acknowledgement proof always matches what was displayed.
func viewScanIntent(id int64, raw []byte, active int64) ScanIntent {
	sum := sha256.Sum256(raw)
	v := ScanIntent{ID: id, Digest: hex.EncodeToString(sum[:]), Size: len(raw), Active: active != 0 && id == active}
	shown := raw
	if len(shown) > scanIntentEvidenceLimit {
		shown, v.Truncated = shown[:scanIntentEvidenceLimit], true
	}
	v.Evidence = string(shown)
	if !utf8.Valid(shown) || bytes.ContainsFunc(shown, func(r rune) bool { return !unicode.IsGraphic(r) && r != ' ' }) {
		v.Evidence, v.Quoted = strconv.Quote(string(shown)), true
	}
	if r, ok := decodeScanIntent(raw); ok {
		v.Valid, v.Staging, v.Source, v.Report, v.Created = true, r.Staging, r.Source, r.Report, r.Created
	}
	return v
}

// ScanIntentPreview holds the exact bytes displayed to an administrator.
// Its fields are private so callers cannot construct or alter the proof.
type ScanIntentPreview struct {
	store *Store
	id    int64
	body  []byte
}

func (s *Store) PreviewScanIntent(id int64) (ScanIntent, *ScanIntentPreview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := s.recoveryConn(ctx)
	if err != nil {
		return ScanIntent{}, nil, err
	}
	defer conn.Close()
	raw, err := readGuardedIntent(ctx, conn, id)
	if err != nil {
		return ScanIntent{}, nil, err
	}
	p := &ScanIntentPreview{store: s, id: id, body: bytes.Clone(raw)}
	return viewScanIntent(id, p.body, s.activeScanIntent.Load()), p, nil
}

// ViewScanIntentPreview returns one page from the immutable saved bytes.
func (s *Store) ViewScanIntentPreview(p *ScanIntentPreview, offset int) (ScanIntent, error) {
	if p == nil || p.store != s || offset < 0 || offset%scanIntentEvidenceLimit != 0 || (offset >= len(p.body) && offset != 0) {
		return ScanIntent{}, errors.New("invalid or expired scan evidence page")
	}
	v := viewScanIntent(p.id, p.body, s.activeScanIntent.Load())
	end := min(offset+scanIntentEvidenceLimit, len(p.body))
	v.HexPage = hex.EncodeToString(p.body[offset:end])
	v.Offset, v.End = offset, end
	v.HasPrevious, v.HasNext = offset > 0, end < len(p.body)
	v.Previous, v.Next = offset-scanIntentEvidenceLimit, end
	return v, nil
}

// AcknowledgeScanPreview compares the server-saved bytes under the scan gate
// and writer transaction, then audits them without changing staging.
func (s *Store) AcknowledgeScanPreview(preview *ScanIntentPreview, accepted bool) error {
	if !accepted {
		return errors.New("confirm that acknowledgement leaves the private scan copy and every other staging entry in place")
	}
	if preview == nil || preview.store != s {
		return errors.New("scan intent preview expired; reload Scan recovery")
	}
	id := preview.id
	if !s.scanMu.TryLock() {
		return errScanRecoveryBusy
	}
	defer s.scanMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := s.recoveryConn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Take the writer lock before reading the intent.
	if _, err = tx.ExecContext(ctx, "DELETE FROM scan_intents WHERE 0"); err != nil {
		return err
	}
	raw, err := readGuardedIntent(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("this scan intent was already acknowledged or no longer exists; reload Scan recovery")
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, preview.body) {
		return errors.New("this scan intent changed after the page loaded; reload Scan recovery and review it again")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO scan_intent_acknowledgements(intent, at, actor, body) SELECT id, ?, ?, body FROM scan_intents WHERE id=?", time.Now().UTC().Format(time.RFC3339Nano), scanIntentActor, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM scan_intents WHERE id=?", id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.Join(err, errors.New("scan intent changed during acknowledgement"))
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("acknowledgement outcome is uncertain; reload Scan recovery: %w", err)
	}
	select {
	case s.scanWake <- struct{}{}:
	default:
	}
	return nil
}

// scanIntentNamesReport runs under s.mu. An unidentified intent can belong to
// any report, so it blocks every dismissal until it is acknowledged.
func (s *Store) scanIntentNamesReport(id int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := s.recoveryConn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The guarded expression returns NULL for unsupported values. Such values
	// remain unattributed and therefore block every report dismissal.
	rows, err := conn.QueryContext(ctx, `SELECT CASE WHEN typeof(body)='blob' AND length(body)<=65536 THEN body END, typeof(body), CASE WHEN typeof(body)='blob' AND length(body)<=65536 THEN 1 ELSE 0 END FROM scan_intents`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var kind string
		var supported bool
		if err = rows.Scan(&raw, &kind, &supported); err != nil {
			return err
		}
		if r, ok := decodeScanIntent(raw); !supported || kind != "blob" || !ok || r.Report == id {
			return errors.New("an unresolved private scan copy names this report or cannot be attributed; review it in Scan recovery before dismissing")
		}
	}
	return rows.Err()
}
