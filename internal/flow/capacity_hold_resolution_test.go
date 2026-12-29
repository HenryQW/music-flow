package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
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

func TestCapacityHoldResolutionRefusesOverCapacityReservation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = identityApprove(t, s, chooseEdition(t, s, j), false)
	j.Attempt = 9
	j.Warning = ""
	recovery := j
	recovery.State = "queued"
	recovery.Message = "Recovered after interruption; saved approval is unchanged."
	body, err := json.Marshal(jobForSave(recovery))
	if err != nil {
		t.Fatal(err)
	}
	// The first requeue fits. Reserving attempt 10 must also leave room for
	// another restart, which adds one byte to that same recovery record.
	j.State, j.Message = "active", ""
	j.Warning = strings.Repeat("x", MaxInitialRecordBytes-len(body))
	body, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(body)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.holdCurrentEditionCapacity(j, raw, ErrEditionRecipientCapacity); err != nil {
		t.Fatal(err)
	}
	review, err := s.CapacityHoldReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject_startup_requeue BEFORE UPDATE OF body ON jobs
		WHEN json_extract(NEW.body, '$.Message') = 'Recovered after interruption; saved approval is unchanged.'
		BEGIN SELECT raise(ABORT, 'synthetic requeue failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, "Reviewed the interrupted attempt.", true); err == nil || !strings.Contains(err.Error(), "synthetic requeue failure") {
		t.Fatalf("release must trial the startup requeue: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if _, err := s.db.Exec("DROP TRIGGER reject_startup_requeue"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, "Reviewed the interrupted attempt.", true); err == nil || !strings.Contains(err.Error(), "safe stored-size limit") {
		t.Fatalf("reservation must fit before release: %v", err)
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
	s, reopen, j := retryFixture(t, true)
	defer func() { s.Close() }()
	j.State = "active"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(recoveryBody(t, s, j.ID), `"Pending":{`, `"Pending": { `, 1)
	pending := pendingJSON(t, raw)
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
	audio := j.Pending.New[0]
	if err := move(s.output, audio.Stage, audio.Path, unix.RENAME_EXCHANGE); err != nil {
		t.Fatal(err)
	}
	exchanged := recoveryFiles(t, s)
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, note, true); err == nil || !strings.Contains(err.Error(), "the saved journal still needs review") {
		t.Fatalf("exchanged journal did not block release: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if !reflect.DeepEqual(recoveryFiles(t, s), exchanged) {
		t.Fatal("refusal changed files after an exchange")
	}
	if err := move(s.output, audio.Stage, audio.Path, unix.RENAME_EXCHANGE); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReleaseCapacityHold(j.ID, review.Token, note, true); err == nil || !strings.Contains(err.Error(), "synthetic History failure") {
		t.Fatalf("expected History failure: %v", err)
	}
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if _, err := s.db.Exec("DROP TRIGGER reject_release_history"); err != nil {
		t.Fatal(err)
	}
	beforeRelease, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if restart, err := s.ReleaseCapacityHold(j.ID, review.Token, note, true); err != nil || !restart {
		t.Fatalf("interrupted active job: restart=%v err=%v", restart, err)
	}
	assertCapacityHold(t, s, j.ID, false)
	if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(recoveryFiles(t, s), files) {
		t.Fatal("release changed the saved job or a media file")
	}
	afterRelease, err := s.History(j.ID)
	if err != nil || len(afterRelease) != len(beforeRelease)+1 || !reflect.DeepEqual(afterRelease[:len(beforeRelease)], beforeRelease) || !strings.Contains(afterRelease[len(beforeRelease)].Message, note) {
		t.Fatalf("release must record only the administrator's decision: %v, %v", afterRelease, err)
	}
	if err := s.input.WriteFile(j.Source, []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	files = recoveryFiles(t, s)
	s.Close()
	s = reopen()
	got, err := s.Get(j.ID)
	if err != nil || got.State != "queued" || !reflect.DeepEqual(got.Pending, j.Pending) || got.ApprovedSourceHash != j.ApprovedSourceHash || pendingJSON(t, recoveryBody(t, s, j.ID)) != pending {
		t.Fatalf("normal startup recovery must retain the journal and source binding: state=%q err=%v", got.State, err)
	}
	got = runJob(t, s)
	if got.State != "held" || !strings.Contains(got.Message, "approved source changed") || !reflect.DeepEqual(got.Pending, j.Pending) || pendingJSON(t, recoveryBody(t, s, j.ID)) != pending || !reflect.DeepEqual(recoveryFiles(t, s), files) {
		t.Fatalf("changed source must retain the journal and files: state=%q, message=%q", got.State, got.Message)
	}
}

func TestCapacityHoldResolutionRefusesUnknownJournalField(t *testing.T) {
	s, _, j := retryFixture(t, true)
	defer s.Close()
	j.State = "active"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Pending.FutureField', 1) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if err := s.holdCurrentEditionCapacity(j, raw, errors.New("Synthetic rejected update exceeded capacity")); err != nil {
		t.Fatal(err)
	}
	review, err := s.CapacityHoldReview(j.ID)
	var final CapacityHoldRefusal
	if !errors.As(err, &final) || !final.Final || review.Token == "" {
		t.Fatalf("the review does not say that no release can work: %+v %v", review, err)
	}
	before, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	restart, err := s.ReleaseCapacityHold(j.ID, review.Token, "Reviewed the saved journal.", true)
	assertHeldEvidence(t, s, j.ID, raw, review.Digest, review.Cause)
	if after, err := s.History(j.ID); err != nil || !reflect.DeepEqual(after, before) {
		t.Fatalf("refusal changed History: %v, %v", after, err)
	}
	if !reflect.DeepEqual(recoveryFiles(t, s), files) {
		t.Fatal("refusal changed media files")
	}
	var refusal CapacityHoldRefusal
	if restart || !errors.Is(err, errUnsupportedPendingJournal) || !errors.As(err, &refusal) || refusal.Reason != "the saved journal still needs review" {
		t.Fatalf("expected a journal-specific release refusal: restart=%v err=%v", restart, err)
	}
}

// These refusals depend only on the saved bytes, so no release can work.
func TestCapacityHoldReviewFinalForUnusableJournal(t *testing.T) {
	for name, path := range map[string]string{"other owned files": "$.Owned", "no source approval": "$.ApprovedSourceHash"} {
		t.Run(name, func(t *testing.T) {
			s, _, j := retryFixture(t, true)
			defer s.Close()
			if _, err := s.db.Exec("UPDATE jobs SET body=json_remove(body, ?) WHERE id=?", path, j.ID); err != nil {
				t.Fatal(err)
			}
			if err := s.holdCurrentEditionCapacity(j, recoveryBody(t, s, j.ID), errors.New("Synthetic rejected update exceeded capacity")); err != nil {
				t.Fatal(err)
			}
			review, err := s.CapacityHoldReview(j.ID)
			var refusal CapacityHoldRefusal
			if review.Token == "" || !errors.As(err, &refusal) || !refusal.Final {
				t.Fatalf("the review offers a release: %v", err)
			}
		})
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

func TestCapacityHoldResolutionExcludesCompetingWriter(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "synthetic.flac", State: "review"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if err := s.holdCurrentEditionCapacity(j, raw, ErrEditionRecipientCapacity); err != nil {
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
	other.SetMaxOpenConns(1)
	if _, err := other.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	attempted := false
	var writeErr error
	original := s.db
	defer original.Close()
	s.db = sql.OpenDB(capacityHoldQueryConnector{Connector: base, beforeReview: func() {
		attempted = true
		_, writeErr = other.Exec("UPDATE jobs SET body=json_set(body,'$.Message','Competing change') WHERE id=?", j.ID)
	}})
	_, err = s.ReleaseCapacityHold(j.ID, review.Token, "Reviewed the held job.", true)
	var busy *sqlite.Error
	if !attempted || !errors.As(writeErr, &busy) || busy.Code() != sqlite3.SQLITE_BUSY {
		t.Fatalf("competing write must be blocked during review: attempted=%t, write=%v, release=%v", attempted, writeErr, err)
	}
	if err != nil || recoveryBody(t, s, j.ID) != raw {
		t.Fatalf("release must keep the original job: %v", err)
	}
	assertCapacityHold(t, s, j.ID, false)
}

type capacityHoldQueryConnector struct {
	driver.Connector
	beforeReview func()
}

func (c capacityHoldQueryConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return capacityHoldQueryConn{albumGapSQLiteConn: conn.(albumGapSQLiteConn), beforeReview: c.beforeReview}, nil
}

type capacityHoldQueryConn struct {
	albumGapSQLiteConn
	beforeReview func()
}

func (c capacityHoldQueryConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	// The review query runs after release acquires the writer lock.
	if strings.Contains(query, "COALESCE((SELECT max(id) FROM history") {
		c.beforeReview()
	}
	return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
}
