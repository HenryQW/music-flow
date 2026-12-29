package flow

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestAlbumEvidenceReviewMissingImported(t *testing.T) {
	for _, action := range []string{"skip", "discard"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			raw := recoveryBody(t, s, j.ID)
			var bad string
			if err := s.db.QueryRow("SELECT json_remove(?, '$.FirstChineseAlbumTitle.Imported')", raw).Scan(&bad); err != nil || bad == raw {
				t.Fatal("fixture", err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "skip" {
				err = s.Action(j.ID, j.Revision, "skip")
			} else {
				err = s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true)
			}
			if err == nil || recoveryBody(t, s, j.ID) != bad {
				t.Fatal("incomplete decision accepted or rewritten", err)
			}
		})
	}
}

func TestAlbumEvidenceReviewRecovery(t *testing.T) {
	for _, before := range []bool{true, false} {
		t.Run(fmt.Sprint(before), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
			bad := titleWireSet(t, s.db, raw, "$.FirstChineseAlbumTitle.Imported.Note", "null")
			if before {
				var val, rest string
				if err := s.db.QueryRow("SELECT json_extract(?, '$.FirstChineseAlbumTitle'), json_remove(?, '$.FirstChineseAlbumTitle')", bad, bad).Scan(&val, &rest); err != nil {
					t.Fatal(err)
				}
				bad = `{"FirstChineseAlbumTitle":` + val + `,` + strings.TrimPrefix(rest, "{")
			}
			if bad == raw {
				t.Fatal("invalid fixture unchanged")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if recoveryBody(t, s, j.ID) != bad {
				t.Fatal("hold rewrote evidence")
			}
			if err := s.checkOtherPublications(0); err != nil {
				t.Fatalf("null journal blocked unrelated publication: %v", err)
			}
		})
	}
}

func TestAlbumEvidenceReviewFrozen(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
	j = prepareInitial(t, s, j, initialInput(j))
	if _, err := s.PreviewInitial(revisions(j)); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	bad := titleWireSet(t, s.db, raw, "$.Members[0].Before.FirstChineseAlbumTitle.Imported.Note", "null")
	assertFrozenTitleRefused(t, s, j, raw, bad)
}

func TestAlbumEvidenceReviewNull(t *testing.T) {
	for _, linked := range []bool{false, true} {
		t.Run(fmt.Sprint(linked), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := importedAlbumReview(t, s)
			var target Job
			if linked {
				_, target = linkPair(t, s)
				if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same edition"); err != nil {
					t.Fatal(err)
				}
				j, target = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
			}
			raw := recoveryBody(t, s, j.ID)
			path := "$.FirstChineseAlbumTitle"
			if linked {
				path = "$.LinkPrior.Review.FirstChineseAlbumTitle"
			}
			bad := titleWireSet(t, s.db, raw, path, "null")
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			var err error
			if linked {
				err = s.CancelLink(j.ID, j.Revision, target.ID, target.Revision, true)
			} else {
				err = s.Action(j.ID, j.Revision, "skip")
			}
			if err == nil || recoveryBody(t, s, j.ID) != bad {
				t.Fatal("null evidence accepted or erased", err)
			}
		})
	}
}

func TestAlbumEvidenceReviewLinkPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
	before := j.FirstChineseAlbumTitlePreview
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same edition"); err != nil {
		t.Fatal(err)
	}
	j, target = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if err := s.CancelLink(j.ID, j.Revision, target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumTitlePreview != nil || s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true) == nil {
		t.Error("retired preview granted authority")
	}
	found := false
	for _, h := range j.HistoricalAlbumTitles {
		if h.ReviewOnly && reflect.DeepEqual(h.Conversion, before) {
			found = true
		}
	}
	if !found {
		t.Fatal("exact preview evidence lost or rewritten")
	}
}

