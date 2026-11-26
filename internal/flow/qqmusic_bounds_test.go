package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// Monitor values crossing the driver only while a transaction is active.
type qqBoundsConnector struct {
	driver.Connector
	beforeBegin func() error
	beforeQuery func(string) error
	beforeExec  func(string) error
	allQueries  bool
	large       *bool
}

func (c qqBoundsConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &qqBoundsConn{albumGapSQLiteConn: base, beforeBegin: c.beforeBegin, beforeQuery: c.beforeQuery, beforeExec: c.beforeExec, allQueries: c.allQueries, large: c.large}, nil
}

type qqBoundsConn struct {
	albumGapSQLiteConn
	beforeBegin func() error
	beforeQuery func(string) error
	beforeExec  func(string) error
	allQueries  bool
	large       *bool
	active      bool
}

func (c *qqBoundsConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *qqBoundsConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if c.beforeBegin != nil {
		if err := c.beforeBegin(); err != nil {
			return nil, err
		}
	}
	tx, err := c.albumGapSQLiteConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	c.active = true
	return &qqBoundsTx{Tx: tx, active: &c.active}, nil
}
func (c *qqBoundsConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if c.beforeExec != nil {
		if err := c.beforeExec(query); err != nil {
			return nil, err
		}
	}
	return c.albumGapSQLiteConn.ExecContext(ctx, query, args)
}
func (c *qqBoundsConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.beforeQuery != nil {
		if err := c.beforeQuery(query); err != nil {
			return nil, err
		}
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil || (!c.active && !c.allQueries) {
		return rows, err
	}
	return &initialSourceLimitRows{Rows: rows, largeTransfer: c.large}, nil
}

type qqBoundsTx struct {
	driver.Tx
	active *bool
}

func (t *qqBoundsTx) Commit() error   { err := t.Tx.Commit(); *t.active = false; return err }
func (t *qqBoundsTx) Rollback() error { err := t.Tx.Rollback(); *t.active = false; return err }

func TestQQMusicWriterBoundedConcurrentRead(t *testing.T) {
	for _, phase := range []string{"dispatch", "save"} {
		for _, field := range []string{"source", "body"} {
			t.Run(phase+"/"+field, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingSearchJob(t, s)
				body := recoveryBody(t, s, j.ID)
				other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				defer other.Close()
				base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				large := strings.Repeat("x", MaxInitialRecordBytes+1)
				changed, transferred, sent := false, false, false
				pendingBegins := 0
				before := func() error {
					if changed {
						return nil
					}
					if phase == "dispatch" {
						var pending string
						err := other.QueryRow("SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&pending)
						if errors.Is(err, sql.ErrNoRows) || err == nil && pending != "pending" {
							return nil
						}
						if err != nil {
							return err
						}
						// The first transaction checks the snapshot; the second reserves the writer.
						pendingBegins++
						if pendingBegins < 2 {
							return nil
						}
					}
					query := "UPDATE jobs SET source=? WHERE id=?"
					if field == "body" {
						query = "UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?"
					}
					_, err := other.Exec(query, large, j.ID)
					changed = err == nil
					transferred = false
					return err
				}
				wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeBegin: before, large: &transferred})
				wrapped.SetMaxOpenConns(1)
				original := s.db
				defer original.Close()
				s.db = wrapped
				var historyBefore, historyAfter int
				if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyBefore); err != nil {
					t.Fatal(err)
				}
				if phase == "save" {
					err = s.saveIfBody(&j, body)
				} else {
					s.QQMusic.interval = 0
					s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { sent = true; return lrclibResponse(200, qqSample), nil })
					_, err = s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
				}
				if !changed || err == nil || sent {
					t.Fatalf("changed=%v err=%v sent=%v", changed, err, sent)
				}
				if transferred {
					t.Error("writer-locked query transferred an oversized value")
				}
				if phase == "dispatch" && field == "body" && !strings.Contains(err.Error(), "before hold and journal checks") {
					t.Fatalf("missing explicit size refusal: %v", err)
				}
				if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyAfter); err != nil {
					t.Fatal(err)
				}
				if phase == "dispatch" {
					historyBefore++
				}
				if historyAfter != historyBefore {
					t.Fatalf("history changed: got %d, want %d", historyAfter, historyBefore)
				}
				var kept bool
				query := "SELECT octet_length(source)=? FROM jobs WHERE id=?"
				if field == "body" {
					query = "SELECT json_extract(body,'$.Message')=? FROM jobs WHERE id=?"
					err = other.QueryRow(query, large, j.ID).Scan(&kept)
				} else {
					err = other.QueryRow(query, len(large), j.ID).Scan(&kept)
				}
				if err != nil || !kept {
					t.Fatalf("concurrent data lost: %v", err)
				}
			})
		}
	}
}

