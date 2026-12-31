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
		`{"ID":10,"Source":"approved.flac","State":"published","Proposed":{"Tags":{"TITLE":["ignored"]}},"Approved":{"Tags":{"TITLE":["Saved","Title"]},"ArtworkSHA256":"ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb","ArtworkBytes":1},"ApprovalNote":"evidence"}`,
		`{"ID":20,"Source":"approved-second.flac","State":"published","Approved":{"Tags":{"TITLE":["Saved","Second"]}},"Unknown":"accepted"}`,
		`{"ID":30,"State":"published","Approved":{},"Pending":{}}`,
		`{"ID":40,"State":"review"}`,
		`{}`,
		`{"ID":60,"Source":"empty.flac","State":"published","Proposed":{"Tags":{"TITLE":["not the approved title"]}},"Approved":{}}`,
		`{"ID":70,"Source":"unapproved.flac","State":"published","Proposed":{"Tags":{"TITLE":["Imported"]}}}`,
		`{"ID":80,"Source":"null-approval.flac","State":"published","Approved":null}`,
	} {
		if _, e := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", (i+1)*10, fmt.Sprint(i), body); e != nil {
			t.Fatal(e)
		}
	}
	want := LinkTargetPage{Found: []LinkTarget{{ID: 60, Source: "empty.flac"}, {ID: 20, Source: "approved-second.flac", Title: "Saved / Second"}, {ID: 10, Source: "approved.flac", Title: "Saved / Title"}}}
	got, e := s.LinkTargets(t.Context(), Job{ID: 40}, "", 0)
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
	// Malformed unrelated fields must fail a complete read. If both ends are
	// invalid, the newest row's error still wins. No target needs such a row.
	for _, corrupt := range []string{"null", "{", `{"State":"skipped","Attempt":"invalid"}`, `{"State":"review","Retry":{"Due":"invalid"}}`} {
		for _, key := range []int{5, 90} {
			body := corrupt
			if key == 90 {
				body = `{"State":"skipped","Revision":[]}`
			}
			if _, e := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(?, ?, ?)", key, fmt.Sprint("invalid-", key), body); e != nil {
				t.Fatal(e)
			}
			if got, e := s.LinkTargets(t.Context(), Job{ID: 40}, "", 0); e != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("targets beside damaged row %d: got %+v, want %+v: %v", key, got, want, e)
			}
			_, want := s.List()
			if want == nil {
				t.Fatalf("List hides damaged row %d", key)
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

// Each page of targets names the songs with the same bytes and the damaged
// records, so that a text or a cursor hides neither.
func TestLinkTargetsPages(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source := Job{Source: "new.flac", SourceHash: strings.Repeat("a", 64), State: "review", Proposed: metadata()}
	if e := s.save(&source); e != nil {
		t.Fatal(e)
	}
	var all, same []int64
	for i := range 230 {
		m := metadata()
		m.Tags["TITLE"], m.Tags["ALBUM"] = []string{fmt.Sprintf("Song %d", i)}, []string{"Plain"}
		j := Job{Source: fmt.Sprintf("folder/%d.flac", i), SourceHash: source.SourceHash, State: "published", Proposed: m, Approved: &m, ApprovedSourceHash: strings.Repeat("b", 64)}
		switch i {
		case 3, 200:
			j.ApprovedSourceHash = source.SourceHash
		case 7:
			m.Tags["ALBUM"] = []string{"虛構專輯"}
		case 9:
			j.Pending = &Journal{}
		}
		if e := s.save(&j); e != nil {
			t.Fatal(e)
		}
		if j.ApprovedSourceHash == source.SourceHash {
			same = append([]int64{j.ID}, same...)
		}
		if j.Pending == nil {
			all = append([]int64{j.ID}, all...)
		}
	}
	damaged := autoQueueJob(t, s, "damaged.flac")
	damage(t, s, damaged, `{"ID":%d,"State":"published","Attempt":"invalid"}`)
	ids := func(targets []LinkTarget) (list []int64) {
		for _, one := range targets {
			list = append(list, one.ID)
		}
		return list
	}
	read := func(text string) (found []int64, pages int) {
		for at := int64(0); ; {
			page, e := s.LinkTargets(t.Context(), source, text, at)
			if e != nil || len(page.Found) > 100 || !reflect.DeepEqual(ids(page.Same), same) || !reflect.DeepEqual(page.Damaged, []LinkTarget{{ID: damaged.ID, Source: damaged.Source}}) {
				t.Fatalf("text %q from %d: %d found, same %v, damaged %v, %v", text, at, len(page.Found), ids(page.Same), page.Damaged, e)
			}
			found, pages = append(found, ids(page.Found)...), pages+1
			if at = page.Next; at == 0 {
				return found, pages
			}
		}
	}
	for text, want := range map[string][]int64{"": all, "FOLDER/": all, "虚构专辑": {source.ID + 8}, "none": nil} {
		if found, pages := read(text); !reflect.DeepEqual(found, want) || pages != max(1, (len(want)+99)/100) {
			t.Errorf("text %q: %d songs on %d pages, want %d", text, len(found), pages, len(want))
		}
	}
	// A source without a complete digest has no song with the same bytes.
	source.SourceHash = ""
	if page, e := s.LinkTargets(t.Context(), source, "", 0); e != nil || page.Same != nil {
		t.Errorf("no digest: %v, %v", ids(page.Same), e)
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

func TestStartupRecoversJobsAroundUnusableRecord(t *testing.T) {
	for badIndex := range 3 {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		jobs := []Job{{Source: "oldest", State: "active"}, {Source: "middle", State: "active"}, {Source: "newest", State: "active"}}
		if e := s.save(&jobs[0], &jobs[1], &jobs[2]); e != nil {
			t.Fatal(e)
		}
		const corrupt = `{"State":"published","Attempt":"invalid"}`
		if _, e := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", corrupt, jobs[badIndex].ID); e != nil {
			t.Fatal(e)
		}
		s.Close()
		s = reopen()
		for i, j := range jobs {
			if i == badIndex {
				requireRecordHeld(t, s, j.ID)
				if recoveryBody(t, s, j.ID) != corrupt {
					t.Fatal("the unusable record changed")
				}
			} else if got, e := s.sourceJob(j.Source); e != nil || got.State != "queued" {
				t.Fatalf("%s was not recovered: %q %v", j.Source, got.State, e)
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

// A record with the identifier of another job is held and never saved over
// that job, by startup recovery or by the queue.
func TestJobIDMismatchHoldsOnlyItsRow(t *testing.T) {
	for _, operation := range []string{"recovery", "queue"} {
		for _, corrupt := range []struct {
			index  int
			rowKey int64
		}{{0, 1}, {0, 0}, {0, -1}, {1, 2}} {
			t.Run(fmt.Sprintf("%s/row%d", operation, corrupt.rowKey), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				state := "queued"
				if operation == "recovery" {
					state = "active"
				}
				jobs := []Job{{Source: "oldest", State: state}, {Source: "newest", State: state}}
				if e := s.save(&jobs[0], &jobs[1]); e != nil {
					t.Fatal(e)
				}
				bad, other := jobs[corrupt.index], jobs[1-corrupt.index]
				raw := strings.Replace(recoveryBody(t, s, bad.ID), fmt.Sprintf(`"ID":%d`, bad.ID), fmt.Sprintf(`"ID":%d`, other.ID), 1)
				replaceSyntheticJob(t, s.db, bad.ID, corrupt.rowKey, bad.Source, raw)
				if operation == "recovery" {
					s.Close()
					s = reopen()
				} else if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
					t.Fatalf("other work stopped: ran=%v error=%v", ran, e)
				}
				if recoveryBody(t, s, corrupt.rowKey) != raw {
					t.Fatal("the mismatched record changed")
				}
				requireRecordHeld(t, s, corrupt.rowKey)
				if got, e := s.Get(other.ID); e != nil || got.Source != other.Source || got.State == "active" {
					t.Fatalf("the other job was lost or not recovered: %+v %v", got, e)
				}
			})
		}
	}
}
