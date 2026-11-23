package flow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func artistFixture(t *testing.T) (*Store, Job, Job) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(func() { s.Close() })
	incoming, j := linkPair(t, s)
	j.Approved.Tags["ARTIST"] = []string{"First", "繁體中文", "第三", "First"}
	j.FieldSources["ARTIST"] = "manual"
	j.TrackCorrections = map[string]TrackCorrection{"ARTIST": {Before: []string{"Earlier"}, Values: slices.Clone(j.Approved.Tags["ARTIST"]), Note: "Earlier independent credit evidence"}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return s, incoming, j
}

func TestChineseArtistConversionPreservesValuesAndHistory(t *testing.T) {
	s, incoming, j := artistFixture(t)
	original := slices.Clone(j.Approved.Tags["ARTIST"])
	prior := j.TrackCorrections["ARTIST"]
	provider := *j.ITunesArtist
	for _, evidence := range []string{"", strings.Repeat("x", 2001), "Chinese\x00 evidence"} {
		if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, 1, evidence, true); err == nil {
			t.Fatal("accepted invalid evidence")
		}
		j = jobAt(t, s, j.Source)
	}
	if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, 1, "Booklet identifies this artist as Chinese", false); err == nil {
		t.Fatal("accepted without language confirmation")
	}
	j = jobAt(t, s, j.Source)
	if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, 1, "Booklet identifies this artist as Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	p := j.ChineseArtistPreview
	if p == nil || p.Index != 1 || !slices.Equal(p.Originals, original) || p.Original != original[1] || p.Converted != "繁体中文" || p.Source != j.Source || p.SourceHash != j.SourceHash || p.Revision != j.Revision || p.ExecutableSHA256 == "" || p.ConfigSHA256 == "" || p.PackageVersions == "" {
		t.Fatalf("invalid preview: %+v", p)
	}
	if err := s.ApplyChineseArtistConversion(j.ID, j.Revision, false, true); err == nil {
		t.Fatal("accepted without identity consent")
	}
	if err := s.ApplyChineseArtistConversion(j.ID, j.Revision, true, false); err == nil {
		t.Fatal("accepted without replacement consent")
	}
	if err := s.ApplyChineseArtistConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	want := []string{"First", "繁体中文", "第三", "First"}
	if j.State != "queued" || !slices.Equal(j.Approved.Tags["ARTIST"], want) || len(j.ChineseArtistHistory) != 1 || !reflect.DeepEqual(j.ChineseArtistHistory[0].PriorCorrection, &prior) || j.ChineseArtistHistory[0].PriorFieldSource != "manual" || !reflect.DeepEqual(j.ChineseArtistHistory[0].Preview, *p) || !reflect.DeepEqual(j.ITunesArtist, &provider) || j.TrackCorrections["ARTIST"].Note != "" || j.TrackCorrections["ARTIST"].ArtistConversion == nil {
		t.Fatal("conversion lost ordered values or prior decision")
	}
	j.State = "published" // Synthetic output fixture; no publication takes place.
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := j.CanPriorityArtistRefresh(); err == nil || !strings.Contains(err.Error(), "manual ARTIST") {
		t.Fatal("artist refresh did not protect converted manual value", err)
	}
	history := slices.Clone(j.ChineseArtistHistory)
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"ARTIST": {"Later credit"}}, "Later independent credit evidence", true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.ChineseArtistHistory, history) {
		t.Fatal("later correction erased conversion")
	}
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(incoming.ID, incoming.Revision, j.ID, j.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	incoming, j = jobAt(t, s, incoming.Source), jobAt(t, s, j.Source)
	if !reflect.DeepEqual(incoming.ChineseArtistHistory, history) || !reflect.DeepEqual(j.ChineseArtistHistory, history) {
		t.Fatal("link erased conversion")
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming, j = jobAt(t, s, incoming.Source), jobAt(t, s, j.Source)
	if len(incoming.ChineseArtistHistory) != 0 || !reflect.DeepEqual(j.ChineseArtistHistory, history) {
		t.Fatal("cancellation failed to restore histories")
	}
}

func TestChineseArtistConversionRejectsProtectedAndStale(t *testing.T) {
	for _, condition := range []string{"index", "classical", "classification", "alias", "designation", "stale"} {
		t.Run(condition, func(t *testing.T) {
			s, _, j := artistFixture(t)
			index := 1
			switch condition {
			case "index":
				index = 9
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
			case "classification":
				j.DraftClassification = &ClassificationDraft{}
			case "alias":
				j.Approved.Tags["artist"] = []string{"unresolved"}
			case "designation":
				j.Approved.Designated = map[string]string{"ARTIST": "uncertain"}
			case "stale":
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j.Revision--
			}
			if condition != "stale" && condition != "index" {
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, index, "Independent Chinese language evidence", true); err == nil {
				t.Fatal("accepted protected or stale conversion")
			}
			got := jobAt(t, s, j.Source)
			if got.ChineseArtistPreview != nil || got.ChineseArtistRequest != nil || !slices.Equal(got.Approved.Tags["ARTIST"], []string{"First", "繁體中文", "第三", "First"}) {
				t.Fatal("refusal changed approval")
			}
		})
	}
}

func TestChineseArtistPreviewRejectsConcurrentAndOversized(t *testing.T) {
	s, _, j := artistFixture(t)
	ctx := &blockedTitleContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() {
		result <- s.PreviewChineseArtistConversion(ctx, j.ID, j.Revision, 1, "Earlier Chinese evidence", true)
	}()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("preview did not start")
	}
	if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, 1, "", false); err == nil {
		t.Fatal("invalid competing preview accepted")
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded preview accepted")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("preview did not finish")
	}
	j = jobAt(t, s, j.Source)
	if j.ChineseArtistPreview != nil || j.ChineseArtistRequest != nil {
		t.Fatal("competing preview remained actionable")
	}
	b, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	j.Proposed.Tags["X_TEST_PADDING"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(b)-400)}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, 1, "Chinese language evidence", true); err == nil {
		t.Fatal("oversized preview accepted")
	}
	j = jobAt(t, s, j.Source)
	if j.ChineseArtistPreview != nil || j.ChineseArtistRequest != nil || j.State != "published" {
		t.Fatal("oversized preview changed approval")
	}
}

func TestChineseArtistApplyRejectsChangedFilesAndOversize(t *testing.T) {
	for _, condition := range []string{"source", "output", "stale", "oversize"} {
		t.Run(condition, func(t *testing.T) {
			s, _, j := artistFixture(t)
			if err := s.PreviewChineseArtistConversion(context.Background(), j.ID, j.Revision, 1, "Independent Chinese language evidence", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			rev := j.Revision
			switch condition {
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := s.output.WriteFile(j.Owned[0].Path, []byte("changed synthetic output"), 0600); err != nil {
					t.Fatal(err)
				}
			case "stale":
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			case "oversize":
				j.ChineseArtistPreview.Revision = j.Revision + 1
				b, err := json.Marshal(jobForSave(j))
				if err != nil {
					t.Fatal(err)
				}
				j.Proposed.Tags["X_TEST_PADDING"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(b)-600)}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				rev = j.Revision
			}
			before := jobAt(t, s, j.Source)
			if err := s.ApplyChineseArtistConversion(j.ID, rev, true, true); err == nil {
				t.Fatal("accepted unsafe conversion")
			}
			after := jobAt(t, s, j.Source)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("rejected conversion changed job")
			}
		})
	}
}
