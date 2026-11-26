package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEditionCapacityHoldRestartAndEditedRow(t *testing.T) {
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
	j.State = "active"
	j.Attempt++
	j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: strings.Repeat("a", 64), Stage: ".staging/synthetic/audio.m4a"}}}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	// An old record contains both an unknown field and duplicate raw evidence.
	raw := string(b[:len(b)-1]) + `,"FutureEvidence":{"k":1,"k":2},"Padding":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"}`
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatal(err)
	}
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("restart rewrote old job, raw evidence or journal")
	}
	assertCapacityHold(t, s, j.ID, true)
	other := Job{Source: "independent.flac", State: "queued"}
	if err = s.save(&other); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated job: ran=%v err=%v", ran, err)
	}
	if got, err := s.Get(other.ID); err != nil || got.State != "review" {
		t.Fatalf("unrelated state: %+v %v", got, err)
	}
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatal(err)
	}
	assertCapacityHold(t, s, j.ID, true)
	var reason string
	if err = s.db.QueryRow("SELECT cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&reason); err != nil || !strings.Contains(reason, "safe stored-size limit") {
		t.Fatalf("capacity hold reason: %q %v", reason, err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("hold did not preserve original bytes")
	}

	var digest, cause string
	if err = s.db.QueryRow("SELECT body_hash, cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&digest, &cause); err != nil {
		t.Fatal(err)
	}
	j.Approved = nil
	j.ApprovedSourceHash = ""
	b, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	for _, edited := range []string{strings.Replace(raw, `"k":2`, `"k":3`, 1), string(b)} {
		if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", edited, j.ID); err != nil {
			t.Fatal(err)
		}
		if ran, err := s.ProcessOne(t.Context()); ran || err == nil || !strings.Contains(err.Error(), "held job body does not match its saved digest") {
			t.Fatalf("edited hold was not refused: ran=%v err=%v", ran, err)
		}
		assertHeldEvidence(t, s, j.ID, edited, digest, cause)
	}
}

func assertHeldEvidence(t *testing.T, s *Store, id int64, body, digest, cause string) {
	t.Helper()
	var gotBody, gotDigest, gotCause string
	if err := s.db.QueryRow(`SELECT j.body, h.body_hash, h.cause FROM jobs j JOIN edition_capacity_holds h ON h.job=j.id WHERE j.id=?`, id).Scan(&gotBody, &gotDigest, &gotCause); err != nil {
		t.Fatal(err)
	}
	if gotBody != body || gotDigest != digest || gotCause != cause {
		t.Fatal("refusal changed the body, saved digest or cause")
	}
}

func TestEditionInterruptedActiveWithoutHoldRecoversJournal(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State = "active"
	j.Approved = nil
	j.ApprovedSourceHash = ""
	j.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: strings.Repeat("a", 64), Stage: ".staging/synthetic/audio.m4a"}}}
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	got, err := s.Get(j.ID)
	if err != nil || got.State != "queued" || !reflect.DeepEqual(got.Pending, j.Pending) {
		t.Fatalf("active recovery changed journal: %+v %v", got, err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("approval recheck: ran=%v err=%v", ran, err)
	}
	got, err = s.Get(j.ID)
	if err != nil || got.State != "held" || !reflect.DeepEqual(got.Pending, j.Pending) {
		t.Fatalf("missing approval changed journal or did not hold it: %+v %v", got, err)
	}
	assertCapacityHold(t, s, j.ID, false)
}

