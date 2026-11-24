package flow

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// InvalidLidarrReport displays bounded evidence without interpreting it.
type InvalidLidarrReport struct {
	ID                   int64
	Path, Evidence       string
	PathClass, BodyClass string
	Size                 int
	Oversized            bool
}

type InvalidLidarrReportPreview struct {
	store                *Store
	id                   int64
	path, body           []byte
	pathClass, bodyClass string
}

func (s *Store) createLidarrRecoveryTables() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS lidarr_report_acknowledgements(id INTEGER PRIMARY KEY, report INTEGER NOT NULL, path TEXT NOT NULL, at TEXT NOT NULL, actor TEXT NOT NULL, body BLOB NOT NULL);
DROP TRIGGER IF EXISTS scan_acknowledgement_limit;
DROP TRIGGER IF EXISTS lidarr_acknowledgement_limit;`)
	return err
}

// reportEvidence reads only on a connection with the SQLite length limit.
// That limit bounds the complete row before a value reaches the Go driver.
// SQLite reports an oversized row as SQLITE_TOOBIG; such rows remain held.
type reportEvidence struct {
	pathClass, bodyClass string
	path, body           []byte
}

func readReportEvidence(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, id int64) (reportEvidence, error) {
	var r reportEvidence
	err := q.QueryRowContext(ctx, `SELECT typeof(path), typeof(body), CAST(path AS BLOB), CAST(body AS BLOB) FROM lidarr_hints WHERE id=?`, id).Scan(&r.pathClass, &r.bodyClass, &r.path, &r.body)
	return r, err
}

func reportTooBig(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && sqliteErr.Code()&255 == sqlite3.SQLITE_TOOBIG
}

func (r reportEvidence) supported() bool {
	return (r.pathClass == "text" || r.pathClass == "blob") && (r.bodyClass == "text" || r.bodyClass == "blob") && len(r.path) <= 8192 && len(r.body) <= lidarrHintBodyLimit
}

func (r reportEvidence) valid() bool {
	var hint LidarrHint
	return r.supported() && decodeLidarrHint(string(r.body), &hint) == nil && hint.ReportedPath == string(r.path)
}

func reportView(id int64, r reportEvidence) InvalidLidarrReport {
	return InvalidLidarrReport{ID: id, Path: strconv.QuoteToASCII(string(r.path)), PathClass: r.pathClass, BodyClass: r.bodyClass, Size: len(r.body), Evidence: strconv.QuoteToASCII(string(r.body)), Oversized: !r.supported()}
}

// InvalidLidarrReportsPage reads identifiers first, then examines each bounded
// row separately. An unreadable oversized row does not hide later reports.
func (s *Store) InvalidLidarrReportsPage(after *int64) ([]InvalidLidarrReport, *int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := s.recoveryConn(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	query := `SELECT id FROM lidarr_hints`
	var args []any
	if after != nil {
		query += ` WHERE id>?`
		args = append(args, *after)
	}
	rows, err := tx.QueryContext(ctx, query+` ORDER BY id LIMIT 101`, args...)
	if err != nil {
		return nil, nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	var next *int64
	if len(ids) > 100 {
		last := ids[99]
		next = &last
		ids = ids[:100]
	}
	var result []InvalidLidarrReport
	for _, id := range ids {
		r, err := readReportEvidence(ctx, tx, id)
		if reportTooBig(err) {
			result = append(result, InvalidLidarrReport{ID: id, Oversized: true})
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		if !r.valid() {
			result = append(result, reportView(id, r))
		}
	}
	return result, next, nil
}

func (s *Store) PreviewInvalidLidarrReport(id int64) (InvalidLidarrReport, *InvalidLidarrReportPreview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := s.recoveryConn(ctx)
	if err != nil {
		return InvalidLidarrReport{}, nil, err
	}
	defer conn.Close()
	r, err := readReportEvidence(ctx, conn, id)
	if reportTooBig(err) {
		return InvalidLidarrReport{ID: id, Oversized: true}, nil, nil
	}
	if err != nil {
		return InvalidLidarrReport{}, nil, err
	}
	v := reportView(id, r)
	if !r.supported() {
		return v, nil, nil
	}
	if r.valid() {
		return v, nil, errors.New("report is valid; reload recovery")
	}
	return v, &InvalidLidarrReportPreview{store: s, id: id, path: bytes.Clone(r.path), body: bytes.Clone(r.body), pathClass: r.pathClass, bodyClass: r.bodyClass}, nil
}

func (s *Store) AcknowledgeInvalidLidarrReport(p *InvalidLidarrReportPreview, accepted bool) error {
	if !accepted || p == nil || p.store != s {
		return errors.New("confirm the displayed report evidence before acknowledgement")
	}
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
	if _, err = tx.ExecContext(ctx, "DELETE FROM lidarr_hints WHERE 0"); err != nil {
		return err
	}
	var held bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM scan_intents)").Scan(&held); err != nil {
		return err
	}
	if held {
		return errScanHeld
	}
	r, err := readReportEvidence(ctx, tx, p.id)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("report was already changed; reload recovery")
	}
	if reportTooBig(err) {
		return errors.New("report changed or exceeds the recovery limit; reload recovery")
	}
	if err != nil {
		return err
	}
	if !r.supported() || r.pathClass != p.pathClass || r.bodyClass != p.bodyClass || !bytes.Equal(r.path, p.path) || !bytes.Equal(r.body, p.body) {
		return errors.New("report changed after preview; reload recovery")
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO lidarr_report_acknowledgements(report,path,at,actor,body) SELECT id,path,?,?,body FROM lidarr_hints WHERE id=?`, time.Now().UTC().Format(time.RFC3339Nano), scanIntentActor, p.id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM lidarr_hints WHERE id=?", p.id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("report acknowledgement outcome uncertain; reload recovery: %w", err)
	}
	select {
	case s.scanWake <- struct{}{}:
	default:
	}
	return nil
}
