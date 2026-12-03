package flow

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestUnlinkApprovedSourceKeepsOwnershipAndSkipsEarlierSource(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	// The source and output are synthetic bytes. Simulate the completed worker.
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j, old, checks, err := s.UnlinkPreview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{checks[0].Current}
	if err := s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, false); err == nil {
		t.Fatal("missing confirmation accepted")
	}
	if err := s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision-1, seen, true); err == nil {
		t.Fatal("stale pair accepted")
	}
	owned, approved, release := append([]OwnedFile(nil), j.Owned...), *j.Approved, *j.Release
	if err := s.output.WriteFile(j.Owned[0].Path, []byte("later edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, true); err == nil {
		t.Fatal("edited output accepted")
	}
	if err := s.output.WriteFile(j.Owned[0].Path, []byte("retained output"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, old.Source), []byte("source changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, true); err == nil {
		t.Fatal("changed earlier source accepted")
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, old.Source), []byte("earlier"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER unlink_test_failure BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'synthetic history failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, true); err == nil {
		t.Fatal("history failure accepted")
	}
	if current, previous := jobAt(t, s, j.Source), jobAt(t, s, old.Source); !reflect.DeepEqual(current, j) || !reflect.DeepEqual(previous, old) {
		t.Fatal("failed unlink changed the pair")
	}
	if _, err := s.db.Exec("DROP TRIGGER unlink_test_failure"); err != nil {
		t.Fatal(err)
	}
	if err := s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	old = jobAt(t, s, old.Source)
	if j.State != "published" || j.Replaces != 0 || !reflect.DeepEqual(j.Owned, owned) || !reflect.DeepEqual(*j.Approved, approved) || !reflect.DeepEqual(*j.Release, release) {
		t.Fatal("current approval or ownership changed")
	}
	if old.State != "skipped" || old.ReplacedBy != 0 || old.SkippedSourceHash != old.SourceHash || old.Approved == nil {
		t.Fatal("earlier source not safely skipped")
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if scanned := jobAt(t, s, old.Source); scanned.State != "skipped" || scanned.SkippedSourceHash != old.SourceHash {
		t.Fatalf("scan changed the saved skip: %s", scanned.State)
	}
	if b, err := os.ReadFile(filepath.Join(s.OutputPath, owned[0].Path)); err != nil || string(b) != "retained output" {
		t.Fatalf("output changed: %q %v", b, err)
	}
}

func TestUnlinkProvenRenameTransactionRechecksSource(t *testing.T) {
	for _, change := range []string{"absent", "changed", "symlink", "missing parent", "missing proof", "ambiguous proof"} {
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
			newDir := filepath.Join(s.InputPath, "moved")
			if err := os.Mkdir(newDir, 0700); err != nil {
				t.Fatal(err)
			}
			newPath := filepath.Join(newDir, "new.flac")
			if err := os.Rename(oldPath, newPath); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := jobAt(t, s, filepath.Join("moved", "new.flac"))
			if j.Replaces != old.ID || j.LinkPrior == nil || j.LinkPrior.Rename == nil {
				t.Fatal("automatic rename proof missing")
			}
			if err := s.Approve(j.ID, j.Revision, *j.Approved, "Synthetic identity", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			ran, err := s.ProcessOne(t.Context())
			if err != nil || !ran {
				t.Fatalf("processing failed: ran=%v err=%v", ran, err)
			}
			j = jobAt(t, s, j.Source)
			j, old, checks, err := s.UnlinkPreview(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			var seen []string
			for _, c := range checks {
				seen = append(seen, c.Current)
			}
			beforeJ, beforeOld := recoveryBody(t, s, j.ID), recoveryBody(t, s, old.ID)
			if change == "ambiguous proof" {
				ambiguous := strings.Replace(beforeJ, `"Rename":{`, `"Rename":{"PreviousHash":"different",`, 1)
				if ambiguous == beforeJ {
					t.Fatal("rename proof missing from saved body")
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", ambiguous, j.ID); err != nil {
					t.Fatal(err)
				}
				beforeJ = ambiguous
			} else if change == "missing proof" {
				j.LinkPrior.Rename = nil
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				beforeJ = recoveryBody(t, s, j.ID)
			} else if change != "absent" {
				path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
				connector, err := sqlite.NewConnector(path)
				if err != nil {
					t.Fatal(err)
				}
				hit := false
				wrapped := sql.OpenDB(albumGapConnector{Connector: connector, beforeBegin: func() error {
					if hit {
						return nil
					}
					hit = true
					switch change {
					case "changed":
						return os.WriteFile(oldPath, []byte("changed"), 0600)
					case "symlink":
						return os.Symlink(newPath, oldPath)
					case "missing parent":
						return os.Rename(filepath.Dir(oldPath), filepath.Dir(oldPath)+"-moved")
					}
					return nil
				}})
				wrapped.SetMaxOpenConns(1)
				original := s.db
				s.db = wrapped
				err = s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, true)
				s.db = original
				wrapped.Close()
				if !hit || err == nil {
					t.Fatalf("transaction accepted %s: hit=%v err=%v", change, hit, err)
				}
				if recoveryBody(t, s, j.ID) != beforeJ || recoveryBody(t, s, old.ID) != beforeOld {
					t.Fatal("refusal changed jobs")
				}
				return
			}
			err = s.UnlinkSource(j.ID, j.Revision, old.ID, old.Revision, seen, true)
			if change == "absent" {
				if err != nil {
					t.Fatal(err)
				}
				if got := jobAt(t, s, old.Source); got.State != "skipped" || got.ReplacedBy != 0 {
					t.Fatal("old source not safely skipped")
				}
				if got := jobAt(t, s, j.Source); got.Replaces != 0 || got.State != "published" {
					t.Fatal("current ownership changed")
				}
			} else if err == nil || recoveryBody(t, s, j.ID) != beforeJ || recoveryBody(t, s, old.ID) != beforeOld {
				t.Fatal("unproven unlink accepted or changed jobs", err)
			}
		})
	}
}
