package flow

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestArchiveJournalConcurrentComposerAuthority(t *testing.T) {
	s, _, target := recoveryFixture(t, false)
	defer s.Close()
	target.Release = &Membership{ID: 123, Note: "synthetic edition", At: time.Now().UTC()}
	body, err := json.Marshal(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), target.ID); err != nil {
		t.Fatal(err)
	}
	_, tags, blocked, err := s.JournalRecovery(target.ID)
	if err != nil || blocked != nil || len(tags) == 0 {
		t.Fatalf("preview: tags=%v blocked=%v err=%v", tags, blocked, err)
	}
	original := recoveryBody(t, s, target.ID)
	files := recoveryFiles(t, s)
	history, err := s.History(target.ID)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := json.Marshal(ReleaseComposerRecord{Version: 1, Revision: 1, Layout: LayoutRecord{Preview: &LayoutCapture{}}, Positions: map[int]ComposerPosition{}, AcceptedAt: time.Now().UTC()})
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
	wrote := false
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		_, err := other.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", target.Release.ID, string(accepted))
		wrote = err == nil
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	if _, err := wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	originalDB := s.db
	defer originalDB.Close()
	s.db = wrapped
	err = s.ArchiveJournal(target.ID, target.Revision, true)
	if !wrote || err == nil || !strings.Contains(err.Error(), "classical publication requires an accepted job mapping") {
		t.Fatalf("boundary write=%v, archive error=%v", wrote, err)
	}
	if recoveryBody(t, s, target.ID) != original {
		t.Error("job evidence changed")
	}
	var composer string
	if err := s.db.QueryRow("SELECT body FROM release_composers WHERE release=?", target.Release.ID).Scan(&composer); err != nil || composer != string(accepted) {
		t.Errorf("composer evidence changed: %v", err)
	}
	after, err := s.History(target.ID)
	if err != nil || !reflect.DeepEqual(history, after) {
		t.Errorf("history changed: %v", err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE job=?", target.ID).Scan(&count); err != nil || count != 0 {
		t.Errorf("archive rows=%d error=%v", count, err)
	}
	if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("files changed")
	}
}
