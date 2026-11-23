package flow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	importedTitleEvidence    = "Synthetic sleeve identifies the exact original album title"
	importedReleaseEvidence  = "Synthetic release inventory establishes one language throughout"
	importedLanguageEvidence = "Synthetic language guide identifies Traditional Chinese title"
)

func importedAlbumReview(t *testing.T, s *Store) Job {
	t.Helper()
	j := identityApprovalReview(t, s, "imported-album.flac", mbReleaseID, 1)
	j.Proposed.Tags["ALBUM"] = []string{"繁體標題"}
	j.Proposed.Tags["SYNTHETIC_UNKNOWN"] = []string{"first", "second"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func previewImportedAlbum(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, true, true, importedLanguageEvidence, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func savedImportedAlbum(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	j = previewImportedAlbum(t, s, j)
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestImportedChineseAlbumApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := importedAlbumReview(t, s)
			before, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil {
				t.Fatal(err)
			}
			j = previewImportedAlbum(t, s, j)
			if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, false); err == nil {
				t.Fatal("conversion consent bypassed")
			}
			if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			d := j.FirstChineseAlbumTitle.Imported
			if d == nil || d.Note != importedTitleEvidence || d.NonMixedNote != importedReleaseEvidence || d.Title != "繁體標題" || j.FirstChineseAlbumTitle.Preview.LanguageEvidence != importedLanguageEvidence || j.Approved != nil || j.AcceptedRecordingIdentity != nil {
				t.Fatal("review lost evidence or granted authority")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, false, j.Profile); err == nil {
				t.Fatal("processing consent bypassed")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				n, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(n, false); err == nil {
					t.Fatal("initial processing consent bypassed")
				}
				if err = s.ApplyInitial(n, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if j.Approved.Value("ALBUM") != "繁体标题" || j.FieldSources["ALBUM"] != "manual" || j.AcceptedChineseAlbumTitle == nil || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle.Imported, d) || j.AcceptedRecordingIdentity != nil {
				t.Fatal("approval lost conversion evidence or granted identity")
			}
			if !reflect.DeepEqual(j.Proposed.Tags["SYNTHETIC_UNKNOWN"], []string{"first", "second"}) || !reflect.DeepEqual(j.Proposed.Tags["ALBUM"], []string{"繁體標題"}) {
				t.Fatal("raw imported evidence changed")
			}
			after, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("source changed", err)
			}
		})
	}
}

func TestImportedChineseAlbumEvidenceAndValues(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		title, release, language bool
		mutate                   func(*Job)
	}{
		{"original consent", false, true, true, nil}, {"release consent", true, false, true, nil}, {"language consent", true, true, false, nil},
		{"multiple values", true, true, true, func(j *Job) { j.Proposed.Tags["ALBUM"] = []string{"繁體", "標題"} }},
		{"newline", true, true, true, func(j *Job) { j.Proposed.Tags["ALBUM"] = []string{"繁體\n標題"} }},
		{"alias", true, true, true, func(j *Job) { j.Proposed.Tags["album"] = []string{"alias"} }},
		{"manual", true, true, true, func(j *Job) { j.Draft = map[string]string{"ALBUM": "manual"} }},
		{"classical", true, true, true, func(j *Job) { j.DraftClassical = &ClassicalMapping{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := importedAlbumReview(t, s)
			if tc.mutate != nil {
				tc.mutate(&j)
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, tc.title, tc.release, importedLanguageEvidence, tc.language); err == nil {
				t.Fatal("invalid review accepted")
			}
			j = jobAt(t, s, j.Source)
			if j.FirstChineseAlbumTitlePreview != nil || j.Approved != nil {
				t.Fatal("invalid review retained authority")
			}
		})
	}
}