func TestEditionCapacityHoldTransactionFailure(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State = "queued"
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b[:len(b)-1]) + `,"FutureEvidence":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"}`
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "independent.flac", State: "queued"}
	if err = s.save(&other); err != nil {
		t.Fatal(err)
	}
	otherBefore := recoveryBody(t, s, other.ID)
	if _, err = s.db.Exec(`CREATE TRIGGER fail_capacity_hold BEFORE INSERT ON edition_capacity_holds BEGIN SELECT RAISE(ABORT,'synthetic hold failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProcessOne(t.Context()); err == nil || !strings.Contains(err.Error(), "synthetic hold failure") {
		t.Fatalf("hold failure not returned: %v", err)
	}
	if recoveryBody(t, s, j.ID) != raw || recoveryBody(t, s, other.ID) != otherBefore {
		t.Fatal("failed hold changed jobs")
	}
	var holds, marks int
	if err = s.db.QueryRow("SELECT count(*) FROM edition_capacity_holds").Scan(&holds); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow("SELECT count(*) FROM job_changes").Scan(&marks); err != nil {
		t.Fatal(err)
	}
	if holds != 0 || marks == 0 {
		t.Fatalf("failed transaction acknowledged work: holds=%d marks=%d", holds, marks)
	}
	if _, err = s.db.Exec("DROP TRIGGER fail_capacity_hold"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("retry after rollback: ran=%v err=%v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
}

func TestEditionWorkerHoldRejectsChangedBody(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State = "active"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message','edited') WHERE id=?", j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.holdCurrentEditionCapacity(j, before, nil); err == nil {
		t.Fatal("stale observation accepted")
	}
	if errors.Is(s.saveWorkerJob(&Job{ID: j.ID}, nil), errEditionCapacityHeld) {
		t.Fatal("invalid worker state was held")
	}
	assertCapacityHold(t, s, j.ID, false)
}

func TestEditionTypedSavePreservesNestedAndRawEvidence(t *testing.T) {
	for _, kind := range []string{"nested duplicate", "raw whitespace"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			raw := recoveryBody(t, s, j.ID)
			var edited string
			switch kind {
			case "nested duplicate":
				edited = strings.Replace(raw, `"Proposed":{`, `"Proposed":{"Lyrics":"first","lyrics":"second",`, 1)
			case "raw whitespace":
				edited = strings.Replace(raw, `"DraftEditionReuse":{`, `"DraftEditionReuse":{ `, 1)
			}
			if edited == raw {
				t.Fatal("fixture did not insert evidence")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", edited, j.ID); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("unsafe typed save returned %v", err)
			}
			if recoveryBody(t, s, j.ID) != edited {
				t.Fatal("refusal rewrote evidence")
			}
		})
	}
	t.Run("case-sensitive map keys", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		_, j := editionFixture(t, s)
		j = chooseEdition(t, s, j)
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.album',json('["lowercase"]')) WHERE id=?`, j.ID); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if err := s.save(&j); err != nil {
			t.Fatalf("valid distinct map keys refused: %v", err)
		}
		got := jobAt(t, s, j.Source)
		if got.Proposed.Value("ALBUM") == "" || got.Proposed.Value("album") != "lowercase" {
			t.Fatal("map keys changed")
		}
	})
}

func TestEditionHoldBlocksActionsAndCorruption(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Message = ""
	j.Proposed.Tags["CAPACITY_TEST"] = []string{""}
	active := jobForSave(j)
	active.Attempt++
	active.State = "active"
	active.Message = "Preparing and validating a private listening copy."
	b, err := json.Marshal(jobForSave(active))
	if err != nil {
		t.Fatal(err)
	}
	j.Proposed.Tags["CAPACITY_TEST"][0] = strings.Repeat("x", MaxInitialRecordBytes-len(b))
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err = s.Action(j.ID, j.Revision, "cancel"); err == nil || !strings.Contains(err.Error(), "Processing is held") {
		t.Fatalf("held action was not blocked: %v", err)
	}
	if err = s.save(&j); err == nil || !strings.Contains(err.Error(), "Processing is held") {
		t.Fatalf("held save was not blocked: %v", err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("held action changed the record")
	}
	if _, err = s.db.Exec("UPDATE edition_capacity_holds SET body_hash='invalid' WHERE job=?", j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=body WHERE id=?", j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProcessOne(t.Context()); err == nil || !strings.Contains(err.Error(), "invalid edition capacity hold") {
		t.Fatalf("corrupt hold accepted: %v", err)
	}
}

func TestEditionWorkerRejectsSameRevisionEdit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	reserved, err := s.reserveJob()
	s.mu.Unlock()
	if err != nil || reserved == nil || reserved.State != "active" {
		t.Fatalf("reservation: %v", err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message','external edit') WHERE id=?", j.ID); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	reserved.Message = "worker update"
	s.mu.Lock()
	err = s.saveWorkerJob(reserved, nil)
	s.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "job changed during processing") {
		t.Fatalf("same-revision edit accepted: %v", err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("worker overwrote external edit")
	}
}

func TestEditionWorkerJournalCapacityCreatesHold(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Message = ""
	j.Proposed.Tags["CAPACITY_TEST"] = []string{""}
	active := jobForSave(j)
	active.Attempt++
	active.State = "active"
	active.Message = "Preparing and validating a private listening copy."
	b, err := json.Marshal(jobForSave(active))
	if err != nil {
		t.Fatal(err)
	}
	j.Proposed.Tags["CAPACITY_TEST"][0] = strings.Repeat("x", MaxInitialRecordBytes-len(b)-150)
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	worker, err := s.reserveJob()
	s.mu.Unlock()
	if err != nil || worker == nil || worker.State != "active" {
		t.Fatalf("reserve: %v", err)
	}
	before := recoveryBody(t, s, j.ID)
	worker.Pending = &Journal{Directory: ".staging/synthetic", New: []NewFile{{Path: "library/synthetic.m4a", Hash: strings.Repeat("a", 64), Stage: ".staging/synthetic/audio.m4a"}}}
	worker.Message = "Validated output: synthetic. Publication journal saved before file changes."
	s.mu.Lock()
	err = s.saveWorkerJob(worker, nil)
	s.mu.Unlock()
	if !errors.Is(err, errEditionCapacityHeld) {
		t.Fatalf("journal did not create hold: %v", err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("journal refusal changed durable approval or job")
	}
	assertCapacityHold(t, s, j.ID, true)
	other := Job{Source: "other-synthetic.flac", State: "queued"}
	if err = s.save(&other); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated job: %v", err)
	}
}

func TestHoldWithLiveAttemptQueue(t *testing.T) {
	for _, edited := range []bool{false, true} {
		name := "unchanged"
		if edited {
			name = "edited"
		}
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			j.State = "active"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			if err := s.holdCurrentEditionCapacity(j, raw, nil); err != nil {
				t.Fatal(err)
			}
			var digest, cause string
			if err := s.db.QueryRow("SELECT body_hash, cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&digest, &cause); err != nil {
				t.Fatal(err)
			}
			if edited {
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message','edited') WHERE id=?", j.ID); err != nil {
					t.Fatal(err)
				}
				raw = recoveryBody(t, s, j.ID)
			}
			s.processing = map[int64]processingStage{j.ID: {attempt: j.Attempt}}
			other := Job{Source: "other-synthetic.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			otherBefore := recoveryBody(t, s, other.ID)
			ran, err := s.ProcessOne(t.Context())
			if edited {
				if ran || err == nil || !strings.Contains(err.Error(), "held job body does not match its saved digest") {
					t.Fatalf("edited live hold was not refused: ran=%v err=%v", ran, err)
				}
				assertHeldEvidence(t, s, j.ID, raw, digest, cause)
				if recoveryBody(t, s, other.ID) != otherBefore {
					t.Fatal("refusal changed unrelated queued job")
				}
				return
			}
			if !ran || err != nil {
				t.Fatalf("unchanged live hold blocked unrelated job: ran=%v err=%v", ran, err)
			}
			assertHeldEvidence(t, s, j.ID, raw, digest, cause)
			got, err := s.Get(other.ID)
			if err != nil || got.State != "review" {
				t.Fatalf("unrelated job was not processed: %+v %v", got, err)
			}
		})
	}
}

func TestEditionStartupHoldsAfterEarlierRecoverySave(t *testing.T) {
	s, _ := testStore(t)
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State, j.Message, j.Warning = "skipped", "", ""
	j.SkippedSourceHash = ""
	j.Owned = []OwnedFile{{Path: "library/missing.m4a", Hash: strings.Repeat("a", 64)}}
	migrated := j
	migrated.SkippedSourceHash = migrated.SourceHash
	b, err := json.Marshal(jobForSave(migrated))
	if err != nil {
		t.Fatal(err)
	}
	j.Warning = strings.Repeat("x", MaxInitialRecordBytes-len(b)-16)
	b, err = json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatal("restart failed instead of retaining the migrated job in a capacity hold:", err)
	}
	assertCapacityHold(t, s, j.ID, true)
	var saved Job
	if err = json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.State != "skipped" || saved.SkippedSourceHash != saved.SourceHash || saved.Warning != j.Warning {
		t.Fatal("recovery hold lost the earlier successful migration or evidence")
	}
}

