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

// Count composer reads and transaction starts on the approval's only connection.
type approvalComposerHook struct {
	reads    int
	tooLarge bool
	onRead   func(read int) error
	onBegin  func(reads int) error
}

type approvalComposerConnector struct {
	driver.Connector
	hook *approvalComposerHook
}

func (c approvalComposerConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("missing SQLite interfaces")
	}
	h := c.hook
	return &approvalComposerConn{albumGapConn: albumGapConn{albumGapSQLiteConn: base, beforeBegin: func() error { return h.onBegin(h.reads) }}, hook: h}, nil
}

type approvalComposerConn struct {
	albumGapConn
	hook *approvalComposerHook
}

func (c *approvalComposerConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if !strings.Contains(query, "FROM release_composers WHERE release=") {
		return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	}
	c.hook.reads++
	if err := c.hook.onRead(c.hook.reads); err != nil {
		return nil, err
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return &bulkComposerLimitRows{Rows: rows, tooLarge: &c.hook.tooLarge}, nil
}

// Approve through the instrumented connection. A separate connection is the
// only writer that can interleave, because in-process writers hold s.mu.
func approveWithComposerHook(t *testing.T, s *Store, j Job, hook *approvalComposerHook) error {
	t.Helper()
	base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	wrapped := sql.OpenDB(approvalComposerConnector{Connector: base, hook: hook})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	t.Cleanup(func() { original.Close() })
	s.db = wrapped
	return s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent current-source identity and import review", false, false, false, true, j.Profile)
}

func approvalTables(t *testing.T, db *sql.DB) string {
	t.Helper()
	return initialPreviewTableSnapshot(t, db, "jobs") + initialPreviewTableSnapshot(t, db, "history")
}

// A separate writer changes the composer record after approval reads it and
// before the writer transaction. Only the reviewed record may be saved.
func TestApprovalComposerSnapshot(t *testing.T) {
	for _, tc := range []struct{ name, action string }{
		{"unchanged", ""},
		{"unrelated release", "unrelated"},
		{"changed bytes", "change"},
		{"removed", "remove"},
		{"inserted", "insert"},
		{"enlarged beyond 1 MiB", "enlarge"},
		{"changed with hold", "hold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			record := savedRaw(t, s, "SELECT body FROM release_composers WHERE release=?", j.Release.ID)
			job := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			if tc.action == "insert" {
				if _, err = other.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID); err != nil {
					t.Fatal(err)
				}
			}
			before := approvalTables(t, other)
			written := false
			hook := &approvalComposerHook{onRead: func(int) error { return nil }, onBegin: func(reads int) error {
				if reads == 0 || written {
					return nil
				}
				written = true
				var err error
				switch tc.action {
				case "unrelated":
					if _, err = other.Exec("INSERT INTO releases(id) SELECT max(id)+1 FROM releases"); err == nil {
						_, err = other.Exec("INSERT INTO release_composers(release,body) SELECT max(id), ? FROM releases", record)
					}
				case "change":
					_, err = other.Exec("UPDATE release_composers SET body=body||' ' WHERE release=?", j.Release.ID)
				case "remove":
					_, err = other.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID)
				case "insert":
					_, err = other.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", j.Release.ID, record)
				case "enlarge":
					_, err = other.Exec("UPDATE release_composers SET body=body||? WHERE release=?", strings.Repeat(" ", maxComposerBytes), j.Release.ID)
				case "hold":
					if _, err = other.Exec("UPDATE release_composers SET body=body||' ' WHERE release=?", j.Release.ID); err == nil {
						_, err = other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(job), "concurrent hold")
					}
				}
				return err
			}}
			err = approveWithComposerHook(t, s, j, hook)
			if !written {
				t.Fatalf("writer transaction not reached: %v", err)
			}
			if hook.tooLarge {
				t.Error("approval transferred a composer record larger than 1 MiB")
			}
			if tc.action == "" || tc.action == "unrelated" {
				if err != nil {
					t.Fatalf("approval refused: %v", err)
				}
				if got := jobAt(t, s, j.Source); got.State != "queued" || got.Approved == nil {
					t.Fatalf("approval did not queue the job: %s", got.State)
				}
				return
			}
			if tc.action == "hold" {
				if err == nil || !strings.Contains(err.Error(), "concurrent hold") {
					t.Fatalf("hold diagnostic was hidden: %v", err)
				}
			} else if !errors.Is(err, errInitialComposerChanged) {
				t.Fatalf("changed composer record was not refused as stale: %v", err)
			}
			if approvalTables(t, other) != before {
				t.Error("refused approval changed the job or History")
			}
			t.Logf("%s: %v", tc.name, err)
		})
	}
}

// A record that changes between two reads in one approval is refused even
// when the writer restores it before the final check.
func TestApprovalComposerChangeBetweenReads(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := albumArtistReview(t, s, "album-artist.flac", 1, releaseCreditFixture)
	peer := identityApprovalReview(t, s, "album-peer.flac", mbReleaseID, 2)
	if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), true, "Synthetic exact release membership"); err != nil {
		t.Fatal(err)
	}
	j = chooseAlbumArtists(t, s, jobAt(t, s, j.Source))
	draft, err := json.Marshal(ReleaseComposerRecord{Version: 1, Revision: 1, Layout: LayoutRecord{Preview: &LayoutCapture{}}, Positions: map[int]ComposerPosition{}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	before := approvalTables(t, other)
	inserted, restored := false, false
	hook := &approvalComposerHook{
		onRead: func(read int) error {
			if read != 2 {
				return nil
			}
			inserted = true
			_, err := other.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", j.Release.ID, string(draft))
			return err
		},
		onBegin: func(int) error {
			if !inserted || restored {
				return nil
			}
			restored = true
			_, err := other.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID)
			return err
		},
	}
	err = approveWithComposerHook(t, s, j, hook)
	if !inserted {
		t.Fatalf("second composer read not reached: %v", err)
	}
	if !errors.Is(err, errInitialComposerChanged) {
		t.Fatalf("change between reads was not refused: %v", err)
	}
	if approvalTables(t, other) != before {
		t.Error("refused approval changed the job or History")
	}
}