func TestQQMusicDispatchBoundedHoldPrecedence(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"unchanged", ""},
		{"missing", "missing"},
		{"source-same-length", "review changed"},
		{"body-same-length", "review changed"},
		{"hold", "concurrent hold"},
		{"hold-large-source", "concurrent hold"},
		{"journal", "ambiguous duplicate publication journal"},
		{"journal-large-source", "ambiguous duplicate publication journal"},
		{"unsupported", "saved publication journal contains unsupported evidence"},
		{"unsupported-large-source", "saved job source does not match its row key"},
		{"hold-large-body", "before hold and journal checks"},
		{"journal-large-body", "before hold and journal checks"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			body := recoveryBody(t, s, j.ID)
			large := strings.Repeat("x", MaxInitialRecordBytes+1)
			switch {
			case strings.HasPrefix(tc.name, "hold"):
				if strings.HasSuffix(tc.name, "large-body") {
					if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", large, j.ID); err != nil {
						t.Fatal(err)
					}
				}
				current := recoveryBody(t, s, j.ID)
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(current), "concurrent hold"); err != nil {
					t.Fatal(err)
				}
			case strings.HasPrefix(tc.name, "journal"):
				padding := "small"
				if strings.HasSuffix(tc.name, "large-body") {
					padding = large
				}
				if _, err := s.db.Exec(`UPDATE jobs SET body=substr(json_set(body,'$.Message',?),1,length(json_set(body,'$.Message',?))-1) || ',"Pending":null,"pending":null}' WHERE id=?`, padding, padding, j.ID); err != nil {
					t.Fatal(err)
				}
			case strings.HasPrefix(tc.name, "unsupported"):
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',json('{"FutureField":1}')) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
			case tc.name == "source-same-length":
				if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", strings.Repeat("x", len(j.Source)), j.ID); err != nil {
					t.Fatal(err)
				}
			case tc.name == "body-same-length":
				changed := strings.Replace(body, j.SourceHash, strings.Repeat("a", len(j.SourceHash)), 1)
				if changed == body {
					t.Fatal("source hash not changed")
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
					t.Fatal(err)
				}
			case tc.name == "missing":
				// A nonexistent key exercises the same no-row path without deleting evidence.
				j.ID += 1000000
			}
			if strings.HasSuffix(tc.name, "large-source") {
				if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", large, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			var before, after int
			if err := s.db.QueryRow("SELECT count(*) FROM history").Scan(&before); err != nil {
				t.Fatal(err)
			}
			var beforeSource, beforeBody string
			if tc.name != "missing" {
				if err := s.db.QueryRow("SELECT source, body FROM jobs WHERE id=?", j.ID).Scan(&beforeSource, &beforeBody); err != nil {
					t.Fatal(err)
				}
			}
			tx, err := s.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
				t.Fatal(err)
			}
			err = checkQQMusicDispatch(t.Context(), tx, j.ID, j.Source, body)
			if rollbackErr := tx.Rollback(); rollbackErr != nil {
				t.Fatal(rollbackErr)
			}
			if tc.want == "missing" {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("expected missing row, got %v", err)
				}
			} else if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM history").Scan(&after); err != nil || before != after {
				t.Fatalf("history changed: %d -> %d: %v", before, after, err)
			}
			if tc.name != "missing" {
				var afterSource, afterBody string
				if err := s.db.QueryRow("SELECT source, body FROM jobs WHERE id=?", j.ID).Scan(&afterSource, &afterBody); err != nil || afterSource != beforeSource || afterBody != beforeBody {
					t.Fatalf("guard changed saved row: %v", err)
				}
			}
		})
	}
}