func TestEditionTypedSaveRefusesAmbiguousAcceptedEvidence(t *testing.T) {
	for _, kind := range []string{"promoted field", "integer map key"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			start := strings.Index(raw, `"AcceptedEditionReuse":{`)
			if start < 0 {
				t.Fatal("accepted edition fixture missing")
			}
			prefix, evidence := raw[:start], raw[start:]
			var edited string
			switch kind {
			case "promoted field":
				edited = strings.Replace(evidence, `"Recipient":{`, `"Recipient":{"source":"different",`, 1)
			case "integer map key":
				marker := `"Members":{"`
				pos := strings.Index(evidence, marker)
				if pos < 0 {
					t.Fatal("edition member map missing")
				}
				keyStart := pos + len(marker)
				keyEnd := strings.IndexByte(evidence[keyStart:], '"')
				if keyEnd < 0 {
					t.Fatal("edition member key missing")
				}
				key := evidence[keyStart : keyStart+keyEnd]
				edited = strings.Replace(evidence, marker, marker+"0"+key+`":{},"`, 1)
			}
			if edited == evidence {
				t.Fatal("fixture did not add ambiguous evidence")
			}
			edited = prefix + edited
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", edited, j.ID); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("unsafe typed save returned %v", err)
			}
			if recoveryBody(t, s, j.ID) != edited {
				t.Fatal("refusal rewrote ambiguous edition evidence")
			}
		})
	}
}

