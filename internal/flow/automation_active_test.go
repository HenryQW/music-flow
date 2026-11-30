package flow

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAutomationActiveApprovalAndRollback(t *testing.T) {
	f := newDryRunFixture(t)
	s := f.s
	if _, err := s.SetAutomationPolicy(AutomationActive, 0, true); err != nil {
		t.Fatal(err)
	}
	if n, err := s.EvaluateAutomation(context.Background()); err != nil || n != 1 {
		t.Fatalf("first evaluation: %d %v", n, err)
	}
	if j := mustJob(t, s); j.State != "review" || j.Approved != nil {
		t.Fatal("first observation approved a track")
	}
	if _, err := s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER fail_automatic_audit BEFORE INSERT ON automation_applied BEGIN SELECT RAISE(ABORT, 'synthetic audit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EvaluateAutomation(context.Background()); err == nil {
		t.Fatal("audit failure accepted")
	}
	if j := mustJob(t, s); j.State != "review" || j.Approved != nil {
		t.Fatal("failed audit saved an approval")
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_automatic_audit"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.EvaluateAutomation(context.Background()); err != nil || n != 1 {
		t.Fatalf("approval: %d %v", n, err)
	}
	j := mustJob(t, s)
	if j.State != "queued" || j.Approved == nil || j.ApprovedSourceHash != j.SourceHash || !strings.Contains(j.ApprovalNote, "Automatic intake") || !strings.Contains(j.Message, "Automatic approval") || strings.Contains(j.Message, "administrator confirmed") {
		t.Fatalf("automatic approval: %+v", j)
	}
	if j.AutomaticIdentity == nil || j.AutomaticIdentity.Recording != mbRecording || j.AutomaticIdentity.Release != mbReleaseID || j.AutomaticIdentity.ReleaseTrack != mbTrack {
		t.Fatalf("lost evaluated identity: %+v", j.AutomaticIdentity)
	}
	audit, err := s.LatestAppliedIntake(t.Context(), j.ID)
	if err != nil || audit == nil || audit.SourceHash != j.SourceHash || len(audit.Results) != len(AutomationRules) || audit.JobRevision != j.Revision-1 {
		t.Fatalf("saved approval evidence: %+v %v", audit, err)
	}

	var applied, dry int
	if err := s.db.QueryRow("SELECT count(*) FROM automation_applied WHERE job=? AND policy_revision=1", j.ID).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM automation_dry_runs").Scan(&dry); err != nil {
		t.Fatal(err)
	}
	if applied != 1 || dry != 0 {
		t.Fatalf("applied=%d dry=%d", applied, dry)
	}
	history, err := s.History(j.ID)
	if err != nil || len(history) == 0 || !strings.Contains(history[len(history)-1].Message, "Automatic approval") {
		t.Fatalf("history: %+v %v", history, err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = mustJob(t, s)
	if err := s.ReopenWrongMatch(j.ID, j.Revision); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := j.rejectWrongMatchIdentity(&AcceptedRecordingIdentity{RecordingIdentityDraft: RecordingIdentityDraft{Binding: RecordingIdentityBinding{Recording: mbRecording, Release: mbReleaseID, ReleaseTrack: mbTrack}}}, j.Proposed); err == nil {
		t.Fatal("reopened automatic match accepted the rejected identity")
	}
	retained, err := s.LatestAppliedIntake(t.Context(), j.ID)
	if err != nil || retained == nil || retained.JobRevision != audit.JobRevision || retained.SourceHash != audit.SourceHash {
		t.Fatal("reopening lost original approval evidence", retained, err)
	}

}

func TestAutomationActiveRejectsMismatchedReleaseGroup(t *testing.T) {
	f := newDryRunFixture(t)
	if _, err := f.s.SetAutomationPolicy(AutomationActive, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
	f.mb.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "release-group": map[string]string{"id": otherGroup}})
		return true
	})
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, f.s)
	if j.State != "review" || j.Approved != nil {
		t.Fatal("mismatched release group was approved")
	}
	var outcome, results string
	if err := f.s.db.QueryRow("SELECT outcome,results FROM automation_active_runs WHERE job=?", j.ID).Scan(&outcome, &results); err != nil {
		t.Fatal(err)
	}
	if outcome != "review" || !strings.Contains(results, "does not match the MusicBrainz release") {
		t.Fatal(outcome, results)
	}
}

func TestAutomationActivePreservesManualNote(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	j.DraftNote = "A reviewer needs to confirm this identity"
	if err := f.s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.SetAutomationPolicy(AutomationActive, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, f.s)
	if j.State != "review" || j.Approved != nil || j.DraftNote != "A reviewer needs to confirm this identity" {
		t.Fatalf("manual note lost: %+v", j)
	}
}

func TestAutomationRejectsMissingEditionSource(t *testing.T) {
	f := newDryRunFixture(t)
	j := mustJob(t, f.s)
	var raw string
	if err := f.s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	peer := Job{ID: j.ID + 1, Source: "missing.flac", SourceHash: j.SourceHash, State: "review"}
	group := &automationGroup{members: []Job{j, peer}, raw: map[int64]string{j.ID: raw}}
	var approval *automationApproval
	err := f.s.checkAutomationApproval(t.Context(), j, Settings{}, 0, group, Evidence{}, j.AcoustID, time.Now(), &approval)
	if err == nil || !strings.Contains(err.Error(), "edition member missing.flac changed or is unreadable") {
		t.Fatalf("missing source accepted: %v", err)
	}
}

func TestAutomationActiveRejectsChangedReviewDuringEvidence(t *testing.T) {
	f := newDryRunFixture(t)
	if _, err := f.s.SetAutomationPolicy(AutomationActive, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, f.s)
	var saveErr error
	f.mb.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		j.DraftNote = "Reviewer changed the decision"
		saveErr = f.s.save(&j)
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "release-group": map[string]string{"id": queueGroup}})
		return true
	})
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	j = mustJob(t, f.s)
	if j.State != "review" || j.Approved != nil || j.DraftNote != "Reviewer changed the decision" {
		t.Fatalf("changed review was approved: %+v", j)
	}
}

func TestAutomationActiveRechecksLidarrBeforeApproval(t *testing.T) {
	f := newDryRunFixture(t)
	if _, err := f.s.SetAutomationPolicy(AutomationActive, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.db.Exec("UPDATE automation_source_witness SET first_seen=?", time.Now().UTC().Add(-11*time.Minute).Format(automationTime)); err != nil {
		t.Fatal(err)
	}
	f.lidarr.Store(0)
	server := changingLidarr(t, func(read int32) []queueItem {
		if read == 1 {
			return nil
		}
		return []queueItem{{"Resumed import", queueGroup}}
	}, f.lidarr)
	q, err := NewLidarrQueue(server.URL+"/lidarr/", lidarrKeyFile(t))
	if err != nil {
		t.Fatal(err)
	}
	f.s.LidarrQueue = q
	if _, err = f.s.EvaluateAutomation(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, f.s)
	if j.State != "review" || j.Approved != nil || f.lidarr.Load() != 2 {
		t.Fatalf("queue recheck: state %s, reads %d", j.State, f.lidarr.Load())
	}
	audit, err := f.s.LatestAppliedIntake(t.Context(), j.ID)
	if err != nil || audit != nil {
		t.Fatalf("unexpected approval: %+v %v", audit, err)
	}
}
