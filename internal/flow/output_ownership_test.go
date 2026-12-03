package flow

import (
	"os"
	"reflect"
	"testing"
)

func TestReleaseOutputOwnershipPreservesFiles(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, metadata(), "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || len(j.Owned) != 2 {
		t.Fatalf("publication: %+v", j)
	}
	files := append([]OwnedFile(nil), j.Owned...)
	if err := s.output.WriteFile(files[0].Path, []byte("external bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	j, checks, err := s.Outputs(t.Context(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := []string{checks[0].Current, checks[1].Current}
	if err := s.ReleaseOutputs(j.ID, j.Revision, seen, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err := s.ReleaseOutputs(j.ID, j.Revision-1, seen, true); err == nil {
		t.Fatal("stale revision accepted")
	}
	s.mu.Lock()
	s.processing[999] = processingStage{}
	s.mu.Unlock()
	if err := s.ReleaseOutputs(j.ID, j.Revision, seen, true); err == nil {
		t.Fatal("active worker accepted")
	}
	s.mu.Lock()
	delete(s.processing, 999)
	s.mu.Unlock()
	peer := Job{Source: "peer.flac", State: "held", Pending: &Journal{}}
	s.mu.Lock()
	err = s.save(&peer)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseOutputs(j.ID, j.Revision, seen, true); err == nil {
		t.Fatal("other journal accepted")
	}
	if _, err := s.db.Exec("DELETE FROM jobs WHERE id=?", peer.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.output.WriteFile(files[0].Path, []byte("new external bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseOutputs(j.ID, j.Revision, seen, true); err == nil {
		t.Fatal("stale output accepted")
	}
	_, checks, err = s.Outputs(t.Context(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen[0] = checks[0].Current
	if err := s.ReleaseOutputs(j.ID, j.Revision, seen, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if j.State != "held" || len(j.Owned) != 0 || len(j.OwnershipReleases) != 1 || !reflect.DeepEqual(j.OwnershipReleases[0].Files, checks) {
		t.Fatalf("release evidence: %+v", j.OwnershipReleases)
	}
	if data, err := s.output.ReadFile(files[0].Path); err != nil || string(data) != "new external bytes" {
		t.Fatalf("external bytes changed: %q %v", data, err)
	}
	if _, err := s.output.Stat(files[1].Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "held" {
		t.Fatalf("collision did not hold retry: %s %s", j.State, j.Message)
	}
	if data, err := s.output.ReadFile(files[0].Path); err != nil || string(data) != "new external bytes" {
		t.Fatalf("retry changed bytes: %q %v", data, err)
	}
	if _, err := s.output.Stat(files[1].Path); os.IsNotExist(err) {
		t.Fatal("sidecar removed")
	} else if err != nil {
		t.Fatal(err)
	}
}
