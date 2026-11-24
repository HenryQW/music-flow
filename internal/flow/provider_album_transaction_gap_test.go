package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// Preserve the optional database/sql interfaces implemented by modernc's
// connection. Only transaction start is intercepted for this one test store.
type albumGapSQLiteConn interface {
	driver.Conn
	driver.ConnBeginTx
	driver.ConnPrepareContext
	driver.Execer
	driver.ExecerContext
	driver.Queryer
	driver.QueryerContext
	driver.Pinger
	driver.SessionResetter
	driver.Validator
}

type albumGapConnector struct {
	driver.Connector
	beforeBegin func() error
}

func (c albumGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks an expected database/sql interface")
	}
	return &albumGapConn{albumGapSQLiteConn: wrapped, beforeBegin: c.beforeBegin}, nil
}

type albumGapConn struct {
	albumGapSQLiteConn
	beforeBegin func() error
}

func (c *albumGapConn) Begin() (driver.Tx, error) {
	if err := c.beforeBegin(); err != nil {
		return nil, err
	}
	return c.albumGapSQLiteConn.Begin()
}

func (c *albumGapConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	if err := c.beforeBegin(); err != nil {
		return nil, err
	}
	return c.albumGapSQLiteConn.BeginTx(ctx, opts)
}

func TestProviderAlbumPreservesJournalAtTransactionBoundary(t *testing.T) {
	s, _, first, peer, wire := providerApplicationFixture(t)
	defer s.Close()
	albumTestPriority(t, s)
	release := first.Release.ID
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(wire), nil
	})
	page := albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page = albumTestPage(t, s, release)
	preview, err := s.PreviewProviderAlbum(release, page.Latest.Number, "Original sleeve", "Release is not mixed", true, true)
	if err != nil {
		t.Fatal(err)
	}
	first = jobAt(t, s, first.Source)
	originalApproval := *first.Approved
	originalPeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
	originalPreview := savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", preview)
	originalObservation := savedRaw(t, s, "SELECT body FROM release_album_observations WHERE id=?", page.Latest.Number)
	originalSource, err := os.ReadFile(filepath.Join(s.InputPath, first.Source))
	if err != nil {
		t.Fatal(err)
	}
	originalOutputs := make(map[string][]byte)
	for _, owned := range first.Owned {
		originalOutputs[owned.Path], err = os.ReadFile(filepath.Join(s.OutputPath, owned.Path))
		if err != nil {
			t.Fatal(err)
		}
	}

	// Create a real validated synthetic replacement and a normal journal for it.
	dir, err := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), fmt.Sprintf("job-%d-", first.ID))
	if err != nil {
		t.Fatal(err)
	}
	directory, err := filepath.Rel(s.OutputPath, dir)
	if err != nil {
		t.Fatal(err)
	}
	audio, _, err := renderAudio(t.Context(), filepath.Join(s.InputPath, first.Source), dir, *first.Approved, Profiles[first.Profile])
	if err != nil {
		t.Fatal(err)
	}
	journal := Journal{Directory: directory, Old: first.Owned}
	staged := make(map[string][]byte)
	addStage := func(path, destination string) {
		t.Helper()
		rel, err := filepath.Rel(s.OutputPath, path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := fileHash(path)
		if err != nil {
			t.Fatal(err)
		}
		staged[rel] = body
		journal.New = append(journal.New, NewFile{Path: destination, Hash: hash, Stage: rel})
	}
	addStage(audio, first.PublishedStem+filepath.Ext(audio))
	if lyrics, ext := first.Approved.LyricSidecar(); lyrics != "" {
		path := filepath.Join(dir, "lyrics"+ext)
		if err := os.WriteFile(path, []byte(lyrics+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		addStage(path, first.PublishedStem+ext)
	}
	if err := preflight(s.output, journal); err != nil {
		t.Fatalf("synthetic journal preflight: %v", err)
	}
	if held, err := s.stagedMetadata(journal, *first.Approved, first.Classical); err != nil || held != nil {
		t.Fatalf("synthetic staged metadata: held=%v error=%v", held, err)
	}

	// The independent connection writes only after the original checks reach
	// s.update's Begin, before SQLite starts its transaction.
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Ping(); err != nil {
		t.Fatal(err)
	}
	var mode string
	if err := other.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("expected SQLite WAL mode: %q, %v", mode, err)
	}
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
	var changed Job
	if err := json.Unmarshal([]byte(raw), &changed); err != nil {
		t.Fatal(err)
	}
	changed.Pending = &journal
	changed.State = "active"
	changed.Revision++
	changed.Message = "Synthetic publication journal saved"
	body, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
	injectedRaw := string(body)
	begins := 0
	wrote := false
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		begins++
		if begins != 1 {
			return errors.New("unexpected extra transaction")
		}
		result, err := other.Exec("UPDATE jobs SET body=? WHERE id=?", injectedRaw, first.ID)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n != 1 {
			return fmt.Errorf("synthetic journal write affected %d rows: %v", n, err)
		}
		wrote = true
		return nil
	}})
	wrapped.SetMaxOpenConns(1)
	if _, err := wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
		wrapped.Close()
		t.Fatal(err)
	}
	originalDB := s.db
	defer originalDB.Close()
	s.db = wrapped

	err = s.ApplyProviderAlbum(release, preview, true)
	if begins != 1 || !wrote {
		t.Fatalf("expected one successful boundary write, got %d starts, wrote=%t; application error: %v", begins, wrote, err)
	}
	if err == nil {
		t.Error("application accepted a pending publication journal inserted at transaction start")
	} else if !strings.Contains(err.Error(), "pending work must be resolved first") {
		t.Errorf("application refused for an unexpected reason: %v", err)
	}
	afterRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
	if afterRaw != injectedRaw {
		t.Error("application changed the exact saved job and pending journal")
	}
	var after Job
	if err := json.Unmarshal([]byte(afterRaw), &after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Approved, &originalApproval) {
		t.Error("application changed the original approval")
	}
	var decisions int
	if err := s.db.QueryRow("SELECT count(*) FROM release_album_applications WHERE release=?", release).Scan(&decisions); err != nil {
		t.Fatal(err)
	}
	if decisions != 0 {
		t.Errorf("application saved %d decisions despite the pending journal", decisions)
	}
	if originalPeer != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) || originalPreview != savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", preview) || originalObservation != savedRaw(t, s, "SELECT body FROM release_album_observations WHERE id=?", page.Latest.Number) {
		t.Error("application changed another member or retained provider evidence")
	}
	if after, err := os.ReadFile(filepath.Join(s.InputPath, first.Source)); err != nil || !reflect.DeepEqual(after, originalSource) {
		t.Errorf("application changed synthetic source: %v", err)
	}
	for path, before := range originalOutputs {
		if after, err := os.ReadFile(filepath.Join(s.OutputPath, path)); err != nil || !reflect.DeepEqual(after, before) {
			t.Errorf("application changed owned output %s: %v", path, err)
		}
	}
	for path, before := range staged {
		if after, err := os.ReadFile(filepath.Join(s.OutputPath, path)); err != nil || !reflect.DeepEqual(after, before) {
			t.Errorf("application changed staged journal file %s: %v", path, err)
		}
	}
	t.Logf("transaction begins=%d application error=%v decisions=%d", begins, err, decisions)
}
