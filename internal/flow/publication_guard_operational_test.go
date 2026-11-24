package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

var errSyntheticGuardRead = errors.New("synthetic transient SQLite guard read failure")

type guardFault struct {
	store             *Store
	job               int64
	mode              string
	injected          bool
	laterTransactions int
}

type guardFaultConnector struct {
	driver.Connector
	fault *guardFault
}

func (c guardFaultConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks required interfaces")
	}
	return &guardFaultConn{albumGapSQLiteConn: base, fault: c.fault}, nil
}

type guardFaultConn struct {
	albumGapSQLiteConn
	fault         *guardFault
	inTransaction bool
}

func (c *guardFaultConn) Begin() (driver.Tx, error) {
	tx, err := c.albumGapSQLiteConn.Begin()
	if err != nil {
		return nil, err
	}
	return c.wrapTx(tx), nil
}
func (c *guardFaultConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.albumGapSQLiteConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return c.wrapTx(tx), nil
}
func (c *guardFaultConn) wrapTx(tx driver.Tx) driver.Tx {
	c.inTransaction = true
	if c.fault.injected {
		c.fault.laterTransactions++
	}
	return &guardFaultTx{Tx: tx, conn: c}
}
func (c *guardFaultConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	p, active := c.fault.store.processing[c.fault.job]
	target := c.inTransaction && active && p.name == "Publication journal" && strings.Contains(query, "json_each(CASE WHEN json_valid(j.body)") && !c.fault.injected
	if target && c.fault.mode == "query" {
		c.fault.injected = true
		return nil, errSyntheticGuardRead
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	if target && c.fault.mode == "rows" {
		c.fault.injected = true
		return &guardFaultRows{Rows: rows}, nil
	}
	return rows, nil
}

type guardFaultTx struct {
	driver.Tx
	conn *guardFaultConn
}

func (tx *guardFaultTx) Commit() error {
	defer func() { tx.conn.inTransaction = false }()
	return tx.Tx.Commit()
}
func (tx *guardFaultTx) Rollback() error {
	defer func() { tx.conn.inTransaction = false }()
	return tx.Tx.Rollback()
}

type guardFaultRows struct{ driver.Rows }

func (r *guardFaultRows) Next([]driver.Value) error { return errSyntheticGuardRead }

// A one-shot driver error occurs only in the journal guard inside the writer
// transaction. Subsequent database writes work, so they must not create a
// safety hold for an operational read failure.
func TestWorkerJournalGuardOperationalReadError(t *testing.T) {
	for _, mode := range []string{"query", "rows"} {
		t.Run(mode, func(t *testing.T) {
			s, _, job := retryFixture(t, false)
			defer s.Close()
			job.Pending = nil
			if err := s.save(&job); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			fault := &guardFault{store: s, job: job.ID, mode: mode}
			db := sql.OpenDB(guardFaultConnector{Connector: base, fault: fault})
			db.SetMaxOpenConns(1)
			if _, err := db.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
				t.Fatal(err)
			}
			old := s.db
			s.db = db
			defer old.Close()
			_, processErr := s.ProcessOne(t.Context())
			got, getErr := s.Get(job.ID)
			_, writeErr := s.db.Exec("UPDATE jobs SET body=body WHERE id=?", job.ID)
			_, outputErr := s.output.Stat("library/track.m4a")
			if !fault.injected || !errors.Is(processErr, errSyntheticGuardRead) || getErr != nil || got.State != "active" || got.Pending != nil || writeErr != nil || !errors.Is(outputErr, fs.ErrNotExist) {
				t.Fatalf("guard read must surface without hold or publication: injected=%v process=%v state=%s pending=%v get=%v later_transactions=%d subsequent_write=%v output=%v", fault.injected, processErr, got.State, got.Pending != nil, getErr, fault.laterTransactions, writeErr, outputErr)
			}
		})
	}
}
