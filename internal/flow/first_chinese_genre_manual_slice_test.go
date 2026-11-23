package flow

import (
	"reflect"
	"testing"
)

func TestFirstChineseGenreManualConversionPreservesReview(t *testing.T) {
	for _, initial := range []bool{false, true} {
		name := "ordinary"
		if initial {
			name = "initial"
		}
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := genreFixture(t, s)
			if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "搖滾", "Manual genre chosen from independent liner notes", true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			originalReview := *j.DraftGenre
			j = saveGenre(t, s, j)
			if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Written Chinese language assessment of this genre", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			j = identityApprove(t, s, j, initial)
			if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{"摇滚"}) {
				t.Fatalf("approved genre = %q", j.Approved.Tags["GENRE"])
			}
			if len(j.ChineseGenreHistory) != 1 || j.ChineseGenreHistory[0].Winner != "manual" || !reflect.DeepEqual(j.ChineseGenreHistory[0].ManualReview, &originalReview) {
				t.Fatal("manual conversion history or exact review missing")
			}
			if c := j.TrackCorrections["GENRE"]; c.Conversion == nil || c.Conversion.Original != originalReview.Correction.Values[0] {
				t.Fatal("conversion correction missing")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.TrackCorrections["GENRE"].Conversion == nil || !reflect.DeepEqual(j.ChineseGenreHistory[0].ManualReview, &originalReview) {
				t.Fatal("conversion or manual review evidence lost after reopen")
			}
		})
	}
}

func TestFirstChineseGenreManualWithoutProvider(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedTitleReview(t, s, "Synthetic title")
	if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "搖滾", "Independent manual genre review", true, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := recoveryBody(t, s, j.ID)
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Independent manual genre review", true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("manual genre review reused as language evidence")
	}
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Independent Traditional Chinese language evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.FirstChineseGenre == nil || j.FirstChineseGenre.Winner != "manual" {
		t.Fatal("manual genre did not win")
	}
}

func TestFirstChineseGenreManualSourceChangeAndSkipRetainsReview(t *testing.T) {
	for _, action := range []string{"source", "skip"} {
		t.Run(action, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedTitleReview(t, s, "Synthetic title")
			if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "搖滾", "Independent manual genre review", true, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			manual := *j.DraftGenre
			if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Independent Traditional Chinese assessment", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if action == "skip" {
				if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if err := s.Action(j.ID, j.Revision, "review"); err != nil {
					t.Fatal(err)
				}
			} else {
				putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if len(j.ChineseGenreHistory) != 1 || !j.ChineseGenreHistory[0].ReviewOnly || !reflect.DeepEqual(j.ChineseGenreHistory[0].ManualReview, &manual) || j.ChineseGenreHistory[0].LanguageInput != "Independent Traditional Chinese assessment" {
				t.Fatal("manual review lost after stale discard")
			}
		})
	}
}

func TestFirstChineseGenreManualLinkCancelRetainsReview(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := importedTitleReview(t, s, "Synthetic title")
	if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "搖滾", "Independent manual genre review", true, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Independent Traditional Chinese assessment", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	prior := *j.FirstChineseGenre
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
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if len(linked.ChineseGenreHistory) != 1 || !reflect.DeepEqual(linked.ChineseGenreHistory[0].ManualReview, prior.ManualReview) {
		t.Fatal("link lost manual review")
	}
	s.Close()
	s = reopen()
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseGenre, &prior) {
		t.Fatal("cancel lost manual review")
	}
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err == nil {
		t.Fatal("cancel revived stale conversion")
	}
}
