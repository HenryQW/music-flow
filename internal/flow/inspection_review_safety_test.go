package flow

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestInspectionNativePeerDuplicateCannotAuthorize(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := identityApprove(t, s, saveRecordingIdentity(t, s, recordingIdentityReview(t, s)), false)
	peer.State = "published"
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	recipient := identityApprovalReview(t, s, "recipient.flac", mbReleaseID, 2)
	if err := s.Join([]int64{peer.ID, recipient.ID}, revisions(peer, recipient), true, "Independent exact release membership consent"); err != nil {
		t.Fatal(err)
	}
	peer, recipient = jobAt(t, s, peer.Source), jobAt(t, s, recipient.Source)
	if peer.AcceptedRecordingIdentity == nil || peer.AcceptedRecordingIdentity.Inspection.Preview.Native == nil {
		t.Fatal("missing native peer evidence")
	}
	raw := recoveryBody(t, s, peer.ID)
	corrupt := raw[:len(raw)-1] + `,"AcceptedRecordingIdentity":null}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", corrupt, peer.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.recordingIdentityRelease(recipient, peer.AcceptedRecordingIdentity.Binding); !errors.Is(err, ErrEditionUnsupported) {
		t.Errorf("peer identity evidence was ignored: %v", err)
	}
	if err := s.Approve(recipient.ID, recipient.Revision, shownMetadata(recipient), "Independent processing review", false, false, false, true, recipient.Profile); !errors.Is(err, ErrEditionUnsupported) {
		t.Errorf("peer approval evidence was ignored: %v", err)
	}
	if got := recoveryBody(t, s, peer.ID); got != corrupt {
		t.Fatal("peer evidence was rewritten")
	}
}

func TestInspectionNativeFrozenSupplierUnknownEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := identityApprove(t, s, saveRecordingIdentity(t, s, recordingIdentityReview(t, s)), false)
	peer.State = "published"
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	recipient := identityApprovalReview(t, s, "recipient.flac", mbReleaseID, 2)
	recipient.RecordingSearch = nil
	if err := s.save(&recipient); err != nil {
		t.Fatal(err)
	}
	if err := s.Join([]int64{peer.ID, recipient.ID}, revisions(peer, recipient), true, "Independent exact release membership consent"); err != nil {
		t.Fatal(err)
	}
	recipient = chooseEdition(t, s, jobAt(t, s, recipient.Source))
	recipient = prepareInitial(t, s, recipient, initialInput(recipient))
	number, err := s.PreviewInitial(revisions(recipient))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.initialPreview(); err != nil {
		t.Fatal("valid frozen supplier was rejected", err)
	}
	var body string
	if err = s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", number).Scan(&body); err != nil {
		t.Fatal(err)
	}
	var preview map[string]any
	if err = json.Unmarshal([]byte(body), &preview); err != nil {
		t.Fatal(err)
	}
	members := preview["Members"].([]any)
	after := members[0].(map[string]any)["After"].(map[string]any)
	reuse := after["AcceptedEditionReuse"].(map[string]any)
	supplier := reuse["Authority"].(map[string]any)["Suppliers"].([]any)[0].(map[string]any)
	identity := supplier["Identity"].(map[string]any)
	if !strings.Contains(string(mustJSON(t, identity)), `"Native"`) {
		t.Fatal("missing original supplier inspection")
	}
	supplier["FutureEvidence"] = "must survive"
	corrupt := mustJSON(t, preview)
	if _, err = s.db.Exec("UPDATE initial_previews SET body=? WHERE id=?", string(corrupt), number); err != nil {
		t.Fatal(err)
	}
	if _, err = s.initialPreview(); !errors.Is(err, ErrEditionUnsupported) {
		t.Fatalf("unsupported frozen supplier evidence was accepted: %v", err)
	}
	var got string
	if err = s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", number).Scan(&got); err != nil || got != string(corrupt) {
		t.Fatal("frozen evidence changed", err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestInspectionNativeEarlyDecodeErrorKeepsQueueAvailable(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "synthetic.flac", State: "queued"}
	other := Job{Source: "other.flac", State: "queued"}
	if err := s.save(&j, &other); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "RecordingSearch")
	body := mustJSON(t, fields)
	raw := `{"RecordingSearch":{"Selected":{"Result":42}},` + strings.TrimPrefix(string(body), "{")
	decoded, err := decodeJob(j.ID, raw)
	if !errors.Is(err, ErrEditionUnsupported) || decoded.ID != j.ID {
		t.Fatalf("malformed fixture did not preserve its ID: %d %v", decoded.ID, err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if err := checkNoEditionHold(s.db, j.ID); err == nil {
		t.Fatal("malformed record was not held")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("unrelated work was removed from the queue")
	}
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("held record was rewritten")
	}
}
