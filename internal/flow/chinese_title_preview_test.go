package flow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestChineseTitlePreviewAndCorrection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Booklet identifies title as Chinese", false); err == nil {
		t.Fatal("language consent not required")
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Booklet identifies title as Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p := j.ChineseTitlePreview
	if p == nil || p.Original != "繁體中文" || p.Converted != "繁体中文" || p.Revision != j.Revision || p.SourceHash != j.SourceHash || p.ConfigSHA256 == "" || p.ExecutableSHA256 == "" {
		t.Fatalf("bad preview: %+v", p)
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Chinese\x00 evidence", true); err == nil {
		t.Fatal("accepted language evidence containing a null character")
	}
	j = jobAt(t, s, j.Source)
	if j.ChineseTitlePreview != nil || j.ChineseTitleRequest != nil {
		t.Fatal("invalid language evidence left an earlier preview active")
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Booklet identifies title as Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p = j.ChineseTitlePreview
	if err := s.ApplyChineseTitleConversion(j.ID, j.Revision, true, false); err == nil {
		t.Fatal("accepted without output consent")
	}
	if err := s.ApplyChineseTitleConversion(j.ID, j.Revision, false, true); err == nil {
		t.Fatal("accepted without identity consent")
	}
	if err := s.ApplyChineseTitleConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	c := j.TrackCorrections["TITLE"]
	if j.State != "queued" || j.Approved.Value("TITLE") != "繁体中文" || j.FieldSources["TITLE"] != "manual" || c.Conversion == nil || *c.Conversion != *p || j.ChineseTitlePreview != nil || len(j.ChineseTitleHistory) != 1 {
		t.Fatal("failed to apply bound conversion as correction")
	}
	history := append([]ChineseTitleDecision(nil), j.ChineseTitleHistory...)
	// Simulate a completed publication; this fixture's output is synthetic.
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"TITLE": {"Another title"}}, "Subsequent credit evidence", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.ChineseTitleHistory, history) || j.TrackCorrections["TITLE"].Conversion != nil {
		t.Fatal("later correction erased conversion history")
	}
}

func TestChineseTitleHistorySurvivesLinkAndCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	incoming, old := linkPair(t, s)
	old.Approved.Tags["TITLE"] = []string{"繁體中文"}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), old.ID, old.Revision, "Title is Chinese", true); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if err := s.ApplyChineseTitleConversion(old.ID, old.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	old.State = "published" // This fixture uses synthetic output bytes.
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	want := append([]ChineseTitleDecision(nil), old.ChineseTitleHistory...)
	if err := s.Link(incoming.ID, incoming.Revision, old.ID, old.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	incoming, old = jobAt(t, s, incoming.Source), jobAt(t, s, old.Source)
	if !reflect.DeepEqual(incoming.ChineseTitleHistory, want) || !reflect.DeepEqual(old.ChineseTitleHistory, want) {
		t.Fatal("link lost conversion history")
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming, old = jobAt(t, s, incoming.Source), jobAt(t, s, old.Source)
	if len(incoming.ChineseTitleHistory) != 0 || !reflect.DeepEqual(old.ChineseTitleHistory, want) {
		t.Fatal("link cancellation did not restore each track's conversion history")
	}
}

func TestChineseTitlePreviewRejectsOversizedJob(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	b, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	j.Proposed.Tags["X_TEST_PADDING"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(b)-400)}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := jobAt(t, s, j.Source)
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Title is Chinese", true); err == nil {
		t.Fatal("oversized preview was saved")
	}
	after := jobAt(t, s, j.Source)
	if after.Approved.Value("TITLE") != before.Approved.Value("TITLE") || after.ChineseTitlePreview != nil || after.ChineseTitleRequest != nil || after.State != before.State {
		t.Fatal("oversized preview changed the approval or left a request")
	}
}

