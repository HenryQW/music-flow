package flow

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdoptCollisionPreservesExternalFiles(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	dest := filepath.Join(s.OutputPath, "library/Artist/Album/03 Track.m4a")
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("different audio"), 0600); err != nil {
		t.Fatal(err)
	}
	sidecar := strings.TrimSuffix(dest, ".m4a") + ".txt"
	if err := os.WriteFile(sidecar, []byte("different lyrics"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, metadata(), "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "held" || j.CollisionEvidence == nil {
		t.Fatalf("collision evidence missing: %+v", j)
	}
	if _, _, err := s.CollisionOutput(t.Context(), j.ID); err == nil {
		t.Fatal("different bytes offered for adoption")
	}
	if err := s.AdoptCollision(j.ID, j.Revision, j.CollisionEvidence.Path, j.CollisionEvidence.Hash, true); err == nil {
		t.Fatal("different bytes adopted")
	}
	// Holds from before collision evidence was added require a fresh attempt.
	j.CollisionEvidence = nil
	s.mu.Lock()
	err := s.save(&j)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CollisionOutput(t.Context(), j.ID); err == nil {
		t.Fatal("old hold offered for adoption")
	}
	if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.CollisionEvidence == nil {
		t.Fatal("retry did not create collision evidence")
	}
	matchingStage := func(hash string) []byte {
		t.Helper()
		var match []byte
		err := filepath.WalkDir(filepath.Join(s.OutputPath, ".staging"), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(s.OutputPath, p)
			if err != nil {
				return err
			}
			h, err := rootHash(s.output, rel)
			if err != nil {
				return err
			}
			if h == hash {
				match, err = os.ReadFile(p)
			}
			return err
		})
		if err != nil || match == nil {
			t.Fatalf("validated stage missing: %v", err)
		}
		return match
	}
	audio := matchingStage(j.CollisionEvidence.Hash)
	if err := os.WriteFile(dest, audio, 0600); err != nil {
		t.Fatal(err)
	}
	j, c, err := s.CollisionOutput(t.Context(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err := s.AdoptCollision(j.ID, j.Revision-1, c.Path, c.Current, true); err == nil {
		t.Fatal("stale revision accepted")
	}
	s.mu.Lock()
	s.processing[999] = processingStage{}
	s.mu.Unlock()
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, true); err == nil {
		t.Fatal("active worker accepted")
	}
	s.mu.Lock()
	delete(s.processing, 999)
	s.mu.Unlock()
	pending := Job{Source: "pending.flac", State: "held", Pending: &Journal{}}
	s.mu.Lock()
	err = s.save(&pending)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, true); err == nil {
		t.Fatal("pending journal accepted")
	}
	if _, err := s.db.Exec("DELETE FROM jobs WHERE id=?", pending.ID); err != nil {
		t.Fatal(err)
	}
	peer := Job{Source: "peer.flac", State: "published", Owned: []OwnedFile{{Path: c.Path, Hash: c.Current}}}
	s.mu.Lock()
	err = s.save(&peer)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, true); err == nil {
		t.Fatal("another track's output adopted")
	}
	if _, err := s.db.Exec("DELETE FROM jobs WHERE id=?", peer.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("changed after preview"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, true); err == nil {
		t.Fatal("stale file accepted")
	}
	if err := os.WriteFile(dest, audio, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if len(j.Owned) != 1 || !j.Owned[0].External || j.Owned[0].Hash != c.Current {
		t.Fatalf("adoption lost: %+v", j.Owned)
	}
	if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "held" || j.CollisionEvidence == nil || !strings.HasSuffix(j.CollisionEvidence.Path, ".txt") {
		t.Fatalf("sidecar collision: %+v", j)
	}
	if _, _, err := s.CollisionOutput(t.Context(), j.ID); err == nil {
		t.Fatal("different sidecar offered")
	}
	lyrics := matchingStage(j.CollisionEvidence.Hash)
	if err := os.WriteFile(sidecar, lyrics, 0600); err != nil {
		t.Fatal(err)
	}
	j, c, err = s.CollisionOutput(t.Context(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdoptCollision(j.ID, j.Revision, c.Path, c.Current, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatalf("retry: %s", j.Message)
	}
	if len(j.Owned) != 2 || !strings.HasSuffix(j.Owned[1].Path, ".txt") {
		t.Fatalf("sidecar missing: %+v", j.Owned)
	}
	if got, err := os.ReadFile(sidecar); err != nil || !bytes.Equal(got, lyrics) {
		t.Fatalf("sidecar changed: %v", err)
	}
}

func TestCollisionEvidenceBinding(t *testing.T) {
	m := metadata()
	j := Job{Revision: 4, State: "held", Source: "track.flac", SourceHash: strings.Repeat("a", 64), Approved: &m, Profile: 0, Message: "Publication check: unrelated output collision: library/track.m4a"}
	j.ApprovedSourceHash = j.SourceHash
	approval, err := collisionApprovalHash(j)
	if err != nil {
		t.Fatal(err)
	}
	j.CollisionEvidence = &CollisionEvidence{Path: "library/track.m4a", Hash: strings.Repeat("b", 64), Source: j.Source, SourceHash: j.SourceHash, Revision: j.Revision, Profile: j.Profile, ApprovalHash: approval}
	if _, err := collisionPath(j); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Job){
		"old hold": func(j *Job) { j.CollisionEvidence = nil },
		"revision": func(j *Job) { j.Revision++ },
		"source":   func(j *Job) { j.Source = "other.flac" },
		"approval": func(j *Job) { m := *j.Approved; m.Tags = map[string][]string{"TITLE": {"different"}}; j.Approved = &m },
		"profile":  func(j *Job) { j.Profile++ },
		"path":     func(j *Job) { j.Message = "Publication check: unrelated output collision: library/track.mp3" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := j
			change(&changed)
			if _, err := collisionPath(changed); err == nil {
				t.Fatal("stale evidence accepted")
			}
		})
	}
}

func TestCollisionDoesNotSaveEvidenceForProhibitedMetadata(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	dest := filepath.Join(s.OutputPath, "library/Artist/Album/03 Track.m4a")
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("collision"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, metadata(), "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	previous := inspectStaged
	inspectStaged = func(path string) (Metadata, error) {
		m, err := previous(path)
		if err == nil {
			m.Tags["ACOUSTID_FINGERPRINT"] = []string{"prohibited"}
		}
		return m, err
	}
	defer func() { inspectStaged = previous }()
	j = runJob(t, s)
	if j.State != "held" || j.CollisionEvidence != nil || !strings.Contains(j.Message, "fingerprint") {
		t.Fatalf("prohibited stage produced collision evidence: %s", j.Message)
	}
}
