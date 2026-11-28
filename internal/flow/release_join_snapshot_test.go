package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// joinGapConnector runs a change on another connection before each writer
// transaction, after the association was validated.
type joinGapConnector struct {
	driver.Connector
	beforeWrite func() error
}

func (c joinGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks an expected database/sql interface")
	}
	return &joinGapConn{albumGapSQLiteConn: wrapped, beforeWrite: c.beforeWrite}, nil
}

type joinGapConn struct {
	albumGapSQLiteConn
	beforeWrite func() error
}

func (c *joinGapConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if !opts.ReadOnly {
		if err := c.beforeWrite(); err != nil {
			return nil, err
		}
	}
	return c.albumGapSQLiteConn.BeginTx(ctx, opts)
}

// An independent SQLite writer between validation and the save must not let
// Join miss a new member, overwrite a changed joining track or reuse a legacy
// release number. An unrelated change does not refuse the association.
func TestJoinRechecksGroupInWriterTransaction(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		existing     bool
		refused      bool
	}{
		{"member joins", "UPDATE jobs SET body=json_set(body,'$.Release',json('{\"ID\":%d}')) WHERE source='D/04.m4a'", true, true},
		{"joining track changes", "UPDATE jobs SET body=json_set(body,'$.Message','Concurrent') WHERE source='C/03.m4a'", true, true},
		{"unrelated track changes", "UPDATE jobs SET body=json_set(body,'$.Message','Concurrent') WHERE source='D/04.m4a'", true, false},
		{"legacy release number", `INSERT INTO jobs(id,source,body) VALUES(100,'legacy','{"ID":100,"Source":"legacy","Release":{"ID":%d}}')`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			for i, rel := range []string{"A/01.m4a", "B/02.m4a", "C/03.m4a", "D/04.m4a"} {
				putSource(t, s, rel, releaseTags("1", fmt.Sprint(i+1), rel))
			}
			if _, e := s.Scan(context.Background()); e != nil {
				t.Fatal(e)
			}
			a, b := jobAt(t, s, "A/01.m4a"), jobAt(t, s, "B/02.m4a")
			if e := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Booklet"); e != nil {
				t.Fatal(e)
			}
			a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			c, d := jobAt(t, s, "C/03.m4a"), jobAt(t, s, "D/04.m4a")
			chosen, seen := []int64{c.ID, d.ID}, revisions(c, d)
			next := a.Release.ID + 1
			if tc.existing {
				chosen, seen, next = []int64{a.ID, c.ID}, revisions(a, b, c), a.Release.ID
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			wrote := false
			wrapped := sql.OpenDB(joinGapConnector{Connector: base, beforeWrite: func() error {
				if wrote {
					return nil
				}
				wrote = true
				query := tc.change
				if strings.Contains(query, "%d") {
					query = fmt.Sprintf(query, next)
				}
				_, err := other.Exec(query)
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			err = s.Join(chosen, seen, true, "Booklet")
			if !wrote {
				t.Fatalf("writer transaction not reached: %v", err)
			}
			if tc.refused {
				if err == nil || !strings.Contains(err.Error(), "changed") {
					t.Fatalf("association saved over a concurrent change: %v", err)
				}
				if got := jobAt(t, s, c.Source); got.Release != nil || (tc.name == "joining track changes" && got.Message != "Concurrent") {
					t.Fatal("refused association changed the joining track")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, c.Source)
			if got.Release == nil || tc.name == "legacy release number" && got.Release.ID == next {
				t.Fatalf("association took legacy release number %d: %+v", next, got.Release)
			}
			if tc.name == "unrelated track changes" && jobAt(t, s, d.Source).Message != "Concurrent" {
				t.Fatal("unrelated concurrent change lost")
			}
		})
	}
}
