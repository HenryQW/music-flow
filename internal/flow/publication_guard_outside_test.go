package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"modernc.org/sqlite"
)

type outsideGuardFault struct {
	store            *Store
	outside          *sql.DB
	target, owner    int64
	scenario         string
	guardCount       int
	injected         bool
	rows             map[int64]string
	files            map[string][32]byte
	captureErr       error
	externalWriteErr error
}
type outsideFaultConnector struct {
	driver.Connector
	fault *outsideGuardFault
}

func (c outsideFaultConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks required interfaces")
	}
	return &outsideFaultConn{albumGapSQLiteConn: base, fault: c.fault}, nil
}

type outsideFaultConn struct {
	albumGapSQLiteConn
	fault *outsideGuardFault
}

func stageSnapshot(root string) (map[string][32]byte, error) {
	out := map[string][32]byte{}
	err := filepath.WalkDir(filepath.Join(root, ".staging"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("nonregular staging entry %s", path)
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		out[rel] = sha256.Sum256(data)
		return nil
	})
	return out, err
}
func (c *outsideFaultConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	f := c.fault
	p, ok := f.store.processing[f.target]
	if !f.injected && ok && len(args) > 0 {
		id, _ := args[0].Value.(int64)
		guard := strings.Contains(q, "json_each(CASE WHEN json_valid(j.body)")
		if guard {
			id, _ = args[len(args)-1].Value.(int64)
		}
		row := strings.Contains(q, "SELECT j.body, j.source, h.body_hash FROM jobs j LEFT JOIN edition_capacity_holds")
		hit := false
		if p.name == "Publication journal" {
			if guard && id == f.target {
				f.guardCount++
			}
			switch f.scenario {
			case "wait-guard":
				hit = guard && id == f.target
			case "waiter-row":
				hit = row && id == f.target
			case "owner-row":
				hit = row && id == f.owner
			case "excluded-guard":
				hit = guard && id == f.owner
			case "recheck-guard":
				hit = guard && id == f.target && f.guardCount == 2
			}
		}
		if (f.scenario == "final-new" || f.scenario == "final-pending" || f.scenario == "final-row-edit" || f.scenario == "final-rows") && p.name == "Publication" && guard && id == f.target {
			hit = true
		}
		if hit {
			f.injected = true
			if f.scenario == "final-row-edit" {
				_, f.externalWriteErr = f.outside.Exec("UPDATE jobs SET body=json_set(body, '$.Message', 'synthetic external edit') WHERE id=?", f.target)
			}
			f.rows = map[int64]string{}
			for _, job := range []int64{f.target, f.owner} {
				if job == 0 {
					continue
				}
				var body string
				if e := f.outside.QueryRow("SELECT body FROM jobs WHERE id=?", job).Scan(&body); e != nil {
					f.captureErr = e
					break
				}
				f.rows[job] = body
			}
			if f.captureErr == nil {
				f.files, f.captureErr = stageSnapshot(f.store.OutputPath)
			}
			if f.scenario == "final-rows" {
				rows, err := c.albumGapSQLiteConn.QueryContext(ctx, q, args)
				if err != nil {
					return nil, err
				}
				return &guardFaultRows{Rows: rows}, nil
			}
			return nil, errSyntheticGuardRead
		}
	}
	return c.albumGapSQLiteConn.QueryContext(ctx, q, args)
}