func TestImportedChineseAlbumStaleAndLink(t *testing.T) {
	t.Run("priority restored", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		old := append([]string(nil), s.settings.Priority...)
		changed := append([]string(nil), old...)
		changed[0], changed[1] = changed[1], changed[0]
		if err := s.SetPriority(changed); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPriority(old); err != nil {
			t.Fatal(err)
		}
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("restored priority silently reused stale conversion")
		}
	})
	t.Run("source changed", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("different synthetic source"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("changed source approved")
		}
	})
	t.Run("link cancel", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		before := j.FirstChineseAlbumTitle
		_, target := linkPair(t, s)
		if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
			t.Fatal(err)
		}
		linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
		if linked.FirstChineseAlbumTitle != nil {
			t.Fatal("linked conversion remained active")
		}
		if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if !reflect.DeepEqual(j.FirstChineseAlbumTitle, before) {
			t.Fatal("cancellation lost independent evidence")
		}
	})
}

func TestImportedChineseAlbumUnknownEvidenceHeld(t *testing.T) {
	for _, replacement := range []string{`"Imported":{"FutureEvidence":1,`, `"Imported":{"Title":"unexpected",`} {
		t.Run(replacement, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
			altered := strings.Replace(raw, `"Imported":{`, replacement, 1)
			if altered == raw {
				t.Fatal("imported evidence missing")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
				t.Fatal(err)
			}
			j.Message = "unrelated"
			j.FirstChineseAlbumTitle = nil
			if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("unsupported evidence save: %v", err)
			}
			if recoveryBody(t, s, j.ID) != altered {
				t.Fatal("unsupported evidence overwritten")
			}
		})
	}
}

func TestImportedChineseAlbumProviderPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture func(*testing.T, *Store) Job
	}{{"MusicBrainz", firstAlbumTitleReview}, {"iTunes", chineseITunesAlbumFixture}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := tc.fixture(t, s)
			if err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, true, true, importedLanguageEvidence, true); err == nil {
				t.Fatal("imported conversion bypassed a reviewed provider decision")
			}
		})
	}
}

func TestImportedChineseAlbumDistinctEvidence(t *testing.T) {
	for _, tc := range []struct{ title, release, language string }{
		{"", importedReleaseEvidence, importedLanguageEvidence},
		{importedTitleEvidence, "", importedLanguageEvidence},
		{importedTitleEvidence, importedTitleEvidence, importedLanguageEvidence},
		{importedTitleEvidence, importedReleaseEvidence, ""},
		{importedTitleEvidence, importedReleaseEvidence, importedTitleEvidence},
	} {
		s, _ := testStore(t)
		j := importedAlbumReview(t, s)
		if err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, tc.title, tc.release, true, true, tc.language, true); err == nil {
			t.Fatal("missing or repeated independent evidence was accepted")
		}
		s.Close()
	}
}

func TestImportedChineseAlbumGroupConflict(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := saveApprovalIdentity(t, s, importedAlbumReview(t, s))
			a = savedImportedAlbum(t, s, a)
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other.flac", mbReleaseID, 3))
			b.Proposed.Tags["ALBUM"] = []string{"Different"}
			if err := s.save(&b); err != nil {
				t.Fatal(err)
			}
			b = jobAt(t, s, b.Source)
			if initial {
				a = prepareInitial(t, s, a, initialInput(a))
				b = prepareInitial(t, s, b, initialInput(b))
				if _, err := s.PreviewInitial(revisions(a, b)); err == nil {
					t.Fatal("conflicting group accepted")
				}
			} else {
				b = identityApprove(t, s, b, false)
				if err := s.Approve(a.ID, a.Revision, shownMetadata(a), "identity", false, false, false, true, a.Profile); err == nil {
					t.Fatal("conflicting group accepted")
				}
			}
		})
	}
}

func TestImportedChineseAlbumHistory(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := identityApprove(t, s, savedImportedAlbum(t, s, importedAlbumReview(t, s)), false)
	prior := j.AcceptedChineseAlbumTitle
	if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent new recording and edition"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "New identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if len(j.HistoricalAlbumTitles) != 1 || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, prior) || j.AcceptedChineseAlbumTitle != nil || j.AcceptedRecordingIdentity != nil {
		t.Fatal("history lost evidence or granted new authority")
	}
}

