package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func initialPreviewTableSnapshot(t *testing.T, db *sql.DB, table string) string {
	t.Helper()
	rows, err := db.Query("SELECT * FROM " + table + " ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var result [][]any
	for rows.Next() {
		values := make([]any, len(columns))
		dest := make([]any, len(columns))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		result = append(result, values)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// Monitor only preview reads so a valid preview may exceed the job-body limit.
type initialPreviewLimitConnector struct {
	driver.Connector
	oversized, admittedLarge, writerLarge, writer *bool
	admittedLength                                int
}

func (c initialPreviewLimitConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &initialPreviewLimitConn{albumGapSQLiteConn: wrapped, oversized: c.oversized, admittedLarge: c.admittedLarge, writerLarge: c.writerLarge, writer: c.writer, admittedLength: c.admittedLength}, nil
}

type initialPreviewLimitConn struct {
	albumGapSQLiteConn
	oversized, admittedLarge, writerLarge, writer *bool
	admittedLength                                int
}

func (c *initialPreviewLimitConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil || !strings.Contains(query, "FROM initial_previews ORDER BY id DESC LIMIT 1") {
		return rows, err
	}
	return &initialPreviewLimitRows{Rows: rows, oversized: c.oversized, admittedLarge: c.admittedLarge, writerLarge: c.writerLarge, writer: c.writer, admittedLength: c.admittedLength}, nil
}

type initialPreviewLimitRows struct {
	driver.Rows
	oversized, admittedLarge, writerLarge, writer *bool
	admittedLength                                int
}

func (r *initialPreviewLimitRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if err == nil {
		for _, value := range dest {
			var size int
			switch v := value.(type) {
			case string:
				size = len(v)
			case []byte:
				size = len(v)
			}
			*r.oversized = *r.oversized || *r.writer && size > r.admittedLength
			*r.admittedLarge = *r.admittedLarge || size > MaxInitialRecordBytes && size <= MaxInitialPreviewBytes
			*r.writerLarge = *r.writerLarge || *r.writer && size > MaxInitialRecordBytes && size == r.admittedLength
		}
	}
	return err
}

func TestInitialPreviewWriterSnapshot(t *testing.T) {
	for _, change := range []string{"same-id-edit", "same-id-edit-large", "delete", "delete-replace", "insert-newer", "enlarge", "grow-within-limit", "edit-hold", "edit-journal", "edit-capacity", "edit-recipient", "unchanged", "unchanged-large"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, _ := initialPair(t, s)
			a = prepareInitial(t, s, a, initialInput(a))
			preview, err := s.PreviewInitial(revisions(a))
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			if change == "unchanged-large" || change == "same-id-edit-large" {
				if _, err := other.Exec("UPDATE initial_previews SET body=body || ? WHERE id=?", strings.Repeat(" ", MaxInitialRecordBytes+1), preview); err != nil {
					t.Fatal(err)
				}
			}
			var admittedLength int
			if err := other.QueryRow("SELECT length(CAST(body AS BLOB)) FROM initial_previews WHERE id=?", preview).Scan(&admittedLength); err != nil {
				t.Fatal(err)
			}
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			var before []string
			wrote, transferred, admittedLarge, writerLarge := false, false, false, false
			mutate := func() error {
				switch change {
				case "same-id-edit", "same-id-edit-large", "edit-hold", "edit-journal", "edit-capacity", "edit-recipient":
					var body string
					if err = other.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&body); err != nil {
						return err
					}
					edited := strings.Replace(body, `"Members"`, `"members"`, 1)
					if edited == body || len(edited) != len(body) || !json.Valid([]byte(edited)) {
						return errors.New("preview edit must be valid JSON and change bytes without changing length")
					}
					_, err = other.Exec("UPDATE initial_previews SET body=? WHERE id=?", edited, preview)
					if err == nil {
						switch change {
						case "edit-hold":
							var body string
							if err = other.QueryRow("SELECT body FROM jobs WHERE id=?", a.ID).Scan(&body); err == nil {
								_, err = other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", a.ID, editionBodyDigest(body), "concurrent hold")
							}
						case "edit-journal":
							_, err = other.Exec(`UPDATE jobs SET body=substr(body,1,length(body)-1) || ',"Pending":null,"pending":null}' WHERE id=?`, a.ID)
						case "edit-capacity":
							_, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), a.ID)
						case "edit-recipient":
							_, err = other.Exec("UPDATE jobs SET source=? WHERE id=?", "changed-source", a.ID)
						}
					}
				case "delete":
					_, err = other.Exec("DELETE FROM initial_previews WHERE id=?", preview)
				case "delete-replace":
					var body string
					if err = other.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&body); err == nil {
						_, err = other.Exec("DELETE FROM initial_previews WHERE id=?", preview)
						if err == nil {
							_, err = other.Exec("INSERT INTO initial_previews(body) VALUES(?)", body)
						}
					}
				case "insert-newer":
					_, err = other.Exec("INSERT INTO initial_previews(body) SELECT body FROM initial_previews WHERE id=?", preview)
				case "enlarge":
					_, err = other.Exec("UPDATE initial_previews SET body=? WHERE id=?", strings.Repeat("x", MaxInitialPreviewBytes+1), preview)
				case "grow-within-limit":
					_, err = other.Exec("UPDATE initial_previews SET body=body || ' ' WHERE id=?", preview)
				}
				if err != nil {
					return err
				}
				wrote = true
				for _, table := range []string{"jobs", "history", "initial_previews"} {
					before = append(before, initialPreviewTableSnapshot(t, other, table))
				}
				return nil
			}
			connector := albumGapConnector{Connector: base, beforeBegin: mutate}
			wrapped := sql.OpenDB(initialPreviewLimitConnector{Connector: connector, oversized: &transferred, admittedLarge: &admittedLarge, writerLarge: &writerLarge, writer: &wrote, admittedLength: admittedLength})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			err = s.ApplyInitial(preview, true)
			if !wrote {
				t.Fatalf("writer boundary not reached: %v", err)
			}
			if (change == "unchanged-large" || change == "same-id-edit-large") && !writerLarge {
				t.Error("writer did not read the complete admitted large preview")
			}
			if change == "unchanged" || change == "unchanged-large" {
				if transferred {
					t.Error("writer transferred more than the admitted preview length")
				}
				if change == "unchanged-large" && !admittedLarge {
					t.Error("valid preview above the job-body limit was not transferred")
				}
				if err != nil {
					t.Fatalf("unchanged preview refused: %v", err)
				}
				if got := jobAt(t, s, a.Source); got.Approved == nil {
					t.Fatal("unchanged preview did not approve the selected job")
				}
				var count int
				if err := other.QueryRow("SELECT count(*) FROM initial_previews WHERE id=?", preview).Scan(&count); err != nil || count != 0 {
					t.Fatalf("validated preview was not consumed: count=%d, error=%v", count, err)
				}
				return
			}
			want := "preview is no longer current"
			switch change {
			case "edit-hold":
				want = "concurrent hold"
			case "edit-journal":
				want = errAmbiguousJournal.Error()
			case "edit-capacity":
				want = ErrInitialCapacity.Error()
			case "edit-recipient":
				want = "selected review changed or is missing"
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("expected refusal containing %q, got %v", want, err)
			}
			var after []string
			for _, table := range []string{"jobs", "history", "initial_previews"} {
				after = append(after, initialPreviewTableSnapshot(t, other, table))
			}
			if !reflect.DeepEqual(before, after) {
				for i, table := range []string{"jobs", "history", "initial_previews"} {
					if before[i] != after[i] {
						t.Errorf("%s changed after refusal", table)
					}
				}
			}
			if transferred {
				t.Error("writer transferred more than the admitted preview length")
			}
		})
	}
}

