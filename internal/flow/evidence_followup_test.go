package flow

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// Each case exercises a saved-job or frozen-preview operation, not only a decoder.
func TestEvidenceFollowupMissingCredit(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			var path string
			if field == "title" {
				j = saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
				path = "$.FirstChineseTitle.Imported"
			} else {
				j = savedImportedArtist(t, s)
				path = "$.FirstChineseArtist.ImportedCredit"
			}
			raw := recoveryBody(t, s, j.ID)
			var bad string
			if err := s.db.QueryRow("SELECT json_remove(?, ?)", raw, path).Scan(&bad); err != nil || bad == raw {
				t.Fatal("fixture", err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Action(j.ID, j.Revision, "skip"); err == nil {
				t.Error("skip accepted imported decision without its original-credit evidence")
			}
			if recoveryBody(t, s, j.ID) != bad {
				t.Error("skip rewrote the incomplete original evidence")
			}
		})
	}
}

func TestEvidenceFollowupMalformedHistoryRecovery(t *testing.T) {
	for _, history := range []string{"approved", "retired"} {
		t.Run(history, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			var j Job
			var key, path string
			if history == "approved" {
				j = identityApprove(t, s, savedImportedArtist(t, s), false)
				key, path = "ChineseArtistHistory", "$.ChineseArtistHistory[0].FirstApproval.ImportedCredit.Evidence"
			} else {
				j = retiredEvidenceJob(t, s, "artist")
				key, path = "RetiredImportedArtists", "$.RetiredImportedArtists[0].ImportedCredit.Evidence"
			}
			j.State = "active"
			j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: "synthetic", Stage: ".staging/synthetic/file"}}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			other := Job{Source: "independent.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			bad := titleWireSet(t, s.db, raw, path, "null")
			var historyRaw, remainder string
			if err := s.db.QueryRow("SELECT json_extract(?, ?), json_remove(?, ?)", bad, "$."+key, bad, "$."+key).Scan(&historyRaw, &remainder); err != nil || bad == raw {
				t.Fatal("fixture", err)
			}
			bad = fmt.Sprintf(`{%q:%s,`, key, historyRaw) + strings.TrimPrefix(remainder, "{")
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if recoveryBody(t, s, j.ID) != bad {
				t.Fatal("restart rewrote malformed history")
			}
			if err := s.checkOtherPublications(0); err == nil || !strings.Contains(err.Error(), "interrupted publication journal") {
				t.Fatal("journal not held", err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal("unrelated queued work blocked", ran, err)
			}
			if recoveryBody(t, s, j.ID) != bad {
				t.Fatal("queue rewrote malformed history")
			}
		})
	}
}

func TestEvidenceFollowupArtistCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedArtist(t, s)
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	remaining := MaxInitialRecordBytes - len(b) - 400
	for remaining > 0 {
		n := min(remaining, 65536)
		j.Proposed.Tags["COMMENT"] = append(j.Proposed.Tags["COMMENT"], strings.Repeat("x", n))
		remaining -= n
	}
	if err := s.save(&j); err != nil {
		t.Fatal("near-limit fixture", err)
	}
	j = jobAt(t, s, j.Source)
	before := recoveryBody(t, s, j.ID)
	if len(before) >= MaxInitialRecordBytes {
		t.Fatal("fixture already exceeds limit")
	}
	draft := form(j)
	draft["TITLE"] = strings.Repeat("t", 2000)
	if err := s.SaveDraft(j.ID, j.Revision, draft); err == nil {
		t.Error("draft admitted an oversized artist evidence record")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Error("oversized draft changed saved evidence")
	}
}

func TestEvidenceFollowupLinkCancelPreview(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewRepairReview(t, s)
			if err := previewRepair(t, s, j, field, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			title, artist := j.FirstChinesePreview, j.FirstChineseArtistPreview
			_, target := linkPair(t, s)
			if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic exact edition"); err != nil {
				t.Fatal(err)
			}
			j, target = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
			if err := s.CancelLink(j.ID, j.Revision, target.ID, target.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if field == "title" && (j.FirstChinesePreview != nil || s.SaveFirstChineseTitle(j.ID, j.Revision, true) == nil) {
				t.Fatal("retired title preview granted conversion authority")
			}
			if field == "artist" && (j.FirstChineseArtistPreview != nil || s.SaveFirstChineseArtist(j.ID, j.Revision, true) == nil) {
				t.Fatal("retired artist preview granted conversion authority")
			}
			if field == "title" && !reflect.DeepEqual(j.FirstChinesePreview, title) && (len(j.RetiredImportedTitles) == 0 || !reflect.DeepEqual(&j.RetiredImportedTitles[len(j.RetiredImportedTitles)-1], title)) {
				t.Error("cancellation changed or lost exact title preview")
			}
			if field == "artist" && !reflect.DeepEqual(j.FirstChineseArtistPreview, artist) && (len(j.RetiredImportedArtists) == 0 || !reflect.DeepEqual(&j.RetiredImportedArtists[len(j.RetiredImportedArtists)-1], artist)) {
				t.Error("cancellation changed or lost exact artist preview")
			}
		})
	}
}

