package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestReviewSnapshotScopedMembership(t *testing.T) {
	for _, group := range []struct {
		name    string
		release int64
		folder  string
		member  string
	}{
		{"release", 7, "", `"Release":{"ID":7}`},
		{"folder", 0, "album", `"Release":null`},
	} {
		for _, scenario := range []struct {
			name   string
			change string
			fail   bool
		}{
			{"unchanged", "", false},
			{"unrelated change", `UPDATE jobs SET body=replace(body,'large','other'), source='other/other' WHERE id=2`, false},
			{"member source changed", `UPDATE jobs SET source='album/other' WHERE id=1`, true},
			{"affected source changed", `UPDATE jobs SET source='other/changed' WHERE id=3`, true},
			{"unrelated source changed", `UPDATE jobs SET source='other/changed' WHERE id=2`, true},
			{"unrelated insert source mismatch", `INSERT INTO jobs VALUES(4,'other/wrong', '{"ID":4,"Source":"other/new"}')`, true},
			{"unrelated insert", `INSERT INTO jobs VALUES(4,'other/new', '{"ID":4,"Source":"other/new"}')`, false},
			{"member bytes", `UPDATE jobs SET body=body || ' ' WHERE id=1`, true},
			{"member removed", `DELETE FROM jobs WHERE id=1`, true},
			{"affected bytes", `UPDATE jobs SET body=body || ' ' WHERE id=3`, true},
			{"member inserted", "insert-member", true},
			{"unrelated enters group", "enter-group", true},
			{"duplicate top-level release", `UPDATE jobs SET body='{"ID":2,"Source":"other/large","Release":null,"release":null}' WHERE id=2`, true},
			{"invalid membership unicode", `UPDATE jobs SET body='{"ID":2,"Source":"other/\ud800","Release":null}' WHERE id=2`, true},
			{"duplicate membership", `UPDATE jobs SET body='{"ID":2,"Source":"other/large","Release":{"ID":9,"id":7}}' WHERE id=2`, true},
			{"unknown unrelated membership field", `UPDATE jobs SET body='{"ID":2,"Source":"other/large","Release":{"ID":9,"Future":7}}' WHERE id=2`, false},
			{"missing membership id", `UPDATE jobs SET body='{"ID":2,"Source":"other/large","Release":{}}' WHERE id=2`, true},
		} {
			t.Run(group.name+"/"+scenario.name, func(t *testing.T) {
				db, err := sql.Open("sqlite", ":memory:")
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				if _, err := db.Exec(`CREATE TABLE jobs(id INTEGER PRIMARY KEY, source TEXT, body TEXT); CREATE TABLE job_changes(id INTEGER)`); err != nil {
					t.Fatal(err)
				}
				insert := func(id int, source, body string) {
					t.Helper()
					if _, err := db.Exec(`INSERT INTO jobs VALUES(?,?,?)`, id, source, body); err != nil {
						t.Fatal(err)
					}
				}
				insert(1, "album/track", fmt.Sprintf(`{"ID":1,"Source":"album/track",%s}`, group.member))
				insert(2, "other/large", fmt.Sprintf(`{"ID":2,"Source":"other/large","Message":%q}`, strings.Repeat("large", 400000)))
				insert(3, "other/affected", `{"ID":3,"Source":"other/affected"}`)
				s := &Store{db: db}
				jobs, bodies, err := s.listWithBodies(group.release, group.folder, 3)
				if err != nil {
					t.Fatal(err)
				}
				if _, retained := bodies[2]; len(jobs) != 2 || len(bodies) != 2 || retained {
					t.Fatal("snapshot retained an unrelated job")
				}
				if scenario.change == "insert-member" {
					insert(4, "album/new", fmt.Sprintf(`{"ID":4,"Source":"album/new",%s}`, group.member))
				} else if scenario.change == "enter-group" {
					body := fmt.Sprintf(`{"ID":2,"Source":"album/moved",%s}`, group.member)
					if _, err := db.Exec(`UPDATE jobs SET source='album/moved', body=? WHERE id=2`, body); err != nil {
						t.Fatal(err)
					}
				} else if scenario.change != "" {
					if _, err := db.Exec(scenario.change); err != nil {
						t.Fatal(err)
					}
				}
				tx, err := db.Begin()
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				err = checkJobBodies(tx, bodies, group.release, group.folder, 3)
				if (err != nil) != scenario.fail {
					t.Fatalf("check error = %v, want failure %v", err, scenario.fail)
				}
			})
		}
	}
}