func TestChineseTitleApplyRejectsOversizedJob(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Title is Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.ChineseTitlePreview.Revision = j.Revision + 1
	b, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	j.Proposed.Tags["X_TEST_PADDING"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(b)-600)}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := jobAt(t, s, j.Source)
	if err := s.ApplyChineseTitleConversion(j.ID, j.Revision, true, true); err == nil {
		t.Fatal("oversized conversion was saved")
	}
	after := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("oversized conversion changed the job")
	}
}

func TestChineseTitleHistoryLimitKeepsApprovalUnchanged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	j.ChineseTitleHistory = make([]ChineseTitleDecision, maxChineseTitleHistory)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Title is Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := j
	if err := s.ApplyChineseTitleConversion(j.ID, j.Revision, true, true); err == nil {
		t.Fatal("applied conversion with full evidence history")
	}
	after := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("failed conversion changed the job")
	}
}

func TestChineseTitleConversionRefusesChangedFiles(t *testing.T) {
	for _, changed := range []string{"source", "output"} {
		t.Run(changed, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := linkPair(t, s)
			j.Approved.Tags["TITLE"] = []string{"繁體中文"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Booklet identifies Chinese title", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			var err error
			if changed == "source" {
				err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("outside source edit"), 0600)
			} else {
				err = s.output.WriteFile(j.Owned[0].Path, []byte("outside output edit"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ApplyChineseTitleConversion(j.ID, j.Revision, true, true); err == nil {
				t.Fatal("accepted changed " + changed)
			}
			if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
				t.Fatal("failed correction changed job or preview")
			}
		})
	}
}

type blockedTitleContext struct {
	context.Context
	started, release chan struct{}
	once             sync.Once
}

func (c *blockedTitleContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.started); <-c.release })
	return c.Context.Done()
}

func TestChineseTitleRejectedOnLinkedTrackKeepsCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	incoming, target := linkPair(t, s)
	if err := s.Link(incoming.ID, incoming.Revision, target.ID, target.Revision, "same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked := jobAt(t, s, incoming.Source)
	old := jobAt(t, s, target.Source)
	if err := s.PreviewChineseTitleConversion(context.Background(), linked.ID, linked.Revision, "", false); err == nil {
		t.Fatal("linked review accepted conversion")
	}
	linked = jobAt(t, s, incoming.Source)
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatalf("refused preview blocked link cancellation: %v", err)
	}
}

func TestChineseTitlePreviewRefusesWhenWorkSlotsAreFull(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	defer func() {
		for len(s.slots) > 0 {
			<-s.slots
		}
	}()
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "language evidence", true); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatalf("full work slots accepted conversion: %v", err)
	}
	got := jobAt(t, s, j.Source)
	if got.ChineseTitlePreview != nil || got.ChineseTitleRequest != nil || got.Approved.Value("TITLE") != "繁體中文" {
		t.Fatal("refused preview left actionable or changed state")
	}
}

func TestChineseTitleNewFailedRequestSupersedesInFlightPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewChineseTitleConversion(ctx, j.ID, j.Revision, "Earlier evidence", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("first preview did not start")
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "", false); err == nil {
		t.Fatal("new invalid preview succeeded")
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded preview was saved")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("first preview did not finish")
	}
	got := jobAt(t, s, j.Source)
	if got.ChineseTitlePreview != nil || got.ChineseTitleRequest != nil || got.Approved.Value("TITLE") != "繁體中文" {
		t.Fatal("failed requests left actionable or changed state")
	}
}

func TestChineseTitlePreviewStaleRevision(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := linkPair(t, s)
	j.Approved.Tags["TITLE"] = []string{"繁體中文"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewChineseTitleConversion(context.Background(), j.ID, j.Revision, "Title is Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	old := j.Revision
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyChineseTitleConversion(j.ID, old, true, true); err == nil {
		t.Fatal("accepted stale preview")
	}
	j = jobAt(t, s, j.Source)
	if j.ChineseTitlePreview != nil || j.Approved.Value("TITLE") != "繁體中文" {
		t.Fatal("stale preview was retained or applied")
	}
}
