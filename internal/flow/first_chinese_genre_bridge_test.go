package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFirstChineseGenreBridgeProviderDependencies(t *testing.T) {
	t.Run("iTunes-only", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := saveGenre(t, s, genreFixture(t, s))
		b, err := s.reserveFirstChineseGenre(j, s.Settings().Priority)
		if err != nil || b.Winner != "iTunes" || b.Recording != "" {
			t.Fatalf("standalone iTunes winner %q: %v", b.Winner, err)
		}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if err := s.validateFirstChineseGenreBridge(j, b, genreConversionReserved); err != nil {
			t.Fatal(err)
		}
	})
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
		t.Run(provider, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := genreFixture(t, s)
			order := slices.Clone(s.Settings().Priority)
			mb, it := slices.Index(order, "MusicBrainz"), slices.Index(order, "iTunes")
			if (provider == "MusicBrainz") != (mb < it) {
				order[mb], order[it] = order[it], order[mb]
			}
			if err := s.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			j = saveGenre(t, s, j)
			j, _ = observeChoiceGenres(t, s, j)
			j = chooseRecordingGenre(t, s, j)
			j = resolveRecordingGenres(t, s, j)
			b, err := s.reserveFirstChineseGenre(j, order)
			if err != nil || b.Winner != provider {
				t.Fatalf("winner %q: %v", b.Winner, err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.validateFirstChineseGenreBridge(j, b, genreConversionReserved); err != nil {
				t.Fatal(err)
			}
			if err := s.validateFirstChineseGenreBridge(j, b, genreConversionPreview); err == nil {
				t.Fatal("wrong phase accepted")
			}
			altered := b
			altered.Original += " changed"
			if err := s.validateFirstChineseGenreBridge(j, altered, genreConversionReserved); err == nil {
				t.Fatal("changed winner value accepted")
			}
			next, err := s.supersedeFirstChineseGenre(j, b, b.InputRevision)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.validateFirstChineseGenreBridge(j, b, genreConversionReserved); err == nil {
				t.Fatal("superseded request remained current")
			}
			b = next
			p := ChineseTitlePreview{Source: b.Source, SourceHash: b.SourceHash, Original: b.Original, Converted: b.Original + " converted", LanguageEvidence: "Written language evidence", At: time.Now(), ExecutableSHA256: strings.Repeat("a", 64), ConfigSHA256: chineseConfigSHA256, PhraseSHA256: chinesePhraseSHA256, CharacterSHA256: chineseCharacterSHA256, LibrarySHA256: strings.Repeat("b", 64), MarisaSHA256: strings.Repeat("c", 64), PackageVersions: chinesePackageVersions, ReportedVersion: chineseReportedVersion}
			b, err = s.advanceFirstChineseGenre(j, b, genreConversionPreview, &p, false)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if _, err := s.advanceFirstChineseGenre(j, b, genreConversionAccepted, nil, false); err == nil {
				t.Fatal("conversion accepted without consent")
			}
			b, err = s.advanceFirstChineseGenre(j, b, genreConversionAccepted, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			j.Message = "unrelated edit"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.validateFirstChineseGenreBridge(j, b, genreConversionAccepted); err == nil {
				t.Fatal("unrelated save revived bridge")
			}
		})
	}
}