func TestReviewSnapshotRejectsSourceMismatch(t *testing.T) {
	for _, id := range []int{1, 2, 3} {
		t.Run(fmt.Sprint(id), func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`CREATE TABLE jobs(id INTEGER PRIMARY KEY, source TEXT, body TEXT)`); err != nil {
				t.Fatal(err)
			}
			for _, row := range []struct {
				id           int
				source, body string
			}{
				{1, "album/track", `{"ID":1,"Source":"album/track","Release":{"ID":7}}`},
				{2, "other/track", `{"ID":2,"Source":"other/track"}`},
				{3, "other/affected", `{"ID":3,"Source":"other/affected"}`},
			} {
				if row.id == id {
					row.source = "other/mismatch"
				}
				if _, err := db.Exec(`INSERT INTO jobs VALUES(?,?,?)`, row.id, row.source, row.body); err != nil {
					t.Fatal(err)
				}
			}
			s := &Store{db: db}
			if _, _, err := s.listWithBodies(7, "", 3); err == nil {
				t.Fatal("snapshot accepted a source column that differs from the job body")
			}
		})
	}
}

func TestExactReviewRejectsConcurrentSourceChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	before := recoveryBody(t, s, j.ID)
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	_, err = s.beginReviewExact(j.ID, j.Revision, nil, func(current *Job) error {
		_, err := other.Exec("UPDATE jobs SET source=? WHERE id=?", "other.flac", current.ID)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "review changed") {
		t.Fatalf("source race was not rejected by the review guard: %v", err)
	}
	var source string
	if err := other.QueryRow("SELECT source FROM jobs WHERE id=?", j.ID).Scan(&source); err != nil {
		t.Fatal(err)
	}
	if after := recoveryBody(t, s, j.ID); source != "other.flac" || after != before {
		t.Fatalf("source race changed reviewed job: source=%q body changed=%v", source, after != before)
	}
}

func TestLinkHoldRejectsConcurrentSourceChange(t *testing.T) {
	for _, changeSource := range []bool{false, true} {
		t.Run(fmt.Sprint(changeSource), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			incoming, target := linkPair(t, s)
			if err := s.output.WriteFile(target.Owned[0].Path, []byte("changed output"), 0600); err != nil {
				t.Fatal(err)
			}
			before := recoveryBody(t, s, target.ID)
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
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				if !changeSource {
					return nil
				}
				_, err := other.Exec("UPDATE jobs SET source=? WHERE id=?", "other.flac", target.ID)
				wrote = err == nil
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			originalDB := s.db
			defer originalDB.Close()
			s.db = wrapped
			err = s.Link(incoming.ID, incoming.Revision, target.ID, target.Revision, "Same recording")
			if err == nil {
				t.Fatal("link accepted changed output")
			}
			after := recoveryBody(t, s, target.ID)
			if changeSource {
				if !strings.Contains(err.Error(), "the review changed") {
					t.Fatalf("source race was not rejected by the review guard: %v", err)
				}
				var source string
				if err := s.db.QueryRow("SELECT source FROM jobs WHERE id=?", target.ID).Scan(&source); err != nil {
					t.Fatal(err)
				}
				if !wrote || source != "other.flac" || after != before {
					t.Fatalf("source race changed reviewed job: wrote=%v source=%q body changed=%v", wrote, source, after != before)
				}
			} else {
				var job Job
				if err := json.Unmarshal([]byte(after), &job); err != nil || job.State != "held" {
					t.Fatalf("unchanged target was not held: state=%q error=%v", job.State, err)
				}
			}
		})
	}
}

// The database changes and restores one body while the evidence query is read.
// Returning the captured row after restoration makes the interleaving deterministic.
type dateEvidenceGapConnector struct {
	driver.Connector
	other *sql.DB
	id    int64
	query string
	hit   *bool
}