func expectStaleImportedEvidence(t *testing.T, got, before *FirstChineseAlbumTitle) {
	t.Helper()
	if got == nil || got.Imported == nil || before == nil || before.Imported == nil {
		t.Fatal("imported evidence missing")
	}
	expected := *before
	imported := *before.Imported
	imported.Stale = true
	imported.Seal = imported.reference()
	expected.Imported = &imported
	if !reflect.DeepEqual(got, &expected) {
		t.Fatal("changed review did not retain stale imported evidence")
	}
}

func TestImportedChineseAlbumIdentityAndSourceChangesRetainEvidence(t *testing.T) {
	t.Run("discard recording identity", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := saveApprovalIdentity(t, s, importedAlbumReview(t, s))
		j = savedImportedAlbum(t, s, j)
		before := j.FirstChineseAlbumTitle
		if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		expectStaleImportedEvidence(t, j.FirstChineseAlbumTitle, before)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("changed identity silently reused imported review")
		}
	})
	t.Run("new recording identity", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		before := j.FirstChineseAlbumTitle
		j = saveApprovalIdentity(t, s, j)
		expectStaleImportedEvidence(t, j.FirstChineseAlbumTitle, before)
		if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		expectStaleImportedEvidence(t, j.FirstChineseAlbumTitle, before)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("new identity silently reused imported review")
		}
	})
	t.Run("source rediscovery", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		before := j.FirstChineseAlbumTitle
		putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		expectStaleImportedEvidence(t, j.FirstChineseAlbumTitle, before)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("new source silently reused imported review")
		}
		stale := j.FirstChineseAlbumTitle
		if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
			t.Fatal("could not discard stale review", err)
		}
		j = jobAt(t, s, j.Source)
		if len(j.HistoricalAlbumTitles) != 1 || !j.HistoricalAlbumTitles[0].ReviewOnly || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, stale) {
			t.Fatal("discard lost stale source-bound evidence")
		}
	})
}

func TestImportedChineseAlbumProviderChangeRetainsStaleReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveApprovalIdentity(t, s, importedAlbumReview(t, s))
	j = savedImportedAlbum(t, s, j)
	before := j.FirstChineseAlbumTitle
	j = saveAlbumChoice(t, s, j)
	if j.RecordingAlbumTitleChoice() == nil {
		t.Fatal("provider decision lost")
	}
	expectStaleImportedEvidence(t, j.FirstChineseAlbumTitle, before)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("provider change bypassed stale review")
	}
	// Simulate an explicit later removal without changing the identity binding.
	j.RecordingSearch.Selected.AlbumTitleChoice = nil
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	expectStaleImportedEvidence(t, j.FirstChineseAlbumTitle, before)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("removed provider silently revived stale review")
	}
}

func TestImportedChineseAlbumOverlappingInvalidReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedAlbumReview(t, s)
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() {
		result <- s.PreviewImportedChineseAlbumTitle(ctx, j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, true, true, importedLanguageEvidence, true)
	}()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("request did not reserve")
	}
	if err := s.PreviewImportedChineseAlbumTitle(context.Background(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, false, true, importedLanguageEvidence, true); err == nil {
		t.Fatal("invalid newer review succeeded")
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded review succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("request did not finish")
	}
	got := jobAt(t, s, j.Source)
	if got.FirstChineseAlbumTitlePreview != nil || got.FirstChineseAlbumTitleRequest != nil || got.FirstChineseAlbumTitle != nil {
		t.Fatal("superseded review retained authority")
	}
}

