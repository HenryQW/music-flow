package flow

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// fallbackGapStore routes s through one connection. The first transaction
// start runs inject on an independent connection, as another writer would.
func fallbackGapStore(t *testing.T, s *Store, inject func(*sql.DB) error) *int {
	t.Helper()
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	begins := 0
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		begins++
		if begins != 1 {
			return nil
		}
		return inject(other)
	}})
	wrapped.SetMaxOpenConns(1)
	if _, err := wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	original := s.db
	t.Cleanup(func() { original.Close() })
	s.db = wrapped
	return &begins
}

func fallbackRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAlbumTitleFallbackLateResponseCannotReplaceRestartedRequest(t *testing.T) {
	s, j, fresh, _, _ := albumTitleFallbackFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		close(started)
		<-release
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fresh)), Header: make(http.Header)}, nil
	})
	page, err := s.AlbumTitleFallback(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatal(err, page.RequestBlocked)
	}
	finished := make(chan error, 1)
	go func() { finished <- s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, true) }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("request did not start")
	}
	// End the original process while its request is in flight. The blocked
	// transport models a response delivered after the next process starts.
	s.Close()
	reopened, err := Open(filepath.Join(filepath.Dir(s.InputPath), "data"), s.InputPath, s.OutputPath)
	if err != nil {
		close(release)
		<-finished
		t.Fatal(err)
	}
	defer reopened.Close()
	p, err := reopened.AlbumTitleFallback(j.Release.ID)
	if err != nil || !p.Interrupted || p.Latest == nil || p.Latest.ITunes.Status != "pending" || p.RequestBlocked != nil {
		close(release)
		<-finished
		t.Fatalf("pending request not durable: %+v %v %v", p.Latest, p.RequestBlocked, err)
	}
	reopened.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fresh)), Header: make(http.Header)}, nil
	})
	if err := reopened.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, p.Token, true); err != nil {
		close(release)
		<-finished
		t.Fatal(err)
	}
	// The late response reaches the same database file, so only the request
	// guard, not a closed handle, can stop it.
	s.mu.Lock()
	closed := s.db
	s.db = reopened.db
	s.mu.Unlock()
	close(release)
	err = <-finished
	s.db = closed
	if err == nil {
		t.Fatal("superseded response was accepted")
	}
	attempts, _, err := reopened.loadAlbumTitleFallbackAttemptsUsing(reopened.db, j.Release.ID)
	if err != nil || len(attempts) != 2 || attempts[0].ITunes.Status != "pending" || attempts[1].ITunes.Status != "observed" || string(attempts[1].ITunes.Response) != fresh {
		var states []string
		for _, a := range attempts {
			states = append(states, a.ITunes.Status)
		}
		t.Fatalf("request history not preserved: %v %v", states, err)
	}
}

// A newer MusicBrainz request saved by another writer at transaction start,
// after every preflight check passed, must stop the application.
func TestAlbumTitleFallbackRechecksEvidenceInTransaction(t *testing.T) {
	s, j, _, _, _ := albumTitleFallbackFixture(t)
	preview := albumTitleFallbackPreview(t, s, j)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	begins := fallbackGapStore(t, s, func(other *sql.DB) error {
		_, err := other.Exec("INSERT INTO release_album_observations(release,body) SELECT release,body FROM release_album_observations WHERE release=? ORDER BY id DESC LIMIT 1", j.Release.ID)
		return err
	})
	err := s.ApplyAlbumTitleFallback(j.Release.ID, preview, true)
	if err == nil || *begins != 1 || !strings.Contains(err.Error(), "preview again") {
		t.Fatalf("changed evidence accepted or checked outside the transaction: %v begins=%d", err, *begins)
	}
	if n := fallbackRows(t, s, "release_album_observations"); n != 2 {
		t.Fatalf("injected MusicBrainz request missing: %d", n)
	}
	if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != before {
		t.Fatal("refusal changed the saved job")
	}
	if n := fallbackRows(t, s, "release_album_fallback_applications"); n != 0 {
		t.Fatalf("decision escaped rollback: %d", n)
	}
}

