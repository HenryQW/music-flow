package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

type diagnosticReadConnector struct {
	driver.Connector
	mode     string
	injected *bool
}

func (c diagnosticReadConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks required interfaces")
	}
	return &diagnosticReadConn{albumGapSQLiteConn: base, mode: c.mode, injected: c.injected}, nil
}

type diagnosticReadConn struct {
	albumGapSQLiteConn
	mode     string
	injected *bool
}

func (c *diagnosticReadConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if q == "SELECT source FROM jobs WHERE id=?" && !*c.injected {
		*c.injected = true
		if c.mode == "error" {
			return nil, errSyntheticGuardRead
		}
		args = []driver.NamedValue{{Ordinal: 1, Value: int64(-1)}}
	}
	return c.albumGapSQLiteConn.QueryContext(ctx, q, args)
}

func TestRawJournalDiagnosticReadFailure(t *testing.T) {
	for _, mode := range []string{"error", "missing"} {
		t.Run(mode, func(t *testing.T) {
			s, _, j := retryFixture(t, false)
			defer s.Close()
			raw, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			before := string(raw)
			raw = []byte(strings.Replace(before, `"Pending":{`, `"Pending":{"UnsupportedSyntheticField":true,`, 1))
			if string(raw) == before {
				t.Fatal("fixture did not alter journal")
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			injected := false
			db := sql.OpenDB(diagnosticReadConnector{Connector: base, mode: mode, injected: &injected})
			defer db.Close()
			_, err = checkRawPendingJournal(db, j.ID, string(raw))
			var read rawJournalReadError
			if !injected || (mode == "error" && (!errors.Is(err, errSyntheticGuardRead) || !errors.As(err, &read))) || (mode == "missing" && (!errors.Is(err, sql.ErrNoRows) || errors.As(err, &read))) {
				t.Fatalf("unexpected diagnostic read classification: injected=%v error=%v", injected, err)
			}
			diagnostic, err := checkRawPendingJournal(db, j.ID, string(raw))
			if diagnostic.ID != j.ID || !errors.Is(err, errUnsupportedPendingJournal) {
				t.Fatalf("unsupported journal not preserved: id=%d error=%v", diagnostic.ID, err)
			}
		})
	}
}
