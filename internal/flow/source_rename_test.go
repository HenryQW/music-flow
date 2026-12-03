package flow

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
	"modernc.org/sqlite"
)

func TestDiscoveryIdenticalSourceRename(t *testing.T) {
	for _, mode := range []string{"rename", "duplicate", "hardlink", "old present", "changed source", "changed output"} {
		t.Run(mode, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			oldPath := source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			old := mustJob(t, s)
			m := metadata()
			m.Tags["TITLE"] = []string{"Saved correction"}
			if err := s.Approve(old.ID, old.Revision, m, "Synthetic identity", false, false, false, true, old.Profile); err != nil {
				t.Fatal(err)
			}
			old = runJob(t, s)
			if old.State != "published" || len(old.Owned) == 0 {
				t.Fatal(old.Message)
			}
			output, err := s.output.ReadFile(old.Owned[0].Path)
			if err != nil {
				t.Fatal(err)
			}
			newPath := filepath.Join(filepath.Dir(oldPath), "renamed.flac")
			data, err := os.ReadFile(oldPath)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "rename", "duplicate", "changed source", "changed output":
				if err = os.Rename(oldPath, newPath); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				if err = os.Link(oldPath, newPath); err != nil {
					t.Fatal(err)
				}
				if err = os.Mkdir(filepath.Join(s.InputPath, ".hidden"), 0700); err != nil {
					t.Fatal(err)
				}
				if err = os.Link(oldPath, filepath.Join(s.InputPath, ".hidden", "alias.flac")); err != nil {
					t.Fatal(err)
				}
				if err = os.Remove(oldPath); err != nil {
					t.Fatal(err)
				}
			case "old present":
				if err = os.WriteFile(newPath, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "duplicate" {
				if err = os.WriteFile(filepath.Join(filepath.Dir(oldPath), "duplicate.flac"), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "changed source" {
				if err = taglib.WriteTags(newPath, map[string][]string{"COMMENT": {"new source version"}}, 0); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "changed output" {
				if err = s.output.WriteFile(old.Owned[0].Path, []byte("external edit"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			_, scanErr := s.Scan(t.Context())
			if mode != "changed output" && scanErr != nil {
				t.Fatal(scanErr)
			}
			jobs, err := s.List()
			if err != nil {
				t.Fatal(err)
			}
			var incoming Job
			for _, j := range jobs {
				if strings.HasSuffix(j.Source, "renamed.flac") {
					incoming = j
				}
			}
			if incoming.ID == 0 {
				t.Fatal("missing incoming review")
			}
			prior, err := s.Get(old.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "rename" {
				if incoming.Replaces != old.ID || incoming.State != "review" || incoming.Approved == nil || incoming.Approved.Value("TITLE") != "Saved correction" || prior.State != "replaced" {
					t.Fatal("rename was not linked with its correction", incoming.Message, prior.Message)
				}
				if got, err := s.output.ReadFile(old.Owned[0].Path); err != nil || string(got) != string(output) {
					t.Fatal("output changed", err)
				}
				s.Close()
				s = reopen()
				after, err := s.Get(incoming.ID)
				if err != nil || after.Replaces != old.ID || after.Approved.Value("TITLE") != "Saved correction" || !strings.Contains(after.DraftNote, "Automatic exact-byte source rename") {
					t.Fatal("link did not survive restart", err)
				}
				if got, err := s.output.ReadFile(old.Owned[0].Path); err != nil || string(got) != string(output) {
					t.Fatal("output changed after restart", err)
				}
			} else if incoming.Replaces != 0 || incoming.Approved != nil || prior.State == "replaced" {
				t.Fatal("ambiguous source linked", incoming.Message, prior.Message)
			}
		})
	}
}

func TestIdenticalRenameRejectsStaleSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	oldPath := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := mustJob(t, s)
	if err := s.Approve(old.ID, old.Revision, metadata(), "Synthetic identity", false, false, false, true, old.Profile); err != nil {
		t.Fatal(err)
	}
	old = runJob(t, s)
	data, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(filepath.Dir(oldPath), "new.flac")
	if err = os.WriteFile(newPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var incoming Job
	for _, j := range jobs {
		if strings.HasSuffix(j.Source, "new.flac") {
			incoming = j
		}
	}
	if incoming.ID == 0 {
		t.Fatal("new review missing")
	}
	if err = os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	stale := incoming
	incoming.Message = "review changed"
	if err = s.save(&incoming); err != nil {
		t.Fatal(err)
	}
	scan := renameTestScan(t, s)
	if err = s.linkIdenticalRename(t.Context(), stale, old, scan); err == nil {
		t.Fatal("stale revision linked")
	}
	if err = taglib.WriteTags(newPath, map[string][]string{"COMMENT": {"changed after discovery"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err = s.linkIdenticalRename(t.Context(), incoming, old, scan); err != nil {
		t.Fatal(err)
	}
	after, err := s.Get(incoming.ID)
	if err != nil || after.Replaces != 0 || after.Approved != nil {
		t.Fatal("stale source linked", err)
	}
}

func renameTestScan(t *testing.T, s *Store) renameScan {
	t.Helper()
	scan := renameScan{files: map[string]renameFile{}, directories: map[string]fs.FileInfo{}, complete: true}
	err := fs.WalkDir(s.input.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != "." && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			f, err := openDirectory(s.input, path)
			if err != nil {
				return err
			}
			info, err := f.Stat()
			if err = errors.Join(err, f.Close()); err != nil {
				return err
			}
			scan.directories[path] = info
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".flac", ".mp3", ".m4a", ".wav":
			hash, info, err := scanHash(t.Context(), s.input, path)
			if err != nil {
				return err
			}
			scan.files[path] = renameFile{hash, info}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

func TestIdenticalRenameTransactionWitnesses(t *testing.T) {
	for _, change := range []string{"database duplicate", "approved digest", "old source returns", "new duplicate", "hidden hardlink", "external output edit"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			oldPath := source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			old := mustJob(t, s)
			if err := s.Approve(old.ID, old.Revision, metadata(), "Synthetic identity", false, false, false, true, old.Profile); err != nil {
				t.Fatal(err)
			}
			old = runJob(t, s)
			data, err := os.ReadFile(oldPath)
			if err != nil {
				t.Fatal(err)
			}
			newPath := filepath.Join(filepath.Dir(oldPath), "new.flac")
			if err := os.WriteFile(newPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			incoming := jobAt(t, s, filepath.Join(filepath.Dir(old.Source), "new.flac"))
			if err := os.Remove(oldPath); err != nil {
				t.Fatal(err)
			}
			other := filepath.Join(s.InputPath, "other")
			hidden := filepath.Join(s.InputPath, ".hidden")
			if err := os.Mkdir(other, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(hidden, 0700); err != nil {
				t.Fatal(err)
			}
			scan := renameTestScan(t, s)
			oldBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID)
			incomingBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", incoming.ID)
			history := savedRaw(t, s, "SELECT coalesce(json_group_array(json_object('id',id,'job',job,'state',state)), '[]') FROM history")
			output, err := s.output.ReadFile(old.Owned[0].Path)
			if err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			err = s.linkLockedGuarded(incoming.ID, incoming.Revision, old.ID, old.Revision, "automatic test", true, func(tx *sql.Tx, _ []Job) error {
				switch change {
				case "external output edit":
					output = []byte("edited by another application")
					err = s.output.WriteFile(old.Owned[0].Path, output, 0600)
				case "database duplicate":
					_, err = tx.Exec(`INSERT INTO jobs(id,source,body) SELECT (SELECT max(id)+1 FROM jobs), 'other/duplicate.flac', json_set(body,'$.ID',(SELECT max(id)+1 FROM jobs),'$.Source','other/duplicate.flac') FROM jobs WHERE id=?`, incoming.ID)
				case "approved digest":
					_, err = tx.Exec(`UPDATE jobs SET body=json_set(body,'$.ApprovedSourceHash','changed') WHERE id=?`, old.ID)
				case "old source returns":
					err = os.WriteFile(oldPath, data, 0600)
				case "new duplicate":
					err = os.WriteFile(filepath.Join(other, "duplicate.flac"), data, 0600)
				case "hidden hardlink":
					err = os.Link(newPath, filepath.Join(hidden, "alias.flac"))
				}
				if err != nil {
					return err
				}
				jobs, err := renameJobs(tx)
				if err != nil {
					return err
				}
				return s.checkIdenticalRename(context.Background(), scan, incoming, old, jobs)
			})
			s.mu.Unlock()
			if err == nil || (change != "external output edit" && !errors.Is(err, errRenameChanged)) {
				t.Fatalf("expected changed evidence refusal, got %v", err)
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID); got != oldBody {
				t.Fatal("old ownership changed")
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", incoming.ID); got != incomingBody {
				t.Fatal("incoming ownership changed")
			}
			if got := savedRaw(t, s, "SELECT coalesce(json_group_array(json_object('id',id,'job',job,'state',state)), '[]') FROM history"); got != history {
				t.Fatal("history changed")
			}
			if got, err := s.output.ReadFile(old.Owned[0].Path); err != nil || string(got) != string(output) {
				t.Fatal("output changed", err)
			}
		})
	}
}

func TestRenameJobsBoundsBeforeDecode(t *testing.T) {
	for _, tc := range []struct {
		name, query string
	}{
		{"too many", `WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<1001) INSERT INTO jobs(id,source,body) SELECT x,printf('%d.flac',x),'invalid' FROM n`},
		{"oversized body", `INSERT INTO jobs(id,source,body) VALUES(1,'one.flac',printf('%.*c',524289,'x'))`},
		{"oversized source", `INSERT INTO jobs(id,source,body) VALUES(1,printf('%.*c',524289,'x'),'invalid')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if _, err := s.db.Exec(tc.query); err != nil {
				t.Fatal(err)
			}
			if _, err := renameJobs(s.db); !errors.Is(err, ErrInitialCapacity) {
				t.Fatalf("expected capacity refusal before invalid body decode, got %v", err)
			}
		})
	}
}

func TestIdenticalRenameRequiresAllFilesWitnessed(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	oldPath := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := mustJob(t, s)
	if err := s.Approve(old.ID, old.Revision, metadata(), "Synthetic identity", false, false, false, true, old.Profile); err != nil {
		t.Fatal(err)
	}
	old = runJob(t, s)
	data, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(filepath.Dir(oldPath), "new.flac")
	busyPath := filepath.Join(filepath.Dir(oldPath), "busy.flac")
	for _, path := range []string{newPath, busyPath} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := taglib.WriteTags(busyPath, map[string][]string{"COMMENT": {"different source"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	incoming := jobAt(t, s, filepath.Join(filepath.Dir(old.Source), "new.flac"))
	busy := jobAt(t, s, filepath.Join(filepath.Dir(old.Source), "busy.flac"))
	busy.State = "active"
	if err := s.save(&busy); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(oldPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	incoming, err = s.Get(incoming.ID)
	if err != nil || incoming.Replaces != 0 || incoming.Approved != nil {
		t.Fatal("linked with an unwitnessed supported file", err)
	}
	prior, err := s.Get(old.ID)
	if err != nil || prior.State != "published" {
		t.Fatal("previous ownership changed", err)
	}
}

func TestRenameJobsRejectsAmbiguousIdentity(t *testing.T) {
	for _, field := range []string{"SourceHash", "State", "ApprovedSourceHash", "Revision"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := s.db.Exec(`UPDATE jobs SET body=substr(body,1,length(body)-1) || ',"' || ? || '":"different"}'`, field)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := renameJobs(s.db); !errors.Is(err, errRenameChanged) {
				t.Fatalf("expected ambiguous identity refusal, got %v", err)
			}
		})
	}
}

func TestIdenticalRenameProductionGuard(t *testing.T) {
	for _, change := range []string{"database duplicate", "old source returns", "oversized history"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			oldPath := source(t, s, "flac")
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			old := mustJob(t, s)
			if err := s.Approve(old.ID, old.Revision, metadata(), "Synthetic identity", false, false, false, true, old.Profile); err != nil {
				t.Fatal(err)
			}
			old = runJob(t, s)
			data, err := os.ReadFile(oldPath)
			if err != nil {
				t.Fatal(err)
			}
			newPath := filepath.Join(filepath.Dir(oldPath), "new.flac")
			if err := os.WriteFile(newPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			incoming := jobAt(t, s, filepath.Join(filepath.Dir(old.Source), "new.flac"))
			if err := os.Remove(oldPath); err != nil {
				t.Fatal(err)
			}
			scan := renameTestScan(t, s)
			oldBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID)
			incomingBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", incoming.ID)
			history := savedRaw(t, s, "SELECT coalesce(json_group_array(json_object('id',id,'job',job,'state',state)), '[]') FROM history")
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			connector, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			begins, hit := 0, false
			wrapped := sql.OpenDB(albumGapConnector{Connector: connector, beforeBegin: func() error {
				begins++
				if begins != 3 {
					return nil
				}
				hit = true
				switch change {
				case "database duplicate":
					_, err := other.Exec(`INSERT INTO jobs(id,source,body) SELECT (SELECT max(id)+1 FROM jobs), 'other/duplicate.flac', json_set(body,'$.ID',(SELECT max(id)+1 FROM jobs),'$.Source','other/duplicate.flac') FROM jobs WHERE id=?`, incoming.ID)
					return err
				case "old source returns":
					return os.WriteFile(oldPath, data, 0600)
				case "oversized history":
					_, err := other.Exec(`UPDATE track_versions SET body=printf('%.*c',?,'x') WHERE id=(SELECT v.id FROM track_versions v JOIN job_lifetimes l ON l.id=v.lifetime WHERE l.job=? ORDER BY v.id DESC LIMIT 1)`, MaxInitialRecordBytes+1, old.ID)
					return err
				}
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			s.db = wrapped
			err = s.linkIdenticalRename(t.Context(), incoming, old, scan)
			s.db = original
			wrapped.Close()
			if err != nil || !hit {
				t.Fatalf("guard not reached or refused with an unexpected error: hit=%v err=%v", hit, err)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID) != oldBody || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", incoming.ID) != incomingBody {
				t.Fatal("ownership changed after concurrent mutation")
			}
			if savedRaw(t, s, "SELECT coalesce(json_group_array(json_object('id',id,'job',job,'state',state)), '[]') FROM history") != history {
				t.Fatal("history changed after concurrent mutation")
			}
		})
	}
}

func TestRenameJobsRejectsDifferentStoredPath(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET source='other.flac'"); err != nil {
		t.Fatal(err)
	}
	if _, err := renameJobs(s.db); !errors.Is(err, errRenameChanged) {
		t.Fatalf("unrelated row accepted: %v", err)
	}
}