func TestFirstChineseGenreConverter(t *testing.T) {
	b := FirstChineseGenreBridge{Source: "synthetic.flac", SourceHash: "synthetic", Original: "搖滾"}
	if _, err := previewFirstChineseGenreText(t.Context(), b, "Written Chinese evidence", false); err == nil {
		t.Fatal("missing language consent accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := previewFirstChineseGenreText(ctx, b, "Written Chinese evidence", true); err == nil {
		t.Fatal("cancelled conversion accepted")
	}
	p, err := previewFirstChineseGenreText(t.Context(), b, "Written Chinese evidence", true)
	if err != nil {
		t.Fatal(err)
	}
	if p.Original != "搖滾" || p.Converted != "摇滚" || p.ExecutableSHA256 == "" || p.SourceHash != b.SourceHash {
		t.Fatalf("invalid conversion evidence: %+v", p)
	}
	b.Original = "摇滚"
	if _, err := previewFirstChineseGenreText(t.Context(), b, "Written Chinese evidence", true); err == nil {
		t.Fatal("unchanged text accepted")
	}
}

func chineseGenreFixture(t *testing.T, s *Store, provider string) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "genre-chinese")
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
	j = mustJob(t, s)
	if provider == "MusicBrainz" {
		order := slices.Clone(s.Settings().Priority)
		mb, it := slices.Index(order, "MusicBrainz"), slices.Index(order, "iTunes")
		if mb > it {
			order[mb], order[it] = order[it], order[mb]
		}
		if err := s.SetPriority(order); err != nil {
			t.Fatal(err)
		}
	}
	_, binding, _, order, err := s.ITunesGenrePage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReviewITunesGenre(j.ID, j.Revision, binding, strings.Join(order, "|"), "Independent musical genre evidence", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if provider == "iTunes" {
		return j
	}
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"搖滾"}]`, genreTestID))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ReviewRecordingGenre(j.ID, j.Revision, j.RecordingGenreToken(), 0, "Independent recording genre evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	return resolveRecordingGenres(t, s, j)
}

func TestFirstChineseGenrePersistedApproval(t *testing.T) {
	for _, provider := range []string{"MusicBrainz", "iTunes"} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/initial=%t", provider, initial), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := chineseGenreFixture(t, s, provider)
				if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese text identified from the original genre", true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if j.FirstChineseGenre == nil || j.FirstChineseGenre.Preview.Converted != "摇滚" || j.Approved != nil {
					t.Fatal("preview was not saved independently")
				}
				if err := s.SaveFirstChineseGenre(j.ID, j.Revision, false); err == nil {
					t.Fatal("accepted without consent")
				}
				if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				j = identityApprove(t, s, j, initial)
				if !slices.Equal(j.Approved.Tags["GENRE"], []string{"摇滚"}) || j.FieldSources["GENRE"] != "manual" || len(j.ChineseGenreHistory) != 1 || j.ChineseGenreHistory[0].Winner != provider || j.FirstChineseGenre != nil {
					t.Fatalf("missing approved genre provenance: %+v", j)
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				if len(j.ChineseGenreHistory) != 1 || j.TrackCorrections["GENRE"].Values[0] != "摇滚" {
					t.Fatal("restart lost converted genre")
				}
			})
		}
	}
}

func acceptedChineseGenre(t *testing.T, s *Store) Job {
	t.Helper()
	j := chineseGenreFixture(t, s, "iTunes")
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese written language evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestFirstChineseGenreRefusals(t *testing.T) {
	for _, reason := range []string{"unrelated", "submitted", "source", "converter"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if reason == "converter" {
				j := chineseGenreFixture(t, s, "iTunes")
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if err := s.PreviewFirstChineseGenre(ctx, j.ID, j.Revision, "Chinese evidence", true); err == nil {
					t.Fatal("cancelled converter accepted")
				}
				j = jobAt(t, s, j.Source)
				if j.FirstChineseGenre != nil {
					t.Fatal("failed reservation remained active")
				}
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity evidence", false, false, false, true, j.Profile); err != nil {
					t.Fatal("cancelled preflight changed the provider review", err)
				}
				return
			}
			j := acceptedChineseGenre(t, s)
			m := shownMetadata(j)
			switch reason {
			case "unrelated":
				j.Message = "Unrelated saved change"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			case "submitted":
				m.Tags["GENRE"] = []string{"Different submitted genre"}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, m, "Independent identity evidence", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("changed dependency approved", err)
			}
		})
	}
}

func TestFirstChineseGenreLinkCancellation(t *testing.T) {
	for _, phase := range []string{genreConversionPreview, genreConversionAccepted} {
		t.Run(phase, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := chineseGenreFixture(t, s, "iTunes")
			if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese written language evidence", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if phase == genreConversionAccepted {
				if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			prior := *j.FirstChineseGenre
			if prior.Phase != phase || prior.Preview.LanguageEvidence != "Chinese written language evidence" || (phase == genreConversionAccepted) == prior.AcceptedAt.IsZero() {
				t.Fatal("fixture lacks preview evidence or consent", prior)
			}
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
			if linked.FirstChineseGenre != nil {
				t.Fatal("link retained conversion authority")
			}
			if !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseGenre, &prior) {
				t.Error("link lost the exact conversion evidence")
			}
			s.Close()
			s = reopen()
			if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(j.FirstChineseGenre, &prior) {
				t.Fatal("link cancellation lost the exact conversion evidence")
			}
			if err := s.validateFirstChineseGenreShape(j, *j.FirstChineseGenre, phase); err == nil {
				t.Error("restored conversion remains current")
			}
			if phase == genreConversionAccepted {
				m := shownMetadata(j)
				if _, err := s.applyFirstChineseGenre(j, &m, shownMetadata(j), nil, nil); err == nil {
					t.Error("restored consent authorized conversion")
				}
			} else if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err == nil {
				t.Error("restored preview accepted without a fresh review")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity evidence", false, false, false, true, j.Profile); err == nil {
				t.Fatal("link cancellation revived old provider review")
			}
		})
	}
}

func TestFirstChineseGenreLinkedEvidenceRefusesUnsafeSavedData(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := acceptedChineseGenre(t, s)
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
	evidence, err := json.Marshal(linked.LinkPrior.Review.FirstChineseGenre)
	if err != nil {
		t.Fatal(err)
	}
	needle := `"FirstChineseGenre":` + string(evidence)
	raw := recoveryBody(t, s, linked.ID)
	if strings.Count(raw, needle) != 1 {
		t.Fatal("linked fixture lacks unique saved genre evidence")
	}
	other := recoveryBody(t, s, replaced.ID)
	for name, corrupt := range map[string]string{
		"duplicate ancestor": strings.Replace(raw, `"LinkPrior":`, `"LinkPrior":null,"LinkPrior":`, 1),
		"duplicate evidence": strings.Replace(raw, needle, needle+`,"firstchinesegenre":null`, 1),
		"unknown evidence":   strings.Replace(raw, needle, `"FirstChineseGenre":{"Unsupported":"retain",`+string(evidence[1:]), 1),
		"null evidence":      strings.Replace(raw, needle, `"FirstChineseGenre":null`, 1),
		"oversize evidence":  strings.Replace(raw, needle, `"FirstChineseGenre":{"padding":"`+strings.Repeat("x", maxRecordingObservationBytes)+`",`+string(evidence[1:]), 1),
	} {
		t.Run(name, func(t *testing.T) {
			editionRawStore(t, s, linked, corrupt)
			if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err == nil {
				t.Error("cancellation accepted unsafe saved evidence")
			}
			if got := recoveryBody(t, s, linked.ID); got != corrupt || recoveryBody(t, s, replaced.ID) != other {
				t.Error("refused cancellation changed saved records")
			}
			initial := []byte(`{"Members":[{"Before":` + corrupt + `,"After":{}}]}`)
			if err := checkInitialInspectionWires(initial); err == nil {
				t.Error("initial snapshot accepted unsafe linked evidence")
			}
		})
	}
	conflicting := strings.TrimSuffix(raw, "}") + `,"FirstChineseGenre":` + string(evidence) + `}`
	editionRawStore(t, s, linked, conflicting)
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err == nil {
		t.Error("cancellation accepted conflicting active and saved evidence")
	}
	if recoveryBody(t, s, linked.ID) != conflicting || recoveryBody(t, s, replaced.ID) != other {
		t.Error("refused cancellation changed conflicting evidence")
	}
	if strings.Count(raw, `"Pending":null`) != 1 {
		t.Fatal("linked fixture lacks an empty journal")
	}
	journal := strings.Replace(raw, needle, `"FirstChineseGenre":{"Unsupported":"retain",`+string(evidence[1:]), 1)
	journal = strings.Replace(journal, `"Pending":null`, `"Pending":{"Directory":".staging/synthetic"}`, 1)
	editionRawStore(t, s, linked, journal)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, linked.ID) != journal {
		t.Fatal("restart changed unsupported linked evidence or its journal")
	}
	assertCapacityHold(t, s, linked.ID, true)
	if err := s.checkOtherPublications(99999); err == nil {
		t.Error("held linked evidence concealed a publication journal")
	}
}

func TestFirstChineseGenreLinkRefusesOversizeSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := acceptedChineseGenre(t, s)
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j.Message = ""
	encoded, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(encoded)-100)
	if err := checkRecordingObservationSize(j); err != nil {
		t.Fatal("fixture exceeds incoming limit", err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before, target := recoveryBody(t, s, j.ID), recoveryBody(t, s, old.ID)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err == nil || !strings.Contains(err.Error(), "524288") {
		t.Errorf("link did not reject an oversized saved review: %v", err)
	}
	if recoveryBody(t, s, j.ID) != before || recoveryBody(t, s, old.ID) != target {
		t.Error("refused link changed saved records")
	}
}

func TestFirstChineseGenreConcurrentPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseGenreFixture(t, s, "iTunes")
	start := make(chan struct{})
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			results <- s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese written language evidence", true)
		}()
	}
	close(start)
	var successes int
	for i := 0; i < 2; i++ {
		if <-results == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent previews succeeded %d times", successes)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseGenre == nil || j.FirstChineseGenre.Phase != genreConversionPreview || j.FirstChineseGenre.ExpectedRevision != j.Revision {
		t.Fatal("no unique current preview")
	}
	if err := s.SaveFirstChineseGenre(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
}

func TestFirstChineseGenreUnsupportedEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := acceptedChineseGenre(t, s)
	original := recoveryBody(t, s, j.ID)
	changed := strings.Replace(original, `"Phase":"accepted"`, `"Phase":"accepted","UnsupportedNewField":true`, 1)
	if changed == original {
		t.Fatal("bridge marker absent")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=? WHERE id=?`, changed, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardFirstChineseGenre(j.ID, j.Revision, true); err == nil || recoveryBody(t, s, j.ID) != changed {
		t.Fatal("unsupported evidence was rewritten", err)
	}
}

func TestFirstChineseGenreHistoryAndManual(t *testing.T) {
	t.Run("history", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := identityApprove(t, s, acceptedChineseGenre(t, s), false)
		before := recoveryBody(t, s, j.ID)
		j.ChineseGenreHistory = nil
		if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("accepted conversion history was removed", err)
		}
	})
	t.Run("manual", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := chineseGenreFixture(t, s, "iTunes")
		if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Manual", "Independent manual genre judgement", true, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true); err == nil {
			t.Fatal("manual genre lost precedence")
		}
	})
}

func TestFirstChineseGenreReservationRollback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := chineseGenreFixture(t, s, "iTunes")
	before := recoveryBody(t, s, j.ID)
	if _, err := s.db.Exec(`CREATE TRIGGER genre_test_reject_event BEFORE INSERT ON job_changes BEGIN SELECT RAISE(ABORT, 'synthetic event failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("failed journal transaction changed the job", err)
	}
}