func TestEditionWorkerHoldRetainsProcessingFailure(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	worker, err := s.reserveJob()
	s.mu.Unlock()
	if err != nil || worker == nil || worker.State != "active" {
		t.Fatalf("reserve: %v", err)
	}
	before := recoveryBody(t, s, j.ID)
	failure := errors.New("Synthetic publication failure: " + strings.Repeat("x", MaxInitialRecordBytes))
	worker.State, worker.Message = "failed", failure.Error()
	s.mu.Lock()
	err = s.saveWorkerJob(worker, failure)
	s.mu.Unlock()
	if !errors.Is(err, errEditionCapacityHeld) || recoveryBody(t, s, j.ID) != before {
		t.Fatalf("failed save changed the job or did not hold it: %v", err)
	}
	s.Close()
	s = reopen()
	var message string
	if err = s.VisitJobs(func(job Job, _ string) {
		if job.ID == j.ID {
			message = job.Message
		}
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(message, "Synthetic publication failure:") || !strings.Contains(message, "[truncated]") || !strings.Contains(message, "may already have changed output") {
		t.Fatal("hold lost or misrepresented the processing failure after restart")
	}
	history, err := s.History(j.ID)
	if err != nil || len(history) == 0 || !strings.Contains(history[len(history)-1].Message, "Synthetic publication failure:") {
		t.Fatal("hold history lost the processing failure", err)
	}
}

func TestEditionCapacityHoldBlocksLyricPolicyWrites(t *testing.T) {
	for _, action := range []string{"confirm", "withdraw"} {
		t.Run(action, func(t *testing.T) {
			var s *Store
			var j Job
			if action == "confirm" {
				s, _, j, _ = lyricPolicyReviewFixture(t, "changed")
			} else {
				s, _, j, _ = instrumentalWithdrawalFixture(t, "current")
			}
			defer s.Close()
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.RetiredEditionReuse',json('{}'),'$.Warning',?) WHERE id=?`, strings.Repeat("x", MaxInitialRecordBytes), j.ID); err != nil {
				t.Fatal(err)
			}
			raw := recoveryBody(t, s, j.ID)
			if err := s.holdCurrentEditionCapacity(j, raw, nil); err != nil {
				t.Fatal(err)
			}
			p, err := s.PreviewLyricPolicy(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if action == "confirm" {
				err = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true)
			} else {
				err = s.WithdrawConflictingInstrumental(j.ID, j.Revision, p.Token, true)
			}
			if err == nil || !strings.Contains(err.Error(), "Processing is held") || recoveryBody(t, s, j.ID) != raw {
				t.Fatalf("held lyric policy action changed evidence or was not refused: %v", err)
			}
		})
	}
}

func TestEditionNativeUpdatesPreserveCapacity(t *testing.T) {
	t.Run("lyric policy", func(t *testing.T) {
		s, _, j, _ := lyricPolicyReviewFixture(t, "changed")
		defer s.Close()
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(json_remove(body,'$.Approved.Designated."USLT:ENG"','$.Approved.Verified."USLT:ENG"','$.Approved.LyricContentProtected'),'$.Approved.Tags."LYRICS:eng:ID"',json('["saved lyrics"]'),'$.RetiredEditionReuse',json('{}'),'$.Warning','') WHERE id=?`, j.ID); err != nil {
			t.Fatal(err)
		}
		raw := recoveryBody(t, s, j.ID)
		var body, approved map[string]json.RawMessage
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body["Approved"], &approved); err != nil {
			t.Fatal(err)
		}
		approved["LyricContentProtected"] = json.RawMessage("true")
		changed, err := json.Marshal(approved)
		if err != nil {
			t.Fatal(err)
		}
		var updated string
		if err = s.db.QueryRow(`SELECT json_set(?, '$.Approved', json(?), '$.Revision', ?)`, raw, string(changed), j.Revision+1).Scan(&updated); err != nil {
			t.Fatal(err)
		}
		if len(updated) <= len(raw) {
			t.Fatal("fixture must grow after policy confirmation")
		}
		padding := MaxInitialRecordBytes - len(updated) + 1
		if _, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Warning',?) WHERE id=?`, strings.Repeat("x", padding), j.ID); err != nil {
			t.Fatal(err)
		}
		raw = recoveryBody(t, s, j.ID)
		if len(raw) > MaxInitialRecordBytes {
			t.Fatal("fixture already exceeds the limit")
		}
		p, err := s.PreviewLyricPolicy(j.ID)
		if err != nil || p.Blocked != "" {
			t.Fatal("preview", p.Blocked, err)
		}
		err = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true)
		if !errors.Is(err, ErrEditionRecipientCapacity) || recoveryBody(t, s, j.ID) != raw {
			t.Fatalf("oversized policy update was saved or not refused: %v", err)
		}
		var count int
		if err = s.db.QueryRow("SELECT count(*) FROM lyric_policy_confirmations WHERE job=?", j.ID).Scan(&count); err != nil || count != 0 {
			t.Fatal("refused policy update recorded consent", count, err)
		}
	})
	t.Run("missing output", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedOutputOwner(t, s, 1)
		if err := s.output.WriteFile(j.Owned[0].Path, []byte("external synthetic edit"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.RetiredEditionReuse',json('{}'),'$.Warning','') WHERE id=?`, j.ID); err != nil {
			t.Fatal(err)
		}
		raw := recoveryBody(t, s, j.ID)
		message := fmt.Sprintf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", j.Owned[0].Path)
		var updated string
		if err := s.db.QueryRow(`SELECT json_set(?, '$.State', 'held', '$.Message', ?, '$.Revision', ?)`, raw, message, j.Revision+1).Scan(&updated); err != nil {
			t.Fatal(err)
		}
		if len(updated) <= len(raw) {
			t.Fatal("fixture must grow after output hold")
		}
		padding := MaxInitialRecordBytes - len(updated) + 1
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
			t.Fatal("oversized output hold rewrote the saved job")
		}
		assertCapacityHold(t, s, j.ID, true)
	})
}