func TestInitialPreviewDeletionRollsBackOnSaveFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, b := initialPair(t, s)
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	preview, err := s.PreviewInitial(revisions(a, b))
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := s.initialPreview()
	if err != nil || frozen == nil || len(frozen.Members) != 2 {
		t.Fatalf("expected two frozen members: %v", err)
	}
	// Fail the second history write only after the preview has been deleted.
	trigger := fmt.Sprintf(`CREATE TRIGGER initial_preview_test_failure BEFORE INSERT ON history
		WHEN NEW.job=%d AND NOT EXISTS (SELECT 1 FROM initial_previews WHERE id=%d)
		BEGIN SELECT RAISE(ABORT, 'injected history failure after preview deletion'); END`, frozen.Members[1].Before.ID, preview)
	if _, err := s.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	tables := []string{"jobs", "history", "initial_previews"}
	var before []string
	for _, table := range tables {
		before = append(before, initialPreviewTableSnapshot(t, s.db, table))
	}
	err = s.ApplyInitial(preview, true)
	if err == nil || !strings.Contains(err.Error(), "injected history failure after preview deletion") {
		t.Errorf("expected injected save failure, got %v", err)
	}
	for i, table := range tables {
		if after := initialPreviewTableSnapshot(t, s.db, table); after != before[i] {
			t.Errorf("%s changed after save failure", table)
		}
	}
}