func TestImportedChineseAlbumRetainsIndependentReview(t *testing.T) {
	for _, action := range []string{"discard", "skip"} {
		t.Run(action, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			before := j.FirstChineseAlbumTitle
			var err error
			if action == "discard" {
				err = s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true)
			} else {
				err = s.Action(j.ID, j.Revision, "skip")
			}
			if err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if len(j.HistoricalAlbumTitles) != 1 || !j.HistoricalAlbumTitles[0].ReviewOnly || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, before) {
				t.Fatal("saved independent imported title and release evidence was lost")
			}
			if j.FirstChineseAlbumTitle != nil || j.Approved != nil || j.AcceptedChineseAlbumTitle != nil || j.AcceptedRecordingIdentity != nil {
				t.Fatal("retained history granted current title or identity authority")
			}
			if action == "skip" {
				if j.State != "skipped" {
					t.Fatal("skip was not retained")
				}
				if err := s.Action(j.ID, j.Revision, "review"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if j.Shown("ALBUM") != "繁體標題" {
				t.Fatal("unapproved history changed the current title")
			}
		})
	}
}

func TestImportedChineseAlbumRetainsPreviewAndRefusesFullHistory(t *testing.T) {
	for _, action := range []string{"discard", "skip"} {
		t.Run(action+" preview", func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
			before := j.FirstChineseAlbumTitlePreview
			var err error
			if action == "discard" {
				err = s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true)
			} else {
				err = s.Action(j.ID, j.Revision, "skip")
			}
			if err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if len(j.HistoricalAlbumTitles) != 1 || !j.HistoricalAlbumTitles[0].ReviewOnly || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, before) || !j.HistoricalAlbumTitles[0].Conversion.AcceptedAt.IsZero() || j.Approved != nil {
				t.Fatal("independently consented preview evidence was lost or gained conversion authority")
			}
		})
		t.Run(action+" full history", func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			for i := 0; i < maxChineseTitleHistory; i++ {
				j.HistoricalAlbumTitles = append(j.HistoricalAlbumTitles, HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: fmt.Sprint(i)}})
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			before := recoveryBody(t, s, j.ID)
			var err error
			if action == "discard" {
				err = s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true)
			} else {
				err = s.Action(j.ID, j.Revision, "skip")
			}
			if err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("full history lost evidence or changed the job", err)
			}
		})
	}
}

func TestImportedChineseAlbumRetainedHistoryLifecycle(t *testing.T) {
	t.Run("frozen initial and source change", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		before := j.FirstChineseAlbumTitle
		j = prepareInitial(t, s, j, initialInput(j))
		token, err := s.PreviewInitial(revisions(j))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
			t.Fatal(err)
		}
		if err := s.ApplyInitial(token, true); err == nil {
			t.Fatal("frozen initial review granted discarded conversion authority")
		}
		j = jobAt(t, s, j.Source)
		if j.InitialReview != nil || j.Approved != nil || len(j.HistoricalAlbumTitles) != 1 || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, before) {
			t.Fatal("discard failed to invalidate frozen review or preserve evidence")
		}
		putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if j.FirstChineseAlbumTitle != nil || j.Approved != nil || len(j.HistoricalAlbumTitles) != 1 || !j.HistoricalAlbumTitles[0].ReviewOnly || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, before) {
			t.Fatal("source change lost historical evidence or restored authority")
		}
	})
	t.Run("link cancellation", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		before := append([]HistoricalAlbumTitleDecision(nil), j.HistoricalAlbumTitles...)
		_, target := linkPair(t, s)
		if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
			t.Fatal(err)
		}
		linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
		if !reflect.DeepEqual(linked.HistoricalAlbumTitles, before) {
			t.Fatal("link lost unapproved evidence")
		}
		if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if !reflect.DeepEqual(j.HistoricalAlbumTitles, before) || j.FirstChineseAlbumTitle != nil {
			t.Fatal("link cancellation changed evidence or restored authority")
		}
	})
	t.Run("publication journal", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
		j.Pending = &Journal{Directory: ".staging/synthetic"}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		before := recoveryBody(t, s, j.ID)
		if err := s.Action(j.ID, j.Revision, "skip"); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("skip changed pending journal or independent evidence", err)
		}
	})
}

