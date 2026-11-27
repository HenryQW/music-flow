package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// A second connection adds a journal at ProcessOne's writer transaction,
// after the ordinary guard and filesystem preflight.
func TestWorkerJournalGuardAtWriterBoundaryKeepsRunAlive(t *testing.T) {
	for _, scenario := range []string{"journal", "malformed", "journal-and-row-edit"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, first := retryFixture(t, false)
			defer s.Close()
			journal := first.Pending
			first.Pending = nil
			first.PublishedStem = ""
			if err := s.save(&first); err != nil {
				t.Fatal(err)
			}
			other := first
			other.ID = 0
			other.Source = "other.m4a"
			other.State = "held"
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			other.Pending = journal
			raw, err := json.Marshal(other)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "malformed" {
				raw = []byte("{")
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			outside, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer outside.Close()
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			inserted := make(chan struct{})
			begins := 0
			var editedRaw string
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				p, ok := s.processing[first.ID]
				if !ok || p.name != "Publication journal" {
					return nil
				}
				begins++
				if begins == 1 {
					if _, e := outside.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), other.ID); e != nil {
						return e
					}
					close(inserted)
				} else if begins == 2 && scenario == "journal-and-row-edit" {
					var body string
					if e := outside.QueryRow("SELECT body FROM jobs WHERE id=?", first.ID).Scan(&body); e != nil {
						return e
					}
					var fields map[string]json.RawMessage
					if e := json.Unmarshal([]byte(body), &fields); e != nil {
						return e
					}
					fields["Message"] = json.RawMessage(`"synthetic external edit"`)
					bytes, e := json.Marshal(fields)
					if e != nil {
						return e
					}
					editedRaw = string(bytes)
					_, e = outside.Exec("UPDATE jobs SET body=? WHERE id=?", editedRaw, first.ID)
					return e
				}
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			if _, err = wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
				t.Fatal(err)
			}
			originalDB := s.db
			s.db = wrapped
			defer originalDB.Close()
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				if scenario == "malformed" {
					_, err := s.ProcessOne(ctx)
					done <- err
					return
				}
				done <- s.Run(ctx)
			}()
			returned := false
			defer func() {
				cancel()
				if !returned {
					select {
					case <-done:
					case <-time.After(3 * time.Second):
						t.Error("run did not stop")
					}
				}
			}()
			select {
			case <-inserted:
			case err := <-done:
				returned = true
				t.Fatalf("run stopped before boundary: %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not reach writer boundary")
			}
			if scenario == "journal-and-row-edit" {
				select {
				case err := <-done:
					returned = true
					if err == nil || !strings.Contains(err.Error(), "job changed during processing; save refused") {
						t.Fatalf("changed row was not refused: %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("changed row did not stop the save")
				}
				var after string
				if err := outside.QueryRow("SELECT body FROM jobs WHERE id=?", first.ID).Scan(&after); err != nil || editedRaw == "" || after != editedRaw {
					t.Fatal("external row edit overwritten", err)
				}
			} else {
				if scenario == "malformed" {
					select {
					case err := <-done:
						returned = true
						if err != nil {
							t.Fatalf("malformed peer did not produce a safe hold: %v", err)
						}
					case <-time.After(10 * time.Second):
						t.Fatal("worker did not save the malformed-peer hold")
					}
				} else {
					select {
					case err := <-done:
						returned = true
						j, e := s.Get(first.ID)
						t.Fatalf("run exited after writer guard: err=%v state=%s pending=%v read=%v", err, j.State, j.Pending != nil, e)
					case <-time.After(500 * time.Millisecond):
					}
				}
				j, err := s.Get(first.ID)
				message := "interrupted publication journal"
				if scenario == "malformed" {
					message = "cannot be checked for an interrupted publication"
				}
				if err != nil || j.State != "held" || j.Pending != nil || j.PublishedStem != first.PublishedStem || !strings.Contains(j.Message, message) || len(j.Message) > 512 {
					t.Fatalf("expected saved short unjournaled hold: state=%s pending=%v stem=%q message=%q error=%v", j.State, j.Pending != nil, j.PublishedStem, j.Message, err)
				}
			}
			var rawAfter string
			if err := outside.QueryRow("SELECT body FROM jobs WHERE id=?", other.ID).Scan(&rawAfter); err != nil || rawAfter != string(raw) {
				t.Fatal("external journal changed", err)
			}
			stages, err := os.ReadDir(filepath.Join(s.OutputPath, ".staging"))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, stage := range stages {
				if strings.HasPrefix(stage.Name(), fmt.Sprintf("job-%d-", first.ID)) {
					found = true
				}
			}
			if !found {
				t.Fatal("prepared stage was not retained")
			}
		})
	}
}

