package flow

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestArchiveJournalConcurrentAuthorityChange(t *testing.T) {
	for _, scenario := range []string{"target-journal", "target-source-column", "other-journal", "peer-ambiguous-state", "other-journal-removed", "other-hold-digest", "other-hold-cause", "held-peer-journal-removed", "held-peer-body-and-hash", "settings-unpaused"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, target := recoveryFixture(t, false)
			defer func() { s.Close() }()
			if scenario == "other-journal-removed" {
				data := audio(t, metadata().Tags)
				if err := s.output.WriteFile(target.Pending.New[0].Stage, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				target.Pending.New[0].Hash, err = rootHash(s.output, target.Pending.New[0].Stage)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.save(&target); err != nil {
					t.Fatal(err)
				}
			}
			peer := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other"}}
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			var originalHold string
			if scenario == "other-hold-digest" || scenario == "other-hold-cause" || scenario == "held-peer-journal-removed" || scenario == "held-peer-body-and-hash" {
				raw := recoveryBody(t, s, peer.ID)
				if scenario == "other-hold-digest" {
					raw = corruptProfile(t, s, peer, `"Profile":null`)
				}
				originalHold = editionBodyDigest(raw)
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", peer.ID, originalHold, "synthetic prior evidence"); err != nil {
					t.Fatal(err)
				}
			}
			originalTarget := recoveryBody(t, s, target.ID)
			originalPeer := recoveryBody(t, s, peer.ID)
			files := recoveryFiles(t, s)
			_, tags, blocked, err := s.JournalRecovery(target.ID)
			if err != nil || blocked != nil {
				t.Fatalf("precheck must allow archive: %v %v", blocked, err)
			}
			if scenario == "other-journal-removed" && len(tags) != 0 {
				t.Fatalf("expected the other journal to be the only archive reason: %v", tags)
			}
			if (scenario == "held-peer-journal-removed" || scenario == "held-peer-body-and-hash") && len(tags) == 0 {
				t.Fatal("expected prohibited target tags to permit an archive without another journal")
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
			expectedTarget, expectedPeer := originalTarget, originalPeer
			wrote := false
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				var result sql.Result
				var err error
				switch scenario {
				case "target-journal":
					expectedTarget = strings.Replace(originalTarget, target.Pending.New[0].Hash, strings.Repeat("a", 64), 1)
					if expectedTarget == originalTarget {
						return fmt.Errorf("target journal did not change")
					}
					result, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", expectedTarget, target.ID)
				case "target-source-column":
					result, err = other.Exec("UPDATE jobs SET source=? WHERE id=?", "changed-target.flac", target.ID)
				case "other-journal":
					expectedPeer = strings.Replace(originalPeer, ".staging/other", target.Pending.Directory, 1)
					result, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", expectedPeer, peer.ID)
				case "peer-ambiguous-state":
					expectedPeer = strings.Replace(originalPeer, `"State":"held"`, `"State":"active","state":"held"`, 1)
					if expectedPeer == originalPeer {
						return fmt.Errorf("peer state did not change")
					}
					result, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", expectedPeer, peer.ID)
				case "other-journal-removed", "held-peer-journal-removed":
					result, err = other.Exec("UPDATE jobs SET body=json_set(body, '$.Pending', NULL) WHERE id=?", peer.ID)
					if err == nil {
						err = other.QueryRow("SELECT body FROM jobs WHERE id=?", peer.ID).Scan(&expectedPeer)
					}
				case "other-hold-digest":
					result, err = other.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", strings.Repeat("0", 64), peer.ID)
				case "other-hold-cause":
					result, err = other.Exec("UPDATE edition_capacity_holds SET cause=? WHERE job=?", "changed synthetic cause", peer.ID)
				case "held-peer-body-and-hash":
					tx, beginErr := other.Begin()
					if beginErr != nil {
						return beginErr
					}
					defer tx.Rollback()
					result, err = tx.Exec("UPDATE jobs SET body=json_set(body, '$.Pending', NULL) WHERE id=?", peer.ID)
					if err == nil {
						err = tx.QueryRow("SELECT body FROM jobs WHERE id=?", peer.ID).Scan(&expectedPeer)
					}
					if err == nil {
						_, err = tx.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", editionBodyDigest(expectedPeer), peer.ID)
					}
					if err == nil {
						err = tx.Commit()
					}
				case "settings-unpaused":
					result, err = other.Exec("UPDATE settings SET body=json_set(body, '$.Paused', json('false')) WHERE id=1")
				}
				if err != nil {
					return err
				}
				n, err := result.RowsAffected()
				if err != nil || n != 1 {
					return fmt.Errorf("boundary update affected %d rows: %v", n, err)
				}
				wrote = true
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			if _, err := wrapped.Exec("PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000"); err != nil {
				t.Fatal(err)
			}
			originalDB := s.db
			defer originalDB.Close()
			s.db = wrapped
			err = s.ArchiveJournal(target.ID, target.Revision, true)
			if !wrote {
				t.Fatalf("boundary writer did not run: %v", err)
			}
			wantError := map[string]string{
				"target-journal":            "track changed",
				"target-source-column":      "track source changed",
				"other-journal":             "another journal uses this staging directory",
				"peer-ambiguous-state":      "cannot safely read held job state",
				"other-journal-removed":     "another journal no longer blocks recovery",
				"other-hold-digest":         "held job evidence changed",
				"other-hold-cause":          "held job evidence changed",
				"held-peer-journal-removed": "held job evidence does not match",
				"held-peer-body-and-hash":   "held job evidence changed",
				"settings-unpaused":         "pause the worker",
			}[scenario]
			if err == nil || !strings.Contains(err.Error(), wantError) {
				t.Errorf("expected %q refusal, got %v", wantError, err)
			}
			if got := recoveryBody(t, s, target.ID); got != expectedTarget {
				t.Error("target raw evidence changed")
			}
			if scenario == "target-source-column" {
				var source string
				if err := s.db.QueryRow("SELECT source FROM jobs WHERE id=?", target.ID).Scan(&source); err != nil || source != "changed-target.flac" {
					t.Errorf("target source evidence changed: %q %v", source, err)
				}
			}
			if got := recoveryBody(t, s, peer.ID); got != expectedPeer {
				t.Error("other job raw evidence changed")
			}
			if scenario == "other-hold-digest" || scenario == "other-hold-cause" || scenario == "held-peer-journal-removed" || scenario == "held-peer-body-and-hash" {
				var hash, cause string
				wantHash, wantCause := originalHold, "synthetic prior evidence"
				if scenario == "other-hold-digest" {
					wantHash = strings.Repeat("0", 64)
				}
				if scenario == "other-hold-cause" {
					wantCause = "changed synthetic cause"
				}
				if scenario == "held-peer-body-and-hash" {
					wantHash = editionBodyDigest(expectedPeer)
				}
				if err := s.db.QueryRow("SELECT body_hash, cause FROM edition_capacity_holds WHERE job=?", peer.ID).Scan(&hash, &cause); err != nil || hash != wantHash || cause != wantCause {
					t.Errorf("hold evidence was not preserved: hash=%q cause=%q error=%v", hash, cause, err)
				}
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE job=?", target.ID).Scan(&count); err != nil || count != 0 {
				t.Errorf("archive rows=%d error=%v", count, err)
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Error("source or staged files changed")
			}
		})
	}
}