func TestImportedChineseAlbumRetentionProtectsRawEvidence(t *testing.T) {
	for _, action := range []string{"discard", "skip"} {
		for _, malformed := range []string{"unknown", "duplicate", "null"} {
			t.Run(action+" "+malformed, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
				raw := recoveryBody(t, s, j.ID)
				var altered string
				switch malformed {
				case "unknown":
					altered = strings.Replace(raw, `"Imported":{`, `"Imported":{"FutureEvidence":1,`, 1)
				case "duplicate":
					altered = strings.Replace(raw, `"Imported":{`, `"Imported":{"Note":"other",`, 1)
				case "null":
					if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FirstChineseAlbumTitle.Imported',json('null')) WHERE id=?`, j.ID); err != nil {
						t.Fatal(err)
					}
					altered = recoveryBody(t, s, j.ID)
				}
				if altered == raw {
					t.Fatal("failed to create protected synthetic evidence")
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
					t.Fatal(err)
				}
				var err error
				if action == "discard" {
					err = s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true)
				} else {
					err = s.Action(j.ID, j.Revision, "skip")
				}
				if err == nil || recoveryBody(t, s, j.ID) != altered {
					t.Fatal("unsupported evidence was overwritten", err)
				}
			})
		}
	}
	for _, replacement := range []string{`"ReviewOnly":null`, `"ReviewOnly":true,"ReviewOnly":false`, `"ReviewOnly":true,"FutureEvidence":1`} {
		t.Run(replacement, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedImportedAlbum(t, s, importedAlbumReview(t, s))
			if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			altered := strings.Replace(raw, `"ReviewOnly":true`, replacement, 1)
			if altered == raw {
				t.Fatal("review marker missing")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.Action(j.ID, j.Revision, "review"); err == nil || recoveryBody(t, s, j.ID) != altered {
				t.Fatal("unsupported historical evidence was overwritten", err)
			}
		})
	}
}

func TestImportedAlbumPreviewPreservedOnReviewChangeAndReplacement(t *testing.T) {
	for _, action := range []string{"review-change", "failed-replacement", "successful-replacement"} {
		t.Run(action, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
			before := j.FirstChineseAlbumTitlePreview
			switch action {
			case "review-change":
				if err := s.SaveDraft(j.ID, j.Revision, form(j)); err != nil {
					t.Fatal(err)
				}
			case "failed-replacement":
				if err := s.PreviewImportedChineseAlbumTitle(t.Context(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, false, true, importedLanguageEvidence, true); err == nil {
					t.Fatal("replacement without consent succeeded")
				}
			case "successful-replacement":
				if err := s.PreviewImportedChineseAlbumTitle(t.Context(), j.ID, j.Revision, importedTitleEvidence+" replacement", importedReleaseEvidence+" replacement", true, true, importedLanguageEvidence+" replacement", true); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if len(j.HistoricalAlbumTitles) != 1 || !j.HistoricalAlbumTitles[0].ReviewOnly || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, before) {
				t.Fatal("independent imported preview evidence was lost")
			}
			if action == "successful-replacement" {
				if j.FirstChineseAlbumTitlePreview == nil || j.FirstChineseAlbumTitlePreview.Imported.Note != importedTitleEvidence+" replacement" || !j.FirstChineseAlbumTitlePreview.AcceptedAt.IsZero() {
					t.Fatal("replacement preview was lost or accepted without consent")
				}
			} else if j.FirstChineseAlbumTitlePreview != nil {
				t.Fatal("invalidated preview remained current")
			}
			if j.FirstChineseAlbumTitle != nil || j.Approved != nil || j.AcceptedChineseAlbumTitle != nil || j.AcceptedRecordingIdentity != nil {
				t.Fatal("preview change granted conversion or processing authority")
			}
		})
	}
}

func assertImportedPreviewHistory(t *testing.T, j Job, before *FirstChineseAlbumTitle) {
	t.Helper()
	if len(j.HistoricalAlbumTitles) != 1 || !j.HistoricalAlbumTitles[0].ReviewOnly || !reflect.DeepEqual(j.HistoricalAlbumTitles[0].Conversion, before) || !j.HistoricalAlbumTitles[0].Conversion.AcceptedAt.IsZero() {
		t.Fatalf("preview evidence was lost or given conversion consent: history=%+v preview=%+v", j.HistoricalAlbumTitles, j.FirstChineseAlbumTitlePreview)
	}
}

