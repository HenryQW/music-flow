package flow

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The SQL prefilter must still find plans under ambiguous or linked ancestors.
func TestImportedRecheckCollectionPlanMarker(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "marker.flac", State: "review"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, fields string
		want         bool
	}{
		{"mixed case", `"Lookup":{"Collection":{"pLaN":[]}}`, true},
		{"duplicate ancestor", `"Lookup":null,"lookup":{"collection":{"PLAN":[]}}`, true},
		{"linked", `"LinkPrior":{"Review":{"Lookup":{"Collection":{"pLaN":[]}}}}`, true},
		{"unrelated", `"Proposed":{"Tags":{"Collection":{"Plan":[]}}}`, false},
		{"similar name", `"Lookup":{"Collection":{"PlanOther":[]}}`, false},
		{"Unicode lookalike", `"Lookup":{"Collection":{"Plαn":[]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := s.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			body := fmt.Sprintf(`{"ID":%d,%s}`, j.ID, tc.fields)
			if _, err := tx.Exec("UPDATE jobs SET body=? WHERE id=?", body, j.ID); err != nil {
				t.Fatal(err)
			}
			marked, err := storedCollectionPlanMarker(tx, j.ID)
			if err != nil || marked != tc.want {
				t.Fatalf("marker=%v want=%v error=%v", marked, tc.want, err)
			}
		})
	}
}

// An unreadable imported review must not hide an unrelated publication journal.
func TestImportedRecheckHeldMalformedCreditIsolation(t *testing.T) {
	for _, damage := range []string{"duplicate-credit", "null-credit", "duplicate-history", "null-history"} {
		for _, otherDamage := range []string{"none", "duplicate-id", "wrong-id", "duplicate-pending", "unknown-root", "unknown-evidence", "journal", "unknown-journal"} {
			t.Run(damage+"/"+otherDamage, func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
				putSource(t, s, "other/track.m4a", releaseTags("1/1", "1/1", "Independent synthetic recording"))
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				other := jobAt(t, s, "other/track.m4a")
				if err := s.Approve(other.ID, other.Revision, shownMetadata(other), "Independent synthetic identity", false, false, false, true, other.Profile); err != nil {
					t.Fatal(err)
				}
				raw := recoveryBody(t, s, j.ID)
				var needle, replacement string
				if strings.HasPrefix(damage, "duplicate") {
					needle = `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`
					replacement = `"OriginalEvidence":"other",` + needle
				} else {
					credit, err := json.Marshal(j.FirstChineseAlbumArtistPreview.Imported)
					if err != nil {
						t.Fatal(err)
					}
					needle, replacement = `"Imported":`+string(credit), `"Imported":null`
				}
				if !strings.Contains(raw, needle) {
					t.Fatalf("fixture missing %s", damage)
				}
				if strings.HasSuffix(damage, "history") {
					i := strings.LastIndex(raw, needle)
					if i <= strings.Index(raw, needle) {
						t.Fatal("fixture lacks distinct historical evidence")
					}
					raw = raw[:i] + replacement + raw[i+len(needle):]
				} else {
					raw = strings.Replace(raw, needle, replacement, 1)
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
					t.Fatal(err)
				}
				s.Close()
				s = reopen()
				assertCapacityHold(t, s, j.ID, true)
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("hold rewrote malformed evidence")
				}
				if otherDamage != "none" {
					switch otherDamage {
					case "duplicate-id":
						needle = fmt.Sprintf(`"ID":%d`, j.ID)
						replacement = needle + "," + needle
					case "wrong-id":
						needle = fmt.Sprintf(`"ID":%d`, j.ID)
						replacement = `"ID":999`
					case "duplicate-pending":
						needle, replacement = `"Pending":null`, `"Pending":null,"Pending":null`
					case "unknown-root":
						needle, replacement = `"ID":`, `"UnrelatedFutureEvidence":{"x":true},"ID":`
					case "unknown-evidence":
						needle, replacement = `"Choice":{`, `"Choice":{"UnrelatedFutureEvidence":true,`
					case "journal":
						needle, replacement = `"Pending":null`, `"Pending":{"Directory":".staging/other"}`
					case "unknown-journal":
						needle, replacement = `"Pending":null`, `"Pending":{"FutureField":true}`
					}
					if !strings.Contains(raw, needle) {
						t.Fatalf("fixture missing %s", otherDamage)
					}
					raw = strings.Replace(raw, needle, replacement, 1)
					if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
						t.Fatal(err)
					}
					if _, err := s.db.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", editionBodyDigest(raw), j.ID); err != nil {
						t.Fatal(err)
					}
				}
				err := s.checkOtherPublications(other.ID)
				if otherDamage != "none" {
					if err == nil {
						t.Fatal("ambiguous unrelated evidence or journal accepted")
					}
				} else {
					if err != nil {
						t.Fatalf("malformed held credit blocked unrelated publication: %v", err)
					}
					if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
						t.Fatalf("unrelated publication failed: %v %v", ran, err)
					}
					other, err = s.Get(other.ID)
					if err != nil || other.State != "published" {
						t.Fatalf("unrelated job not published: %s %v", other.State, err)
					}
				}
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("publication check rewrote held evidence")
				}
			})
		}
	}
}
