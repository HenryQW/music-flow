package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// twoJobs gives a journal owner and fresh approved work with a smaller row key
// and unrelated output paths.
func twoJobs(t *testing.T, ownerState string) (*Store, func() *Store, Job, Job) {
	t.Helper()
	s, reopen, owner := retryFixture(t, false)
	fresh := owner
	fresh.Pending, fresh.Retry = nil, nil
	if err := s.save(&fresh); err != nil {
		t.Fatal(err)
	}
	data, err := s.input.ReadFile(fresh.Source)
	if err != nil {
		t.Fatal(err)
	}
	owner.ID, owner.Source, owner.State, owner.PublishedStem = 0, "owner.m4a", ownerState, "library/owner"
	if err = s.input.WriteFile(owner.Source, data, 0600); err != nil {
		t.Fatal(err)
	}
	journal := *owner.Pending
	journal.New = append([]NewFile(nil), journal.New...)
	for i, f := range journal.New {
		journal.New[i].Path = "library/owner" + filepath.Ext(f.Path)
	}
	owner.Pending = &journal
	if err = s.save(&owner); err != nil {
		t.Fatal(err)
	}
	return s, reopen, owner, fresh
}

func requirePublicationWait(t *testing.T, s *Store, waiting, owner int64) {
	t.Helper()
	j, err := s.Get(waiting)
	if err != nil || j.State != "queued" || j.Pending != nil || len(j.Owned) != 0 {
		t.Fatalf("approved job did not wait in the queue: state=%s message=%q error=%v", j.State, j.Message, err)
	}
	if block, err := s.PublicationBlock(); err != nil || block == nil || block.JobID != owner {
		t.Fatalf("the wait does not name job %d: %+v %v", owner, block, err)
	}
}

func TestRestartFinishesJournalBeforeFreshWork(t *testing.T) {
	s, reopen, owner, fresh := twoJobs(t, "active")
	s.Close()
	s = reopen()
	defer s.Close()
	for range 3 {
		if _, err := s.ProcessOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{owner.ID, fresh.ID} {
		if j, err := s.Get(id); err != nil || j.State != "published" {
			t.Errorf("job %d after restart: %s: %s %v", id, j.State, j.Message, err)
		}
	}
}

func TestHeldJournalKeepsFreshWorkQueued(t *testing.T) {
	s, _, owner, fresh := twoJobs(t, "held")
	defer s.Close()
	unapproved := Job{Source: "unapproved.flac", State: "queued"}
	if err := s.save(&unapproved); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, fresh.ID)
	for range 3 {
		if _, err := s.ProcessOne(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Get(unapproved.ID); err != nil || got.State != "review" {
		t.Errorf("work that publishes nothing did not continue: %s %v", got.State, err)
	}
	if recoveryBody(t, s, fresh.ID) != before {
		got, err := s.Get(fresh.ID)
		t.Fatalf("fresh work changed while job %d holds a journal: %s: %s %v", owner.ID, got.State, got.Message, err)
	}
	owner.State = "queued"
	if err := s.save(&owner); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatalf("ran=%v err=%v", ran, err)
		}
	}
	if got, err := s.Get(fresh.ID); err != nil || got.State != "published" {
		t.Fatalf("fresh work did not continue after recovery: %s: %s %v", got.State, got.Message, err)
	}
}

