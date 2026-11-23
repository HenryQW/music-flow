package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestITunesAlbumRefreshProtectsManualAlbum(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	tags := map[string][]string{"ALBUM": {"Manual album"}, "ALBUMARTIST": j.Approved.Tags["ALBUMARTIST"]}
	if err := s.PreviewCorrection(j.Release.ID, tags); err != nil {
		t.Fatal(err)
	}
	page, err := s.Correction(j.Release.ID)
	if err != nil || page.Preview == nil {
		t.Fatal(err)
	}
	if err := s.ApplyCorrection(j.Release.ID, page.Preview.Number, tags, "Synthetic sleeve identifies the title"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publish manual album", ran, err)
	}
	j = jobAt(t, s, j.Source)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if err := s.SetPriority(s.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	p, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, p.Token, true); err != nil {
		t.Fatal(err)
	}
	p, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || p.Latest == nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewITunesAlbumRefresh(j.Release.ID, p.Latest.Number, "Booklet identifies title", "Booklet confirms one language", true, true); err == nil || !strings.Contains(err.Error(), "manual ALBUM") {
		t.Fatalf("manual album was not protected: %v", err)
	}
	if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != before {
		t.Fatal("manual album job changed")
	}
}

func TestITunesAlbumRefreshLateResponseCannotReplaceRestartedRequest(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	if err := s.SetPriority(s.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		close(started)
		<-release
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	page, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true) }()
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
	p, err := reopened.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || !p.Interrupted || p.Latest == nil || p.Latest.Status != "pending" {
		close(release)
		<-finished
		t.Fatalf("pending request not durable: %+v %v", p.Latest, err)
	}
	reopened.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	if err := reopened.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, p.Token, true); err != nil {
		close(release)
		<-finished
		t.Fatal(err)
	}
	close(release)
	if err := <-finished; err == nil {
		t.Fatal("superseded response was accepted")
	}
	attempts, _, err := reopened.loadITunesAlbumRefreshAttempts(j.Release.ID)
	if err != nil || len(attempts) != 2 || attempts[0].Status != "pending" || attempts[1].Status != "observed" || string(attempts[1].Response) != wire {
		t.Fatalf("request history not preserved: %+v %v", attempts, err)
	}
}

// Inject a real validated synthetic journal at transaction start, after preflight.
func TestITunesAlbumRefreshRechecksJournalInTransaction(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	preview := itunesAlbumReadyPreview(t, s, j, wire)
	dir, err := os.MkdirTemp(filepath.Join(s.OutputPath, ".staging"), fmt.Sprintf("job-%d-", j.ID))
	if err != nil {
		t.Fatal(err)
	}
	directory, err := filepath.Rel(s.OutputPath, dir)
	if err != nil {
		t.Fatal(err)
	}
	audio, _, err := renderAudio(t.Context(), filepath.Join(s.InputPath, j.Source), dir, *j.Approved, Profiles[j.Profile])
	if err != nil {
		t.Fatal(err)
	}
	stage, err := filepath.Rel(s.OutputPath, audio)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(audio)
	if err != nil {
		t.Fatal(err)
	}
	journal := Journal{Directory: directory, Old: j.Owned, New: []NewFile{{Path: j.PublishedStem + filepath.Ext(audio), Hash: hash, Stage: stage}}}
	if err := preflight(s.output, journal); err != nil {
		t.Fatal(err)
	}
	if held, err := s.stagedMetadata(journal, *j.Approved, j.Classical); err != nil || held != nil {
		t.Fatalf("invalid synthetic journal: %v %v", held, err)
	}
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	var changed Job
	if err := json.Unmarshal([]byte(raw), &changed); err != nil {
		t.Fatal(err)
	}
	changed.Pending, changed.State, changed.Revision = &journal, "active", changed.Revision+1
	body, err := json.Marshal(changed)
	if err != nil {
		t.Fatal(err)
	}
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
	begins := 0
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		begins++
		if begins != 1 {
			return errors.New("unexpected extra transaction")
		}
		_, err := other.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID)
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	if _, err := wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	original := s.db
	defer original.Close()
	s.db = wrapped
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err == nil || begins != 1 {
		t.Fatalf("pending journal accepted: %v begins=%d", err, begins)
	}
	if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != string(body) {
		t.Fatal("pending journal or job changed")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM release_itunes_album_applications").Scan(&count); err != nil || count != 0 {
		t.Fatalf("decision escaped rollback: %d %v", count, err)
	}
	if got, err := os.ReadFile(audio); err != nil || len(got) == 0 {
		t.Fatal("staged journal was changed", err)
	}
	if !reflect.DeepEqual(changed.Approved, j.Approved) {
		t.Fatal("journal setup changed approval")
	}
}
