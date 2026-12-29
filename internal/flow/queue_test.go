package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestQueueOrdinaryWritesAfterWarmup(t *testing.T) {
	for _, independent := range []bool{false, true} {
		t.Run(fmt.Sprintf("independent=%t", independent), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			writer := s.db
			if independent {
				var e error
				writer, e = sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data/music-flow.sqlite"))
				if e != nil {
					t.Fatal(e)
				}
				defer writer.Close()
			}
			// Outside Unix nanosecond range, with a nonzero fraction and offset.
			due := time.Date(2500, 2, 3, 4, 5, 6, 123456789, time.FixedZone("synthetic", 3600))
			jobs := []Job{{Source: "moved"}, {Source: "cancelled"}, {Source: "deleted"}}
			for i := range jobs {
				jobs[i].State, jobs[i].Retry = "queued", &PublicationRetry{Count: 1, Due: due}
				if e := s.save(&jobs[i]); e != nil {
					t.Fatal(e)
				}
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("future work ran during warmup", e)
			}
			if !s.queued[jobs[0].ID].due.Equal(due) {
				t.Fatal("projection lost the exact deadline")
			}
			if e := s.Action(jobs[1].ID, jobs[1].Revision, "cancel"); e != nil {
				t.Fatal(e)
			}
			if _, e := writer.Exec("DELETE FROM jobs WHERE id=?", jobs[2].ID); e != nil {
				t.Fatal(e)
			}
			old := jobs[0].ID
			jobs[0].ID, jobs[0].Retry = 10, &PublicationRetry{Count: 2, Due: time.Now().Add(-time.Minute)}
			raw, e := json.Marshal(jobs[0])
			if e != nil {
				t.Fatal(e)
			}
			replaceSyntheticJob(t, writer, old, jobs[0].ID, jobs[0].Source, string(raw))
			// Go accepts unknown fields and later duplicate/case variants.
			// A JSON index or narrow decoder could select the wrong state/time.
			body := `{"ID":4,"Source":"entered","State":"held","State":"failed","state":"queued","Retry":{"Count":1,"Due":"2500-01-01T00:00:00.123456789Z"},"retry":{"Due":"2000-01-01T00:00:00.987654321Z"},"FutureEvidence":"kept"}`
			if _, e = writer.Exec("INSERT INTO jobs(id,source,body) VALUES(4,'entered',?)", body); e != nil {
				t.Fatal(e)
			}
			for _, id := range []int64{4, 10} {
				if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
					t.Fatal("changed due row did not run", e)
				}
				j, e := s.Get(id)
				if e != nil || j.State != "review" || j.Attempt != 0 {
					t.Fatalf("wrong selection or source approval bypass: %+v %v", j, e)
				}
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("cancelled, deleted or moved old key remained queued", e)
			}
			j, e := s.Get(jobs[1].ID)
			if e != nil || j.State != "skipped" || j.Retry != nil {
				t.Fatal("cancel lost its state or retry reset", e)
			}
		})
	}
}

func TestQueueChangedNonqueuedValidation(t *testing.T) {
	for _, body := range []string{`{`, `{"ID":2,"State":"published","Attempt":"invalid"}`, `{"ID":2,"State":"review","Retry":{"Due":"invalid"}}`, `{"ID":1,"State":"review"}`} {
		t.Run(body, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			ready, other := Job{Source: "ready", State: "review"}, Job{Source: "other", State: "review"}
			if e := s.save(&ready, &other); e != nil {
				t.Fatal(e)
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("warmup", e)
			}
			ready.queue()
			if e := s.save(&ready); e != nil {
				t.Fatal(e)
			}
			before := recoveryBody(t, s, ready.ID)
			events, e := s.History(ready.ID)
			if e != nil {
				t.Fatal(e)
			}
			writer, e := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data/music-flow.sqlite"))
			if e != nil {
				t.Fatal(e)
			}
			defer writer.Close()
			if _, e = writer.Exec("UPDATE jobs SET body=? WHERE id=?", body, other.ID); e != nil {
				t.Fatal(e)
			}
			if e = s.SetSettings(0, true); e != nil {
				t.Fatal(e)
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("pause read changed jobs", e)
			}
			if e = s.SetSettings(0, false); e != nil {
				t.Fatal(e)
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e == nil {
				t.Fatal("invalid changed nonqueued row did not block reservation", e)
			}
			got, e := s.History(ready.ID)
			if e != nil || !reflect.DeepEqual(events, got) || recoveryBody(t, s, ready.ID) != before {
				t.Fatal("validation failure changed ready work or History", e)
			}
		})
	}
}

