package flow

import (
	"testing"
)

func TestJournalImportedAlbumRejectsUnrelatedEvidence(t *testing.T) {
	for _, variant := range []string{"decision timestamp", "history title", "null imported", "unknown decision", "unknown imported", "null stale", "invalid imported timestamp"} {
		t.Run(variant, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
			bad := titleWireSet(t, s.db, raw, "$.FirstChineseAlbumTitle.Imported.Note", "null")
			bad = titleWireSet(t, s.db, bad, "$.Pending", `{"Directory":".staging/synthetic"}`)
			switch variant {
			case "decision timestamp":
				bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitle.AcceptedAt", `"invalid"`)
			case "history title":
				var decision string
				if err := s.db.QueryRow(`SELECT json_extract(?, '$.FirstChineseAlbumTitle')`, bad).Scan(&decision); err != nil {
					t.Fatal(err)
				}
				bad = titleWireSet(t, s.db, bad, "$.HistoricalAlbumTitles", `[{"Conversion":`+decision+`,"ReviewOnly":true,"Title":"invalid"}]`)
			case "null imported":
				bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitle.Imported", "null")
			case "unknown decision":
				bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitle.Unexpected", "true")
			case "unknown imported":
				bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitle.Imported.Future", "true")
			case "null stale":
				bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitle.Imported.Stale", "null")
			case "invalid imported timestamp":
				bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitle.Imported.TitleAt", `"invalid"`)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.initializeQueue(); err == nil {
				t.Fatal("accepted unrelated invalid evidence")
			}
			if recoveryBody(t, s, j.ID) != bad {
				t.Fatal("rewrote saved body")
			}
		})
	}
}

func TestArrayJournalWithInvalidImportedAlbum(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
	other := Job{Source: "independent-synthetic.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
	bad := titleWireSet(t, s.db, raw, "$.FirstChineseAlbumTitle.Imported.Note", "null")
	bad = titleWireSet(t, s.db, bad, "$.Pending", "[]")
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.initializeQueue(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("independent work was lost")
	}
	if err := s.checkOtherPublications(other.ID); err == nil {
		t.Fatal("journal did not block publication")
	}
	if recoveryBody(t, s, j.ID) != bad {
		t.Fatal("rewrote saved body")
	}
}
