package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLinkTargetsKeepListDecodingAndOrder(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for i, body := range []string{
		`{"ID":50,"Source":"approved.flac","State":"published","Proposed":{"Tags":{"TITLE":["ignored"]}},"Approved":{"Tags":{"TITLE":["Saved","Title"]},"ArtworkSHA256":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","ArtworkBytes":1},"ApprovalNote":"evidence"}`,
		`{"ID":2,"Source":"approved-second.flac","State":"held","state":"published","Approved":{"Tags":{"TITLE":["Saved","Second"]}},"Unknown":"accepted"}`,
		`{"ID":3,"State":"published","Approved":{},"Pending":{}}`,
		`{"ID":4,"State":"review"}`,
		`{}`,
		`{"ID":6,"Source":"empty.flac","State":"published","Proposed":{"Tags":{"TITLE":["not the approved title"]}},"Approved":{}}`,
		`{"ID":7,"Source":"unapproved.flac","State":"published","Proposed":{"Tags":{"TITLE":["Imported"]}}}`,
		`{"ID":8,"Source":"null-approval.flac","State":"published","Approved":null}`,
	} {
		if _, e := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", (i+1)*10, fmt.Sprint(i), body); e != nil {
			t.Fatal(e)
		}
	}
	want := []LinkTarget{{ID: 6, Source: "empty.flac"}, {ID: 2, Source: "approved-second.flac", Title: "Saved / Second"}, {ID: 50, Source: "approved.flac", Title: "Saved / Title"}}
	got, e := s.LinkTargets()
	if e != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("target summaries: got %+v, want %+v: %v", got, want, e)
	}
	listed, e := s.List()
	if e != nil {
		t.Fatal(e)
	}
	var visited []Job
	if e := s.VisitJobs(func(j Job, stage string) {
		if stage != "" {
			t.Error("saved record without a live worker has a stage", stage)
		}
		visited = append(visited, j)
	}); e != nil || !reflect.DeepEqual(visited, listed) {
		t.Fatalf("visited jobs differ from List: %v", e)
	}
	// Malformed unrelated fields must fail even when the row cannot be a
	// target. If both ends are invalid, the newest row's error still wins.
	for _, corrupt := range []string{"null", "{", `{"State":"skipped","Attempt":"invalid"}`, `{"State":"review","Retry":{"Due":"invalid"}}`, `{"State":"held","Proposed":{"Artwork":"YQ=="}}`} {
		for _, key := range []int{5, 90} {
			body := corrupt
			if key == 90 {
				body = `{"State":"skipped","Revision":[]}`
			}
			if _, e := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", key, fmt.Sprint("invalid-", key), body); e != nil {
				t.Fatal(e)
			}
			_, want := s.List()
			got, e := s.LinkTargets()
			if want == nil || e == nil || e.Error() != want.Error() || got != nil {
				t.Fatalf("decode error at row %d: got %v, want %v", key, e, want)
			}
			if e := s.VisitJobs(func(Job, string) {}); e == nil || e.Error() != want.Error() {
				t.Fatalf("visitor decode error at row %d: got %v, want %v", key, e, want)
			}
		}
		if _, e := s.db.Exec("DELETE FROM jobs WHERE id IN (5,90)"); e != nil {
			t.Fatal(e)
		}
	}
}