func TestChangedHoldRecordDoesNotStopTheService(t *testing.T) {
	for name, change := range map[string]string{
		"job body": `UPDATE jobs SET body=json_set(body,'$.Message','edited') WHERE id=?`,
		"digest":   `UPDATE edition_capacity_holds SET body_hash='` + strings.Repeat("a", 64) + `' WHERE job=?`,
		"damaged":  `UPDATE edition_capacity_holds SET body_hash='invalid' WHERE job=?`,
		"cause":    `UPDATE edition_capacity_holds SET cause=CAST(x'ff' AS TEXT) WHERE job=?`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer func() { s.Close() }()
			putSource(t, s, "A/Album/01 A.m4a", releaseTags("1/1", "1/1", "A"))
			putSource(t, s, "B/Album/01 B.m4a", releaseTags("1/1", "1/1", "B"))
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			a, b := jobAt(t, s, "A/Album/01 A.m4a"), jobAt(t, s, "B/Album/01 B.m4a")
			if err := s.Approve(b.ID, b.Revision, b.Proposed, "Release material", false, false, false, true, b.Profile); err != nil {
				t.Fatal(err)
			}
			if err := s.holdCurrentEditionCapacity(a, recoveryBody(t, s, a.ID), nil); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(change, a.ID); err != nil {
				t.Fatal(err)
			}
			var digest, cause string
			if err := s.db.QueryRow("SELECT body_hash, cause FROM edition_capacity_holds WHERE job=?", a.ID).Scan(&digest, &cause); err != nil {
				t.Fatal(err)
			}
			body := recoveryBody(t, s, a.ID)
			base := filepath.Dir(s.InputPath)
			s.Close()
			next, err := Open(filepath.Join(base, "data"), filepath.Join(base, "input"), filepath.Join(base, "output"))
			if err != nil {
				t.Fatalf("a changed hold record stopped startup: %v", err)
			}
			s = next
			if _, err := s.db.Exec("UPDATE jobs SET body=body WHERE id=?", a.ID); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("a changed hold record stopped the worker: ran=%v err=%v", ran, err)
			}
			if got, err := s.Get(b.ID); err != nil || got.State != "published" {
				t.Errorf("unrelated approved job: %s: %s %v", got.State, got.Message, err)
			}
			assertHeldEvidence(t, s, a.ID, body, digest, cause)
			var shown Job
			if err := s.VisitJobs(func(j Job, _ string) {
				if j.ID == a.ID {
					shown = j
				}
			}); err != nil {
				t.Fatal(err)
			}
			if shown.State != "held" || !shown.CapacityHold || shown.Source != a.Source || !strings.Contains(shown.Message, "changed after") {
				t.Errorf("Jobs does not show the changed hold: %+v", shown)
			}
			// A new source version is a normal reason to save the job again.
			putSource(t, s, a.Source, releaseTags("1/1", "1/1", "Replacement"))
			if _, err := s.Scan(t.Context()); err == nil {
				t.Error("the scan did not report the held job")
			}
			assertHeldEvidence(t, s, a.ID, body, digest, cause)
		})
	}
}

// The source can change after the last check. The approved copy is published,
// the new source stays, and the next scan asks for a review.
func TestSourceReplacedAfterFinalCheckKeepsBothVersions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const rel = "A/Album/01 A.m4a"
	putSource(t, s, rel, releaseTags("1/1", "1/1", "A"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	inspectStaged = func(path string) (Metadata, error) {
		inspectStaged = inspect
		putSource(t, s, "incoming.m4a", releaseTags("1/1", "1/1", "Replacement"))
		if err := os.Rename(filepath.Join(s.InputPath, "incoming.m4a"), filepath.Join(s.InputPath, rel)); err != nil {
			t.Error(err)
		}
		return inspect(path)
	}
	j := approveAndPublish(t, s, rel)
	m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || m.Value("TITLE") != "A" {
		t.Fatalf("published copy is not the approved version: %q %v", m.Value("TITLE"), err)
	}
	replacement, err := fileHash(filepath.Join(s.InputPath, rel))
	if err != nil || replacement == j.ApprovedSourceHash {
		t.Fatalf("replacement source is missing: %v", err)
	}
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := jobAt(t, s, rel); got.State != "review" || got.SourceHash != replacement {
		t.Fatalf("the replaced source did not return to review: %s", got.State)
	}
}

// An edit can remove a journal. The staging of the held job shows that a
// publication may have started, so approved work waits for the investigation.
func TestChangedHoldWithStagingKeepsPublicationWaiting(t *testing.T) {
	s, _, owner, fresh := twoJobs(t, "held")
	defer s.Close()
	if err := s.holdCurrentEditionCapacity(owner, recoveryBody(t, s, owner.ID), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=json_remove(body,'$.Pending') WHERE id=?", owner.ID); err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(s.OutputPath, ".staging", fmt.Sprintf("job-%d-synthetic", owner.ID))
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("approved work did not wait: ran=%v err=%v", ran, err)
	}
	requirePublicationWait(t, s, fresh.ID, owner.ID)
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
	if got, err := s.Get(fresh.ID); err != nil || got.State != "published" {
		t.Fatalf("approved work did not continue: %s: %s %v", got.State, got.Message, err)
	}
}
