package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestCombinedImportedCreditBeforeIDLiveQueue(t *testing.T) {
	for _, extra := range []string{"none", "duplicate-id", "wrong-id", "unknown-field", "duplicate-pending", "unknown-journal", "live-journal"} {
		t.Run(extra, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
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
			raw = `{"FirstChineseAlbumArtistPreview":` + decision + "," + strings.TrimPrefix(remainder, "{")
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
					t.Fatalf("missing %s fixture", extra)
				}
				raw = strings.Replace(raw, from, to, 1)
			}
			var direct Job
			directErr := json.Unmarshal([]byte(raw), &direct)
			t.Logf("direct decoded ID: %d, error: %v", direct.ID, directErr)
			partial, decodeErr := decodeJob(j.ID, raw)
			var credit *importedAlbumArtistWireError
			if !errors.As(decodeErr, &credit) {
				t.Fatalf("fixture did not produce imported credit error: id=%d error=%v", partial.ID, decodeErr)
			}
			t.Logf("partial decoded ID: %d", partial.ID)
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			var holds int
			if err := s.db.QueryRow("SELECT count(*) FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&holds); err != nil || holds != 0 {
				t.Fatalf("fixture must begin without a hold: %d %v", holds, err)
			}
			ran, err := s.ProcessOne(t.Context())
			if extra == "none" {
				if !ran || err != nil {
					t.Fatalf("safe malformed credit blocked independent queue: %v %v", ran, err)
				}
				other, err = s.Get(other.ID)
				if err != nil || other.State != "published" {
					t.Fatalf("independent publication: %s %v", other.State, err)
				}
				s.Close()
				s = reopen()
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("restart changed held evidence")
				}
			} else {
				if err == nil && ran {
					other, err = s.Get(other.ID)
					if err != nil || other.State == "published" {
						t.Fatalf("unsafe row allowed publication: %s %v", other.State, err)
					}
				}
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("unsafe row changed")
				}
			}
		})
	}
}
