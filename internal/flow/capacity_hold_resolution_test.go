package flow

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestCapacityHoldResolutionRefusesOverCapacityRecovery(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State, j.Message, j.Warning = "active", "", ""
	body, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	j.Warning = strings.Repeat("x", MaxInitialRecordBytes-len(body))
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(body)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	review, err := s.CapacityHoldReview(j.ID)
	if err != nil || !strings.Contains(review.Cause, "safe stored-size limit") {
		t.Fatalf("startup must hold the over-capacity recovery: %v, %v", review, err)
	}
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, "Reviewed the failed startup recovery.", true); err == nil || !strings.Contains(err.Error(), "safe stored-size limit") {
		t.Fatalf("recovery still exceeds capacity and must remain held: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
}

func TestCapacityHoldResolutionChecksOwnedOutput(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const path, saved = "library/synthetic.m4a", "synthetic owned copy"
	j := Job{Source: "synthetic.flac", State: "published", Owned: []OwnedFile{{Path: path, Hash: editionBodyDigest(saved)}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	failure := checkOwned(s.output, j.Owned)
	if failure == nil {
		t.Fatal("fixture must have missing output")
	}
	if err := s.holdCurrentEditionCapacity(j, raw, editionHoldReason(ErrEditionRecipientCapacity, failure)); err != nil {
		t.Fatal(err)
	}
	review, err := s.CapacityHoldReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	const rationale = "Restored the exact owned copy after review."
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, rationale, true); err == nil || !strings.Contains(err.Error(), "the saved output still needs attention") {
		t.Fatalf("missing output did not block release: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if err := s.output.MkdirAll("library", 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.output.WriteFile(path, []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	if restart, err := s.ReleaseCapacityHold(j.ID, review.Token, rationale, true); err != nil || restart {
		t.Fatalf("restored output: restart=%v err=%v", restart, err)
	}
	assertCapacityHold(t, s, j.ID, false)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("release rewrote the job")
	}
	events, err := s.History(j.ID)
	if err != nil || len(events) != 3 || !strings.Contains(events[2].Message, rationale) || !strings.Contains(events[2].Message, review.Cause) {
		t.Fatalf("History must keep the hold and its resolution: %v, %v", events, err)
	}
}

func TestCapacityHoldResolutionKeepsExactJournalAndFiles(t *testing.T) {
	s, reopen, j := recoveryFixture(t, true)
	defer func() { s.Close() }()
	j.State = "active"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(recoveryBody(t, s, j.ID), `"Pending":{`, `"Pending": { `, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.holdCurrentEditionCapacity(j, raw, errors.New("Synthetic rejected update exceeded capacity")); err != nil {
		t.Fatal(err)
	}
	review, err := s.CapacityHoldReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_release_history BEFORE INSERT ON history
		WHEN NEW.message LIKE 'Capacity hold released%' BEGIN SELECT raise(ABORT, 'synthetic History failure'); END`); err != nil {
		t.Fatal(err)
	}
	const note = "Reviewed the prior failure and the retained journal."
	stage := j.Pending.New[0].Stage
	if err := s.output.Rename(stage, stage+".moved"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, note, true); err == nil || !strings.Contains(err.Error(), "the saved journal still needs review") {
		t.Fatalf("missing journal stage did not block release: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if err := s.output.Rename(stage+".moved", stage); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, note, true); err == nil || !strings.Contains(err.Error(), "synthetic History failure") {
		t.Fatalf("expected History failure: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if _, err := s.db.Exec("DROP TRIGGER reject_release_history"); err != nil {
		t.Fatal(err)
	}
	if restart, err := s.ReleaseCapacityHold(j.ID, review.Token, note, true); err != nil || !restart {
		t.Fatalf("interrupted active job: restart=%v err=%v", restart, err)
	}
	assertCapacityHold(t, s, j.ID, false)
	if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(recoveryFiles(t, s), files) {
		t.Fatal("release changed the saved job or a media file")
	}
	s.Close()
	s = reopen()
	got, err := s.Get(j.ID)
	if err != nil || got.State != "queued" || !reflect.DeepEqual(got.Pending, j.Pending) || got.ApprovedSourceHash != j.ApprovedSourceHash || !strings.Contains(recoveryBody(t, s, j.ID), `"Pending":{ `) {
		t.Fatalf("normal startup recovery must retain the journal and source binding: state=%q err=%v", got.State, err)
	}
}

func TestCapacityHoldResolutionRefusesConcurrentChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "synthetic.flac", State: "review"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	cause := errors.New("Synthetic capacity hold")
	if err := s.holdCurrentEditionCapacity(j, raw, cause); err != nil {
		t.Fatal(err)
	}
	review, err := s.CapacityHoldReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(raw, `"Message":""`, `"Message":"Changed by another writer"`, 1)
	if changed == raw {
		t.Fatal("fixture must change the body without changing the revision")
	}
	digest := editionBodyDigest(changed)
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		tx, err := other.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE edition_capacity_holds SET body_hash=? WHERE job=?", digest, j.ID); err != nil {
			return err
		}
		return tx.Commit()
	}})
	original := s.db
	s.db = wrapped
	defer original.Close()
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, "Reviewed the original hold.", true); err == nil || !strings.Contains(err.Error(), "saved hold changed") {
		t.Fatalf("stale release was not refused: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, changed, digest, cause.Error())
}
