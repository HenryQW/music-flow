package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func genreFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "genre")
	j.Proposed.Tags["GENRE"] = []string{"Imported", "Second imported"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The digital edition matches every track and position.", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func saveGenre(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	_, binding, genre, order, err := s.ITunesGenrePage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if genre != "Rock" {
		t.Fatalf("selected-song genre = %q", genre)
	}
	if err := s.ReviewITunesGenre(j.ID, j.Revision, binding, strings.Join(order, "|"), "The selected performance has a rock arrangement.", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestITunesGenreApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, manual := range []bool{false, true} {
			t.Run(fmt.Sprintf("initial=%t/manual=%t", initial, manual), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := genreFixture(t, s)
				if manual {
					if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Manual", "Independent listening judgement", true, true); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
				}
				j = saveGenre(t, s, j)
				choice := *j.ITunesGenreReview()
				if j.Approved != nil || len(s.queued) != 0 {
					t.Fatal("genre review granted approval")
				}
				j = identityApprove(t, s, j, initial)
				want, source := "Rock", "iTunes"
				if manual {
					want, source = "Manual", "manual"
				}
				if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{want}) || j.FieldSources["GENRE"] != source {
					t.Fatalf("genre=%v source=%q", j.Approved.Tags["GENRE"], j.FieldSources["GENRE"])
				}
				if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.GenreReview, &choice) || !reflect.DeepEqual(choice.Before, []string{"Imported", "Second imported"}) {
					t.Fatal("lost genre evidence")
				}
				s.Close()
				s = reopen()
				j = mustJob(t, s)
				if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.GenreReview, &choice) {
					t.Fatal("restart lost genre evidence")
				}
			})
		}
	}
}

func TestITunesGenreConsentAndStale(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := genreFixture(t, s)
	_, binding, _, order, err := s.ITunesGenrePage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	for _, tc := range []struct {
		rev                  int
		binding, order, note string
		consent              bool
	}{
		{j.Revision, binding, strings.Join(order, "|"), "The digital edition matches every track and position.", true},
		{j.Revision, binding, strings.Join(order, "|"), "", true},
		{j.Revision, binding, strings.Join(order, "|"), "review", false},
		{j.Revision - 1, binding, strings.Join(order, "|"), "review", true},
		{j.Revision, "stale", strings.Join(order, "|"), "review", true},
		{j.Revision, binding, "stale", "review", true},
	} {
		if err := s.ReviewITunesGenre(j.ID, tc.rev, tc.binding, tc.order, tc.note, tc.consent); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("invalid review changed evidence", err)
		}
	}
	j = saveGenre(t, s, j)
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	before = recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("stale order approved", err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("changed source approved", err)
	}
}

func TestITunesGenreSelectedWire(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := genreFixture(t, s)
	jobs, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	e, err := prospectiveITunesEdition(j, artistMetadata(j, j.Shown), jobs)
	if err != nil {
		t.Fatal(err)
	}
	original := string(e.Collection.Retained.Wire)
	cases := map[string]string{
		"missing":   strings.Replace(original, `"primaryGenreName":"Rock",`, "", 1),
		"null":      strings.Replace(original, `"primaryGenreName":"Rock"`, `"primaryGenreName":null`, 1),
		"number":    strings.Replace(original, `"primaryGenreName":"Rock"`, `"primaryGenreName":1`, 1),
		"alias":     strings.Replace(original, `"primaryGenreName":"Rock"`, `"PrimaryGenreName":"Rock"`, 1),
		"duplicate": strings.Replace(original, `"primaryGenreName":"Rock"`, `"primaryGenreName":"Rock","primarygenrename":"Jazz"`, 1),
	}
	for name, wire := range cases {
		t.Run(name, func(t *testing.T) {
			copy := *e
			collection := e.Collection
			retained := *collection.Retained
			retained.Wire = collectionWireBytes(wire)
			collection.Retained = &retained
			copy.Collection = collection
			if _, err := itunesSelectedGenre(&copy); err == nil {
				t.Fatal("ambiguous selected-song genre accepted")
			}
		})
	}
}

func TestITunesGenreLinkCancellation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveGenre(t, s, genreFixture(t, s))
	choice := *j.ITunesGenreReview()
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	data := "synthetic output"
	if err := s.output.WriteFile("library/old.m4a", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText(data)}}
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
	s.Close()
	s = reopen()
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(&choice, j.ITunesGenreReview()) {
		t.Fatal("link cancellation lost genre review")
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "revision") || recoveryBody(t, s, j.ID) != before {
		t.Fatal("link cancellation did not preserve stale evidence", err)
	}
}