func TestQueueReservationRollback(t *testing.T) {
	for _, failure := range []struct{ name, trigger string }{
		{"history", `CREATE TRIGGER refuse_reservation BEFORE INSERT ON history WHEN NEW.state='review' BEGIN SELECT RAISE(ABORT,'synthetic reservation failure'); END`},
		{"acknowledgement", `CREATE TRIGGER refuse_reservation BEFORE DELETE ON job_changes BEGIN SELECT RAISE(ABORT,'synthetic reservation failure'); END`},
	} {
		t.Run(failure.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := Job{Source: "queued", State: "queued", Retry: &PublicationRetry{Count: 1, Due: time.Now().Add(time.Hour)}}
			removed := Job{Source: "deleted", State: "queued", Retry: j.Retry}
			if e := s.save(&j, &removed); e != nil {
				t.Fatal(e)
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("warmup", e)
			}
			projection := maps.Clone(s.queued)
			j.Retry = nil
			j.InitialReview = &InitialReview{Revision: j.Revision + 1}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			if _, e := s.db.Exec("DELETE FROM jobs WHERE id=?", removed.ID); e != nil {
				t.Fatal(e)
			}
			if _, e := s.db.Exec(failure.trigger); e != nil {
				t.Fatal(e)
			}
			before := recoveryBody(t, s, j.ID)
			events, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			if ran, e := s.ProcessOne(t.Context()); !ran || e == nil || !strings.Contains(e.Error(), "synthetic reservation failure") {
				t.Fatal("failed source-approval save changed its result", ran, e)
			}
			var marks int
			if e = s.db.QueryRow("SELECT count(*) FROM job_changes").Scan(&marks); e != nil {
				t.Fatal(e)
			}
			got, e := s.History(j.ID)
			if e != nil || marks != 2 || !reflect.DeepEqual(s.queued, projection) || recoveryBody(t, s, j.ID) != before || !reflect.DeepEqual(got, events) {
				t.Fatal("rollback lost marks, installed candidate memory, or changed job/History", e)
			}
			if _, e = s.db.Exec("DROP TRIGGER refuse_reservation"); e != nil {
				t.Fatal(e)
			}
			if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
				t.Fatal("rollback lost ready work", e)
			}
			saved, e := s.Get(j.ID)
			if e != nil || saved.InitialReview != nil || saved.Revision != j.Revision+1 {
				t.Fatal("reservation bypassed normal save invalidation", e)
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("rollback or deletion created duplicate work", e)
			}
		})
	}
}

func TestQueueStartupBeforeTriggerInstallation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "older queued row", State: "queued"}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	if e := s.SetSettings(0, true); e != nil {
		t.Fatal(e)
	}
	// Reproduce the earlier schema, whose existing rows have no marks.
	if _, e := s.db.Exec(`DROP TRIGGER jobs_insert; DROP TRIGGER jobs_update;
		DROP TRIGGER jobs_delete; DROP TABLE job_changes`); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("startup lost pause", e)
	}
	if e := s.SetSettings(0, false); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
		t.Fatal("startup omitted a row from before trigger installation", e)
	}
	// The next process must rebuild from all rows even after marks were cleared.
	s.Close()
	s = reopen()
	j.State = "queued"
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); !ran || e != nil {
		t.Fatal("restart did not track later writes", e)
	}
}

