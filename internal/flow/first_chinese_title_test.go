package flow

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// syntheticFirstTitle saves a synthetic preview to exercise consent and
// approval without depending on the native converter in these tests.
func syntheticFirstTitle(t *testing.T, s *Store) Job {
	t.Helper()
	j, _, _ := checkedTitle(t, s)
	j = priorityCandidate(t, s, j, "繁體中文")
	j = reviewPriorityITunes(t, s, j)
	if err := j.firstChineseEligible(s.Settings().Priority); err != nil {
		t.Fatal(err)
	}
	j.FirstChinesePreview = &FirstChineseTitle{
		Preview:    ChineseTitlePreview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Synthetic Chinese booklet", ExecutableSHA256: "synthetic executable", ConfigSHA256: "synthetic configuration", PhraseSHA256: "synthetic phrases", CharacterSHA256: "synthetic characters", LibrarySHA256: "synthetic library", MarisaSHA256: "synthetic dependency", PackageVersions: "synthetic packages", ReportedVersion: "synthetic version", At: time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)},
		Resolution: *j.DraftResolution, Choice: *j.DraftITunesTitle,
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestFirstChineseTitleConsentAndOrdinaryApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := syntheticFirstTitle(t, s)
	original := *j.DraftResolution
	choice := *j.DraftITunesTitle
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
		t.Fatal("saved without conversion consent")
	}
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision-1, true); err == nil {
		t.Fatal("saved stale preview")
	}
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved != nil || j.Shown("TITLE") != "繁体中文" {
		t.Fatal("conversion consent approved processing or lost its proposal")
	}
	changed := shownMetadata(j)
	changed.Tags["TITLE"] = []string{"Other title"}
	if err := s.Approve(j.ID, j.Revision, changed, "Synthetic identity evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("approved a different conversion")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved.Value("TITLE") != "繁体中文" || j.FieldSources["TITLE"] != "manual" || !reflect.DeepEqual(j.TitleResolution, &original) || !reflect.DeepEqual(j.ITunesTitle, &choice) {
		t.Fatal("lost original resolution, credit, or manual provenance")
	}
	c := j.TrackCorrections["TITLE"]
	if c.Conversion == nil || c.Conversion.Original != "繁體中文" || len(j.ChineseTitleHistory) != 1 || j.FirstChineseTitle != nil {
		t.Fatal("lost protected conversion evidence")
	}
}

func TestFirstChineseTitleInitialReconstruction(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := syntheticFirstTitle(t, s)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	p, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Initial()
	if err != nil || before.Problem != "" {
		t.Fatal(before.Problem, err)
	}
	s.Close()
	s = reopen()
	after, err := s.Initial()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("initial reconstruction changed the frozen conversion", err)
	}
	if err := s.ApplyInitial(p, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.FieldSources["TITLE"] != "manual" || j.ITunesTitle == nil || j.TitleResolution.Value != "繁體中文" || len(j.ChineseTitleHistory) != 1 || j.TrackCorrections["TITLE"].Conversion == nil {
		t.Fatal("initial approval lost conversion or original title evidence")
	}
	resolution, history, correction := *j.TitleResolution, append([]ChineseTitleDecision(nil), j.ChineseTitleHistory...), j.TrackCorrections["TITLE"]
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if j.PriorityTitleRefreshable() || j.TitleRefreshable() {
		t.Fatal("manual conversion offered a title refresh")
	}
	selection := j.ITunesRefreshSelection()
	if selection == nil {
		t.Fatal("missing iTunes identity for other refreshable fields")
	}
	preview := j
	preview.Refresh = &Refresh{Provider: "iTunes", Revision: j.Revision, Fetched: selection}
	foundTitle := false
	for _, field := range preview.RefreshFields() {
		if field.Key == "TITLE" {
			foundTitle = true
			if field.Offered || field.Reason != "Kept: your manual correction." {
				t.Fatalf("iTunes refresh did not preserve the converted title: %+v", field)
			}
		}
	}
	if !foundTitle {
		t.Fatal("iTunes refresh omitted the title comparison")
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Approved.Value("TITLE") != "繁体中文" || !reflect.DeepEqual(j.TitleResolution, &resolution) || !reflect.DeepEqual(j.ChineseTitleHistory, history) || !reflect.DeepEqual(j.TrackCorrections["TITLE"], correction) {
		t.Fatal("rebuild lost the protected conversion or its original evidence")
	}
}

func TestFirstChineseTitleDiscardRestoresOriginal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := syntheticFirstTitle(t, s)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.DiscardFirstChineseTitle(j.ID, j.Revision, false); err == nil {
		t.Fatal("discarded without consent")
	}
	if err := s.DiscardFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.FirstChineseTitle != nil || j.FirstChinesePreview != nil || j.Shown("TITLE") != "繁體中文" || len(j.ChineseTitleHistory) != 0 {
		t.Fatal("discard did not restore the unapproved original title")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved.Value("TITLE") != "繁體中文" || j.FieldSources["TITLE"] != "iTunes" || len(j.ChineseTitleHistory) != 0 {
		t.Fatal("approval after discard did not retain original iTunes provenance")
	}
}

func TestFirstChineseTitleFailedPreviewPreservesLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	incoming, target := linkPair(t, s)
	if err := s.Link(incoming.ID, incoming.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, incoming.Source), jobAt(t, s, target.Source)
	if err := s.PreviewFirstChineseTitle(context.Background(), linked.ID, linked.Revision, "Synthetic Chinese evidence", true); err == nil {
		t.Fatal("linked track accepted first conversion")
	}
	if got := jobAt(t, s, incoming.Source); !reflect.DeepEqual(got, linked) {
		t.Fatal("failed preview changed linked review")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal("failed preview blocked cancellation", err)
	}
}