func TestQQMusicSaveIfBodyMissingAndUnchanged(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("missing=%v", missing), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			body := recoveryBody(t, s, j.ID)
			var before, after int
			if err := s.db.QueryRow("SELECT count(*) FROM history").Scan(&before); err != nil {
				t.Fatal(err)
			}
			if missing {
				j.ID += 1000000
			}
			j.decision = "Synthetic bounded save"
			err := s.saveIfBody(&j, body)
			if missing {
				if err == nil || !strings.Contains(err.Error(), "the review changed") {
					t.Fatalf("missing row: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if err := s.db.QueryRow("SELECT count(*) FROM history").Scan(&after); err != nil {
				t.Fatal(err)
			}
			if !missing {
				before++
			}
			if before != after {
				t.Fatalf("history changed: %d -> %d", before, after)
			}
		})
	}
}

type qqBoundsResponseBody struct {
	io.ReadCloser
	beforeRead func() error
}

func (b *qqBoundsResponseBody) Read(p []byte) (int, error) {
	if b.beforeRead != nil {
		if err := b.beforeRead(); err != nil {
			return 0, err
		}
		b.beforeRead = nil
	}
	return b.ReadCloser.Read(p)
}

func TestQQMusicBoundaryBoundedConcurrentRead(t *testing.T) {
	for _, phase := range []string{"admission", "pre-dispatch", "post-response"} {
		for _, field := range []string{"source", "body"} {
			t.Run(phase+"/"+field, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingSearchJob(t, s)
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
				var historyBefore, historyAfter int
				if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyBefore); err != nil {
					t.Fatal(err)
				}
				large := strings.Repeat("x", MaxInitialRecordBytes+1)
				changed, transferred, sent := false, false, false
				change := func() error {
					query := "UPDATE jobs SET source=? WHERE id=?"
					if field == "body" {
						query = "UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?"
					}
					_, err := other.Exec(query, large, j.ID)
					changed = err == nil
					return err
				}
				beforeQuery := func(query string) error {
					if changed || phase == "post-response" {
						return nil
					}
					if phase == "admission" {
						return change()
					}
					var count int
					if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&count); err != nil {
						return err
					}
					if count > historyBefore {
						return change()
					}
					return nil
				}
				wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: beforeQuery, allQueries: true, large: &transferred})
				wrapped.SetMaxOpenConns(1)
				original := s.db
				defer original.Close()
				s.db = wrapped
				s.QQMusic.interval = 0
				s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
					sent = true
					resp := lrclibResponse(200, qqSample)
					if phase == "post-response" {
						resp.Body = &qqBoundsResponseBody{ReadCloser: resp.Body, beforeRead: change}
					}
					return resp, nil
				})
				_, err = s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
				if !changed || err == nil || sent != (phase == "post-response") {
					t.Fatalf("changed=%v err=%v sent=%v", changed, err, sent)
				}
				if transferred {
					t.Error("boundary query transferred an oversized value")
				}
				if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyAfter); err != nil {
					t.Fatal(err)
				}
				if phase != "admission" {
					historyBefore++
				}
				if historyAfter != historyBefore {
					t.Fatalf("history changed: got %d want %d", historyAfter, historyBefore)
				}
				var kept bool
				query := "SELECT octet_length(source)=? FROM jobs WHERE id=?"
				if field == "body" {
					query = "SELECT json_extract(body,'$.Message')=? FROM jobs WHERE id=?"
					err = other.QueryRow(query, large, j.ID).Scan(&kept)
				} else {
					err = other.QueryRow(query, len(large), j.ID).Scan(&kept)
				}
				if err != nil || !kept {
					t.Fatalf("concurrent data lost: %v", err)
				}
			})
		}
	}
}