func TestApprovalKeepsConflictingRowsAndOrder(t *testing.T) {
	for _, release := range []bool{false, true} {
		for _, newestConflict := range []bool{false, true} {
			t.Run(fmt.Sprintf("release=%t/newest-conflict=%t", release, newestConflict), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := Job{Source: "Album/target", State: "review", Proposed: metadata()}
				if release {
					j.Release = &Membership{ID: 1}
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				old, latest := metadata(), metadata()
				old.Tags["ALBUM"] = []string{"Older conflicting album"}
				if newestConflict {
					latest.Tags["ALBUM"] = []string{"Newer conflicting album"}
				}
				// Unknown states do not remove saved approvals. Current
				// different-identity reviews keep the earlier approval's authority
				// until replacement.
				peers := []Job{
					{Source: "Album/z-older", State: "unknown", Approved: &old, Release: j.Release, SourceHash: "new", NewIdentity: "new", ApprovedSourceHash: "old"},
					{Source: "Album/./a-newer", State: "skipped", Approved: &latest, Release: j.Release},
				}
				for i, peer := range peers {
					peer.ID = j.ID + int64(i) + 1
					body, err := json.Marshal(peer)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", j.ID+int64(i)+1, peer.Source, string(body)); err != nil {
						t.Fatal(err)
					}
				}
				jobs, err := s.List()
				if err != nil {
					t.Fatal(err)
				}
				histories := map[int64][]Event{}
				for _, job := range jobs {
					if histories[job.ID], err = s.History(job.ID); err != nil {
						t.Fatal(err)
					}
				}
				candidate, err := s.Get(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				want := s.constructApproval(&candidate, j.Revision, metadata(), "Identity", false, false, false, true, j.Profile, jobs, nil, false, nil)
				if want == nil || !strings.Contains(want.Error(), "ALBUM") {
					t.Fatal("full List did not refuse the conflicting approval", want)
				}
				if !release && newestConflict && !strings.Contains(want.Error(), peers[1].Source) {
					t.Fatal("folder conflict did not use the newest row", want)
				}
				if err := s.Approve(j.ID, j.Revision, metadata(), "Identity", false, false, false, true, j.Profile); err == nil || err.Error() != want.Error() {
					t.Fatal("approval changed the full List conflict", err, want)
				}
				if got, err := s.List(); err != nil || !reflect.DeepEqual(got, jobs) {
					t.Fatal("refusal changed jobs", err)
				}
				for id, history := range histories {
					if events, err := s.History(id); err != nil || !reflect.DeepEqual(events, history) {
						t.Fatal("refusal changed history", err)
					}
				}
			})
		}
	}
}

func TestJobReadErrorsPrecedeRecoveryAndQueue(t *testing.T) {
	for _, operation := range []string{"recovery", "queue"} {
		for _, corrupt := range []string{"{", `{"Attempt":"invalid"}`, `{"State":"published","Attempt":"invalid"}`, `{"State":"review","Retry":{"Due":"invalid"}}`} {
			for _, badIndex := range []int{0, 2} {
				t.Run(operation+"/"+corrupt+"/"+string(rune('0'+badIndex)), func(t *testing.T) {
					s, _ := testStore(t)
					defer func() { s.Close() }()
					state := "queued"
					if operation == "recovery" {
						state = "active"
					}
					jobs := []Job{{Source: "oldest", State: state}, {Source: "middle", State: state}, {Source: "newest", State: state}}
					if e := s.save(&jobs[0], &jobs[1], &jobs[2]); e != nil {
						t.Fatal(e)
					}
					if _, e := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", corrupt, jobs[badIndex].ID); e != nil {
						t.Fatal(e)
					}
					before := recoveryBody(t, s, jobs[1].ID)
					_, want := s.List()
					if want == nil {
						t.Fatal("invalid job was accepted")
					}
					var got error
					if operation == "recovery" {
						s.Close()
						data := filepath.Join(filepath.Dir(s.InputPath), "data")
						opened, e := Open(data, s.InputPath, s.OutputPath)
						if opened != nil {
							opened.Close()
						}
						got = e
						s.db, e = sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
						if e != nil {
							t.Fatal(e)
						}
					} else {
						// Pause still returns before reading any jobs.
						if e := s.SetSettings(0, true); e != nil {
							t.Fatal(e)
						}
						if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
							t.Fatalf("paused worker: ran=%v error=%v", ran, e)
						}
						if e := s.SetSettings(0, false); e != nil {
							t.Fatal(e)
						}
						var ran bool
						ran, got = s.ProcessOne(t.Context())
						if ran {
							t.Fatal("work started before all jobs were decoded")
						}
					}
					if got == nil || got.Error() != want.Error() {
						t.Fatalf("decode error changed: got %v, want %v", got, want)
					}
					var events int
					if e := s.db.QueryRow("SELECT count(*) FROM history").Scan(&events); e != nil {
						t.Fatal(e)
					}
					if events != 3 || recoveryBody(t, s, jobs[1].ID) != before {
						t.Fatal("decode failure changed job or history")
					}
				})
			}
		}
	}
}

