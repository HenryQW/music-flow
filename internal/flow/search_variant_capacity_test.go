package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSearchVariantCapacityHoldRetainsStaging(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, src := lookupSource(t, s, f)
	before, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	j, _ = guidedSelection(t, s, j)
	if err = s.Approve(j.ID, j.Revision, metadata(), "Synthetic source and edition review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Selected == nil || j.Selected.SearchVariant == nil {
		t.Fatal("approval lost reviewed search provenance")
	}
	j.Message, j.Warning = "", ""
	active := jobForSave(j)
	active.Attempt++
	active.State = "active"
	active.Message = "Preparing and validating a private listening copy."
	b, err := json.Marshal(jobForSave(active))
	if err != nil {
		t.Fatal(err)
	}
	padding := MaxInitialRecordBytes - len(b) - 150
	if padding <= 0 {
		t.Fatal("fixture lacks room")
	}
	j.Warning = strings.Repeat("x", padding)
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("worker stopped rather than holding: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	entries, err := filepath.Glob(filepath.Join(s.OutputPath, ".staging", "job-*", "audio.m4a"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("staged audio missing: %v %v", entries, err)
	}
	raw := recoveryBody(t, s, j.ID)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart changed held job")
	}
	if _, err = os.Stat(entries[0]); err != nil {
		t.Fatal("restart removed staged audio", err)
	}
	if after, err := fileHash(src); err != nil || before != after {
		t.Fatal("source changed", err)
	}
	other := Job{Source: "independent.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("held search job blocked the queue: %v %v", ran, err)
	}
}

func TestSearchVariantCapacityHoldSkipsReservation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, _ = guidedSelection(t, s, j)
	if err := s.Approve(j.ID, j.Revision, metadata(), "Synthetic source and edition review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.Message, j.Warning = "", ""
	b, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	padding := MaxInitialRecordBytes - len(b) - 20
	if padding <= 0 {
		t.Fatal("fixture lacks room")
	}
	j.Warning = strings.Repeat("x", padding)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "independent.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("oversized reservation stopped the queue: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	raw := recoveryBody(t, s, j.ID)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart changed held reservation")
	}
}

func TestSearchVariantUnknownEvidenceIsHeld(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, _ = guidedSelection(t, s, j)
	if err := s.Approve(j.ID, j.Revision, metadata(), "Synthetic source and edition review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	raw = raw[:len(raw)-1] + `,"FutureEvidence":{"keep":"unknown"}}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	generation := s.JobsProgress().Generation
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("unknown search evidence reserved processing: %v %v", ran, err)
	}
	if s.JobsProgress().Generation == generation {
		t.Fatal("hold-only reservation did not signal a Jobs refresh")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("unknown search evidence was rewritten")
	}
	assertCapacityHold(t, s, j.ID, true)
}

