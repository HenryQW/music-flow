package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestCombinedFrozenAlbumArtistDuplicateMembers(t *testing.T) {
	for _, linked := range []bool{false, true} {
		for _, folded := range []bool{false, true} {
			for _, evidenceFirst := range []bool{true, false} {
				t.Run(fmt.Sprintf("linked=%v/folded=%v/evidenceFirst=%v", linked, folded, evidenceFirst), func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
					if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					var prior []byte
					if linked {
						_, target := linkPair(t, s)
						if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Same synthetic recording"); err != nil {
							t.Fatal(err)
						}
						linkedJob, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
						var err error
						prior, err = json.Marshal(linkedJob.LinkPrior)
						if err != nil || linkedJob.LinkPrior == nil || linkedJob.LinkPrior.Review.FirstChineseAlbumArtist == nil {
							t.Fatal("real link lost original consent", err)
						}
						if err = s.CancelLink(linkedJob.ID, linkedJob.Revision, old.ID, old.Revision, true); err != nil {
							t.Fatal(err)
						}
						j = jobAt(t, s, j.Source)
					}
					j = prepareInitial(t, s, j, initialInput(j))
					if _, err := s.PreviewInitial(revisions(j)); err != nil {
						t.Fatal(err)
					}
					var raw string
					if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
						t.Fatal(err)
					}
					if linked {
						var changed string
						err := s.db.QueryRow(`SELECT json_set(json_remove(?, '$.Members[0].Before.FirstChineseAlbumArtist', '$.Members[0].After.AcceptedChineseAlbumArtist', '$.Members[0].Before.HistoricalAlbumArtists', '$.Members[0].After.HistoricalAlbumArtists'), '$.Members[0].Before.LinkPrior', json(?))`, raw, string(prior)).Scan(&changed)
						if err != nil {
							t.Fatal(err)
						}
						raw = changed
					}
					var members, rest string
					if err := s.db.QueryRow("SELECT json_extract(?, '$.Members'), json_remove(?, '$.Members')", raw, raw).Scan(&members, &rest); err != nil {
						t.Fatal(err)
					}
					var paths [][]string
					for _, p := range importedAlbumArtistPaths() {
						for _, side := range []string{"Before", "After"} {
							paths = append(paths, append([]string{side}, p...))
						}
					}
					if !hasInspectionNative([]byte(members), paths) {
						t.Fatal("fixture missing imported album artist evidence")
					}
					for _, group := range [][][]string{firstChineseTitleWirePaths(), importedArtistPaths(), importedAlbumPaths()} {
						var unrelated [][]string
						for _, p := range group {
							for _, side := range []string{"Before", "After"} {
								unrelated = append(unrelated, append([]string{side}, p...))
							}
						}
						if hasInspectionNative([]byte(members), unrelated) {
							t.Fatal("fixture contains another protected conversion")
						}
					}
					key := "Members"
					if folded {
						key = "members"
					}
					evidence, empty := `"Members":`+members, `"`+key+`":[]`
					if !evidenceFirst {
						evidence, empty = empty, evidence
					}
					bad := "{" + evidence + "," + empty + "," + strings.TrimPrefix(rest, "{")
					assertFrozenTitleRefused(t, s, j, raw, bad)
				})
			}
		}
	}
}

