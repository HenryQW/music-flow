package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestFirstGenreApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			before := []string{"Rock", "Post; literal"}
			j.Proposed.Tags["GENRE"] = before
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			source, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil {
				t.Fatal(err)
			}
			if err = s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Alternative", "Independent listening judgement", true, false); err == nil {
				t.Fatal("missing consent accepted")
			}
			if err = s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Alternative", "Independent listening judgement", true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Approved != nil || j.DraftGenre == nil || !reflect.DeepEqual(j.DraftGenre.Correction.Before, before) {
				t.Fatal("unapproved evidence lost")
			}
			j = identityApprove(t, s, j, initial)
			if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{"Alternative"}) || !reflect.DeepEqual(j.TrackCorrections["GENRE"].Before, before) || j.FieldSources["GENRE"] != "manual" {
				t.Fatal("approved genre or evidence lost")
			}
			after, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil || !reflect.DeepEqual(source, after) {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestFirstGenreSavedEvidenceAndLink(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Alternative", "Independent listening judgement", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior := j.DraftGenre
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Explicit identity evidence"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.DraftGenre, prior) {
		t.Fatal("link cancellation lost the unapproved decision")
	}
	raw := recoveryBody(t, s, j.ID)
	other := Job{Source: "unrelated.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.DraftGenre.Present", "$.DraftGenre.Correction.Note", "$.DraftGenre.Correction.Values", "$.DraftGenre.Correction.Values[0]"} {
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, ?, NULL) WHERE id=?`, raw, path, j.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(j.ID); err == nil {
			t.Fatalf("null genre evidence accepted: %s", path)
		}
	}
	if err := s.db.QueryRow(`SELECT json_patch(json_object('DraftGenre',json_extract(body,'$.DraftGenre')),json_remove(body,'$.DraftGenre')) FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
		t.Fatal(err)
	}
	raw = recoveryBody(t, s, j.ID)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart rewrote evidence")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("unrelated work blocked")
	}
}

func TestFirstGenreSourceAndAliasRefusals(t *testing.T) {
	for _, reason := range []string{"alias", "source"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			if reason == "alias" {
				j.Proposed.Tags["genre"] = []string{"Imported"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Alternative", "Independent listening judgement", true, true)
			if reason == "alias" {
				if err == nil {
					t.Fatal("ambiguous imported alias accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing approval", false, false, false, true, j.Profile); err == nil {
				t.Fatal("changed source approved")
			}
			got := jobAt(t, s, j.Source)
			if got.Approved != nil || got.DraftGenre == nil {
				t.Fatal("refusal changed saved decision")
			}
		})
	}
}

func TestFirstGenrePromotedEvidencePreserved(t *testing.T) {
	for _, malformed := range []string{"null", "number"} {
		t.Run(malformed, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := recordingSearchJob(t, s)
			if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Alternative", "Independent listening judgement", true, true); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), false)
			other := Job{Source: "unrelated.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			statement := `UPDATE jobs SET body=json_set(?, '$.TrackCorrections.GENRE.Note', NULL) WHERE id=?`
			if malformed == "number" {
				statement = `UPDATE jobs SET body=json_set(?, '$.TrackCorrections.GENRE.Note', 42) WHERE id=?`
			}
			if _, err := s.db.Exec(statement, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.db.QueryRow(`SELECT json_patch(json_object('TrackCorrections',json_extract(body,'$.TrackCorrections')),json_remove(body,'$.TrackCorrections')) FROM jobs WHERE id=?`, j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, raw, j.ID); err != nil {
				t.Fatal(err)
			}
			raw = recoveryBody(t, s, j.ID)
			if strings.Index(raw, `"TrackCorrections"`) > strings.Index(raw, `"ID"`) {
				t.Fatal("fixture does not put correction before ID")
			}
			if malformed == "null" {
				if err := s.Action(j.ID, j.Revision, "cancel"); err == nil {
					t.Fatal("null evidence was rewritten")
				}
				if recoveryBody(t, s, j.ID) != raw {
					t.Fatal("saved raw correction changed")
				}
			}
			s.Close()
			s = reopen()
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("restart changed correction evidence")
			}
			if _, ok := s.queued[other.ID]; !ok {
				t.Fatal("unrelated work blocked")
			}
		})
	}
}

func TestTrackCorrectionNestedEvidencePreserved(t *testing.T) {
	for _, path := range []string{"$.TrackCorrections.TITLE.Conversion.SourceHash", "$.TrackCorrections.TITLE.ArtistConversion.Originals[0]"} {
		t.Run(path, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Alternative", "Independent listening judgement", true, true); err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), false)
			j.TrackCorrections["TITLE"] = TrackCorrection{Values: []string{"Converted"}, Note: "evidence", Conversion: &ChineseTitlePreview{SourceHash: "original"}, ArtistConversion: &ChineseArtistPreview{Originals: []string{"original"}}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(?, ?, NULL) WHERE id=?`, raw, path, j.ID); err != nil {
				t.Fatal(err)
			}
			raw = recoveryBody(t, s, j.ID)
			if err := s.Action(j.ID, j.Revision, "cancel"); err == nil {
				t.Fatal("null nested evidence was accepted")
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("nested evidence changed")
			}
		})
	}
}