func TestEvidenceFollowupNullArtistMarker(t *testing.T) {
	t.Run("job", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := importedArtistReview(t, s)
		raw := recoveryBody(t, s, j.ID)
		bad := titleWireSet(t, s.db, raw, "$.FirstChineseArtist", "null")
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.Action(j.ID, j.Revision, "skip"); err == nil {
			t.Error("skip accepted null artist marker")
		}
		if recoveryBody(t, s, j.ID) != bad {
			t.Error("skip erased null artist marker")
		}
	})
	t.Run("frozen", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := importedArtistReview(t, s)
		j = prepareInitial(t, s, j, initialInput(j))
		if _, err := s.PreviewInitial(revisions(j)); err != nil {
			t.Fatal(err)
		}
		var raw string
		if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{
			"$.Members[0].Before.FirstChineseArtist", "$.Members[0].After.FirstChineseArtistPreview",
			"$.Members[0].Before.LinkPrior.Review.FirstChineseArtist", "$.Members[0].After.LinkPrior.Review.FirstChineseArtistPreview",
		} {
			bad := titleWireSet(t, s.db, raw, path, "null")
			assertFrozenTitleRefused(t, s, j, raw, bad)
		}
	})
}

func TestEvidenceFollowupHistoryDoesNotHideOtherErrors(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprove(t, s, savedImportedArtist(t, s), false)
	j.State = "active"
	j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: "synthetic", Stage: ".staging/synthetic/file"}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	bad := titleWireSet(t, s.db, raw, "$.ChineseArtistHistory[0].FirstApproval.ImportedCredit.Evidence", "null")
	if bad == raw {
		t.Fatal("history fixture did not change")
	}
	cases := map[string]string{
		"unrelated field":   titleWireSet(t, s.db, bad, "$.Revision", `"invalid"`),
		"invalid pending":   titleWireSet(t, s.db, bad, "$.Pending", `"invalid"`),
		"duplicate pending": `{"Pending":null,` + strings.TrimPrefix(bad, "{"),
		"duplicate ID":      fmt.Sprintf(`{"ID":%d,`, j.ID) + strings.TrimPrefix(bad, "{"),
		"wrong ID":          titleWireSet(t, s.db, bad, "$.ID", fmt.Sprint(j.ID+1)),
	}
	for name, candidate := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", candidate, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.initializeQueue(); err != nil {
				t.Fatal(err)
			}
			requireRecordHeld(t, s, j.ID)
			if recoveryBody(t, s, j.ID) != candidate {
				t.Fatal("queue rewrote evidence")
			}
			if _, err := s.db.Exec("DELETE FROM edition_capacity_holds; UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEvidenceFollowupFrozenMissingCredit(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			var before, after string
			if field == "title" {
				j = saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
				before, after = "$.Members[0].Before.FirstChineseTitle.Imported", "$.Members[0].After.ChineseTitleHistory[0].FirstApproval.Imported"
			} else {
				j = savedImportedArtist(t, s)
				before, after = "$.Members[0].Before.FirstChineseArtist.ImportedCredit", "$.Members[0].After.ChineseArtistHistory[0].FirstApproval.ImportedCredit"
			}
			j = prepareInitial(t, s, j, initialInput(j))
			if _, err := s.PreviewInitial(revisions(j)); err != nil {
				t.Fatal(err)
			}
			var raw string
			if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{before, after} {
				var bad string
				if err := s.db.QueryRow("SELECT json_remove(?, ?)", raw, path).Scan(&bad); err != nil {
					t.Fatal(err)
				}
				assertFrozenTitleRefused(t, s, j, raw, bad)
			}
		})
	}
}

func TestEvidenceFollowupNullLinkedArtistCancel(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedImportedArtist(t, s)
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic exact edition"); err != nil {
		t.Fatal(err)
	}
	j, target = jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	raw := recoveryBody(t, s, j.ID)
	bad := titleWireSet(t, s.db, raw, "$.LinkPrior.Review.FirstChineseArtist", "null")
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.CancelLink(j.ID, j.Revision, target.ID, target.Revision, true); err == nil || recoveryBody(t, s, j.ID) != bad {
		t.Fatal("cancellation accepted or rewrote null linked evidence", err)
	}
}

func TestEvidenceFollowupMissingCreditOnRescan(t *testing.T) {
	for _, field := range []string{"title", "artist"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			var path string
			if field == "title" {
				j = saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
				path = "$.FirstChineseTitle.Imported"
			} else {
				j = savedImportedArtist(t, s)
				path = "$.FirstChineseArtist.ImportedCredit"
			}
			raw := recoveryBody(t, s, j.ID)
			var bad string
			if err := s.db.QueryRow("SELECT json_remove(?, ?)", raw, path).Scan(&bad); err != nil || bad == raw {
				t.Fatal("fixture", err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
				t.Fatal(err)
			}
			tags := metadata().Tags
			tags["TITLE"] = []string{"Changed synthetic source"}
			if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			_, _ = s.Scan(t.Context())
			if recoveryBody(t, s, j.ID) != bad {
				t.Fatal("rescan rewrote incomplete imported decision")
			}
		})
	}
}
