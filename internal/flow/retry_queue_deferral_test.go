package flow

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func TestRetryJournalQueueDeferral(t *testing.T) {
	s, reopen, owner := retryFixture(t, false)
	defer func() { s.Close() }()
	// Give fresh work the smaller key, so ordering alone cannot select the owner.
	fresh := owner
	fresh.Pending, fresh.Retry = nil, nil
	if err := s.save(&fresh); err != nil {
		t.Fatal(err)
	}
	owner.ID = 0
	owner.Source = "owner.m4a"
	data, err := s.input.ReadFile(fresh.Source)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.input.WriteFile(owner.Source, data, 0600); err != nil {
		t.Fatal(err)
	}
	owner.Retry = &PublicationRetry{Count: 3, Due: time.Now().Add(20 * time.Second), Cause: "synthetic stale handle"}
	if err = s.save(&owner); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, fresh.ID)
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil || recoveryBody(t, s, fresh.ID) != before {
		t.Fatalf("fresh work changed before deadline: ran=%v err=%v", ran, err)
	}
	retryDue(t, s, owner)
	// A live waiter can follow only the attempt reserved from these exact bytes.
	previous := &publicationAttempt{retryBody: recoveryBody(t, s, owner.ID)}
	s.mu.Lock()
	s.retryAttempts = map[int64]*publicationAttempt{owner.ID: previous}
	s.mu.Unlock()
	inspect := inspectStaged
	started, release := make(chan struct{}), make(chan struct{})
	inspectStaged = func(path string) (Metadata, error) {
		close(started)
		<-release
		return inspect(path)
	}
	result := make(chan error, 1)
	go func() { _, err := s.ProcessOne(t.Context()); result <- err }()
	defer func() {
		close(release)
		if err := <-result; err != nil {
			t.Error(err)
		}
		inspectStaged = inspect
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("due journal owner did not start")
	}
	s.mu.Lock()
	current := s.processing[owner.ID].publication
	linked := previous.next == current && current != nil
	s.mu.Unlock()
	if !linked {
		t.Fatal("reserved retry was not linked to its saved attempt")
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil || recoveryBody(t, s, fresh.ID) != before {
		t.Fatalf("fresh work ran while owner was active: ran=%v err=%v", ran, err)
	}
}

func TestRetryJournalAmbiguityHasNoQueueAuthority(t *testing.T) {
	for _, scenario := range []string{"held", "unapproved", "distant deadline", "duplicate retry", "unicode journal alias", "unsupported journal", "second journal", "bad layout", "oversized owner"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, owner := retryFixture(t, false)
			defer s.Close()
			owner.Retry = &PublicationRetry{Count: 3, Due: time.Now().Add(20 * time.Second), Cause: "synthetic stale handle"}
			if scenario == "unapproved" {
				owner.ApprovedSourceHash = ""
			}
			if scenario == "distant deadline" {
				owner.Retry.Due = time.Now().Add(time.Hour)
			}
			if scenario == "held" {
				owner.State = "held"
			}
			if scenario == "bad layout" {
				owner.Pending.Directory = ".staging/../unsafe"
			}
			if err := s.save(&owner); err != nil {
				t.Fatal(err)
			}
			var transferred bool
			if scenario == "oversized owner" {
				raw := recoveryBody(t, s, owner.ID)
				// JSON permits trailing whitespace. Keep the otherwise eligible journal intact.
				raw += strings.Repeat(" ", MaxInitialRecordBytes+1-len(raw))
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, owner.ID); err != nil {
					t.Fatal(err)
				}
				base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
				if err != nil {
					t.Fatal(err)
				}
				original := s.db
				wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, allQueries: true, large: &transferred})
				s.db = wrapped
				defer func() { s.db = original; wrapped.Close() }()
			}
			if scenario == "second journal" {
				other := owner
				other.ID, other.Source = 0, "other.m4a"
				if err := s.save(&other); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "duplicate retry" || scenario == "unicode journal alias" || scenario == "unsupported journal" {
				raw := recoveryBody(t, s, owner.ID)
				switch scenario {
				case "duplicate retry":
					raw = strings.Replace(raw, `"Retry":`, `"Retry":null,"Retry":`, 1)
				case "unicode journal alias":
					raw = strings.Replace(raw, `"Pending":`, `"Pe\u006eding":null,"Pending":`, 1)
				case "unsupported journal":
					raw = strings.Replace(raw, `"Pending":{`, `"Pending":{"Unknown":true,`, 1)
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, owner.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.update(func(tx *sql.Tx) error {
				if _, err := tx.Exec("DELETE FROM job_changes WHERE 0"); err != nil {
					return err
				}
				_, _, eligible, err := s.retryJournalOwner(tx)
				if err != nil || eligible {
					t.Fatalf("unsafe owner gained queue authority: eligible=%v err=%v", eligible, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if transferred {
				t.Fatal("retry priority transferred an oversized saved job")
			}
		})
	}
}
