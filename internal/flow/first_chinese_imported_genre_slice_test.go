package flow

import (
	"encoding/json"
	"fmt"
	"go.senan.xyz/taglib"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func importedGenreFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "genre-chinese")
	j.Proposed.Tags["GENRE"] = []string{"搖滾"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestFirstChineseGenreImportedConversionReview(t *testing.T) {
	for _, initial := range []bool{false, true} {
		name := "ordinary"
		if initial {
			name = "initial"
		}
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedGenreFixture(t, s)
			note := "Independent liner notes confirm the complete original genre"
			language := "Original wording is Traditional Chinese based on language review"
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, language, true, note, false); err == nil {
				t.Fatal("original accepted without consent")
			}
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, note, true, note, true); err == nil {
				t.Fatal("same evidence accepted for language")
			}
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, language, true, note, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.FirstChineseGenre == nil || j.FirstChineseGenre.ImportedReview == nil || j.FirstChineseGenre.Preview.Converted != "摇滚" {
				t.Fatal("imported review and preview missing")
			}
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, false); err == nil {
				t.Fatal("preview accepted without separate consent")
			}
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			j = identityApprove(t, s, j, initial)
			if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{"摇滚"}) || len(j.ChineseGenreHistory) != 1 || j.ChineseGenreHistory[0].ImportedReview.Note != note {
				t.Fatal("approval lost original review")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.ChineseGenreHistory[0].ImportedReview.Note != note {
				t.Fatal("reopen lost original review")
			}
		})
	}
}

func TestFirstChineseGenreImportedRetiresReview(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese written assessment", true, "Independent source liner note", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if j.FirstChineseGenre != nil || len(j.ChineseGenreHistory) != 1 || !j.ChineseGenreHistory[0].ReviewOnly || j.ChineseGenreHistory[0].ImportedReview.Note != "Independent source liner note" {
		t.Fatal("discard lost independent review")
	}
}

func TestFirstChineseGenreImportedChangedDependencies(t *testing.T) {
	for _, reason := range []string{"source", "revision", "priority", "submitted"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := importedGenreFixture(t, s)
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			m := shownMetadata(j)
			switch reason {
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "revision":
				j.Message = "unrelated revision"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			case "priority":
				order := slices.Clone(s.Settings().Priority)
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "submitted":
				m.Tags["GENRE"] = []string{"Different genre"}
			}
			before := recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, m, "Independent identity evidence", false, false, false, true, j.Profile); err == nil {
				t.Fatal("changed dependency approved")
			}
			if recoveryBody(t, s, j.ID) != before {
				t.Fatal("refusal rewrote evidence")
			}
		})
	}
}

func TestFirstChineseGenreImportedLinkCancel(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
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
	if linked.FirstChineseGenre != nil || !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseGenre, &prior) {
		t.Fatal("link lost review")
	}
	s.Close()
	s = reopen()
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseGenre, &prior) {
		t.Fatal("cancel lost exact review")
	}
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err == nil {
		t.Fatal("stale preview accepted")
	}
}

func TestFirstChineseGenreImportedUnsupportedReviewPreserved(t *testing.T) {
	for _, name := range []string{"unknown", "duplicate", "null"} {
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedGenreFixture(t, s)
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			evidence, err := json.Marshal(j.FirstChineseGenre.ImportedReview)
			if err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			needle := `"ImportedReview":` + string(evidence)
			if strings.Count(raw, needle) != 1 {
				t.Fatal("missing unique imported evidence")
			}
			replacement := map[string]string{
				"unknown":   `"ImportedReview":{"Unsupported":"keep",` + string(evidence[1:]),
				"duplicate": needle + `,"importedreview":null`,
				"null":      `"ImportedReview":null`,
			}[name]
			corrupt := strings.Replace(raw, needle, replacement, 1)
			editionRawStore(t, s, j, corrupt)
			if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err == nil {
				t.Fatal("discard accepted unsupported evidence")
			}
			if recoveryBody(t, s, j.ID) != corrupt {
				t.Fatal("refusal rewrote raw evidence")
			}
			s.Close()
			s = reopen()
			if recoveryBody(t, s, j.ID) != corrupt {
				t.Fatal("reopen rewrote raw evidence")
			}
			assertCapacityHold(t, s, j.ID, true)
		})
	}
}

func TestFirstChineseGenreScannedImportAndAmbiguousValues(t *testing.T) {
	for _, values := range [][]string{{"搖滾"}, {"搖滾", "流行"}, nil} {
		t.Run(fmt.Sprint(values), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			p := source(t, s, "flac")
			tags := metadata().Tags
			tags["GENRE"] = values
			if err := taglib.WriteTags(p, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.Proposed.Tags["GENRE"], values) && !(len(j.Proposed.Tags["GENRE"]) == 0 && len(values) == 0) {
				t.Fatalf("scan genre: %q", j.Proposed.Tags["GENRE"])
			}
			err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent liner note review", true)
			if len(values) != 1 {
				if err == nil {
					t.Fatal("ambiguous imported genre accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.FirstChineseGenre.ImportedReview.Note != "Independent liner note review" || j.FirstChineseGenre.Preview.Converted != "摇滚" {
				t.Fatal("scanned evidence lost")
			}
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity evidence", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{"摇滚"}) {
				t.Fatal("import conversion not approved")
			}
		})
	}
}