func TestSearchVariantNativeOutputHoldKeepsOversizedBody(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := savedOutputOwner(t, s, 1)
	if err := s.output.WriteFile(j.Owned[0].Path, []byte("external synthetic edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Selected',json('{"SearchVariant":{"Revision":1}}'),'$.Warning','') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	message := fmt.Sprintf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", j.Owned[0].Path)
	var updated string
	if err := s.db.QueryRow(`SELECT json_set(?, '$.State', 'held', '$.Message', ?, '$.Revision', ?)`, raw, message, j.Revision+1).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	padding := MaxInitialRecordBytes - len(updated) + 1
	if padding <= 0 {
		t.Fatal("fixture lacks room")
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Warning',?) WHERE id=?`, strings.Repeat("x", padding), j.ID); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	raw, evidence := snapshotOutputEvidence(t, s, j)
	if len(raw) > MaxInitialRecordBytes {
		t.Fatal("fixture already exceeds the limit")
	}
	source, err := s.outputSourceCheck(t.Context(), j.Source)
	if err != nil || source.state != outputSourceAbsent {
		t.Fatal("synthetic source is not absent", source.state, err)
	}
	if err := s.holdAbsentOutput(t.Context(), j, raw, source, evidence); err != nil {
		t.Fatal(err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("oversized output hold rewrote the saved search evidence")
	}
	assertCapacityHold(t, s, j.ID, true)
}

func TestFirstSearchPreviewPreservesUnknownEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	j, _ := lookupSource(t, s, f)
	raw := recoveryBody(t, s, j.ID)
	raw = raw[:len(raw)-1] + `,"FutureEvidence":{"keep":"unknown"}}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	err := s.PreviewSearchVariant(t.Context(), j.ID, j.Revision, map[string]string{"TITLE": "繁體"}, SearchVariantRequest{Store: "HK", By: "artist", Direction: "t2s", Fields: map[string]SearchVariantField{"TITLE": {Chinese: true, Evidence: "Chinese title"}}})
	if err == nil || recoveryBody(t, s, j.ID) != raw {
		t.Fatalf("first search request rewrote unknown saved evidence: %v", err)
	}
}

func TestIncompatibleSearchEvidenceDoesNotBlockRestartOrQueue(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "synthetic.flac", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.SearchVariantPreview','future-format') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	other := Job{Source: "independent.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart rewrote incompatible search evidence")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("incompatible search evidence blocked the queue: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	found := false
	if err := s.VisitJobs(func(got Job, _ string) {
		if got.ID == j.ID {
			found = true
			if got.Source != j.Source || !got.CapacityHold {
				t.Fatal("incompatible record did not produce a safe placeholder")
			}
		}
	}); err != nil || !found {
		t.Fatal("held job was not visible", err)
	}
}

func TestSearchVariantUnicodeFoldKeepsUnknownEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	f := newFakeITunes(t)
	provenanceProvider(t, f)
	j, _ := lookupSource(t, s, f)
	j, _ = guidedSelection(t, s, j)
	j.Lookup, j.SearchAttempt, j.SearchVariantPreview = nil, nil, nil
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if !strings.Contains(raw, `"SearchVariant":`) {
		t.Fatal("fixture lacks selected search evidence")
	}
	raw = strings.ReplaceAll(raw, `"SearchVariant":`, `"ſearchVariant":`)
	raw = raw[:len(raw)-1] + `,"FutureEvidence":{"keep":"unknown"}}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	j, err := s.Get(j.ID)
	if err != nil || j.Selected == nil || j.Selected.SearchVariant == nil {
		t.Fatal("folded search evidence did not decode", err)
	}
	j.Selected = nil
	if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != raw {
		t.Fatalf("clearing search selection rewrote unknown saved evidence: %v", err)
	}
}

func TestIncompatibleNestedSearchEvidenceDoesNotBlockRestart(t *testing.T) {
	for _, path := range []string{"$.DateCorrectionHistory", "$.LinkPrior.Review.DateCorrectionHistory", "$.LinkPrior.Review.DateCorrection", "$.RecordingSearch.Selected.CoverArt", "$.RecordingSearch.Selected.CoverArt.Status", "$.LinkPrior.Review.RecordingSearch.Selected.CoverArt", "$.LRCLIBSearch", "$.LRCLIBSearch.Status", "$.LinkPrior.Review.LRCLIBSearch", "$.SearchAttempt", "$.SearchAttempt.Number", "$.SearchAttempt.Status", "$.SearchAttempt.At", "$.SearchVariantPreview.At", "$.SearchVariantPreview.At#number", "$.LinkPrior.Review.Lookup.Variant", "$.LinkPrior.Review.Lookup.Variant.At", "$.LinkPrior.Review.Selected.SearchVariant.At", "$.LinkPrior.Review.SearchAttempt.At", "$.LinkPrior.Review.SearchAttempt.Variant", "$.SearchAttempt.VariantRelated"} {
		t.Run(path, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			value := any("future-format")
			if strings.HasSuffix(path, ".Status") || strings.HasSuffix(path, "#number") {
				value = 42
			}
			path = strings.TrimSuffix(path, "#number")
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,?,?) WHERE id=?`, path, value, j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			other := Job{Source: "independent.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("restart changed incompatible evidence")
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("incompatible search evidence blocked the queue: %v %v", ran, err)
			}
			assertCapacityHold(t, s, j.ID, true)
		})
	}
}

func TestSeparateSearchAttemptPreservesUnknownEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "synthetic.flac", State: "queued", SearchAttempt: &TextSearchAttempt{Separate: true, Status: "failed"}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.SearchAttempt.Future',json_object('keep','unknown')) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	j, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != raw {
		t.Fatalf("typed save lost separate search evidence: %v", err)
	}
}
