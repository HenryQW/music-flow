package flow

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// The connector changes only synthetic files just before SQLite begins the
// application transaction, after the normal application preflight.
func TestProviderAlbumArtistFilesAtTransactionBoundary(t *testing.T) {
	for _, kind := range []string{"unchanged", "source", "output"} {
		t.Run(kind, func(t *testing.T) {
			s, _, first, peer, wire := providerApplicationFixture(t)
			defer func() { s.Close() }()
			release := first.Release.ID
			attempt := artistRefreshObservation(t, s, release, wire)
			preview := artistRefreshPreview(t, s, release, attempt)
			firstRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
			peerRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
			observationRaw := savedRaw(t, s, "SELECT body FROM release_album_observations WHERE id=?", attempt)
			previewRaw := savedRaw(t, s, "SELECT body FROM release_album_artist_previews WHERE id=?", preview)
			sourcePath := filepath.Join(s.InputPath, first.Source)
			outputPath := filepath.Join(s.OutputPath, first.Owned[0].Path)
			sourceBefore, err := os.ReadFile(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			outputBefore, err := os.ReadFile(outputPath)
			if err != nil {
				t.Fatal(err)
			}

			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			begins := 0
			var editedPath string
			var edited []byte
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				begins++
				if begins != 1 {
					return fmt.Errorf("unexpected transaction start %d", begins)
				}
				switch kind {
				case "source":
					editedPath = sourcePath
				case "output":
					editedPath = outputPath
				default:
					return nil
				}
				f, err := os.OpenFile(editedPath, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					return err
				}
				if _, err = f.Write([]byte("synthetic external edit")); err != nil {
					f.Close()
					return err
				}
				if err = f.Close(); err != nil {
					return err
				}
				edited, err = os.ReadFile(editedPath)
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			if _, err := wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
				wrapped.Close()
				t.Fatal(err)
			}
			originalDB := s.db
			defer originalDB.Close()
			s.db = wrapped

			applyErr := s.ApplyProviderAlbumArtist(release, preview, true)
			if begins != 1 {
				t.Fatalf("expected one transaction start, got %d; error %v", begins, applyErr)
			}
			var decisions int
			if err := s.db.QueryRow("SELECT count(*) FROM release_album_artist_applications WHERE release=?", release).Scan(&decisions); err != nil {
				t.Fatal(err)
			}
			t.Logf("boundary=%s application_error=%v decisions=%d", kind, applyErr, decisions)
			if observationRaw != savedRaw(t, s, "SELECT body FROM release_album_observations WHERE id=?", attempt) || previewRaw != savedRaw(t, s, "SELECT body FROM release_album_artist_previews WHERE id=?", preview) {
				t.Error("retained review evidence changed")
			}
			if kind == "unchanged" {
				if applyErr != nil || decisions != 1 {
					t.Fatalf("unchanged application failed: %v, decisions=%d", applyErr, decisions)
				}
				return
			}
			if applyErr == nil || decisions != 0 {
				t.Error("changed file did not stop the application")
			}
			if applyErr != nil && ((kind == "source" && !strings.Contains(applyErr.Error(), "source changed")) || (kind == "output" && !strings.Contains(applyErr.Error(), "owned output changed"))) {
				t.Errorf("unexpected refusal: %v", applyErr)
			}
			if firstRaw != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) || peerRaw != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) {
				t.Error("raw jobs changed")
			}
			if after, err := os.ReadFile(editedPath); err != nil || !bytes.Equal(after, edited) {
				t.Errorf("edited bytes changed: %v", err)
			}
			otherPath, otherBefore := sourcePath, sourceBefore
			if kind == "source" {
				otherPath, otherBefore = outputPath, outputBefore
			}
			if after, err := os.ReadFile(otherPath); err != nil || !bytes.Equal(after, otherBefore) {
				t.Errorf("untouched file changed: %v", err)
			}
		})
	}
}