func TestFirstChineseGenreImportedFailedPreviewRetainsReview(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := importedGenreFixture(t, s)
	j.Proposed.Tags["GENRE"] = []string{"Rock"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	note := "Independent original genre review"
	language := "Traditional Chinese written language review"
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, language, true, note, true); err == nil {
		t.Fatal("unchanged conversion accepted")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseGenre == nil || j.FirstChineseGenre.Phase != genreConversionReserved || j.FirstChineseGenre.ImportedReview.Note != note {
		t.Fatal("failed preview lost review")
	}
	prior := *j.FirstChineseGenre
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, language, true, "Different source review", true); err == nil {
		t.Fatal("replaced review without retirement")
	}
	if !reflect.DeepEqual(jobAt(t, s, j.Source).FirstChineseGenre, &prior) {
		t.Fatal("replaced review mutated reservation")
	}
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, language, true, note, true); err == nil {
		t.Fatal("unchanged retry accepted")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseGenre.Reservations != 2 || j.FirstChineseGenre.ImportedReview.Note != note {
		t.Fatal("retry lost review")
	}
	if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.ChineseGenreHistory) != 1 || !j.ChineseGenreHistory[0].ReviewOnly || j.ChineseGenreHistory[0].ImportedReview.Note != note || j.ChineseGenreHistory[0].LanguageInput != language {
		t.Fatal("failed review lost after discard")
	}
}

func TestFirstChineseGenreImportedFrozenDiscard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j = prepareInitial(t, s, j, initialInput(j))
	before := *j.FirstChineseGenre
	token, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyInitial(token, true); err == nil {
		t.Fatal("frozen snapshot revived discarded consent")
	}
	j = jobAt(t, s, j.Source)
	if j.InitialReview != nil || j.Approved != nil || len(j.ChineseGenreHistory) != 1 || !j.ChineseGenreHistory[0].ReviewOnly || !reflect.DeepEqual(j.ChineseGenreHistory[0].ImportedReview, before.ImportedReview) {
		t.Fatal("discard lost imported evidence")
	}
}

func TestFirstChineseGenreImportedPendingJournalProtection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Pending = &Journal{Directory: ".staging/synthetic"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := recoveryBody(t, s, j.ID)
	if err := s.Action(j.ID, j.Revision, "skip"); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("skip changed pending journal or original review", err)
	}
}

func TestFirstChineseGenreImportedMalformedHistoryQueueAndJournal(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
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
	bad := titleWireSet(t, s.db, raw, "$.ChineseGenreHistory[0].ImportedReview.Note", "null")
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", bad, j.ID); err != nil {
		t.Fatal(err)
	}
	id := j.ID
	s.Close()
	s = reopen()
	if recoveryBody(t, s, id) != bad {
		t.Fatal("recovery rewrote raw evidence or pending journal")
	}
	assertCapacityHold(t, s, id, true)
	if err := s.checkOtherPublications(0); err == nil || !strings.Contains(err.Error(), "interrupted publication journal") {
		t.Fatal("journal not held", err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("unrelated queued work blocked", ran, err)
	}
	if recoveryBody(t, s, id) != bad {
		t.Fatal("queue rewrote evidence or row id")
	}
}

func TestFirstChineseGenreImportedFrozenRawEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j = prepareInitial(t, s, j, initialInput(j))
	if _, err := s.PreviewInitial(revisions(j)); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.Members[0].Before.FirstChineseGenre.ImportedReview", "$.Members[0].After.ChineseGenreHistory[0].ImportedReview.Note"} {
		bad := titleWireSet(t, s.db, raw, path, "null")
		assertFrozenTitleRefused(t, s, j, raw, bad)
	}
	assertFrozenTitleRefused(t, s, j, raw, strings.Replace(raw, `"ImportedReview":`, `"importedreview":null,"ImportedReview":`, 1))
}

func TestFirstChineseGenreImportedSourceChangeAndSkip(t *testing.T) {
	for _, action := range []string{"source", "skip"} {
		t.Run(action, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedGenreFixture(t, s)
			if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			prior := *j.FirstChineseGenre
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
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(j.FirstChineseGenre, &prior) {
				t.Fatal("source or skip lost original review")
			}
			if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err == nil {
				t.Fatal("stale conversion accepted")
			}
			if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if len(j.ChineseGenreHistory) != 1 || !reflect.DeepEqual(j.ChineseGenreHistory[0].ImportedReview, prior.ImportedReview) {
				t.Fatal("discard lost stale review")
			}
		})
	}
}

func TestFirstChineseGenreImportedFullHistoryRefusesDiscard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedGenreFixture(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Traditional Chinese language review", true, "Independent source review", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	retired := *j.FirstChineseGenre
	retired.ReviewOnly = true
	j.ChineseGenreHistory = make([]FirstChineseGenreBridge, maxChineseTitleHistory)
	for i := range j.ChineseGenreHistory {
		j.ChineseGenreHistory[i] = retired
	}
	raw, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err == nil || !strings.Contains(err.Error(), "history is full") {
		t.Fatal("full history did not refuse discard", err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("full history changed evidence")
	}
}

func TestFirstChineseGenreImportedSyntheticOutput(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	p := source(t, s, "flac")
	tags := metadata().Tags
	tags["GENRE"] = []string{"搖滾"}
	if err := taglib.WriteTags(p, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.PreviewImportedChineseGenre(t.Context(), j.ID, j.Revision, "Independent Traditional Chinese language evidence", true, "Independent liner notes verify original", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = mustJob(t, s)
	if j.State != "published" || len(j.Owned) == 0 {
		t.Fatalf("synthetic output: %s %s, owned=%v", j.State, j.Message, j.Owned)
	}
	got, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !reflect.DeepEqual(got.Tags["GENRE"], []string{"摇滚"}) {
		t.Fatalf("output genre %q: %v", got.Tags["GENRE"], err)
	}
	after, err := os.ReadFile(p)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("synthetic source changed", err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.ChineseGenreHistory) != 1 || j.ChineseGenreHistory[0].ImportedReview.Note != "Independent liner notes verify original" {
		t.Fatal("output lost source review")
	}
}
