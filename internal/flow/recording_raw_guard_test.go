package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRecordingRawEvidenceProtectsTypedSaves(t *testing.T) {
	cases := []struct {
		name, fragment string
	}{
		{"unknown selected inspection", `"RecordingSearch":{"Selected":{"Inspection":{"FutureEvidence":{"k":1,"k":2}}}}`},
		{"duplicate selected", `"RecordingSearch":{"Selected":{"Inspection":{"Status":"a","status":"b"}}}`},
		{"invalid unicode", `"RecordingSearch":{"Selected":{"Inspection":{"Failure":"\ud800"}}}`},
		{"date unknown", `"RecordingSearch":{"Selected":{"ReleaseDateObservation":{"FutureEvidence":1}}}`},
		{"date duplicate", `"RecordingSearch":{"Selected":{"ReleaseDateObservation":{"Status":"a","status":"b"}}}`},
		{"date invalid unicode", `"RecordingSearch":{"Selected":{"ReleaseDateObservation":{"Fields":[{"Value":"\ud800"}]}}}`},
		{"medium unknown", `"RecordingSearch":{"Selected":{"MediumFormatObservation":{"Media":[{"Format":{"FutureEvidence":1}}]}}}`},
		{"medium duplicate", `"RecordingSearch":{"Selected":{"MediumFormatObservation":{"Media":[{"Format":{"Status":"a","status":"b"}}]}}}`},
		{"medium invalid unicode", `"RecordingSearch":{"Selected":{"MediumFormatObservation":{"Media":[{"Format":{"Fields":[{"Value":"\ud800"}]}}]}}}`},
		{"prior medium unknown", `"LinkPrior":{"Review":{"RecordingSearch":{"Selected":{"MediumFormatObservation":{"Media":[{"Format":{"FutureEvidence":1}}]}}}}}`},
		{"prior review", `"LinkPrior":{"Review":{"RecordingSearch":{"FutureEvidence":1}}}`},
		{"accepted identity", `"AcceptedRecordingIdentity":{"FutureEvidence":1}`},
		{"accepted relationships", `"AcceptedRecordingRelationships":{"FutureEvidence":1}`},
		{"accepted album title", `"AcceptedAlbumTitle":{"FutureEvidence":1}`},
		{"overwritten recording", `"RecordingSearch":{"FutureEvidence":1},"recordingsearch":null`},
		{"folded recording key", `"Recordingſearch":{"FutureEvidence":1}`},
		{"overwritten linked review", `"LinkPrior":{"Review":{"RecordingSearch":{"FutureEvidence":1}},"review":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := Job{Source: "synthetic.flac", State: "review"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			raw = raw[:len(raw)-1] + "," + tc.fragment + "}"
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			// This proposed state clears all recording fields, as a rescan can.
			j.Message = "unrelated update"
			if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("save: %v", err)
			}
			if got := recoveryBody(t, s, j.ID); got != raw {
				t.Fatal("saved evidence changed")
			}
		})
	}
}

func TestRecordingQueueHoldsMalformedAndOversizedEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	var originals = map[int64]string{}
	for _, tc := range []struct{ state, fragment string }{
		{"queued", `"RecordingSearch":{"Selected":{"Inspection":{"Number":"wrong"}}}`},
		{"active", `"LinkPrior":{"Review":{"RecordingSearch":{"Selected":{"Inspection":{"Future":1}}}}}`},
		{"active", `"AcceptedRecordingIdentity":{"Future":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"}`},
	} {
		j := Job{Source: tc.state + string(rune('a'+len(originals))) + ".flac", State: tc.state}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		raw := recoveryBody(t, s, j.ID)
		raw = raw[:len(raw)-1] + "," + tc.fragment + "}"
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
			t.Fatal(err)
		}
		originals[j.ID] = raw
	}
	// A timestamp decoder can fail before it reaches the job identifier.
	early := Job{Source: "early.flac", State: "active"}
	if err := s.save(&early); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, early.ID)
	raw = `{"RecordingSearch":{"AttemptedAt":"invalid"},` + raw[1:]
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, early.ID); err != nil {
		t.Fatal(err)
	}
	originals[early.ID] = raw
	s.Close()
	s = reopen()
	// A malformed row arriving after startup must not block a later poll.
	late := Job{Source: "late.flac", State: "queued"}
	if err := s.save(&late); err != nil {
		t.Fatal(err)
	}
	raw = recoveryBody(t, s, late.ID)
	raw = raw[:len(raw)-1] + `,"AcceptedRecordingRelationships":{"Observation":"wrong"}}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, late.ID); err != nil {
		t.Fatal(err)
	}
	originals[late.ID] = raw
	other := Job{Source: "ordinary.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("ordinary job: ran=%v err=%v", ran, err)
	}
	if got, err := s.Get(other.ID); err != nil || got.State != "review" {
		t.Fatalf("ordinary job: %+v %v", got, err)
	}
	var lateMessage string
	if err := s.VisitJobs(func(j Job, _ string) {
		if j.ID == late.ID {
			lateMessage = j.Message
		}
	}); err != nil || !strings.Contains(lateMessage, "cannot unmarshal string") {
		t.Fatalf("malformed evidence hold lost its reason: %q %v", lateMessage, err)
	}
	for id, raw := range originals {
		assertCapacityHold(t, s, id, true)
		if recoveryBody(t, s, id) != raw {
			t.Fatal("restart or queue rewrote evidence")
		}
	}
}

func TestRecordingWorkerCapacityHoldAndUnrelatedMarkers(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "worker.flac", SourceHash: "synthetic", ApprovedSourceHash: "synthetic", Approved: &Metadata{}, State: "queued", RecordingSearch: &RecordingSearch{}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	worker, err := s.reserveJob()
	s.mu.Unlock()
	if err != nil || worker == nil || worker.State != "active" {
		t.Fatalf("reserve: %v", err)
	}
	before := recoveryBody(t, s, j.ID)
	worker.RecordingSearch = nil
	worker.Message = strings.Repeat("x", MaxInitialRecordBytes)
	s.mu.Lock()
	err = s.saveWorkerJob(worker, nil)
	s.mu.Unlock()
	if !errors.Is(err, errEditionCapacityHeld) {
		t.Fatalf("worker save: %v", err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("worker changed saved body")
	}

	ordinary := Job{Source: "ordinary.flac", State: "queued", Proposed: Metadata{Tags: map[string][]string{"RecordingSearch": {strings.Repeat("x", MaxInitialRecordBytes)}}}}
	if err = s.save(&ordinary); err != nil {
		t.Fatalf("unrelated metadata marker blocked: %v", err)
	}
	if err = s.update(func(tx *sql.Tx) error {
		return checkNativeEditionSize(tx, ordinary.ID, strings.Repeat("x", MaxInitialRecordBytes+1))
	}); err != nil {
		t.Fatalf("unrelated metadata marker blocked native write: %v", err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("ordinary job: ran=%v err=%v", ran, err)
	}
	if got, err := s.Get(ordinary.ID); err != nil || got.State != "review" {
		t.Fatalf("ordinary state: %+v %v", got, err)
	}
}

func TestRecordingNativeSizeGuard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "native.flac", State: "review", RecordingSearch: &RecordingSearch{}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	err := s.update(func(tx *sql.Tx) error {
		return checkNativeEditionSize(tx, j.ID, strings.Repeat("x", MaxInitialRecordBytes+1))
	})
	if !errors.Is(err, errSearchVariantCapacity) {
		t.Fatalf("native size: %v", err)
	}
	var saved Job
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &saved); err != nil || saved.RecordingSearch == nil {
		t.Fatal("saved evidence changed", err)
	}
}
