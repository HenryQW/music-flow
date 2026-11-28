package flow

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// An independent SQLite writer changes the leaving track or its destination
// folder group after Leave's checks, before its write transaction begins.
func TestLeaveRefusesWriteAfterPreflight(t *testing.T) {
	for _, action := range []string{"unchanged", "peer_date", "peer_enters_folder", "own_approved", "own_unapproved"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			reviewed := func(path, date string, pos int) Job {
				j := dateReview(t, s, path, date, pos)
				if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, date, "Synthetic edition evidence", true, true); err != nil {
					t.Fatal(err)
				}
				j = identityApprove(t, s, jobAt(t, s, j.Source), false)
				j.State = "published"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				return jobAt(t, s, j.Source)
			}
			join := func(j Job, confirmed bool) Job {
				if err := s.Join([]int64{j.ID}, revisions(j), confirmed, "Synthetic booklet"); err != nil {
					t.Fatal(err)
				}
				return jobAt(t, s, j.Source)
			}
			var leaving Job
			var changed int64
			var update string
			switch action {
			case "own_unapproved":
				leaving = join(dateReview(t, s, "same/a.flac", "2020", 1), true)
				changed, update = leaving.ID, `UPDATE jobs SET body=json_set(body,'$.Message','Synthetic concurrent decision') WHERE id=?`
			default:
				leaving = join(reviewed("same/a.flac", "2020", 1), false)
				// A track of another release in the same folder, with a conflicting date.
				member := join(reviewed("same/c.flac", "2021", 3), false)
				peer := reviewed("same/b.flac", "2020", 2)
				changed = peer.ID
				switch action {
				case "peer_date":
					update = `UPDATE jobs SET body=json_set(body,'$.Approved.Tags.DATE',json('["2021"]')) WHERE id=?`
				case "peer_enters_folder":
					changed, update = member.ID, `UPDATE jobs SET body=json_remove(body,'$.Release') WHERE id=?`
				case "own_approved":
					changed, update = leaving.ID, `UPDATE jobs SET body=json_set(body,'$.Message','Synthetic concurrent decision') WHERE id=?`
				}
			}
			if (leaving.Approved == nil) != (action == "own_unapproved") {
				t.Fatal("fixture has the wrong approval state")
			}
			if leaving.Release == nil {
				t.Fatal("fixture track is not a release member")
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			const raw = "SELECT body FROM jobs WHERE id=?"
			leavingBody := savedRaw(t, s, raw, leaving.ID)
			wrote := false
			var afterBody string
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				if wrote {
					return nil
				}
				wrote = true
				if update == "" {
					return nil
				}
				if _, err := other.Exec(update, changed); err != nil {
					return err
				}
				return other.QueryRow(raw, changed).Scan(&afterBody)
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			before := initialRawState(t, s)
			err = s.Leave(leaving.ID, leaving.Revision)
			if !wrote {
				t.Fatalf("writer boundary was not reached: %v", err)
			}
			if action == "unchanged" {
				if err != nil {
					t.Fatalf("unchanged control refused: %v", err)
				}
				if got := jobAt(t, s, leaving.Source); got.Release != nil {
					t.Fatal("control kept the membership")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatalf("stale removal accepted: %v", err)
			}
			if after := initialRawState(t, s); after[0] == before[0] || after[2] != before[2] {
				t.Fatal("the writer changed nothing, or the refusal wrote history")
			}
			if savedRaw(t, s, raw, changed) != afterBody || changed != leaving.ID && savedRaw(t, s, raw, leaving.ID) != leavingBody {
				t.Fatal("refused removal overwrote a job")
			}
			if action == "peer_date" || action == "peer_enters_folder" {
				fresh := jobAt(t, s, leaving.Source)
				if err := s.Leave(fresh.ID, fresh.Revision); err == nil || !strings.Contains(err.Error(), "conflicts with approved track") {
					t.Fatalf("expected a release date conflict after reload, got %v", err)
				}
			}
		})
	}
}
