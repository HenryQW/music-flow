package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"modernc.org/sqlite"
)

type reviewSnapshotConnector struct {
	driver.Connector
	afterCommit func() error
}

func (c reviewSnapshotConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &reviewSnapshotConn{albumGapSQLiteConn: base, afterCommit: c.afterCommit}, nil
}

type reviewSnapshotConn struct {
	albumGapSQLiteConn
	afterCommit func() error
}

func (c *reviewSnapshotConn) Begin() (driver.Tx, error) {
	return c.BeginTx(context.Background(), driver.TxOptions{})
}
func (c *reviewSnapshotConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.albumGapSQLiteConn.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &reviewSnapshotTx{Tx: tx, afterCommit: c.afterCommit}, nil
}

type reviewSnapshotTx struct {
	driver.Tx
	afterCommit func() error
}

func (t *reviewSnapshotTx) Commit() error {
	if err := t.Tx.Commit(); err != nil {
		return err
	}
	return t.afterCommit()
}

func TestReviewSnapshotReleasedBeforeSourceChecks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j, want := releaseReview(t, s)
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err = writer.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	wrapped := sql.OpenDB(reviewSnapshotConnector{Connector: base, afterCommit: func() error { close(entered); <-resume; return nil }})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	s.db = wrapped
	defer func() { s.db = original; wrapped.Close() }()
	type result struct {
		page ReleaseReusePage
		err  error
	}
	done := make(chan result, 1)
	go func() { p, err := s.ReviewReleaseValues(j.ID); done <- result{p, err} }()
	select {
	case <-entered:
	case r := <-done:
		t.Fatalf("comparison ended before snapshot commit: %v", r.err)
	case <-time.After(5 * time.Second):
		close(resume)
		t.Fatal("comparison did not close snapshot")
	}
	// The review is paused after snapshot closure and before authority hashes files.
	if _, err := writer.Exec("INSERT INTO jobs(source,body) VALUES(?,?)", "new unrelated", `{"Source":"new unrelated"}`); err != nil {
		close(resume)
		t.Fatal(err)
	}
	var busy, logFrames, checkpointed int
	if err := writer.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil || busy != 0 {
		close(resume)
		t.Fatalf("checkpoint blocked: busy=%d log=%d checkpointed=%d error=%v", busy, logFrames, checkpointed, err)
	}
	close(resume)
	r := <-done
	if r.err != nil || r.page.Token != want.Token {
		t.Fatalf("snapshot changed after writer: %v", r.err)
	}
}

func TestReviewSnapshotCommitFailureStopsComparison(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j, _ := releaseReview(t, s)
	base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("snapshot close failed")
	wrapped := sql.OpenDB(reviewSnapshotConnector{Connector: base, afterCommit: func() error { return failure }})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	s.db = wrapped
	defer func() { s.db = original; wrapped.Close() }()
	if _, err := s.ReviewReleaseValues(j.ID); !errors.Is(err, failure) {
		t.Fatalf("close error lost: %v", err)
	}
}