func TestEditionCapacityHoldRetainsRealStaging(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	_, j := editionFixture(t, s)
	generated := source(t, s, "flac")
	sample, err := os.ReadFile(generated)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.InputPath, j.Source), sample, 0600); err != nil {
		t.Fatal(err)
	}
	j.SourceHash = digestText(string(sample))
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j = chooseEdition(t, s, j)
	if err = s.Approve(j.ID, j.Revision, j.Proposed, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Warning, j.Message = "", ""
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
		t.Fatal("fixture has no capacity for reservation")
	}
	j.Warning = strings.Repeat("x", padding)
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err = s.output.WriteFile("unrelated-sentinel", []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("worker", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	entries, err := os.ReadDir(filepath.Join(s.OutputPath, ".staging"))
	if err != nil {
		t.Fatal(err)
	}
	var stage string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), fmt.Sprintf("job-%d-", j.ID)) {
			stage = filepath.Join(s.OutputPath, ".staging", entry.Name())
		}
	}
	if stage == "" {
		t.Fatal("capacity refusal lost private staging")
	}
	staged, err := os.ReadFile(filepath.Join(stage, "audio.m4a"))
	if err != nil || len(staged) == 0 {
		t.Fatal("validated staged audio missing", err)
	}
	before := recoveryBody(t, s, j.ID)
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("restart changed the capacity-held job")
	}
	after, err := os.ReadFile(filepath.Join(stage, "audio.m4a"))
	if err != nil || digestText(string(after)) != digestText(string(staged)) {
		t.Fatal("restart changed staged audio", err)
	}
	input, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil || digestText(string(input)) != digestText(string(sample)) {
		t.Fatal("source changed", err)
	}
	other, err := s.output.ReadFile("unrelated-sentinel")
	if err != nil || string(other) != "unchanged" {
		t.Fatal("unrelated output changed", err)
	}
	if _, err = s.output.Stat("library/recipient.m4a"); !os.IsNotExist(err) {
		t.Fatal("unvalidated output was published", err)
	}
}

