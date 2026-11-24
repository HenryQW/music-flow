package flow

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestGenrePreviewPreflightPreservesReservation(t *testing.T) {
	for _, failure := range []string{"cancelled", "language", "busy"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := chineseGenreFixture(t, s, "iTunes")
			inputRevision := j.Revision
			if failure == "busy" {
				b, err := s.reserveFirstChineseGenre(j, s.Settings().Priority)
				if err != nil {
					t.Fatal(err)
				}
				j.FirstChineseGenre, j.genreConversionTransition = &b, true
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				for range cap(s.slots) {
					s.slots <- struct{}{}
				}
			}
			before := recoveryBody(t, s, j.ID)
			ctx := t.Context()
			if failure == "cancelled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			err := s.PreviewFirstChineseGenre(ctx, j.ID, inputRevision, "Chinese evidence", failure != "language")
			if err == nil {
				t.Fatal("preflight failure accepted")
			}
			if after := recoveryBody(t, s, j.ID); after != before {
				t.Fatal("preflight failure changed current reservation or provider review")
			}
		})
	}
}

func TestGenreConversionFailureCanRetryExactReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveGenre(t, s, genreFixture(t, s))
	seal := j.ITunesGenreReview().Seal
	for attempt := 0; attempt < 2; attempt++ {
		err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese language evidence", true)
		if err == nil || !strings.Contains(err.Error(), "conversion did not change the genre") {
			t.Fatalf("attempt %d did not reach conversion: %v", attempt, err)
		}
		j = jobAt(t, s, j.Source)
		if j.FirstChineseGenre == nil || j.ITunesGenreReview().Seal != seal {
			t.Fatal("failed conversion lost exact provider retry")
		}
	}
	j.Message = "unrelated change"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := recoveryBody(t, s, j.ID)
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese language evidence", true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("unrelated save revived retry", err)
	}
}

func TestGenreRetryRejectsSourceChangeAndLinkCancellation(t *testing.T) {
	for _, reason := range []string{"source", "link"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveGenre(t, s, genreFixture(t, s))
			if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true); err == nil || !strings.Contains(err.Error(), "conversion did not change") {
				t.Fatal("fixture did not fail conversion", err)
			}
			j = jobAt(t, s, j.Source)
			if reason == "source" {
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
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
				if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			before := recoveryBody(t, s, j.ID)
			err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true)
			if err == nil || strings.Contains(err.Error(), "conversion did not change") || recoveryBody(t, s, j.ID) != before {
				t.Fatal("changed review revived retry", err)
			}
		})
	}
}

func TestGenreRetryRejectsMissingPriorityGeneration(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveGenre(t, s, genreFixture(t, s))
	if err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true); err == nil || !strings.Contains(err.Error(), "conversion did not change") {
		t.Fatal("fixture did not fail conversion", err)
	}
	j = jobAt(t, s, j.Source)
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_remove(body, '$.FirstChineseGenre.PriorityEpoch') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	err := s.PreviewFirstChineseGenre(t.Context(), j.ID, j.Revision, "Chinese evidence", true)
	if err == nil || strings.Contains(err.Error(), "conversion did not change") || recoveryBody(t, s, j.ID) != before {
		t.Fatal("unverified predecessor revived retry", err)
	}
}

func TestGenreApprovalCoreOnlyAndExplicitConflict(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "core only", true: "conflict"}[conflict], func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := acceptedChineseGenre(t, s)
			m := shownMetadata(j)
			if _, ok := m.Tags["GENRE"]; ok {
				t.Fatal("GENRE is unexpectedly core metadata")
			}
			if conflict {
				m.Tags["GENRE"] = []string{"Conflict"}
			}
			before := recoveryBody(t, s, j.ID)
			err := s.Approve(j.ID, j.Revision, m, "Separate identity evidence", false, false, false, true, j.Profile)
			if conflict {
				if err == nil || recoveryBody(t, s, j.ID) != before {
					t.Fatal("conflicting genre accepted", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{"摇滚"}) {
					t.Fatal("core-only approval lost genre")
				}
			}
		})
	}
}