// Change the row after the size query but before hold and raw-journal reads.
// WAL lets the other connection commit while the reader retains its snapshot.
func TestQQMusicBoundedSnapshotConcurrentWrite(t *testing.T) {
	for _, phase := range []string{"admission", "pre-dispatch", "post-response"} {
		for _, field := range []string{"source", "body"} {
			t.Run(phase+"/"+field, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingSearchJob(t, s)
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
				var before, after int
				if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&before); err != nil {
					t.Fatal(err)
				}
				changed, transferred, sent := false, false, false
				large := strings.Repeat("x", MaxInitialRecordBytes+1)
				beforeQuery := func(query string) error {
					if changed || !strings.Contains(query, "FROM edition_capacity_holds h JOIN jobs") {
						return nil
					}
					var count int
					if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&count); err != nil {
						return err
					}
					if phase == "admission" && count != before || phase == "pre-dispatch" && (count == before || sent) || phase == "post-response" && !sent {
						return nil
					}
					statement := "UPDATE jobs SET source=? WHERE id=?"
					if field == "body" {
						statement = "UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?"
					}
					_, err := other.Exec(statement, large, j.ID)
					changed = err == nil
					return err
				}
				wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: beforeQuery, allQueries: true, large: &transferred})
				wrapped.SetMaxOpenConns(1)
				original := s.db
				defer original.Close()
				s.db = wrapped
				s.QQMusic.interval = 0
				s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { sent = true; return lrclibResponse(200, qqSample), nil })
				_, err = s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
				if !changed || err == nil || sent != (phase == "post-response") {
					t.Fatalf("changed=%v err=%v sent=%v", changed, err, sent)
				}
				if transferred {
					t.Error("snapshot transferred concurrent oversized data")
				}
				if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&after); err != nil {
					t.Fatal(err)
				}
				if phase != "admission" {
					before++
				}
				if before != after {
					t.Fatalf("history changed: %d -> %d", before, after)
				}
				var kept bool
				statement := "SELECT octet_length(source)=? FROM jobs WHERE id=?"
				if field == "body" {
					statement = "SELECT json_extract(body,'$.Message')=? FROM jobs WHERE id=?"
					err = other.QueryRow(statement, large, j.ID).Scan(&kept)
				} else {
					err = other.QueryRow(statement, len(large), j.ID).Scan(&kept)
				}
				if err != nil || !kept {
					t.Fatalf("concurrent data lost: %v", err)
				}
			})
		}
	}
}

func TestQQMusicBoundedReadJournalIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, statement string
		want            error
	}{
		{"duplicate", `UPDATE jobs SET body=substr(body,1,length(body)-1) || ',"Pending":null,"pending":null}' WHERE id=?`, errAmbiguousJournal},
		{"unsupported", `UPDATE jobs SET body=json_set(body,'$.Pending',json('{"FutureField":1}')) WHERE id=?`, errUnsupportedPendingJournal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			if _, err := s.db.Exec(tc.statement, j.ID); err != nil {
				t.Fatal(err)
			}
			_, _, err := s.qqMusicGetWithBody(j.ID, MaxInitialRecordBytes, MaxInitialRecordBytes)
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
		})
	}
}

func TestQQMusicDispatchGuardQueryFailure(t *testing.T) {
	for _, cancellation := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%v", cancellation), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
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
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			injected := errors.New("private database guard failure")
			if cancellation {
				injected = context.Canceled
			}
			var before, after int
			if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&before); err != nil {
				t.Fatal(err)
			}
			var pendingBegins int
			var startBody string
			var triggered, transferred, sent bool
			beforeBegin := func() error {
				var pending string
				err := other.QueryRow("SELECT until FROM qq_music_cooldown WHERE id=1").Scan(&pending)
				if errors.Is(err, sql.ErrNoRows) || err == nil && pending != "pending" {
					return nil
				}
				if err != nil {
					return err
				}
				pendingBegins++
				return nil
			}
			beforeQuery := func(query string) error {
				if triggered || pendingBegins < 2 || !strings.Contains(query, "SELECT octet_length(source)") {
					return nil
				}
				if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&startBody); err != nil {
					return err
				}
				triggered = true
				if cancellation {
					cancel()
				}
				return injected
			}
			wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeBegin: beforeBegin, beforeQuery: beforeQuery, large: &transferred})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			s.QQMusic.interval = 0
			s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { sent = true; return lrclibResponse(200, qqSample), nil })
			rev, err := s.SearchQQMusic(ctx, j.ID, j.Revision, j.SourceHash, nil, true)
			if !triggered || !errors.Is(err, injected) || sent || rev != j.Revision+1 {
				t.Fatalf("triggered=%v err=%v sent=%v revision=%d", triggered, err, sent, rev)
			}
			var body string
			if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); err != nil {
				t.Fatal(err)
			}
			if body != startBody {
				t.Error("guard refusal changed the search-start body")
			}
			var status string
			if err := other.QueryRow("SELECT json_extract(body,'$.QQMusicSearch.Status') FROM jobs WHERE id=?", j.ID).Scan(&status); err != nil || status != "incomplete" {
				t.Fatalf("search-start status=%q err=%v", status, err)
			}
			if err := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != before+1 {
				t.Fatalf("history changed: got %d want %d", after, before+1)
			}
		})
	}
}

func TestQQMusicLargeValidSavedReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	message := strings.Repeat("large review text ", 26000)
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", message, j.ID); err != nil {
		t.Fatal(err)
	}
	var size int
	if err := s.db.QueryRow("SELECT octet_length(body) FROM jobs WHERE id=?", j.ID).Scan(&size); err != nil {
		t.Fatal(err)
	}
	if size < 450000 || size >= MaxInitialRecordBytes {
		t.Fatalf("unexpected fixture size: %d", size)
	}
	s.QQMusic.interval = 0
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { return lrclibResponse(200, qqSample), nil })
	if _, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true); err != nil {
		t.Fatal(err)
	}
	got := mustJob(t, s)
	if got.Message != message || got.QQMusicSearch == nil || got.QQMusicSearch.Status != "results" {
		t.Fatal("large review or result was not retained")
	}
}

func TestQQMusicGuardAndCooldownFailurePreserveCause(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, err := s.db.Exec(`CREATE TRIGGER reject_qq_cooldown BEFORE UPDATE ON qq_music_cooldown WHEN NEW.until <> 'pending' BEGIN SELECT RAISE(FAIL,'synthetic cooldown failure'); END`); err != nil {
		t.Fatal(err)
	}
	cause := errors.New("synthetic dispatch guard failure")
	ctx := context.WithValue(t.Context(), qqMusicDispatchGuardKey{}, func() (func(), error) { return nil, cause })
	s.QQMusic.interval = 0
	var sent bool
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { sent = true; return lrclibResponse(200, qqSample), nil })
	_, err := s.QQMusic.search(ctx, "title", "artist")
	var refusal *QQMusicDispatchRefusal
	var provider *ProviderError
	if !errors.Is(err, cause) || !errors.As(err, &refusal) || !errors.As(err, &provider) || !s.QQMusic.disabled || sent {
		t.Fatalf("err=%v disabled=%v sent=%v", err, s.QQMusic.disabled, sent)
	}
}

func TestQQMusicNetworkFailureRemainsVisible(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	s.QQMusic.interval = 0
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("synthetic network failure") })
	_, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
	var recovery *QQMusicRecoveryError
	if !errors.As(err, &recovery) {
		t.Fatalf("missing recovery error: %v", err)
	}
	got := mustJob(t, s)
	if got.QQMusicSearch == nil || got.QQMusicSearch.Status != "failed" || !strings.Contains(got.QQMusicSearch.Failure, "could not be reached") {
		t.Fatalf("network failure not saved: %+v", got.QQMusicSearch)
	}
}

func TestQQMusicCanceledAfterDispatchRequiresRecovery(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	s.QQMusic.interval = 0
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, context.Canceled
	})
	_, err := s.SearchQQMusic(ctx, j.ID, j.Revision, j.SourceHash, nil, true)
	if !errors.Is(err, context.Canceled) || err == nil || !strings.Contains(err.Error(), "manual recovery") {
		t.Fatalf("lost cancellation or recovery: %v", err)
	}
	got := mustJob(t, s)
	if got.Source != j.Source || got.SourceHash != j.SourceHash || got.QQMusicSearch == nil || got.QQMusicSearch.Status != "failed" || !strings.Contains(got.QQMusicSearch.Failure, "manual recovery") || !strings.Contains(got.QQMusicSearch.Failure, "canceled") {
		t.Fatalf("lost source or failure: %+v", got.QQMusicSearch)
	}
	_, err = s.SearchQQMusic(t.Context(), got.ID, got.Revision, got.SourceHash, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	got = mustJob(t, s)
	if calls != 1 || got.QQMusicSearch == nil || !strings.Contains(got.QQMusicSearch.Failure, "manual recovery") {
		t.Fatalf("subsequent search dispatched or hid recovery: calls=%d evidence=%+v", calls, got.QQMusicSearch)
	}
}

