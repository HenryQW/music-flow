package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"modernc.org/sqlite"
)

// A second connection changes only the worker's saved row after a real journal
// is committed and before the final guard. No query error is injected.
func TestPublicationRejectsExternallyChangedJournal(t *testing.T) {
	for _, scenario := range []string{"clear-pending", "change-pending", "source-column", "source-body"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, first := retryFixture(t, false)
			defer s.Close()
			first.Pending = nil
			if err := s.save(&first); err != nil {
				t.Fatal(err)
			}
			dbpath := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			outside, err := sql.Open("sqlite", dbpath)
			if err != nil {
				t.Fatal(err)
			}
			defer outside.Close()
			inspect := inspectStaged
			defer func() { inspectStaged = inspect }()
			entered, gate := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			inspectStaged = func(path string) (Metadata, error) { m, e := inspect(path); close(entered); <-gate; return m, e }
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, e := s.ProcessOne(ctx); done <- e }()
			stopped := false
			defer func() {
				release()
				if !stopped {
					select {
					case <-done:
					case <-time.After(10 * time.Second):
						t.Error("worker did not stop")
					}
				}
			}()
			select {
			case <-entered:
			case e := <-done:
				stopped = true
				t.Fatalf("worker stopped before journal inspection: %v", e)
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not reach saved journal")
			}
			current, err := s.Get(first.ID)
			if err != nil || current.State != "active" || current.Pending == nil || len(current.Pending.New) == 0 {
				t.Fatalf("worker did not save journal: job=%+v err=%v", current, err)
			}
			journal := *current.Pending
			dest := journal.New[0].Path
			if !strings.HasPrefix(journal.Directory, ".staging/job-") || !strings.HasSuffix(journal.New[0].Stage, "audio.m4a") {
				t.Fatalf("not a generated worker stage: %+v", journal)
			}
			files, err := stageSnapshot(s.OutputPath)
			if err != nil {
				t.Fatal(err)
			}
			for p := range files {
				if !strings.HasPrefix(p, journal.Directory+string(filepath.Separator)) {
					delete(files, p)
				}
			}
			if len(files) == 0 {
				t.Fatal("generated stage is empty")
			}
			switch scenario {
			case "clear-pending":
				_, err = outside.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',NULL) WHERE id=?`, first.ID)
			case "change-pending":
				_, err = outside.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending.New[0].Path','library/external.m4a') WHERE id=?`, first.ID)
			case "source-column":
				_, err = outside.Exec(`UPDATE jobs SET source='external.m4a' WHERE id=?`, first.ID)
			case "source-body":
				_, err = outside.Exec(`UPDATE jobs SET body=json_set(body,'$.Source','external.m4a') WHERE id=?`, first.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			var beforeBody, beforeSource string
			if err = outside.QueryRow("SELECT body, source FROM jobs WHERE id=?", first.ID).Scan(&beforeBody, &beforeSource); err != nil {
				t.Fatal(err)
			}
			release()
			var workerErr error
			select {
			case workerErr = <-done:
				stopped = true
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not finish")
			}
			var afterBody, afterSource string
			if err = outside.QueryRow("SELECT body, source FROM jobs WHERE id=?", first.ID).Scan(&afterBody, &afterSource); err != nil {
				t.Fatal(err)
			}
			afterFiles, err := stageSnapshot(s.OutputPath)
			if err != nil {
				t.Fatal(err)
			}
			for p := range afterFiles {
				if !strings.HasPrefix(p, journal.Directory+string(filepath.Separator)) {
					delete(afterFiles, p)
				}
			}
			_, outputErr := os.Stat(filepath.Join(s.OutputPath, dest))
			var parsed struct{ Pending json.RawMessage }
			if err = json.Unmarshal([]byte(afterBody), &parsed); err != nil {
				t.Fatal(err)
			}
			if workerErr == nil || beforeBody != afterBody || beforeSource != afterSource || !reflect.DeepEqual(files, afterFiles) || !os.IsNotExist(outputErr) {
				t.Fatalf("external edit allowed publication or was overwritten: worker=%v bodySame=%v sourceSame=%v stageSame=%v output=%v durablePending=%s", workerErr, beforeBody == afterBody, beforeSource == afterSource, reflect.DeepEqual(files, afterFiles), outputErr, parsed.Pending)
			}
		})
	}
}