func TestITunesGenreRetainsMalformedEvidence(t *testing.T) {
	for _, path := range []string{"$.RecordingSearch.Selected.ITunesGenreReview", "$.RecordingSearch.Selected.ITunesGenreReview.Note", "$.RecordingSearch.Selected.ITunesGenreReview.Order", "$.RecordingSearch.Selected.ITunesGenreReview.Unknown"} {
		t.Run(path, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := saveGenre(t, s, genreFixture(t, s))
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,?,NULL) WHERE id=?`, path, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			if _, err := s.Get(j.ID); err == nil {
				t.Fatal("malformed genre evidence accepted")
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("restart rewrote evidence")
			}
		})
	}
}

func TestITunesGenreImportedOrderAndSource(t *testing.T) {
	for _, mode := range []string{"imported order", "source"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveGenre(t, s, genreFixture(t, s))
			if mode == "source" {
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				j.Proposed.Tags["GENRE"] = []string{"Second imported", "Imported"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			before := recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("stale evidence approved", err)
			}
		})
	}
}

func TestITunesGenreCapacityRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := genreFixture(t, s)
	j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{}
	b, err := json.Marshal(j.RecordingSearch.Selected)
	if err != nil {
		t.Fatal(err)
	}
	j.RecordingSearch.Selected.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(b)-500)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, binding, _, order, err := s.ITunesGenrePage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.ReviewITunesGenre(j.ID, j.Revision, binding, strings.Join(order, "|"), strings.Repeat("x", 1000), true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("oversized review changed evidence", err)
	}
}

func TestITunesGenreDuplicateEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveGenre(t, s, genreFixture(t, s))
	raw := recoveryBody(t, s, j.ID)
	duplicate := strings.Replace(raw, `"ITunesGenreReview":{`, `"ITunesGenreReview":{"note":"extra",`, 1)
	if duplicate == raw {
		t.Fatal("missing genre evidence")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, duplicate, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("duplicate genre note accepted")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != duplicate {
		t.Fatal("restart rewrote duplicate evidence")
	}
}

func TestITunesGenreRequiresEdition(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := eligibleEditionReviewVariant(t, s, "genre")
	before := recoveryBody(t, s, j.ID)
	if _, _, _, _, err := s.ITunesGenrePage(j.ID); err == nil {
		t.Fatal("genre preview without edition eligibility")
	}
	if err := s.ReviewITunesGenre(j.ID, j.Revision, "forged", strings.Join(s.Settings().Priority, "|"), "Independent descriptive review", true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("genre saved without edition eligibility", err)
	}
}

func TestITunesGenreChangedRevision(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveGenre(t, s, genreFixture(t, s))
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("changed revision approved", err)
	}
	if err := s.DiscardITunesGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = saveGenre(t, s, mustJob(t, s))
	j = identityApprove(t, s, j, false)
	if j.Approved.Value("GENRE") != "Rock" {
		t.Fatal("fresh review was not applied")
	}
}

func TestITunesGenreManualAfterProvider(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveGenre(t, s, genreFixture(t, s))
	if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Manual", "Independent listening judgement", true, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("changed revision approved")
	}
	if err := s.DiscardITunesGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = saveGenre(t, s, mustJob(t, s))
	j = identityApprove(t, s, j, false)
	if j.Approved.Value("GENRE") != "Manual" || j.FieldSources["GENRE"] != "manual" || j.AcceptedITunesEdition.GenreReview == nil {
		t.Fatal("manual decision lost precedence or provider evidence")
	}
}

func TestITunesGenreSourceReinspectionProbe(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := genreFixture(t, s)
	if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Manual", "Independent listening judgement", true, true); err != nil {
		t.Fatal(err)
	}
	j = saveGenre(t, s, mustJob(t, s))
	putSource(t, s, j.Source, releaseTags("1/1", "1/1", "Changed album"))
	if err := s.DiscardITunesEditionDraft(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatalf("source reinspection failed: %v", err)
	}
	j = mustJob(t, s)
	if j.DraftGenre != nil {
		t.Fatal("reinspection retained a manual genre bound to the previous source")
	}
}