func TestAlbumEvidenceReviewRecoveryBoundaries(t *testing.T) {
	for _, variant := range []string{"unrelated revision", "invalid pending", "duplicate pending", "duplicate id", "wrong id", "journal"} {
		t.Run(variant, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			other := Job{Source: "independent-synthetic.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
			bad := titleWireSet(t, s.db, raw, "$.FirstChineseAlbumTitle.Imported.Note", "null")
			switch variant {
			case "unrelated revision":
				bad = titleWireSet(t, s.db, bad, "$.Revision", `"invalid"`)
			case "invalid pending":
				bad = titleWireSet(t, s.db, bad, "$.Pending", `"invalid"`)
			case "duplicate pending":
				bad = `{"Pending":null,` + strings.TrimPrefix(bad, "{")
			case "duplicate id":
				bad = fmt.Sprintf(`{"ID":%d,`, j.ID) + strings.TrimPrefix(bad, "{")
			case "wrong id":
				bad = titleWireSet(t, s.db, bad, "$.ID", fmt.Sprint(j.ID+1))
			case "journal":
				bad = titleWireSet(t, s.db, bad, "$.Pending", `{"Directory":".staging/synthetic"}`)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			err := s.initializeQueue()
			if variant != "journal" {
				if err == nil {
					t.Fatal("queue accepted unrelated invalid or ambiguous evidence")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := s.queued[other.ID]; !ok {
					t.Fatal("unrelated queued work was lost")
				}
				if err := s.checkOtherPublications(other.ID); err == nil {
					t.Fatal("held journal did not block publication")
				}
			}
			if recoveryBody(t, s, j.ID) != bad {
				t.Fatal("invalid evidence or journal was rewritten")
			}
		})
	}
}

func TestAlbumEvidenceReviewFrozenNull(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedAlbumReview(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	if _, err := s.PreviewInitial(revisions(j)); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.Members[0].Before.FirstChineseAlbumTitle", "$.Members[0].After.FirstChineseAlbumTitlePreview", "$.Members[0].Before.LinkPrior.Review.FirstChineseAlbumTitle"} {
		t.Run(path, func(t *testing.T) {
			bad := titleWireSet(t, s.db, raw, path, "null")
			assertFrozenTitleRefused(t, s, j, raw, bad)
		})
	}
}

func TestAlbumEvidenceReviewCombined(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := previewRepairReview(t, s)
	j.Proposed.Tags["ALBUM"] = []string{"繁體標題"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := previewRepair(t, s, j, "title", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	title := *j.FirstChinesePreview
	if err := previewRepair(t, s, j, "artist", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	artist := *j.FirstChineseArtistPreview
	j = previewImportedAlbum(t, s, j)
	album := *j.FirstChineseAlbumTitlePreview
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.RetiredImportedTitles) != 1 || !reflect.DeepEqual(j.RetiredImportedTitles[0], title) || len(j.RetiredImportedArtists) != 1 || !reflect.DeepEqual(j.RetiredImportedArtists[0], artist) {
		t.Fatal("album preview changed retired title or artist evidence")
	}
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same edition"); err != nil {
		t.Fatal(err)
	}
	j, target = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if err := s.CancelLink(j.ID, j.Revision, target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(j.RetiredImportedTitles) != 1 || !reflect.DeepEqual(j.RetiredImportedTitles[0], title) || len(j.RetiredImportedArtists) != 1 || !reflect.DeepEqual(j.RetiredImportedArtists[0], artist) {
		t.Fatal("link cancellation changed title or artist evidence")
	}
	assertImportedPreviewHistory(t, j, &album)
	if j.Approved != nil || j.FirstChineseAlbumTitle != nil || j.FirstChineseAlbumTitlePreview != nil {
		t.Fatal("combined review granted authority")
	}
}

func TestAlbumEvidenceReviewMalformedHistory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
	if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
	bad := titleWireSet(t, s.db, raw, "$.HistoricalAlbumTitles[0].Conversion.Imported.Note", "null")
	if bad == raw {
		t.Fatal("history fixture did not change")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.initializeQueue(); err != nil {
		t.Fatal(err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if err := s.checkOtherPublications(0); err != nil {
		t.Fatal(err)
	}
	if recoveryBody(t, s, j.ID) != bad {
		t.Fatal("malformed history was rewritten")
	}
}

func TestAlbumEvidenceReviewCombinedMalformed(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := previewRepairReview(t, s)
	j.Proposed.Tags["ALBUM"] = []string{"繁體標題"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := previewRepair(t, s, j, "artist", true); err != nil {
		t.Fatal(err)
	}
	j = previewImportedAlbum(t, s, jobAt(t, s, j.Source))
	raw := recoveryBody(t, s, j.ID)
	bad := titleWireSet(t, s.db, raw, "$.RetiredImportedArtists[0].ImportedCredit.Evidence", "null")
	bad = titleWireSet(t, s.db, bad, "$.FirstChineseAlbumTitlePreview.Imported.Note", "null")
	if bad == raw {
		t.Fatal("invalid fixture unchanged")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if err := s.checkOtherPublications(0); err != nil {
		t.Fatal("null journal blocked unrelated publication", err)
	}
	if recoveryBody(t, s, j.ID) != bad {
		t.Fatal("corrupt combined evidence rewritten")
	}
	badRevision := titleWireSet(t, s.db, bad, "$.Revision", `"invalid"`)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", badRevision, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.initializeQueue(); err != nil || recoveryBody(t, s, j.ID) != badRevision {
		t.Fatal("a changed hold stopped the queue or its evidence was rewritten", err)
	}
	if _, err := s.CapacityHoldReview(j.ID); err == nil {
		t.Fatal("a changed hold can be released")
	}
}