func TestStartupRecoveryKeepsOrderAndSaveBoundaries(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	active := Job{Source: "active", State: "active", Retry: &PublicationRetry{Count: 2, Due: time.Now().UTC().Add(time.Hour), Cause: "saved cause"}}
	skipped := Job{Source: "skipped", State: "skipped", SourceHash: "saved version", Owned: []OwnedFile{{Path: "library/missing", Hash: "old bytes"}}}
	published := Job{Source: "published", State: "published", Owned: skipped.Owned}
	if e := s.save(&active, &skipped, &published); e != nil {
		t.Fatal(e)
	}
	// The newest ownership hold and skip migration must commit before the
	// oldest recovery save fails. Recovery has never been one transaction.
	if _, e := s.db.Exec(`CREATE TRIGGER stop_recovery BEFORE INSERT ON history WHEN NEW.state='queued'
		BEGIN SELECT RAISE(ABORT, 'synthetic recovery history failure'); END`); e != nil {
		t.Fatal(e)
	}
	s.Close()
	data := filepath.Join(filepath.Dir(s.InputPath), "data")
	opened, e := Open(data, s.InputPath, s.OutputPath)
	if opened != nil {
		opened.Close()
	}
	if e == nil || !strings.Contains(e.Error(), "synthetic recovery history failure") {
		t.Fatal("recovery history failure was lost", e)
	}
	s.db, e = sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	for _, j := range []Job{published, skipped, active} {
		got, e := s.Get(j.ID)
		if e != nil {
			t.Fatal(e)
		}
		if j.ID == active.ID {
			if !reflect.DeepEqual(got, active) {
				t.Fatal("failed recovery save changed active job")
			}
		} else if got.State != "held" || got.Message == "" || (j.ID == skipped.ID && got.SkippedSourceHash != skipped.SourceHash) {
			t.Fatalf("newer ownership hold or skip migration was lost: %+v", got)
		}
	}
	if _, e := s.db.Exec("DROP TRIGGER stop_recovery"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	got, e := s.Get(active.ID)
	if e != nil || got.State != "queued" || !reflect.DeepEqual(got.Retry, active.Retry) {
		t.Fatalf("restart lost recovered work or its retry: %+v %v", got, e)
	}
}

func TestQueueSelectsOldestDueJob(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	now := time.Now().UTC()
	jobs := []Job{
		{Source: "oldest delayed", State: "queued", Retry: &PublicationRetry{Count: 1, Due: now.Add(time.Hour)}},
		{Source: "older due", State: "queued", Retry: &PublicationRetry{Count: 2, Due: now.Add(-time.Minute)}},
		{Source: "newer same deadline", State: "queued", Retry: &PublicationRetry{Count: 1, Due: now.Add(-time.Minute)}},
		{Source: "newer due earlier", State: "queued", Retry: &PublicationRetry{Count: 3, Due: now.Add(-time.Hour)}},
		{Source: "zero deadline", State: "queued", Retry: &PublicationRetry{Count: 1}},
		{Source: "newest ready", State: "queued"},
	}
	for i := range jobs {
		if e := s.save(&jobs[i]); e != nil {
			t.Fatal(e)
		}
	}
	// Keep the existing Go decoding rules: later case-insensitive keys win,
	// and unknown fields are allowed. Database JSON projection is not equal.
	raw := recoveryBody(t, s, jobs[1].ID)
	raw = strings.Replace(raw, `"State":"queued"`, `"State":"held"`, 1)
	raw = raw[:len(raw)-1] + `,"State":"held","state":"queued","FutureEvidence":"retained"}`
	if _, e := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, jobs[1].ID); e != nil {
		t.Fatal(e)
	}
	for _, selected := range []int{1, 2, 3, 4, 5} {
		if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
			t.Fatalf("due work did not run: ran=%v error=%v", ran, e)
		}
		jobs[selected].State = "review" // No source approval: do not publish.
		for i, before := range jobs {
			got, e := s.Get(before.ID)
			if e != nil || got.State != before.State || got.Attempt != 0 || !reflect.DeepEqual(got.Retry, before.Retry) {
				t.Fatalf("wrong queue order or changed retry at %d: %+v %v", i, got, e)
			}
		}
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatalf("delayed work ran: ran=%v error=%v", ran, e)
	}
	before, e := s.Get(jobs[0].ID)
	if e != nil || !reflect.DeepEqual(before, jobs[0]) {
		t.Fatal("queue selection changed delayed work", e)
	}
}

