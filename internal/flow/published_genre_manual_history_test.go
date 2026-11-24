package flow

import (
	"context"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestPublishedChineseGenrePreservesRealManualCorrection(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": {"搖滾"}}, "First manual genre rationale", true, true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	prior := j.TrackCorrections["GENRE"]
	if prior.Note != "First manual genre rationale" || j.FieldSources["GENRE"] != "manual" {
		t.Fatal("manual correction was not saved")
	}
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 0, "The selected genre is Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || !slices.Equal(j.Approved.Tags["GENRE"], []string{"摇滚"}) {
		t.Fatal("conversion was not published", j.State, j.Message)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if len(j.PublishedChineseGenreHistory) != 1 || !reflect.DeepEqual(j.PublishedChineseGenreHistory[0].PriorCorrection, &prior) || j.PublishedChineseGenreHistory[0].PriorFieldSource != "manual" {
		t.Fatal("the prior manual correction did not survive restart")
	}
	if after, err := os.ReadFile(src); err != nil || !slices.Equal(after, before) {
		t.Fatal("source changed", err)
	}
}
