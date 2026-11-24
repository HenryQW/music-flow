package flow

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestPublishedChineseGenrePublicationAndHistory(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	genres := []string{"First", "搖滾", "Other"}
	if err := taglib.WriteTags(src, map[string][]string{"GENRE": genres}, 0); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic same recording and edition", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	prior := TrackCorrection{Before: []string{"Earlier"}, Values: slices.Clone(genres), Source: j.Source, SourceHash: j.SourceHash, Note: "Prior genre rationale", At: time.Now().UTC()}
	j.TrackCorrections = map[string]TrackCorrection{"GENRE": prior}
	if j.FieldSources == nil {
		j.FieldSources = map[string]string{}
	}
	j.FieldSources["GENRE"] = "manual"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "", true); err == nil {
		t.Fatal("missing language evidence accepted")
	}
	j = mustJob(t, s)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Chinese\x00 evidence", true); err == nil {
		t.Fatal("null language evidence accepted")
	}
	j = mustJob(t, s)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "The selected genre is Chinese", false); err == nil {
		t.Fatal("missing language consent accepted")
	}
	j = mustJob(t, s)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "The selected genre is Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision-1, true, true); err == nil {
		t.Fatal("stale preview accepted")
	}
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, false, true); err == nil {
		t.Fatal("missing identity consent accepted")
	}
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, false); err == nil {
		t.Fatal("missing replacement consent accepted")
	}
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	want := []string{"First", "摇滚", "Other"}
	got, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !slices.Equal(got.Tags["GENRE"], want) {
		t.Fatalf("published genres %q: %v", got.Tags["GENRE"], err)
	}
	if after, err := os.ReadFile(src); err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal("source changed", err)
	}
	if len(j.PublishedChineseGenreHistory) != 1 || !reflect.DeepEqual(j.PublishedChineseGenreHistory[0].PriorCorrection, &prior) || j.PublishedChineseGenreHistory[0].PriorFieldSource != "manual" {
		t.Fatal("prior genre evidence missing")
	}
	history := slices.Clone(j.PublishedChineseGenreHistory)
	if err := s.CorrectTrack(j.ID, j.Revision, map[string][]string{"GENRE": {"Later"}}, "Later descriptive rationale", true, true); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if !reflect.DeepEqual(j.PublishedChineseGenreHistory, history) {
		t.Fatal("restart or later correction lost conversion evidence")
	}
}

func genreConversionFixture(t *testing.T) (*Store, Job, Job) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(func() { s.Close() })
	incoming, j := linkPair(t, s)
	j.Approved.Tags["GENRE"] = []string{"Other", "搖滾"}
	j.FieldSources["GENRE"] = "manual"
	j.TrackCorrections = map[string]TrackCorrection{"GENRE": {Before: []string{"Earlier"}, Values: []string{"Other", "搖滾"}, Source: j.Source, SourceHash: j.SourceHash, Note: "Prior genre rationale", At: time.Now().UTC()}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	return s, incoming, j
}

func TestPublishedChineseGenreLinkAndStaleSource(t *testing.T) {
	s, incoming, j := genreConversionFixture(t)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Written Chinese language evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	sourcePath := filepath.Join(s.InputPath, j.Source)
	original, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sourcePath, append(slices.Clone(original), 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err == nil {
		t.Fatal("changed source accepted")
	}
	if err := os.WriteFile(sourcePath, original, 0600); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(s.OutputPath, j.Owned[0].Path)
	output, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outputPath, append(slices.Clone(output), 'x'), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err == nil {
		t.Fatal("changed owned output accepted")
	}
	if err := os.WriteFile(outputPath, output, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	history := slices.Clone(j.PublishedChineseGenreHistory)
	j.State = "published" // Synthetic output fixture; publication is covered separately.
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Link(incoming.ID, incoming.Revision, j.ID, j.Revision, "Same recording and edition"); err != nil {
		t.Fatal(err)
	}
	incoming, j = jobAt(t, s, incoming.Source), jobAt(t, s, j.Source)
	if !reflect.DeepEqual(incoming.PublishedChineseGenreHistory, history) || !reflect.DeepEqual(j.PublishedChineseGenreHistory, history) {
		t.Fatal("link lost conversion evidence")
	}
	if err := s.CancelLink(incoming.ID, incoming.Revision, j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming, j = jobAt(t, s, incoming.Source), jobAt(t, s, j.Source)
	if len(incoming.PublishedChineseGenreHistory) != 0 || !reflect.DeepEqual(j.PublishedChineseGenreHistory, history) {
		t.Fatal("cancellation lost evidence")
	}
}

func TestPublishedChineseGenreLinkRefusesIncomingCorrection(t *testing.T) {
	s, incoming, old := genreConversionFixture(t)
	prior := TrackCorrection{Before: []string{"Before"}, Values: []string{"搖滾"}, Source: incoming.Source, SourceHash: incoming.SourceHash, Note: "Earlier evidence", At: time.Now().UTC()}
	incoming.TrackCorrections = map[string]TrackCorrection{"GENRE": prior}
	if err := s.save(&incoming); err != nil {
		t.Fatal(err)
	}
	incoming = jobAt(t, s, incoming.Source)
	if err := s.Link(incoming.ID, incoming.Revision, old.ID, old.Revision, "Same recording and edition"); err == nil {
		t.Fatal("link discarded incoming correction")
	}
	incoming = jobAt(t, s, incoming.Source)
	if !reflect.DeepEqual(incoming.TrackCorrections["GENRE"], prior) {
		t.Fatal("refusal changed prior correction")
	}
}

func TestPublishedChineseGenreProtectsRawEvidence(t *testing.T) {
	for _, kind := range []string{"unknown", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j := genreConversionFixture(t)
			if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Chinese evidence", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			withoutHistory := j
			withoutHistory.PublishedChineseGenreHistory = nil
			if err := s.save(&withoutHistory); err == nil {
				t.Fatal("conversion evidence was discarded")
			}
			var raw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			needle := `"PriorFieldSource":"manual"`
			replacement := needle + `,"FutureEvidence":"keep"`
			if kind == "duplicate" {
				replacement = needle + `,"priorfieldsource":"other"`
			}
			changed := strings.Replace(raw, needle, replacement, 1)
			if changed == raw {
				t.Fatal("evidence marker absent")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
				t.Fatal(err)
			}
			j.Message = "unrelated change"
			if err := s.save(&j); err == nil {
				t.Fatal("saved over unsupported evidence")
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != changed {
				t.Fatal("raw evidence changed", err)
			}
		})
	}
}

func TestPublishedChineseGenreRejectsProtectedFields(t *testing.T) {
	for _, condition := range []string{"alias", "correction-alias", "designation", "queued"} {
		t.Run(condition, func(t *testing.T) {
			s, _, j := genreConversionFixture(t)
			switch condition {
			case "alias":
				j.Approved.Tags["genre"] = []string{"ambiguous"}
			case "correction-alias":
				j.TrackCorrections = map[string]TrackCorrection{"genre": {Before: []string{"Earlier"}, Values: []string{"Prior"}, Note: "Prior evidence"}}
			case "designation":
				j.Approved.Designated = map[string]string{"GENRE": "uncertain"}
			case "queued":
				j.State = "queued"
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Chinese language evidence", true); err == nil {
				t.Fatal("protected state accepted")
			}
		})
	}
}
