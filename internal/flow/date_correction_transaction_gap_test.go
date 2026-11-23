package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestReleaseDateCorrectionTransactionSnapshot(t *testing.T) {
	for _, change := range []string{"member", "unchanged member", "inserted member", "same preview", "replaced preview"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := identityApprove(t, s, dateReview(t, s, "original.flac", "2020", 1), false)
			j.State, j.PublishedStem = "published", "library/original"
			output := []byte("synthetic published output")
			if err := s.output.WriteFile("library/original.m4a", output, 0600); err != nil {
				t.Fatal(err)
			}
			j.Owned = []OwnedFile{{Path: "library/original.m4a", Hash: digestText(string(output))}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			peer := dateReview(t, s, "peer.flac", "2021", 2)
			peer.Proposed.Tags["DATE"] = []string{"2021"}
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			peer = identityApprove(t, s, jobAt(t, s, peer.Source), false)
			peer.State, peer.PublishedStem = "published", "library/peer"
			peerOutput := []byte("synthetic peer output")
			if err := s.output.WriteFile("library/peer.m4a", peerOutput, 0600); err != nil {
				t.Fatal(err)
			}
			peer.Owned = []OwnedFile{{Path: "library/peer.m4a", Hash: digestText(string(peerOutput))}}
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			peer = jobAt(t, s, peer.Source)
			if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), false, "Exact synthetic edition"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			peer = jobAt(t, s, peer.Source)
			if peer.Approved == nil || peer.Approved.Value("DATE") != "2021" || j.Approved == nil || j.Approved.Value("DATE") == "2021" {
				t.Fatal("fixture must have one member needing a date update and one already matching")
			}
			otherJob := Job{Source: "unrelated.flac", SourceHash: digestText("unrelated source"), State: "review", Proposed: metadata(), Profile: 1}
			if err := os.WriteFile(filepath.Join(s.InputPath, otherJob.Source), []byte("unrelated source"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(s.InputPath, "inserted.flac"), []byte("inserted source"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.save(&otherJob); err != nil {
				t.Fatal(err)
			}
			if err := s.PreviewDateCorrection(j.Release.ID, "2021"); err != nil {
				t.Fatal(err)
			}
			page, err := s.Correction(j.Release.ID)
			if err != nil || page.Blocked != nil || page.Preview == nil {
				t.Fatalf("preview: %+v, %v", page, err)
			}
			previewID := page.Preview.Number
			jobBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			peerBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
			otherBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", otherJob.ID)
			previewBody := savedRaw(t, s, "SELECT body FROM release_previews WHERE id=?", previewID)
			source, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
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
			var insertedID int64
			var insertedBody string
			begins := 0
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				begins++
				if begins != 1 {
					return errors.New("unexpected transaction")
				}
				switch change {
				case "member", "unchanged member":
					id, original := j.ID, jobBody
					if change == "unchanged member" {
						id, original = peer.ID, peerBody
					}
					var changed Job
					if err := json.Unmarshal([]byte(original), &changed); err != nil {
						return err
					}
					changed.Message = "Concurrent valid member update"
					body, err := json.Marshal(changed)
					if err != nil {
						return err
					}
					_, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), id)
					if err == nil {
						if change == "member" {
							jobBody = string(body)
						} else {
							peerBody = string(body)
						}
					}
					return err
				case "inserted member":
					insertedID = otherJob.ID + 100
					inserted := Job{ID: insertedID, Source: "inserted.flac", SourceHash: digestText("inserted source"), State: "review", Proposed: metadata(), Profile: 1, Release: j.Release}
					body, err := json.Marshal(inserted)
					if err != nil {
						return err
					}
					_, err = other.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", insertedID, inserted.Source, string(body))
					if err == nil {
						insertedBody = string(body)
					}
					return err
				case "same preview":
					previewBody += " "
					_, err := other.Exec("UPDATE release_previews SET body=? WHERE id=?", previewBody, previewID)
					return err
				case "replaced preview":
					tx, err := other.Begin()
					if err != nil {
						return err
					}
					defer tx.Rollback()
					if _, err = tx.Exec("DELETE FROM release_previews WHERE id=?", previewID); err != nil {
						return err
					}
					result, err := tx.Exec("INSERT INTO release_previews(release,body) VALUES(?,?)", j.Release.ID, previewBody)
					if err != nil {
						return err
					}
					previewID, err = result.LastInsertId()
					if err != nil {
						return err
					}
					return tx.Commit()
				}
				return fmt.Errorf("unknown change: %s", change)
			}})
			wrapped.SetMaxOpenConns(1)
			originalDB := s.db
			defer originalDB.Close()
			s.db = wrapped

			err = s.ApplyDateCorrection(j.Release.ID, page.Preview.Number, "2021", "Exact edition evidence", true, true)
			if begins != 1 {
				t.Fatalf("expected one transaction boundary, got %d: %v", begins, err)
			}
			if err == nil || !strings.Contains(err.Error(), "changed") {
				t.Errorf("expected changed snapshot error, got %v", err)
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != jobBody {
				t.Error("member bytes changed")
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID); got != peerBody {
				t.Error("matching-date member bytes changed")
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", otherJob.ID); got != otherBody {
				t.Error("unrelated job bytes changed")
			}
			if insertedID != 0 && savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", insertedID) != insertedBody {
				t.Error("inserted member bytes changed")
			}
			var gotID int64
			var gotBody string
			if err := s.db.QueryRow("SELECT id,body FROM release_previews WHERE release=?", j.Release.ID).Scan(&gotID, &gotBody); err != nil || gotID != previewID || gotBody != previewBody {
				t.Errorf("preview changed: id=%d error=%v", gotID, err)
			}
			if got, err := os.ReadFile(filepath.Join(s.InputPath, j.Source)); err != nil || string(got) != string(source) {
				t.Errorf("source changed: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(s.InputPath, otherJob.Source)); err != nil || string(got) != "unrelated source" {
				t.Errorf("unrelated source changed: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(s.InputPath, "inserted.flac")); err != nil || string(got) != "inserted source" {
				t.Errorf("inserted source changed: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(s.InputPath, peer.Source)); err != nil || string(got) != "synthetic source: "+peer.Source {
				t.Errorf("peer source changed: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(s.OutputPath, peer.Owned[0].Path)); err != nil || string(got) != string(peerOutput) {
				t.Errorf("peer output changed: %v", err)
			}
			if got, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path)); err != nil || string(got) != string(output) {
				t.Errorf("output changed: %v", err)
			}
		})
	}
}
