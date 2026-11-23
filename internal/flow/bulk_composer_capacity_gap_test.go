package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// Only count composer bodies returned by the diagnostic classical guard after
// the competing writer commits. Other bounded reads are separate operations.
type bulkDiagnosticConnector struct {
	driver.Connector
	beforeBegin  func() error
	active       *bool
	bytes, reads *int
}

func (c bulkDiagnosticConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("missing SQLite interfaces")
	}
	return &bulkDiagnosticConn{albumGapConn: albumGapConn{albumGapSQLiteConn: base, beforeBegin: c.beforeBegin}, active: c.active, bytes: c.bytes, reads: c.reads}, nil
}

type bulkDiagnosticConn struct {
	albumGapConn
	active       *bool
	bytes, reads *int
}

func (c *bulkDiagnosticConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil || !*c.active || !strings.Contains(query, "SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_composers") {
		return rows, err
	}
	*c.reads++
	return &bulkDiagnosticRows{Rows: rows, bytes: c.bytes}, nil
}

type bulkDiagnosticRows struct {
	driver.Rows
	bytes *int
}

func (r *bulkDiagnosticRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if err == nil {
		for _, v := range dest {
			switch x := v.(type) {
			case string:
				*r.bytes += len(x)
			case []byte:
				*r.bytes += len(x)
			}
		}
	}
	return err
}

func TestBulkComposerDiagnosticAggregateBound(t *testing.T) {
	for _, tc := range []struct {
		name        string
		exact, zero bool
	}{
		{"over", false, false}, {"exact", true, false}, {"zero-release-over", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) { testBulkComposerDiagnosticAggregateBound(t, tc.exact, tc.zero) })
	}
}

func testBulkComposerDiagnosticAggregateBound(t *testing.T, exact, zero bool) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	p := acceptMappingAuthority(t, s, j)
	j = saveMapping(t, s, j)
	j = prepareInitial(t, s, j, initialInput(j))
	selected := []Job{j}
	p.AcceptedAt, p.ClassificationAcceptedAt = time.Time{}, time.Time{}
	draft, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	original, _ := composerSaved(t, s, j)
	for i := int64(1); i <= 9; i++ {
		id := i
		if i == 9 && zero {
			id = 0
		}
		body := string(draft)
		if i == j.Release.ID {
			body = original
		} else {
			if _, err = s.db.Exec("INSERT INTO releases(id) VALUES(?)", id); err != nil {
				t.Fatal(err)
			}
			source := fmt.Sprintf("bulk-diag-%d.flac", i)
			if err = os.WriteFile(filepath.Join(s.InputPath, source), []byte("synthetic source"), 0600); err != nil {
				t.Fatal(err)
			}
			hash, e := rootHash(s.input, source)
			if e != nil {
				t.Fatal(e)
			}
			other := Job{Source: source, SourceHash: hash, State: "review", Release: &Membership{ID: id}, Proposed: Metadata{Tags: releaseTags("1", "1", source)}}
			if err = s.save(&other); err != nil {
				t.Fatal(err)
			}
			selected = append(selected, prepareInitial(t, s, other, initialInput(other)))
		}
		if i < 9 {
			size := maxComposerBytes
			if exact && i == 8 {
				size -= len(draft)
			}
			body += strings.Repeat(" ", size-len(body))
			if _, err = s.db.Exec("INSERT INTO release_composers(release,body) VALUES(?,?) ON CONFLICT(release) DO UPDATE SET body=excluded.body", i, body); err != nil {
				t.Fatal(err)
			}
		}
	}
	number, err := s.PreviewInitial(revisions(selected...))
	if err != nil {
		t.Fatal(err)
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
	var before []string
	active := false
	transferred, reads := 0, 0
	wrapped := sql.OpenDB(bulkDiagnosticConnector{Connector: base, active: &active, bytes: &transferred, reads: &reads, beforeBegin: func() error {
		body := string(draft) + strings.Repeat(" ", maxComposerBytes-len(draft))
		if exact {
			body = string(draft)
		}
		release := int64(9)
		if zero {
			release = 0
		}
		if _, err := other.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", release, body); err != nil {
			return err
		}
		for _, table := range []string{"jobs", "initial_previews", "history"} {
			before = append(before, initialPreviewTableSnapshot(t, other, table))
		}
		active = true
		return nil
	}})
	wrapped.SetMaxOpenConns(1)
	originalDB := s.db
	defer originalDB.Close()
	s.db = wrapped
	err = s.ApplyInitial(number, true)
	if !active {
		t.Fatalf("writer interleaving not reached: %v", err)
	}
	if err == nil {
		t.Fatal("concurrent insertion was accepted")
	}
	for i, table := range []string{"jobs", "initial_previews", "history"} {
		if got := initialPreviewTableSnapshot(t, other, table); !reflect.DeepEqual(got, before[i]) {
			t.Errorf("refusal changed %s", table)
		}
	}
	t.Logf("diagnostic classical guard: %d reads, %d bytes; limit %d", reads, transferred, MaxInitialComposerBytes)
	if exact && (transferred != MaxInitialComposerBytes || reads != 9 || !errors.Is(err, errInitialComposerChanged)) {
		t.Errorf("exact limit did not reach classical guard and preserve its diagnostic: %v", err)
	}
	if !exact && (reads != 0 || !errors.Is(err, ErrInitialCapacity)) {
		t.Errorf("over-limit diagnostics were not refused before reads: %v", err)
	}
	if transferred > MaxInitialComposerBytes {
		t.Fatalf("diagnostic composer transfers exceeded aggregate limit: %d > %d", transferred, MaxInitialComposerBytes)
	}
}