func (c dateEvidenceGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &dateEvidenceGapConn{albumGapSQLiteConn: base, other: c.other, id: c.id, query: c.query, hit: c.hit}, nil
}

type dateEvidenceGapConn struct {
	albumGapSQLiteConn
	other *sql.DB
	id    int64
	query string
	hit   *bool
}

func (c *dateEvidenceGapConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if *c.hit || query != c.query || len(args) == 0 || args[len(args)-1].Value != c.id {
		return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	}
	var original string
	if err := c.other.QueryRowContext(ctx, "SELECT body FROM jobs WHERE id=?", c.id).Scan(&original); err != nil {
		return nil, err
	}
	if _, err := c.other.ExecContext(ctx, "UPDATE jobs SET body=? WHERE id=?", original+" ", c.id); err != nil {
		return nil, err
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	cols := rows.Columns()
	values := make([]driver.Value, len(cols))
	err = rows.Next(values)
	closeErr := rows.Close()
	_, restoreErr := c.other.ExecContext(ctx, "UPDATE jobs SET body=? WHERE id=?", original, c.id)
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if restoreErr != nil {
		return nil, restoreErr
	}
	*c.hit = true
	return &dateEvidenceGapRow{cols: cols, values: values}, nil
}

type dateEvidenceGapRow struct {
	cols   []string
	values []driver.Value
}

func (r *dateEvidenceGapRow) Columns() []string { return r.cols }
func (r *dateEvidenceGapRow) Close() error      { return nil }
func (r *dateEvidenceGapRow) Next(dest []driver.Value) error {
	if r.values == nil {
		return io.EOF
	}
	copy(dest, r.values)
	r.values = nil
	return nil
}

func dateEvidenceGap(t *testing.T, s *Store, id int64, query string) *bool {
	t.Helper()
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	hit := new(bool)
	wrapped := sql.OpenDB(dateEvidenceGapConnector{Connector: base, other: other, id: id, query: query, hit: hit})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	s.db = wrapped
	t.Cleanup(func() { wrapped.Close(); original.Close(); other.Close() })
	return hit
}

func TestReviewSnapshotDateEvidenceChangeAndRestore(t *testing.T) {
	for _, operation := range []string{"link", "cancel", "date correction"} {
		t.Run(operation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var apply func() error
			var id int64
			query := "SELECT body FROM jobs WHERE id=?"
			if operation == "date correction" {
				j := identityApprove(t, s, dateReview(t, s, "original.flac", "2020", 1), false)
				j.State, j.PublishedStem = "published", "library/original"
				output := []byte("synthetic output")
				if err := s.output.WriteFile("library/original.m4a", output, 0600); err != nil {
					t.Fatal(err)
				}
				j.Owned = []OwnedFile{{Path: "library/original.m4a", Hash: digestText(string(output))}}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if err := s.Join([]int64{j.ID}, revisions(j), false, "Synthetic edition"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if err := s.PreviewDateCorrection(j.Release.ID, "2021"); err != nil {
					t.Fatal(err)
				}
				page, err := s.Correction(j.Release.ID)
				if err != nil || page.Blocked != nil || page.Preview == nil {
					t.Fatalf("preview: %+v %v", page, err)
				}
				id = j.ID
				query = "SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM jobs WHERE id=?"
				apply = func() error {
					return s.ApplyDateCorrection(j.Release.ID, page.Preview.Number, "2021", "Synthetic edition evidence", true, true)
				}
			} else {
				j, old := linkPair(t, s)
				old.Approved.Tags["DATE"] = []string{"2000"}
				if err := s.save(&old); err != nil {
					t.Fatal(err)
				}
				old = jobAt(t, s, old.Source)
				m := *old.Approved
				m.Tags = maps.Clone(m.Tags)
				m.Tags["TRACKNUMBER"] = []string{"2/12"}
				peer := Job{Source: "peer.flac", State: "published", Approved: &m, Release: old.Release}
				if err := s.save(&peer); err != nil {
					t.Fatal(err)
				}
				if operation == "cancel" {
					if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording"); err != nil {
						t.Fatal(err)
					}
					j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
					apply = func() error { return s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true) }
				} else {
					apply = func() error { return s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording") }
				}
				id = peer.ID
			}
			allBodies := func() map[int64]string {
				t.Helper()
				rows, err := s.db.Query("SELECT id, body FROM jobs")
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				all := make(map[int64]string)
				for rows.Next() {
					var jobID int64
					var body string
					if err := rows.Scan(&jobID, &body); err != nil {
						t.Fatal(err)
					}
					all[jobID] = body
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				return all
			}
			before := allBodies()
			hit := dateEvidenceGap(t, s, id, query)
			err := apply()
			if !*hit {
				t.Fatalf("evidence reread was not reached: %v", err)
			}
			if err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatalf("expected changed snapshot refusal, got %v", err)
			}
			if after := allBodies(); !maps.Equal(after, before) {
				t.Fatal("refused operation changed job bodies or failed to restore original bytes")
			}
		})
	}
}