func TestQQMusicConcurrentEditPreservesFailedDispatch(t *testing.T) {
	for _, mode := range []string{"network", "context", "transport"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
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
			var sent, changed, large bool
			var editorBody string
			var editorHistory int
			wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, allQueries: true, large: &large, beforeQuery: func(q string) error {
				if !sent || changed {
					return nil
				}
				if _, e := other.Exec("UPDATE jobs SET body=json_set(body,'$.Message','concurrent edit') WHERE id=?", j.ID); e != nil {
					return e
				}
				if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&editorBody); e != nil {
					return e
				}
				if e := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&editorHistory); e != nil {
					return e
				}
				changed = true
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.QQMusic.interval = 0
			calls := 0
			s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
				calls++
				sent = true
				if mode == "context" {
					cancel()
				}
				if mode != "network" {
					return nil, context.Canceled
				}
				return nil, errors.New("synthetic network failure")
			})
			_, err = s.SearchQQMusic(ctx, j.ID, j.Revision, j.SourceHash, nil, true)
			if !changed || calls != 1 || err == nil || !strings.Contains(err.Error(), "manual recovery") || !strings.Contains(err.Error(), "review changed") || (mode != "network" && !errors.Is(err, context.Canceled)) {
				t.Fatalf("changed=%v calls=%d err=%v", changed, calls, err)
			}
			var body string
			var count int
			if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); e != nil {
				t.Fatal(e)
			}
			if e := other.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&count); e != nil {
				t.Fatal(e)
			}
			if body != editorBody || count != editorHistory || large {
				t.Fatalf("concurrent data or history changed: history %d/%d large=%v", count, editorHistory, large)
			}
		})
	}
}

func TestQQMusicRecoveryRetainsDatabaseError(t *testing.T) {
	for _, phase := range []string{"read", "save"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("synthetic database failure")
			var sent, large bool
			wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, allQueries: true, large: &large, beforeQuery: func(string) error {
				if sent && phase == "read" {
					return failure
				}
				return nil
			}, beforeBegin: func() error {
				if sent && phase == "save" {
					return failure
				}
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			s.QQMusic.interval = 0
			calls := 0
			s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
				calls++
				sent = true
				return nil, errors.New("synthetic network failure")
			})
			_, err = s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
			if calls != 1 || !errors.Is(err, failure) || !strings.Contains(err.Error(), "manual recovery") {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestQQMusicOrdinaryProviderFailureStillSaves(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	calls := 0
	s.QQMusic.interval = 0
	s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	_, err := s.SearchQQMusic(t.Context(), j.ID, j.Revision, j.SourceHash, nil, true)
	if err != nil {
		t.Fatalf("ordinary provider error changed: %v", err)
	}
	got := mustJob(t, s)
	if calls != 1 || got.QQMusicSearch == nil || got.QQMusicSearch.Status != "failed" || !strings.Contains(got.QQMusicSearch.Failure, "503") {
		t.Fatalf("calls=%d result=%+v", calls, got.QQMusicSearch)
	}
}

func TestQQMusicCooldownDatabaseFailurePreservesCause(t *testing.T) {
	for _, phase := range []string{"read", "reserve", "finish", "finish-canceled"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			failure := errors.New("private synthetic SQL failure")
			var sent, large bool
			wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, large: &large,
				beforeQuery: func(q string) error {
					if phase == "read" && strings.Contains(q, "SELECT until FROM qq_music_cooldown") {
						return failure
					}
					return nil
				},
				beforeExec: func(q string) error {
					if strings.Contains(q, "INSERT INTO qq_music_cooldown") && (phase == "reserve" && !sent || strings.HasPrefix(phase, "finish") && sent) {
						return failure
					}
					return nil
				},
			})
			defer wrapped.Close()
			s.QQMusic.db = wrapped
			s.QQMusic.interval = 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.QQMusic.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
				sent = true
				if phase == "finish-canceled" {
					cancel()
				}
				return lrclibResponse(200, qqSample), nil
			})
			_, err = s.SearchQQMusic(ctx, j.ID, j.Revision, j.SourceHash, nil, true)
			if !errors.Is(err, failure) {
				t.Errorf("lost database cause: %v", err)
			}
			if phase == "finish-canceled" && !errors.Is(err, context.Canceled) {
				t.Errorf("lost cancellation: %v", err)
			}
			if sent != strings.HasPrefix(phase, "finish") {
				t.Errorf("sent=%v", sent)
			}
			got := mustJob(t, s)
			if got.QQMusicSearch == nil || got.QQMusicSearch.Status != "incomplete" || got.QQMusicSearch.Failure != "" {
				t.Errorf("fabricated provider failure: %+v", got.QQMusicSearch)
			}
			if strings.HasPrefix(phase, "finish") && (err == nil || !strings.Contains(err.Error(), "manual recovery")) {
				t.Errorf("missing recovery: %v", err)
			}
		})
	}
}