type stalledOwnedRead struct {
	io.Reader
	entered chan struct{}
	release <-chan struct{}
	once    sync.Once
}

func (r *stalledOwnedRead) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.entered) })
	<-r.release
	return r.Reader.Read(p)
}

// Pause the third owned-output read, which is the preflight after waiting.
// A real read may stall inside the kernel; this fixture releases it after the
// test has checked store progress and changed the context or durable state.
func TestWorkerPreflightAllowsProgressAndCancellation(t *testing.T) {
	for _, scenario := range []string{"cancel", "source", "journal", "row"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, first := retryFixture(t, true)
			defer s.Close()
			journal := first.Pending
			first.Pending = nil
			if err := s.save(&first); err != nil {
				t.Fatal(err)
			}
			originalDigest := digest
			entered, release := make(chan struct{}), make(chan struct{})
			releaseRead := sync.OnceFunc(func() { close(release) })
			count := 0
			digest = func(r io.Reader) (string, error) {
				if c, ok := r.(contextReader); ok {
					if f := hashReaderFile(c.r); f != nil && f.Name() == "library/track.m4a" {
						count++
						if count == 3 {
							c.r = &stalledOwnedRead{Reader: c.r, entered: entered, release: release}
							r = c
						}
					}
				}
				return originalDigest(r)
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { _, err := s.ProcessOne(ctx); done <- err }()
			stopped := false
			defer func() {
				cancel()
				if !stopped {
					releaseRead()
					select {
					case <-done:
					case <-time.After(10 * time.Second):
						t.Error("worker did not stop")
					}
				}
				digest = originalDigest
			}()
			select {
			case <-entered:
			case err := <-done:
				stopped = true
				t.Fatalf("worker stopped before owned preflight: %v count=%d", err, count)
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not enter stalled owned preflight")
			}
			progress := make(chan error, 1)
			go func() { _, err := s.Get(first.ID); progress <- err }()
			select {
			case err := <-progress:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("stalled preflight blocked store progress")
			}
			switch scenario {
			case "cancel":
				cancel()
			case "source":
				if err := s.input.WriteFile(first.Source, []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "journal":
				other := first
				other.ID = 0
				other.Source = "other.m4a"
				other.State = "held"
				other.Pending = journal
				s.mu.Lock()
				err := s.save(&other)
				s.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			case "row":
				if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", "external.m4a", first.ID); err != nil {
					t.Fatal(err)
				}
			}
			releaseRead()
			var processErr error
			select {
			case processErr = <-done:
				stopped = true
			case <-time.After(10 * time.Second):
				t.Fatal("worker did not stop after read released")
			}
			got, err := s.Get(first.ID)
			if err != nil || got.Pending != nil {
				t.Fatalf("unexpected job after preflight: state=%s pending=%v err=%v", got.State, got.Pending != nil, err)
			}
			switch scenario {
			case "cancel":
				if processErr != nil || got.State != "queued" {
					t.Fatalf("cancellation ignored: state=%s error=%v", got.State, processErr)
				}
			case "source":
				if processErr != nil || got.State != "held" || !strings.Contains(got.Message, "source changed") {
					t.Fatalf("source change missed: state=%s message=%s error=%v", got.State, got.Message, processErr)
				}
			case "journal":
				if processErr != nil || got.State != "held" || !strings.Contains(got.Message, "interrupted publication journal") {
					t.Fatalf("journal change missed: state=%s message=%s error=%v", got.State, got.Message, processErr)
				}
			case "row":
				var source string
				if e := s.db.QueryRow("SELECT source FROM jobs WHERE id=?", first.ID).Scan(&source); e != nil || source != "external.m4a" || processErr == nil || !strings.Contains(processErr.Error(), "job changed during processing; save refused") {
					t.Fatalf("row change overwritten: source=%s query=%v process=%v", source, e, processErr)
				}
			}
			out, err := s.output.ReadFile("library/track.m4a")
			if err != nil || string(out) != "old external audio" {
				t.Fatalf("owned output changed: %q %v", out, err)
			}
		})
	}
}
