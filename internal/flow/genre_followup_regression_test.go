package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenreFollowupReorderedImportedReview(t *testing.T) {
	for _, variant := range []string{"valid-remainder", "bad-revision", "wrong-id", "duplicate-id", "duplicate-pending", "held-valid-remainder", "held-bad-revision", "held-wrong-id", "held-duplicate-id", "held-duplicate-pending"} {
		t.Run(variant, func(t *testing.T) {
			kind := strings.TrimPrefix(variant, "held-")
			s, _ := testStore(t)
			j := importedGenreFixture(t, s)
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Independent Chinese language assessment", true, "Synthetic original genre review", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			other := Job{Source: "independent.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			var root map[string]json.RawMessage
			if err := json.Unmarshal([]byte(raw), &root); err != nil {
				t.Fatal(err)
			}
			var bridge map[string]json.RawMessage
			if err := json.Unmarshal(root["FirstChineseGenre"], &bridge); err != nil {
				t.Fatal(err)
			}
			bridge["ImportedReview"] = json.RawMessage(`null`)
			root["FirstChineseGenre"], _ = json.Marshal(bridge)
			if kind == "bad-revision" {
				root["Revision"] = json.RawMessage(`"not-a-number"`)
			}
			if kind == "wrong-id" {
				root["ID"] = json.RawMessage(`999`)
			}
			data, err := json.Marshal(root)
			if err != nil {
				t.Fatal(err)
			}
			bad := string(data)
			if kind == "duplicate-id" {
				bad = fmt.Sprintf(`{"id":%d,`, j.ID) + bad[1:]
			}
			if kind == "duplicate-pending" {
				bad = `{"pending":null,` + bad[1:]
			}
			if strings.Index(bad, `"FirstChineseGenre"`) > strings.Index(bad, `"ID"`) {
				t.Fatal("fixture does not precede ID")
			}
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(variant, "held-") {
				if _, err = s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(bad), "earlier hold"); err != nil {
					t.Fatal(err)
				}
			}
			rootPath := filepath.Dir(s.InputPath)
			s.Close()
			s, err = Open(filepath.Join(rootPath, "data"), filepath.Join(rootPath, "input"), filepath.Join(rootPath, "output"))
			if kind == "valid-remainder" {
				if err != nil {
					t.Fatalf("valid unrelated fields blocked startup: %v", err)
				}
				defer s.Close()
				if recoveryBody(t, s, j.ID) != bad {
					t.Fatal("startup rewrote corrupt evidence")
				}
				assertCapacityHold(t, s, j.ID, true)
				if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
					t.Fatalf("unrelated queued work: %v %v", ran, e)
				}
				if recoveryBody(t, s, j.ID) != bad {
					t.Fatal("worker rewrote corrupt evidence")
				}
			} else {
				if err == nil {
					s.Close()
					t.Fatalf("startup accepted %s", variant)
				}
				db, e := sql.Open("sqlite", filepath.Join(rootPath, "data", "music-flow.sqlite"))
				if e != nil {
					t.Fatal(e)
				}
				defer db.Close()
				var saved string
				if e = db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&saved); e != nil || saved != bad {
					t.Fatalf("failed startup rewrote evidence: %v", e)
				}
			}
		})
	}
}

func TestGenreFollowupLinkedImportedReview(t *testing.T) {
	for _, badRevision := range []bool{false, true} {
		t.Run(fmt.Sprintf("bad-revision-%t", badRevision), func(t *testing.T) {
			s, _ := testStore(t)
			j := importedGenreFixture(t, s)
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
			old.State, old.PublishedStem = "published", "library/old"
			if err := s.output.WriteFile("library/old.m4a", []byte("synthetic output"), 0600); err != nil {
				t.Fatal(err)
			}
			old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic output")}}
			if err := s.save(&old); err != nil {
				t.Fatal(err)
			}
			if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
				t.Fatal(err)
			}
			other := Job{Source: "independent.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			bad := titleWireSet(t, s.db, raw, "$.LinkPrior.Review.FirstChineseGenre.ImportedReview", "null")
			if badRevision {
				bad = titleWireSet(t, s.db, bad, "$.Revision", `"bad"`)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal([]byte(bad), &fields); err != nil {
				t.Fatal(err)
			}
			link := fields["LinkPrior"]
			delete(fields, "LinkPrior")
			remainder, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			bad = `{"LinkPrior":` + string(link) + `,` + string(remainder[1:])
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			root := filepath.Dir(s.InputPath)
			s.Close()
			s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if badRevision {
				if err == nil {
					s.Close()
					t.Fatal("linked corrupt review hid invalid revision")
				}
				db, e := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
				if e != nil {
					t.Fatal(e)
				}
				defer db.Close()
				var after string
				if e := db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); e != nil || after != bad {
					t.Fatal("failed startup changed linked evidence", e)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			assertCapacityHold(t, s, j.ID, true)
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal("unrelated queue blocked", ran, err)
			}
			if after := recoveryBody(t, s, j.ID); after != bad {
				t.Fatal("linked evidence changed")
			}
		})
	}
}