func TestStartupSkipMigrationSurvivesHoldSaveFailure(t *testing.T) {
	s, _ := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "skipped", State: "skipped", SourceHash: "saved version", Owned: []OwnedFile{{Path: "library/missing", Hash: "old bytes"}}}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	// The skip migration and ownership hold are separate saves of one job.
	if _, e := s.db.Exec(`CREATE TRIGGER stop_hold BEFORE INSERT ON history WHEN NEW.state='held'
		BEGIN SELECT RAISE(ABORT, 'synthetic hold history failure'); END`); e != nil {
		t.Fatal(e)
	}
	s.Close()
	data := filepath.Join(filepath.Dir(s.InputPath), "data")
	opened, e := Open(data, s.InputPath, s.OutputPath)
	if opened != nil {
		opened.Close()
	}
	if e == nil || !strings.Contains(e.Error(), "synthetic hold history failure") {
		t.Fatal("hold history failure was lost", e)
	}
	s.db, e = sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	j.Revision++
	j.SkippedSourceHash = j.SourceHash
	got, e := s.Get(j.ID)
	if e != nil || !reflect.DeepEqual(got, j) {
		t.Fatalf("hold failure lost the earlier migration or changed other state: %+v %v", got, e)
	}
	events, e := s.History(j.ID)
	if e != nil || len(events) != 1 || events[0].State != "skipped" {
		t.Fatalf("failed hold changed history: %+v %v", events, e)
	}
}

func replaceSyntheticJob(t *testing.T, db *sql.DB, oldID, newID int64, source, body string) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM jobs WHERE id=?", oldID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", newID, source, body); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestJobIDMismatchPrecedesRecoveryAndQueue(t *testing.T) {
	for _, operation := range []string{"recovery", "queue"} {
		for _, corrupt := range []struct {
			index  int
			rowKey int64
		}{{0, 1}, {0, 0}, {0, -1}, {1, 2}} {
			t.Run(fmt.Sprintf("%s/row%d", operation, corrupt.rowKey), func(t *testing.T) {
				s, _ := testStore(t)
				defer func() { s.Close() }()
				state := "queued"
				if operation == "recovery" {
					state = "active"
				}
				jobs := []Job{{Source: "oldest", State: state}, {Source: "newest", State: state}}
				if e := s.save(&jobs[0], &jobs[1]); e != nil {
					t.Fatal(e)
				}
				// A newer corrupt row could overwrite the unread older row during
				// recovery. An older corrupt row must stop even earlier saves.
				bad, other := jobs[corrupt.index], jobs[1-corrupt.index]
				raw := recoveryBody(t, s, bad.ID)
				raw = strings.Replace(raw, fmt.Sprintf(`"ID":%d`, bad.ID), fmt.Sprintf(`"ID":%d`, other.ID), 1)
				replaceSyntheticJob(t, s.db, bad.ID, corrupt.rowKey, bad.Source, raw)
				keys := []int64{jobs[0].ID, jobs[1].ID}
				keys[corrupt.index] = corrupt.rowKey
				before := []string{recoveryBody(t, s, keys[0]), recoveryBody(t, s, keys[1])}
				history := make([][]Event, len(jobs))
				for i, j := range jobs {
					var e error
					if history[i], e = s.History(j.ID); e != nil {
						t.Fatal(e)
					}
				}
				var got error
				if operation == "recovery" {
					s.Close()
					data := filepath.Join(filepath.Dir(s.InputPath), "data")
					opened, e := Open(data, s.InputPath, s.OutputPath)
					if opened != nil {
						opened.Close()
					}
					got = e
					s.db, e = sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
					if e != nil {
						t.Fatal(e)
					}
				} else {
					if e := s.SetSettings(0, true); e != nil {
						t.Fatal(e)
					}
					if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
						t.Fatalf("paused worker: ran=%v error=%v", ran, e)
					}
					if e := s.SetSettings(0, false); e != nil {
						t.Fatal(e)
					}
					var ran bool
					ran, got = s.ProcessOne(t.Context())
					if ran {
						t.Fatal("work started with a mismatched job identifier")
					}
				}
				want := fmt.Sprintf("stored job identifier %d does not match row key %d", other.ID, corrupt.rowKey)
				if got == nil || got.Error() != want {
					t.Fatalf("got %v, want %s", got, want)
				}
				for i, j := range jobs {
					events, e := s.History(j.ID)
					if e != nil || !reflect.DeepEqual(events, history[i]) || recoveryBody(t, s, keys[i]) != before[i] {
						t.Fatalf("identifier mismatch changed job %d or history: %v", keys[i], e)
					}
				}
			})
		}
	}
}