func TestImportedAlbumPreviewLifecycle(t *testing.T) {
	t.Run("source change", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
		before := j.FirstChineseAlbumTitlePreview
		putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		assertImportedPreviewHistory(t, j, before)
		if j.FirstChineseAlbumTitlePreview != nil || j.FirstChineseAlbumTitle != nil || j.Approved != nil {
			t.Fatal("source change granted preview authority")
		}
	})
	t.Run("link and cancellation", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
		before := j.FirstChineseAlbumTitlePreview
		_, target := linkPair(t, s)
		if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
			t.Fatal(err)
		}
		linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
		assertImportedPreviewHistory(t, linked, before)
		if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if j.FirstChineseAlbumTitlePreview != nil || j.FirstChineseAlbumTitle != nil || j.Approved != nil {
			t.Fatal("link cancellation restored conversion authority")
		}
		assertImportedPreviewHistory(t, j, before)
	})
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprintf("separate approval initial=%v", initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
			before := j.FirstChineseAlbumTitlePreview
			j = identityApprove(t, s, j, initial)
			assertImportedPreviewHistory(t, j, before)
			if j.AcceptedChineseAlbumTitle != nil || j.Approved.Value("ALBUM") != "繁體標題" {
				t.Fatal("approval treated unaccepted preview as conversion consent")
			}
		})
	}
}

func TestImportedAlbumPreviewFullHistoryRefusesChanges(t *testing.T) {
	for _, action := range []string{"review", "replacement", "source", "link", "approval", "initial"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			// Model a previously saved preview with a full history.
			j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
			for i := 0; i < maxChineseTitleHistory; i++ {
				j.HistoricalAlbumTitles = append(j.HistoricalAlbumTitles, HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: fmt.Sprint(i)}})
			}
			initialRawSave(t, s, j)
			before := recoveryBody(t, s, j.ID)
			var err error
			switch action {
			case "review":
				err = s.SaveDraft(j.ID, j.Revision, form(j))
			case "replacement":
				err = s.PreviewImportedChineseAlbumTitle(t.Context(), j.ID, j.Revision, importedTitleEvidence, importedReleaseEvidence, true, true, importedLanguageEvidence, true)
			case "source":
				putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
				_, err = s.Scan(t.Context())
			case "link":
				_, target := linkPair(t, s)
				err = s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition")
			case "approval":
				err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile)
			case "initial":
				err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
			}
			if err == nil || recoveryBody(t, s, j.ID) != before {
				t.Fatal("full history lost preview or rewrote job", err)
			}
		})
	}
}

func TestImportedAlbumPreviewPreservesProtectedRecords(t *testing.T) {
	for _, marker := range []string{`"ReviewOnly":null`, `"ReviewOnly":true,"ReviewOnly":false`, `"ReviewOnly":true,"FutureEvidence":1`} {
		t.Run(marker, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
			if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = previewImportedAlbum(t, s, jobAt(t, s, j.Source))
			raw := recoveryBody(t, s, j.ID)
			altered := strings.Replace(raw, `"ReviewOnly":true`, marker, 1)
			if altered == raw {
				t.Fatal("synthetic history marker missing")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.SaveDraft(j.ID, j.Revision, form(j)); err == nil || recoveryBody(t, s, j.ID) != altered {
				t.Fatal("review rewrote unsupported history or preview", err)
			}
		})
	}
	t.Run("pending journal", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := previewImportedAlbum(t, s, importedAlbumReview(t, s))
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',json('{"Directory":".staging/synthetic"}')) WHERE id=?`, j.ID); err != nil {
			t.Fatal(err)
		}
		before := recoveryBody(t, s, j.ID)
		if err := s.SaveDraft(j.ID, j.Revision, form(j)); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("review changed pending journal or preview", err)
		}
		if err := s.Action(j.ID, j.Revision, "skip"); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("skip changed pending journal or preview", err)
		}
	})
}