// Change one pair member for the group read, then restore it before the
// comparison. A later writer would see that same changed body again.
type pairSnapshotGapConnector struct {
	driver.Connector
	other      *sql.DB
	id         int64
	original   string
	hit, began *bool
}

func (c pairSnapshotGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &pairSnapshotGapConn{albumGapSQLiteConn: base, gap: c}, nil
}

type pairSnapshotGapConn struct {
	albumGapSQLiteConn
	gap pairSnapshotGapConnector
}

func (c *pairSnapshotGapConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if *c.gap.hit || query != "SELECT id, source, body FROM jobs ORDER BY id DESC" {
		return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	}
	if _, err := c.gap.other.ExecContext(ctx, "UPDATE jobs SET body=? WHERE id=?", c.gap.original+" ", c.gap.id); err != nil {
		return nil, err
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return &pairSnapshotGapRows{Rows: rows, gap: c.gap}, nil
}

func (c *pairSnapshotGapConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	*c.gap.began = true
	if _, err := c.gap.other.ExecContext(ctx, "UPDATE jobs SET body=? WHERE id=?", c.gap.original+" ", c.gap.id); err != nil {
		return nil, err
	}
	return c.albumGapSQLiteConn.BeginTx(ctx, opts)
}

type pairSnapshotGapRows struct {
	driver.Rows
	gap pairSnapshotGapConnector
}

func (r *pairSnapshotGapRows) Close() error {
	if err := r.Rows.Close(); err != nil {
		return err
	}
	if _, err := r.gap.other.Exec("UPDATE jobs SET body=? WHERE id=?", r.gap.original, r.gap.id); err != nil {
		return err
	}
	*r.gap.hit = true
	return nil
}

func TestReviewSnapshotPairChangeAndRestore(t *testing.T) {
	for _, operation := range []string{"link", "cancel"} {
		for _, member := range []string{"recipient", "target"} {
			t.Run(operation+"/"+member, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, old := linkPair(t, s)
				if operation == "cancel" {
					if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording"); err != nil {
						t.Fatal(err)
					}
					j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
				}
				beforeJ, beforeOld := recoveryBody(t, s, j.ID), recoveryBody(t, s, old.ID)
				id, original := j.ID, beforeJ
				if member == "target" {
					id, original = old.ID, beforeOld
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
				var hit, began bool
				wrapped := sql.OpenDB(pairSnapshotGapConnector{Connector: base, other: other, id: id, original: original, hit: &hit, began: &began})
				wrapped.SetMaxOpenConns(1)
				originalDB := s.db
				defer originalDB.Close()
				s.db = wrapped
				if operation == "link" {
					err = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording")
				} else {
					err = s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true)
				}
				if !hit {
					t.Fatalf("changed group snapshot was not read and restored: %v", err)
				}
				if err == nil || !strings.Contains(err.Error(), "changed") || began {
					t.Fatalf("expected refusal before the writer, got %v; writer started: %t", err, began)
				}
				if recoveryBody(t, s, j.ID) != beforeJ || recoveryBody(t, s, old.ID) != beforeOld {
					t.Fatal("refused operation changed a pair body")
				}
			})
		}
	}
}