func TestPublicationRequiresDurableAncestors(t *testing.T) {
	if openat2Missing.Load() {
		t.Skip("requires the confined directory-open fault probe")
	}
	for _, scenario := range []struct {
		name, parent, failureStage string
		fresh, moved               bool
	}{
		{name: "fresh staging", parent: ".staging", failureStage: "Output staging", fresh: true},
		{name: "recovery staging", parent: ".staging", failureStage: "Publication"},
		{name: "before destination move", parent: "library", failureStage: "Publication"},
		{name: "after destination move", parent: "library", failureStage: "Publication", moved: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, _, first := retryFixture(t, false)
			defer s.Close()
			first.PublishedStem = "library/artist/album/track"
			journal := first.Pending
			for i := range journal.New {
				f := &journal.New[i]
				f.Path = first.PublishedStem + filepath.Ext(f.Path)
			}
			if scenario.fresh {
				first.Pending = nil
			}
			if err := s.save(&first); err != nil {
				t.Fatal(err)
			}
			audio := journal.New[0]
			if scenario.moved {
				if err := s.output.MkdirAll(filepath.Dir(audio.Path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := move(s.output, audio.Stage, audio.Path, unix.RENAME_NOREPLACE); err != nil {
					t.Fatal(err)
				}
			}
			originalOpen := openat2
			defer func() { openat2 = originalOpen }()
			// A directory-open failure prevents syncing this ancestor. File
			// lookups and rename endpoints still use the real filesystem.
			openat2 = func(dir int, path string, how *unix.OpenHow) (int, error) {
				if path == scenario.parent && how.Flags&unix.O_DIRECTORY != 0 {
					return -1, unix.ESTALE
				}
				return originalOpen(dir, path, how)
			}
			failed := runJob(t, s)
			if failed.State != "queued" || failed.Retry == nil || failed.Retry.Count != 1 ||
				!strings.HasPrefix(failed.Retry.Cause, scenario.failureStage+": ") || !reflect.DeepEqual(first.Pending, failed.Pending) {
				t.Fatalf("ancestor failure lost the retry boundary: state=%s pending=%v message=%s", failed.State, failed.Pending, failed.Message)
			}
			if scenario.moved {
				if err := checkHash(s.output, audio.Path, audio.Hash, "moved output changed"); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.output.Lstat(audio.Path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("file moved before its destination was durable", err)
			}
			openat2 = originalOpen
			retryDue(t, s, failed)
			got := runJob(t, s)
			if got.State != "published" || got.Pending != nil || len(got.Owned) != 2 {
				t.Fatal("retry did not complete publication", got.State, got.Message)
			}
		})
	}
}

func TestPublicationHashRejectsGrowthBeyondLimit(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "synthetic-audio"
	if err := root.WriteFile(name, []byte("small file"), 0600); err != nil {
		t.Fatal(err)
	}
	originalDigest := digest
	defer func() { digest = originalDigest }()
	var read int64
	digest = func(r io.Reader) (string, error) {
		// Extend the sparse fixture after the size check, without allocating media.
		if err := os.Truncate(filepath.Join(dir, name), maxScanFileBytes+4096); err != nil {
			t.Fatal(err)
		}
		var err error
		read, err = io.Copy(io.Discard, r)
		return "synthetic digest", err
	}
	hash, err := rootHashContext(t.Context(), root, name)
	var hold safetyHold
	if hash != "" || !errors.As(err, &hold) || read != maxScanFileBytes+1 {
		t.Fatalf("growing file escaped the bounded integrity check: hash=%q read=%d error=%v", hash, read, err)
	}
}

func hashReaderFile(r io.Reader) *os.File {
	if limited, ok := r.(*io.LimitedReader); ok {
		r = limited.R
	}
	f, _ := r.(*os.File)
	return f
}

// Cancel while publish is hashing, then prove another SQLite connection cannot
// change the active journal until the filesystem transition and completion commit.
func TestPublicationWriterLockSurvivesCancellation(t *testing.T) {
	s, _, first := retryFixture(t, false)
	defer s.Close()
	first.Pending = nil
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	dbpath := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	outside, err := sql.Open("sqlite", dbpath)
	if err != nil {
		t.Fatal(err)
	}
	defer outside.Close()
	if _, err := outside.Exec("PRAGMA busy_timeout=250"); err != nil {
		t.Fatal(err)
	}
	originalDigest := digest
	defer func() { digest = originalDigest }()
	entered, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	digest = func(r io.Reader) (string, error) {
		if cr, ok := r.(contextReader); ok {
			// Only publication opens the stage relative to its held parent.
			if f := hashReaderFile(cr.r); f != nil && f.Name() == "audio.m4a" {
				close(entered)
				<-gate
			}
		}
		return originalDigest(r)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := s.ProcessOne(ctx); done <- err }()
	stopped := false
	defer func() {
		release()
		if !stopped {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("worker did not stop")
			}
		}
	}()
	select {
	case <-entered:
	case err := <-done:
		stopped = true
		t.Fatalf("worker stopped before publication: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not reach publication")
	}
	cancel()
	_, err = outside.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',NULL) WHERE id=?`, first.ID)
	if err == nil || !strings.Contains(err.Error(), "database is locked") {
		t.Fatalf("external writer was not excluded after cancellation: %v", err)
	}
	if _, err := outside.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	type result struct {
		n   int64
		err error
	}
	writerDone := make(chan result, 1)
	go func() {
		r, err := outside.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',NULL) WHERE id=? AND json_extract(body,'$.State')='active'`, first.ID)
		if err != nil {
			writerDone <- result{err: err}
			return
		}
		n, err := r.RowsAffected()
		writerDone <- result{n: n, err: err}
	}()
	release()
	select {
	case err := <-done:
		stopped = true
		if err != nil {
			t.Fatalf("publication did not finish: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not finish")
	}
	select {
	case r := <-writerDone:
		if r.err != nil || r.n != 0 {
			t.Fatalf("writer saw active row after publication: rows=%d err=%v", r.n, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("writer did not finish")
	}
	job, err := s.Get(first.ID)
	if err != nil || job.State != "published" || job.Pending != nil {
		t.Fatalf("completion was not committed: job=%+v err=%v", job, err)
	}
	if len(job.Owned) == 0 {
		t.Fatal("published output was not recorded")
	}
	if _, err = os.Stat(filepath.Join(s.OutputPath, job.Owned[0].Path)); err != nil {
		t.Fatalf("published output missing: %v", err)
	}
}

func TestPublicationCompletionFailureRetainsRecoverableJournal(t *testing.T) {
	s, reopen, first := retryFixture(t, false)
	defer func() { s.Close() }()
	first.Pending = nil
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER synthetic_completion_failure BEFORE UPDATE OF body ON jobs WHEN json_extract(NEW.body,'$.State')='published' BEGIN SELECT RAISE(FAIL,'synthetic completion failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcessOne(t.Context()); err == nil || !strings.Contains(err.Error(), "synthetic completion failure") {
		t.Fatalf("completion error did not surface: %v", err)
	}
	job, err := s.Get(first.ID)
	if err != nil || job.State != "active" || job.Pending == nil {
		t.Fatalf("saved journal was not retained: job=%+v err=%v", job, err)
	}
	journal := *job.Pending
	for _, f := range journal.New {
		h, err := rootHash(s.output, f.Path)
		if err != nil || h != f.Hash {
			t.Fatalf("published file does not match retained journal: %s %v", f.Path, err)
		}
	}
	if _, err := s.db.Exec("DROP TRIGGER synthetic_completion_failure"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	job, err = s.Get(first.ID)
	if err != nil || job.State != "queued" || !reflect.DeepEqual(job.Pending, &journal) {
		t.Fatalf("restart lost journal: job=%+v err=%v", job, err)
	}
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatalf("journal recovery failed: %v", err)
	}
	job, err = s.Get(first.ID)
	if err != nil || job.State != "published" || job.Pending != nil {
		t.Fatalf("recovery did not complete: job=%+v err=%v", job, err)
	}
	for _, f := range journal.New {
		h, err := rootHash(s.output, f.Path)
		if err != nil || h != f.Hash {
			t.Fatalf("recovery changed published file: %s %v", f.Path, err)
		}
	}
}

type publicationLockConnector struct {
	driver.Connector
	store   *Store
	id      int64
	entered chan struct{}
}

func (c publicationLockConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks required interfaces")
	}
	return &publicationLockConn{albumGapSQLiteConn: base, store: c.store, id: c.id, entered: c.entered}, nil
}

type publicationLockConn struct {
	albumGapSQLiteConn
	store   *Store
	id      int64
	entered chan struct{}
}

func (c *publicationLockConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if q == "DELETE FROM job_changes WHERE 0" && c.store.processing[c.id].name == "Publication" {
		close(c.entered)
	}
	return c.albumGapSQLiteConn.ExecContext(ctx, q, args)
}

func TestPublicationCancellationWhileWriterBusy(t *testing.T) {
	s, _, first := retryFixture(t, false)
	defer s.Close()
	first.Pending = nil
	if err := s.save(&first); err != nil {
		t.Fatal(err)
	}
	dbpath := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	outside, err := sql.Open("sqlite", dbpath)
	if err != nil {
		t.Fatal(err)
	}
	defer outside.Close()
	base, err := sqlite.NewConnector(dbpath)
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	db := sql.OpenDB(publicationLockConnector{Connector: base, store: s, id: first.ID, entered: entered})
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	old := s.db
	s.db = db
	defer old.Close()
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	atInspect, gate := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	inspectStaged = func(path string) (Metadata, error) { m, e := inspect(path); close(atInspect); <-gate; return m, e }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := s.ProcessOne(ctx); done <- e }()
	stopped := false
	defer func() {
		release()
		if !stopped {
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("worker did not stop")
			}
		}
	}()
	select {
	case <-atInspect:
	case e := <-done:
		stopped = true
		t.Fatalf("worker stopped before final boundary: %v", e)
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not reach journal")
	}
	tx, err := outside.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("UPDATE jobs SET body=body WHERE id=?", first.ID); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case <-entered:
	case e := <-done:
		stopped = true
		t.Fatalf("worker stopped before writer lock: %v", e)
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not attempt writer lock")
	}
	select {
	case e := <-done:
		stopped = true
		t.Fatalf("worker did not wait for the writer lock: %v", e)
	case <-time.After(150 * time.Millisecond):
	}
	cancel()
	select {
	case e := <-done:
		stopped = true
		if !errors.Is(e, context.Canceled) {
			t.Fatalf("cancellation did not surface: %v", e)
		}
	case <-time.After(2 * time.Second):
		tx.Rollback()
		select {
		case <-done:
			stopped = true
		case <-time.After(10 * time.Second):
			t.Error("worker remained stuck")
		}
		t.Fatal("worker did not respond to cancellation while SQLite writer was busy")
	}
	job, err := s.Get(first.ID)
	if err != nil || job.Pending == nil || job.State != "active" {
		t.Fatalf("saved journal changed: %+v %v", job, err)
	}
	if _, err = os.Stat(filepath.Join(s.OutputPath, job.Pending.New[0].Path)); !os.IsNotExist(err) {
		t.Fatalf("cancelled worker changed output: %v", err)
	}
}
