package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func importedAlbumArtistJob(t *testing.T, s *Store) Job {
	t.Helper()
	path := source(t, s, "flac")
	tags := metadata().Tags
	tags["ALBUMARTIST"] = []string{"First unchanged", "繁體藝人", "Last unchanged"}
	if err := taglib.WriteTags(path, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func previewImportedAlbumArtist(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.PreviewImportedFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 1, "The synthetic booklet identifies this name as Chinese", true, "Synthetic sleeve shows all three credits in order", "Synthetic release review finds one language", "Synthetic genre and performers exclude classical mapping", true, true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestImportedAlbumArtistConsentAndApprovals(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedAlbumArtistJob(t, s)
			for _, flags := range [][4]bool{{false, true, true, true}, {true, false, true, true}, {true, true, false, true}, {true, true, true, false}} {
				err := s.PreviewImportedFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 1, "Chinese language source", flags[3], "Full original ordered credit", "Release is not mixed language", "Release is not classical", flags[0], flags[1], flags[2])
				if err == nil {
					t.Fatal("missing separate consent accepted")
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.PreviewImportedFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 1, "Chinese\x00 language", true, "Original ordered credit", "Not mixed language", "Not classical", true, true, true); err == nil {
				t.Fatal("accepted language evidence containing NUL")
			}
			j = jobAt(t, s, j.Source)
			if err := s.PreviewImportedFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 1, "Chinese", true, "same evidence", "same evidence", "not classical", true, true, true); err == nil {
				t.Fatal("duplicate evidence accepted")
			}
			j = jobAt(t, s, j.Source)
			j = previewImportedAlbumArtist(t, s, j)
			if j.FirstChineseAlbumArtistPreview == nil || len(j.HistoricalAlbumArtists) != 1 {
				t.Fatal("original review not retained", j.HistoricalAlbumArtists)
			}
			p := j.FirstChineseAlbumArtistPreview
			if !reflect.DeepEqual(p.Preview.Originals, []string{"First unchanged", "繁體藝人", "Last unchanged"}) || p.Preview.Index != 1 || p.Preview.Converted != "繁体艺人" {
				t.Fatalf("incorrect preview: %+v", p.Preview)
			}
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, false); err == nil {
				t.Fatal("conversion consent bypassed")
			}
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Approved != nil || j.AcceptedRecordingIdentity != nil {
				t.Fatal("review granted approval")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, false, j.Profile); err == nil {
				t.Fatal("processing consent bypassed")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				number, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, false); err == nil {
					t.Fatal("initial consent bypassed")
				}
				if err = s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"First unchanged", "繁体艺人", "Last unchanged"}) || j.AcceptedChineseAlbumArtist == nil || j.AcceptedChineseAlbumArtist.Imported == nil {
				t.Fatal("approval lost converted ordered credit or evidence")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.AcceptedChineseAlbumArtist == nil || j.AcceptedChineseAlbumArtist.Imported.OriginalEvidence == "" {
				t.Fatal("restart lost consent")
			}
		})
	}
}

func TestImportedAlbumArtistRetirementAndFailure(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	prior := j.FirstChineseAlbumArtistPreview
	j.Warning = "ordinary save"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumArtistPreview != nil || len(j.HistoricalAlbumArtists) != 2 || !reflect.DeepEqual(j.HistoricalAlbumArtists[1].Conversion, prior) {
		t.Fatal("ordinary save lost review or left preview actionable")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.PreviewImportedFirstChineseAlbumArtist(ctx, j.ID, j.Revision, 1, "Chinese language evidence", true, "Original ordered credit", "Non mixed release", "Non classical release", true, true, true); err == nil {
		t.Fatal("cancelled conversion succeeded")
	}
	j = jobAt(t, s, j.Source)
	if len(j.HistoricalAlbumArtists) != 3 || j.FirstChineseAlbumArtistPreview != nil {
		t.Fatal("failed conversion lost independently consented evidence")
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.HistoricalAlbumArtists) != 3 {
		t.Fatal("restart lost history")
	}
	j = previewImportedAlbumArtist(t, s, j)
	if err := s.DiscardFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumArtistPreview != nil || len(j.HistoricalAlbumArtists) != 5 {
		t.Fatal("discard lost preview evidence")
	}
}

func TestImportedAlbumArtistRawAndCapacity(t *testing.T) {
	for _, mutation := range []string{"duplicate", "unknown", "null"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			var raw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "duplicate":
				raw = strings.Replace(raw, `"OriginalEvidence":`, `"OriginalEvidence":"other","OriginalEvidence":`, 1)
			case "unknown":
				raw = strings.Replace(raw, `"Imported":{`, `"Imported":{"Future":true,`, 1)
			case "null":
				raw = strings.Replace(raw, `"OriginalEvidence":"Synthetic sleeve shows all three credits in order"`, `"OriginalEvidence":null`, 1)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Get(j.ID); err == nil {
				t.Fatal("unsupported raw evidence accepted")
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != raw {
				t.Fatal("raw evidence changed", err)
			}
		})
	}
	s, _ := testStore(t)
	defer s.Close()
	j := importedAlbumArtistJob(t, s)
	j.HistoricalAlbumArtists = make([]HistoricalAlbumArtistDecision, maxChineseTitleHistory-1)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewImportedFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 1, "Chinese language", true, "Original credit", "Not mixed language", "Not classical", true, true, true); err == nil {
		t.Fatal("preview created without retirement capacity")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumArtistPreview != nil {
		t.Fatal("preview remains actionable")
	}
	if _, err := json.Marshal(j); err != nil {
		t.Fatal(err)
	}
}