func TestCombinedImportedCreditBeforeIDStartup(t *testing.T) {
	for _, order := range []string{"credit-first", "id-first"} {
		for _, extra := range []string{"none", "duplicate-id", "wrong-id", "unknown-field", "duplicate-pending", "unknown-journal", "live-journal"} {
			t.Run(order+"/"+extra, func(t *testing.T) {
				s, _ := testStore(t)
				root := filepath.Dir(s.InputPath)
				j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
				putSource(t, s, "independent/track.m4a", releaseTags("1/1", "1/1", "Independent synthetic track"))
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				other := jobAt(t, s, "independent/track.m4a")
				if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Independent synthetic identity", false, false, false, true, other.Profile); err != nil {
					t.Fatal(err)
				}
				raw := recoveryBody(t, s, j.ID)
				var decision, remainder string
				if err := s.db.QueryRow("SELECT json_extract(?, '$.FirstChineseAlbumArtistPreview'), json_remove(?, '$.FirstChineseAlbumArtistPreview')", raw, raw).Scan(&decision, &remainder); err != nil {
					t.Fatal(err)
				}
				needle := `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`
				if !strings.Contains(decision, needle) {
					t.Fatal("fixture missing credit")
				}
				decision = strings.Replace(decision, needle, `"OriginalEvidence":null`, 1)
				if order == "credit-first" {
					raw = `{"FirstChineseAlbumArtistPreview":` + decision + "," + strings.TrimPrefix(remainder, "{")
				} else {
					raw = strings.TrimSuffix(remainder, "}") + `,"FirstChineseAlbumArtistPreview":` + decision + "}"
				}
				decoder := json.NewDecoder(strings.NewReader(raw))
				if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
					t.Fatal("invalid root", err)
				}
				var fields []string
				for decoder.More() {
					key, err := decoder.Token()
					if err != nil {
						t.Fatal(err)
					}
					var value json.RawMessage
					if err = decoder.Decode(&value); err != nil {
						t.Fatal(err)
					}
					fields = append(fields, key.(string))
				}
				creditPos, idPos := -1, -1
				for i, name := range fields {
					if name == "FirstChineseAlbumArtistPreview" {
						creditPos = i
					}
					if name == "ID" {
						idPos = i
					}
				}
				if creditPos < 0 || idPos < 0 || (creditPos < idPos) != (order == "credit-first") {
					t.Fatalf("incorrect root field order: %v", fields)
				}
				var from, to string
				switch extra {
				case "duplicate-id":
					from = fmt.Sprintf(`"ID":%d`, j.ID)
					to = from + "," + from
				case "wrong-id":
					from = fmt.Sprintf(`"ID":%d`, j.ID)
					to = `"ID":999`
				case "unknown-field":
					from = `"ID":`
					to = `"UnrelatedFutureEvidence":true,"ID":`
				case "duplicate-pending":
					from = `"Pending":null`
					to = `"Pending":null,"Pending":null`
				case "unknown-journal":
					from = `"Pending":null`
					to = `"Pending":{"UnknownJournal":true}`
				case "live-journal":
					from = `"Pending":null`
					to = `"Pending":{"Directory":".staging/synthetic"}`
				}
				if extra != "none" {
					if !strings.Contains(raw, from) {
						t.Fatalf("fixture missing %s", extra)
					}
					raw = strings.Replace(raw, from, to, 1)
				}
				if !json.Valid([]byte(raw)) {
					t.Fatal("invalid test fixture")
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
				s.Close()
				opened, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
				if extra == "none" {
					if err != nil {
						t.Fatalf("safe malformed credit blocked restart: %v", err)
					}
					defer opened.Close()
					if ran, err := opened.ProcessOne(t.Context()); !ran || err != nil {
						t.Fatalf("unrelated queue blocked: %v %v", ran, err)
					}
					other, err = opened.Get(other.ID)
					if err != nil || other.State != "published" {
						t.Fatalf("unrelated publication: %s %v", other.State, err)
					}
					if recoveryBody(t, opened, j.ID) != raw {
						t.Fatal("held raw changed")
					}
				} else {
					if err == nil {
						if check := opened.checkOtherPublications(other.ID); check == nil {
							opened.Close()
							t.Fatal("unsafe row allowed unrelated publication")
						}
						opened.Close()
					}
					db, e := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
					if e != nil {
						t.Fatal(e)
					}
					defer db.Close()
					var after string
					if e = db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); e != nil || after != raw {
						t.Fatalf("unsafe raw changed: %v", e)
					}
				}
			})
		}
	}
}