func TestQueueDoesNotReserveActiveJobTwice(t *testing.T) {
	s, _, j := retryFixture(t, false)
	defer s.Close()
	j.Retry = &PublicationRetry{Count: 1, Due: time.Now().Add(time.Hour)}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("warmup", e)
	}
	retryDue(t, s, j)
	inspect := inspectStaged
	defer func() { inspectStaged = inspect }()
	started, release := make(chan struct{}, 1), make(chan struct{})
	inspectStaged = func(path string) (Metadata, error) {
		started <- struct{}{}
		<-release
		return inspect(path)
	}
	result := make(chan error, 1)
	go func() { _, e := s.ProcessOne(t.Context()); result <- e }()
	<-started
	// The first worker has committed its reservation, but has not completed.
	ran, e := s.ProcessOne(t.Context())
	close(release)
	first := <-result
	if ran || e != nil || first != nil {
		t.Fatal("active job was reserved twice", ran, e, first)
	}
	saved, e := s.Get(j.ID)
	if e != nil || saved.State != "published" || saved.Attempt != 1 {
		t.Fatal("reservation or publication changed", e)
	}
	events, e := s.History(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	starts := 0
	for _, event := range events {
		if event.State == "active" && event.Message == "Preparing and validating a private listening copy." {
			starts++
		}
	}
	if starts != 1 {
		t.Fatal("duplicate reservation History", starts)
	}
}

// An older version saved first approvals without the current 524288-byte
// check. Such a record retains its metadata and has no record size cap:
// restart keeps it queued and the worker publishes its saved approval.
func TestLegacyOversizedApprovalPublishesAfterRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	// Each value stays within the 65536-byte tag limit. Chinese text would add
	// a separate conversion review.
	tags := map[string][]string{"TITLE": {"Synthetic Song"}, "ARTIST": {"Example Artist"}, "ALBUM": {"Example Album"},
		"ALBUMARTIST": {"Example Artist"}, "TRACKNUMBER": {"3/12"}, "DISCNUMBER": {"1/1"}}
	for i := range 6 {
		tags["COMMENT"] = append(tags["COMMENT"], fmt.Sprintf("Synthetic liner note %d\n", i)+strings.Repeat("Recorded in a synthetic room.\n", 2000))
	}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if n, e := s.Scan(t.Context()); e != nil || n != 1 {
		t.Fatalf("scan %d: %v", n, e)
	}
	j := mustJob(t, s)
	jobs, e := s.List()
	if e != nil {
		t.Fatal(e)
	}
	// Build the ordinary approval and save it as the older version did.
	if e = s.constructApproval(&j, j.Revision, j.Proposed, "Synthetic release material and listening check; no catalogue identifier.", false, false, false, true, j.Profile, jobs, nil, false, nil); e == nil || !strings.Contains(e.Error(), "524288") {
		t.Fatal("expected the current approval size check", e)
	}
	b, e := json.Marshal(jobForSave(j))
	if e != nil || len(b) <= MaxInitialRecordBytes || j.State != "queued" || !reflect.DeepEqual(j.Approved.Tags["COMMENT"], tags["COMMENT"]) {
		t.Fatalf("legacy approval has %d bytes in state %s: %v", len(b), j.State, e)
	}
	if _, e = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != string(b) {
		t.Fatal("startup rewrote the queued record")
	}
	assertCapacityHold(t, s, j.ID, false)
	j = runJob(t, s)
	if j.State != "published" || !reflect.DeepEqual(j.Approved.Tags["COMMENT"], tags["COMMENT"]) {
		t.Fatalf("%s: %s", j.State, j.Message)
	}
	if len(recoveryBody(t, s, j.ID)) <= MaxInitialRecordBytes {
		t.Fatal("published record lost retained metadata")
	}
	got, e := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if e != nil || !reflect.DeepEqual(got.Tags["COMMENT"], tags["COMMENT"]) {
		t.Fatal("published file lost approved metadata", e)
	}
}
