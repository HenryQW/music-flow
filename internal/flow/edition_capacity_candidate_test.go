package flow

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// The approved record fits, but the exact next journal does not.
func TestEditionJournalCapacityDoesNotPersist(t *testing.T) {
	s, _ := testStore(t)
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", 64000), strings.Repeat("x", 64000), strings.Repeat("x", 64000), strings.Repeat("x", 64000), ""}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	projected := j
	if err := s.constructApproval(&projected, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile, jobs, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(jobForSave(projected))
	if err != nil {
		t.Fatal(err)
	}
	padding := (MaxInitialRecordBytes - len(b) - 100) / 2
	if padding < 0 || padding > 65536 {
		t.Fatalf("invalid padding %d", padding)
	}
	j.Proposed.Tags["COMMENT"][4] = strings.Repeat("x", padding)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	var before string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	j.State = "active"
	j.Message = "Validated output: synthetic. Publication journal saved before file changes."
	j.Pending = &Journal{Directory: ".staging/job-1-1234567890", New: []NewFile{
		{Path: "library/Synthetic/Track.m4a", Hash: strings.Repeat("a", 64), Stage: ".staging/job-1-1234567890/audio.m4a"},
		{Path: "library/Synthetic/Track.lrc", Hash: strings.Repeat("b", 64), Stage: ".staging/job-1-1234567890/lyrics.lrc"},
	}}
	b, err = json.Marshal(jobForSave(j))
	if err != nil || len(b) <= MaxInitialRecordBytes {
		t.Fatalf("fixture journal size %d: %v", len(b), err)
	}
	if err := s.save(&j); !errors.Is(err, ErrEditionRecipientCapacity) {
		t.Fatalf("expected capacity refusal, got %v", err)
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != before {
		t.Fatalf("journal refusal changed durable record: %v", err)
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(j.ID)
	if err != nil || got.State != "queued" || got.Pending != nil || got.AcceptedEditionReuse == nil {
		t.Fatalf("approval changed after restart: %v", err)
	}
}

func TestEditionReservationMustRemainRecoverable(t *testing.T) {
	s, _ := testStore(t)
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Message = ""
	j.Proposed.Tags["CAPACITY_TEST"] = []string{""}
	active := jobForSave(j) // queued save below
	active.Attempt++
	active.State = "active"
	active.Message = "Preparing and validating a private listening copy."
	b, err := json.Marshal(jobForSave(active))
	if err != nil {
		t.Fatal(err)
	}
	padding := MaxInitialRecordBytes - len(b)
	if padding < 0 {
		t.Fatal("fixture too large")
	}
	j.Proposed.Tags["CAPACITY_TEST"][0] = strings.Repeat("x", padding)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	s.mu.Lock()
	reserved, err := s.reserveJob()
	s.mu.Unlock()
	if err != nil || reserved != nil || recoveryBody(t, s, j.ID) != before {
		t.Fatalf("capacity hold changed or reserved the job: %v", err)
	}
	assertCapacityHold(t, s, j.ID, true)
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatalf("restart after refused reservation: %v", err)
	}
	got, err := decodeJob(j.ID, recoveryBody(t, s, j.ID))
	if err != nil || got.State != "queued" || got.AcceptedEditionReuse == nil {
		t.Fatalf("reservation changed durable approval: %v", err)
	}
	assertCapacityHold(t, s, j.ID, true)
	t.Run("unrelated queue remains available", func(t *testing.T) {
		other := Job{Source: "unrelated.flac", State: "queued"}
		if err := s.save(&other); err != nil {
			t.Fatal(err)
		}
		if ran, err := s.ProcessOne(t.Context()); err != nil || !ran {
			t.Fatalf("unrelated job blocked by capacity refusal: ran=%v err=%v", ran, err)
		}
		got, err := s.Get(other.ID)
		if err != nil || got.State != "review" {
			t.Fatalf("unrelated job was not processed: %v", err)
		}
	})
}

func TestEditionDurableJournalCapacityRollback(t *testing.T) {
	s, _ := testStore(t)
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: strings.Repeat("a", 64), Stage: ".staging/synthetic/audio.m4a"}}}
	j.Message = ""
	j.Proposed.Tags["CAPACITY_TEST"] = []string{""}
	b, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	padding := MaxInitialRecordBytes - len(b)
	if padding < 0 {
		t.Fatal("fixture too large")
	}
	j.Proposed.Tags["CAPACITY_TEST"][0] = strings.Repeat("x", padding)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "unrelated.flac", State: "review"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	var before, otherBefore string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", other.ID).Scan(&otherBefore); err != nil {
		t.Fatal(err)
	}
	j.Message = "This transition cannot fit"
	other.Message = "must roll back"
	if err := s.save(&other, &j); !errors.Is(err, ErrEditionRecipientCapacity) {
		t.Fatalf("expected capacity refusal: %v", err)
	}
	var after, otherAfter string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", other.ID).Scan(&otherAfter); err != nil {
		t.Fatal(err)
	}
	if before != after || otherBefore != otherAfter {
		t.Fatal("failed transaction changed a durable job or journal")
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(j.ID)
	if err != nil || got.Pending == nil || got.Pending.Directory != ".staging/synthetic" {
		t.Fatalf("durable journal lost on restart: %v", err)
	}
}

func TestEditionHistoricOversizeNeverRewritten(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.HistoricPadding',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes), j.ID); err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	j.Message = "must not replace historic record"
	if err := s.save(&j); !errors.Is(err, ErrEditionRecipientCapacity) {
		t.Fatalf("expected historic refusal: %v", err)
	}
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != before {
		t.Fatalf("historic record changed: %v", err)
	}
}

func assertCapacityHold(t *testing.T, s *Store, id int64, want bool) {
	t.Helper()
	found := false
	if err := s.VisitJobs(func(j Job, _ string) {
		if j.ID == id {
			found = j.CapacityHold
			if found && (j.State != "held" || !strings.Contains(j.Message, "private staging")) {
				t.Errorf("hold is not visible or actionable: %q", j.Message)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if found != want {
		t.Fatalf("capacity hold = %v, want %v", found, want)
	}
}