func TestEditionUnsupportedEvidenceIsHeldForQueueAndRestart(t *testing.T) {
	for _, state := range []string{"queued", "active"} {
		t.Run(state, func(t *testing.T) {
			s, _ := testStore(t)
			defer func() {
				if s != nil {
					s.Close()
				}
			}()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			j.State = state
			b, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			raw := string(b[:len(b)-1]) + `,"FutureEvidence":{"keep":true}}`
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			other := Job{Source: "independent.flac", State: "queued"}
			if err = s.save(&other); err != nil {
				t.Fatal(err)
			}
			if state == "active" {
				root := filepath.Dir(s.InputPath)
				s.Close()
				s = nil
				s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
				if err != nil {
					t.Fatalf("restart blocked by unsupported evidence: %v", err)
				}
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatalf("independent job blocked: ran=%v err=%v", ran, err)
			}
			assertCapacityHold(t, s, j.ID, true)
			var reason string
			if err = s.db.QueryRow("SELECT cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&reason); err != nil || !strings.Contains(reason, "unsupported structured recipient data") {
				t.Fatalf("unsupported hold reason: %q %v", reason, err)
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("unsupported evidence was rewritten")
			}
			got, err := s.Get(other.ID)
			if err != nil || got.State != "review" {
				t.Fatalf("independent job: %+v %v", got, err)
			}
		})
	}
}

func TestEditionTypedSavePreservesInvalidUnicode(t *testing.T) {
	for name, value := range map[string]string{"invalid-utf8": string([]byte{0xff}), "unpaired-surrogate": `\ud800`} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			j.Message = "unicode-sentinel"
			b, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			raw := strings.Replace(string(b), "unicode-sentinel", value, 1)
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err = s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
				t.Fatalf("unsafe Unicode save returned %v", err)
			}
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("invalid Unicode evidence was rewritten")
			}
		})
	}
}

func TestIncompatibleEditionEvidenceDoesNotBlockRestartOrQueue(t *testing.T) {
	s, _ := testStore(t)
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State = "active"
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = s.db.QueryRow(`SELECT json_set(?, '$.AcceptedEditionReuse', 'future-format')`, string(b)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	other := Job{Source: "independent.flac", State: "queued"}
	if err = s.save(&other); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	s = nil
	s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err != nil {
		t.Fatalf("incompatible edition blocked startup: %v", err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated job blocked: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("incompatible edition bytes changed")
	}
	var displayed Job
	if err = s.VisitJobs(func(v Job, _ string) {
		if v.ID == j.ID {
			displayed = v
		}
	}); err != nil {
		t.Fatalf("jobs display failed: %v", err)
	}
	if displayed.ID != j.ID || !displayed.CapacityHold || !strings.Contains(displayed.Message, "edition") {
		t.Fatalf("missing actionable hold: %+v", displayed)
	}
	var digest, cause, mismatched string
	if err = s.db.QueryRow("SELECT body_hash, cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&digest, &cause); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT json_set(?, '$.ID', ?)`, raw, j.ID+100).Scan(&mismatched); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", mismatched, j.ID); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err == nil || !strings.Contains(err.Error(), "held job body does not match its saved digest") {
		t.Fatalf("edited hold was not refused: ran=%v err=%v", ran, err)
	}
	assertHeldEvidence(t, s, j.ID, mismatched, digest, cause)
}

func TestIncompatibleEditionEvidenceRejectsMismatchedIdentity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	j.State = "active"
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = s.db.QueryRow(`SELECT json_set(?, '$.AcceptedEditionReuse', 'future-format', '$.ID', ?)`, string(b), j.ID+100).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProcessOne(t.Context()); err == nil || !strings.Contains(err.Error(), "does not match row key") {
		t.Fatalf("mismatched row identity was not refused: %v", err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("identity mismatch changed the saved job")
	}
}