// Another writer fills the history between preflight and admission. Admission
// counts under the writer lock, so neither iTunes nor the history is touched.
func TestAlbumTitleFallbackAdmissionCountsUnderWriterLock(t *testing.T) {
	t.Run("request", func(t *testing.T) {
		s, j, _, calls, _ := albumTitleFallbackFixture(t)
		page, err := s.AlbumTitleFallback(j.Release.ID)
		if err != nil || page.RequestBlocked != nil {
			t.Fatal(err, page.RequestBlocked)
		}
		begins := fallbackGapStore(t, s, func(other *sql.DB) error {
			for range maxLayoutMembers {
				if _, err := other.Exec("INSERT INTO release_album_fallback_observations(release,body) VALUES(?,'{}')", j.Release.ID); err != nil {
					return err
				}
			}
			return nil
		})
		err = s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, true)
		if err == nil || !strings.Contains(err.Error(), "history is full") || *begins != 1 || *calls != 0 {
			t.Fatalf("full request history admitted: %v begins=%d calls=%d", err, *begins, *calls)
		}
		if n := fallbackRows(t, s, "release_album_fallback_observations"); n != maxLayoutMembers {
			t.Fatalf("refusal changed request history: %d", n)
		}
	})
	t.Run("preview", func(t *testing.T) {
		s, j, _, _, _ := albumTitleFallbackFixture(t)
		albumTitleFallbackPreview(t, s, j)
		page, err := s.AlbumTitleFallback(j.Release.ID)
		if err != nil || page.Latest == nil {
			t.Fatal(err)
		}
		begins := fallbackGapStore(t, s, func(other *sql.DB) error {
			for range maxLayoutMembers - 1 {
				if _, err := other.Exec("INSERT INTO release_album_fallback_previews(release,body) SELECT release,body FROM release_album_fallback_previews WHERE release=? ORDER BY id LIMIT 1", j.Release.ID); err != nil {
					return err
				}
			}
			return nil
		})
		_, err = s.PreviewAlbumTitleFallback(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single language", true, true)
		if err == nil || !strings.Contains(err.Error(), "preview history is full") || *begins != 1 {
			t.Fatalf("full preview history admitted: %v begins=%d", err, *begins)
		}
		if n := fallbackRows(t, s, "release_album_fallback_previews"); n != maxLayoutMembers {
			t.Fatalf("refusal changed preview history: %d", n)
		}
	})
}

// A database fault is not a refusal or an iTunes failure. The page and the
// saved evidence name no SQL; the returned error keeps the cause for the log.
func TestAlbumTitleFallbackStorageFaultIsNotARefusal(t *testing.T) {
	hide := func(t *testing.T, s *Store) {
		t.Helper()
		if _, err := s.db.Exec("ALTER TABLE release_album_observations RENAME TO hidden_album_observations"); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("page", func(t *testing.T) {
		s, j, _, _, _ := albumTitleFallbackFixture(t)
		hide(t, s)
		page, err := s.AlbumTitleFallback(j.Release.ID)
		if !errors.Is(err, ErrAlbumTitleFallbackStorage) || !strings.Contains(err.Error(), "no such table") {
			t.Fatalf("storage fault shown as a refusal: %v %v %v", err, page.RequestBlocked, page.Blocked)
		}
	})
	t.Run("outstanding request", func(t *testing.T) {
		s, j, fresh, _, _ := albumTitleFallbackFixture(t)
		page, err := s.AlbumTitleFallback(j.Release.ID)
		if err != nil || page.RequestBlocked != nil {
			t.Fatal(err, page.RequestBlocked)
		}
		// The fault appears while iTunes answers, so the final check finds it.
		s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
			hide(t, s)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(fresh)), Header: make(http.Header)}, nil
		})
		err = s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, true)
		if !errors.Is(err, ErrAlbumTitleFallbackStorage) || !strings.Contains(err.Error(), "no such table") {
			t.Fatalf("storage fault not reported as storage: %v", err)
		}
		attempts, _, err := s.loadAlbumTitleFallbackAttemptsUsing(s.db, j.Release.ID)
		if err != nil || len(attempts) != 1 {
			t.Fatal(err, len(attempts))
		}
		if got := attempts[0].ITunes; got.Status != "failed" || got.Failure == "" || strings.Contains(got.Failure, "no such table") || strings.Contains(got.Failure, "album_observations") || strings.Contains(got.Failure, "iTunes request failed") {
			t.Fatalf("saved evidence blames iTunes or discloses SQL: %q %q", got.Status, got.Failure)
		}
	})
}