func TestImportedAlbumArtistReplacementAndStaleness(t *testing.T) {
	t.Run("failed replacement", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
		old := j.FirstChineseAlbumArtistPreview
		if err := s.PreviewImportedFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, -1, "Chinese", true, "Original credit", "Non mixed release", "Not classical", true, true, true); err == nil {
			t.Fatal("invalid index accepted")
		}
		j = jobAt(t, s, j.Source)
		if j.FirstChineseAlbumArtistPreview != nil || len(j.HistoricalAlbumArtists) != 2 || !reflect.DeepEqual(j.HistoricalAlbumArtists[1].Conversion, old) {
			t.Fatal("failed replacement lost evidence or left prior preview actionable")
		}
	})
	for _, saved := range []bool{false, true} {
		t.Run(fmt.Sprintf("early failure after saved=%v", saved), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			old := j.FirstChineseAlbumArtistPreview
			if saved {
				if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				old = j.FirstChineseAlbumArtist
			}
			if err := s.PreviewFirstChineseAlbumArtist(t.Context(), j.ID, j.Revision, 1, "Chinese", true); err == nil {
				t.Fatal("provider-only preview accepted imported credit")
			}
			j = jobAt(t, s, j.Source)
			if j.FirstChineseAlbumArtist != nil || j.FirstChineseAlbumArtistPreview != nil || len(j.HistoricalAlbumArtists) != 2 || !reflect.DeepEqual(j.HistoricalAlbumArtists[1].Conversion, old) {
				t.Fatal("early failure left old consent actionable or lost its evidence")
			}
		})
	}
	for _, change := range []string{"order", "original", "manual", "classical", "source"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			switch change {
			case "order":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "original":
				j.Proposed.Tags["ALBUMARTIST"][0] = "changed"
			case "manual":
				j.Draft = map[string]string{"ALBUMARTIST": "manual override"}
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
			case "source":
				j.SourceHash = "changed"
			}
			if change != "order" {
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("stale conversion approved")
			}
		})
	}
}

func TestImportedAlbumArtistLinkSkipAndSource(t *testing.T) {
	for _, action := range []string{"link", "skip", "source"} {
		t.Run(action, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			before := j.FirstChineseAlbumArtistPreview
			switch action {
			case "link":
				_, target := linkPair(t, s)
				if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Same synthetic recording"); err != nil {
					t.Fatal(err)
				}
				linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
				if linked.LinkPrior == nil || linked.LinkPrior.Review.FirstChineseAlbumArtistPreview == nil {
					t.Fatal("link lost review")
				}
				if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
					t.Fatal(err)
				}
			case "skip":
				if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
			case "source":
				tags := metadata().Tags
				tags["ALBUMARTIST"] = []string{"New source"}
				if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), tags, taglib.Clear); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if !hasImportedAlbumArtist(j, before) {
				t.Fatal("action lost independently reviewed evidence")
			}
			if j.FirstChineseAlbumArtistPreview != nil {
				t.Fatal("action left stale preview actionable")
			}
		})
	}
}

func TestImportedAlbumArtistFrozenRawEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j = prepareInitial(t, s, j, initialInput(j))
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", number).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	corrupt := strings.Replace(raw, `"Imported":{`, `"Imported":{"FutureEvidence":true,`, 1)
	if raw == corrupt {
		t.Fatal("missing imported evidence in frozen preview")
	}
	if _, err = s.db.Exec("UPDATE initial_previews SET body=? WHERE id=?", corrupt, number); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(number, true); err == nil {
		t.Fatal("unknown frozen evidence accepted")
	}
	var after string
	if err = s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", number).Scan(&after); err != nil || after != corrupt {
		t.Fatal("frozen raw evidence changed", err)
	}
}

func TestImportedAlbumArtistIdentityAndJournal(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprint(different), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewImportedAlbumArtist(t, s, importedAlbumArtistJob(t, s))
			if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), false)
			prior := j.AcceptedChineseAlbumArtist
			events, err := s.History(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, event := range events {
				if strings.Contains(event.Message, "Imported album artist original credit") {
					found = true
				}
			}
			if !found {
				t.Fatal("separate review is missing from journal")
			}
			if err = s.Action(j.ID, j.Revision, "cancel"); err != nil {
				t.Fatal(err)
			}
			putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
			if _, err = s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent different recording evidence"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if different {
				if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "New recording evidence", false, false, false, true, j.Profile); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if j.AcceptedChineseAlbumArtist != nil || !hasImportedAlbumArtist(j, prior) {
					t.Fatal("different identity lost evidence or inherited conversion authority")
				}
			} else {
				if err = s.DecideIdentity(j.ID, j.Revision, false, nil, ""); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if !reflect.DeepEqual(j.AcceptedChineseAlbumArtist, prior) {
					t.Fatal("same identity lost accepted conversion")
				}
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if !hasImportedAlbumArtist(j, prior) {
				t.Fatal("restart lost identity evidence")
			}
		})
	}
}