func TestFirstChineseTitleStaleEvidenceAndCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := syntheticFirstTitle(t, s)
	j.DraftITunesTitle.Note = "Changed credit evidence"
	j.FirstChinesePreview.Preview.Revision = j.Revision + 1
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err == nil {
		t.Fatal("changed credit evidence accepted")
	}
	originalChoice := j.FirstChinesePreview.Choice
	j.DraftITunesTitle = &originalChoice
	j.FirstChinesePreview = nil
	j.ChineseTitleHistory = make([]ChineseTitleDecision, maxChineseTitleHistory)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := j
	if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese evidence", true); err == nil {
		t.Fatal("full conversion history accepted")
	}
	got := mustJob(t, s)
	if got.Revision <= before.Revision || got.FirstChinesePreview != nil || got.FirstChineseRequest != nil || !reflect.DeepEqual(got.DraftResolution, before.DraftResolution) || !reflect.DeepEqual(got.ChineseTitleHistory, before.ChineseTitleHistory) {
		t.Fatal("failed capacity check changed original decisions or kept a preview")
	}
}

func TestFirstChineseTitleWorkSlotsAndLanguageConsent(t *testing.T) {
	for _, failure := range []string{"language", "slots"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := syntheticFirstTitle(t, s)
			if failure == "slots" {
				for range cap(s.slots) {
					s.slots <- struct{}{}
				}
			}
			if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "Synthetic language evidence", failure != "language"); err == nil {
				t.Fatal("failed request accepted")
			}
			got := mustJob(t, s)
			if got.FirstChinesePreview != nil || got.FirstChineseRequest != nil || got.Revision <= j.Revision || !reflect.DeepEqual(got.DraftResolution, j.DraftResolution) || !reflect.DeepEqual(got.DraftITunesTitle, j.DraftITunesTitle) {
				t.Fatal("failed request kept the preview or changed the original decision")
			}
			if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err == nil {
				t.Fatal("retired preview accepted")
			}
		})
	}
}

type blockedFirstChineseContext struct {
	context.Context
	started, release chan struct{}
}

func (c *blockedFirstChineseContext) Err() error {
	close(c.started)
	<-c.release
	return c.Context.Err()
}

func TestFirstChineseTitleNewerFailedRequestRejectsLateResult(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := syntheticFirstTitle(t, s)
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewFirstChineseTitle(ctx, j.ID, j.Revision, "Earlier evidence", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("first request did not reserve")
	}
	reserved := mustJob(t, s)
	if reserved.FirstChineseRequest == nil || reserved.FirstChinesePreview != nil {
		t.Fatal("first request did not retire the prior preview")
	}
	if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "", false); err == nil {
		t.Fatal("invalid newer request succeeded")
	}
	late := j.FirstChinesePreview.Preview
	if err := s.saveFirstChinesePreview(reserved, reserved.Revision, late); err == nil {
		t.Fatal("superseded conversion result was saved")
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded request succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first request did not finish")
	}
	got := mustJob(t, s)
	if got.FirstChinesePreview != nil || got.FirstChineseRequest != nil || !reflect.DeepEqual(got.DraftResolution, j.DraftResolution) || !reflect.DeepEqual(got.DraftITunesTitle, j.DraftITunesTitle) {
		t.Fatal("late request changed the earlier title decision")
	}
}

func TestFirstChineseTitleReservationRollbackAndSavedDecision(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := syntheticFirstTitle(t, s)
	if _, err := s.db.Exec("CREATE TRIGGER refuse_first_reservation BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "", false); err == nil {
		t.Fatal("failed reservation succeeded")
	}
	if got := mustJob(t, s); !reflect.DeepEqual(got, j) {
		t.Fatal("failed transaction changed the review")
	}
	if _, err := s.db.Exec("DROP TRIGGER refuse_first_reservation"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	saved := mustJob(t, s)
	if err := s.PreviewFirstChineseTitle(context.Background(), saved.ID, saved.Revision, "", false); err == nil {
		t.Fatal("saved decision accepted a replacement preview")
	}
	if got := mustJob(t, s); !reflect.DeepEqual(got, saved) {
		t.Fatal("failed request changed the saved decision")
	}
}