func TestWorkerOutsideGuardOperationalReadError(t *testing.T) {
	for _, scenario := range []string{"wait-guard", "waiter-row", "owner-row", "excluded-guard", "recheck-guard", "final-new", "final-pending", "final-row-edit", "final-rows"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, first := retryFixture(t, false)
			defer s.Close()
			waiting := strings.HasPrefix(scenario, "wait") || scenario == "owner-row" || scenario == "excluded-guard"
			if scenario != "final-pending" {
				first.Pending = nil
				if e := s.save(&first); e != nil {
					t.Fatal(e)
				}
			}
			target := first
			if waiting {
				m := *first.Approved
				m.Tags = maps.Clone(m.Tags)
				m.Tags["TITLE"] = []string{"Second synthetic track"}
				target = Job{Source: "second.m4a", SourceHash: first.SourceHash, ApprovedSourceHash: first.SourceHash, Approved: &m, Profile: first.Profile}
				data, e := s.input.ReadFile(first.Source)
				if e != nil {
					t.Fatal(e)
				}
				if e = s.input.WriteFile(target.Source, data, 0600); e != nil {
					t.Fatal(e)
				}
				target.queue()
				if e = s.save(&target); e != nil {
					t.Fatal(e)
				}
			}
			dbpath := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			outside, e := sql.Open("sqlite", dbpath)
			if e != nil {
				t.Fatal(e)
			}
			defer outside.Close()
			base, e := sqlite.NewConnector(dbpath)
			if e != nil {
				t.Fatal(e)
			}
			fault := &outsideGuardFault{store: s, outside: outside, target: target.ID, scenario: scenario}
			if waiting {
				fault.owner = first.ID
			}
			db := sql.OpenDB(outsideFaultConnector{Connector: base, fault: fault})
			db.SetMaxOpenConns(1)
			if _, e = db.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); e != nil {
				t.Fatal(e)
			}
			old := s.db
			s.db = db
			defer old.Close()
			inspect := inspectStaged
			defer func() { inspectStaged = inspect }()
			gate, entered := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(gate) })
			var ownerDone chan error
			if waiting {
				inspectStaged = func(path string) (Metadata, error) {
					m, e := inspect(path)
					if m.Value("TITLE") != "Second synthetic track" {
						close(entered)
						<-gate
					}
					return m, e
				}
				ownerDone = make(chan error, 1)
				go func() { _, e := s.ProcessOne(t.Context()); ownerDone <- e }()
				defer func() {
					release()
					select {
					case <-ownerDone:
					case <-time.After(10 * time.Second):
						t.Error("owner did not stop")
					}
				}()
				select {
				case <-entered:
				case e := <-ownerDone:
					t.Fatalf("owner stopped before journal: %v", e)
				case <-time.After(10 * time.Second):
					t.Fatal("owner did not reach journal")
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			_, processErr := s.ProcessOne(ctx)
			after := map[int64]string{}
			for id := range fault.rows {
				var body string
				if e := outside.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&body); e != nil {
					t.Fatal(e)
				}
				after[id] = body
			}
			files, e := stageSnapshot(s.OutputPath)
			if e != nil {
				t.Fatal(e)
			}
			var beforePending, afterPending json.RawMessage
			var b, a map[string]json.RawMessage
			_ = json.Unmarshal([]byte(fault.rows[target.ID]), &b)
			_ = json.Unmarshal([]byte(after[target.ID]), &a)
			beforePending = b["Pending"]
			afterPending = a["Pending"]
			_, writeErr := outside.Exec("UPDATE jobs SET body=body WHERE id=?", target.ID)
			_, outputErr := s.output.Stat("library/track.m4a")
			if scenario == "final-row-edit" {
				if fault.externalWriteErr == nil || !strings.Contains(fault.externalWriteErr.Error(), "database is locked") {
					t.Fatalf("external edit was not excluded during final guard: %v", fault.externalWriteErr)
				}
				if _, e := outside.Exec("UPDATE jobs SET body=json_set(body, '$.Message', 'synthetic external edit') WHERE id=?", target.ID); e != nil {
					t.Fatalf("external edit did not proceed after rollback: %v", e)
				}
				var edited string
				if e := outside.QueryRow("SELECT body FROM jobs WHERE id=?", target.ID).Scan(&edited); e != nil || !strings.Contains(edited, "synthetic external edit") {
					t.Fatalf("external edit was not retained after rollback: %v", e)
				}
			}
			if !fault.injected || fault.captureErr != nil || !errors.Is(processErr, errSyntheticGuardRead) || !reflect.DeepEqual(fault.rows, after) || !reflect.DeepEqual(fault.files, files) || !reflect.DeepEqual(beforePending, afterPending) || writeErr != nil || !errors.Is(outputErr, fs.ErrNotExist) {
				t.Fatalf("guard fault must surface and preserve saved rows, pending and staged files: injected=%v capture=%v process=%v rowsSame=%v pendingBefore=%s pendingAfter=%s stageSame=%v laterWrite=%v output=%v", fault.injected, fault.captureErr, processErr, reflect.DeepEqual(fault.rows, after), beforePending, afterPending, reflect.DeepEqual(fault.files, files), writeErr, outputErr)
			}
		})
	}
}
