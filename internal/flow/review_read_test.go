package flow

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// Review must discard irrelevant rows only after validating them, and preserve
// the same newest-first results and errors as the complete job list.
func TestReviewJobsPreservesListBehavior(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := s.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	first := recordingSearchJob(t, s)
	other := Job{Source: "other.flac", State: "published", Message: strings.Repeat("x", 2<<20)}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	last := Job{Source: "last.flac", State: "review"}
	if err := s.save(&last); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var expected []ReviewListItem
	for _, j := range all {
		if j.State == "review" {
			item := reviewListItem(&j)
			item.Reason = ReasonManual
			expected = append(expected, item)
		}
	}
	var got []ReviewListItem
	_, _, err = s.VisitReviewPage(0, func(j ReviewListItem) { got = append(got, j) })
	if err != nil || !reflect.DeepEqual(got, expected) || len(got) != 2 || got[0].ID != last.ID || got[1].ID != first.ID {
		t.Fatalf("review list = %#v, error = %v", got, err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body = '{' WHERE id = ?", other.ID); err != nil {
		t.Fatal(err)
	}
	_, listErr := s.List()
	got = nil
	_, total, err := s.VisitReviewPage(0, func(j ReviewListItem) { got = append(got, j) })
	expected = append([]ReviewListItem{{ID: other.ID, Source: other.Source, Damaged: true}}, expected...)
	if listErr == nil || err != nil || total != 2 || !reflect.DeepEqual(got, expected) {
		t.Fatalf("malformed unrelated row: list error = %v, review error = %v, results = %v", listErr, err, got)
	}
}

// A second connection changes a row immediately before the instrumented read.
func TestReviewReadConcurrentOversizedJob(t *testing.T) {
	for _, view := range []string{"list", "links", "target"} {
		for _, current := range []bool{false, true} {
			t.Run(view+map[bool]string{false: "/old", true: "/current"}[current], func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				if view == "list" && current {
					if err := s.SetAutoMatchEnabled(false, 0); err != nil {
						t.Fatal(err)
					}
				}
				j := recordingSearchJob(t, s)
				path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
				writer, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer writer.Close()
				connector, err := sqlite.NewConnector(path)
				if err != nil {
					t.Fatal(err)
				}
				var changed, transferred bool
				before := func(q string) error {
					if changed || !strings.Contains(q, "FROM jobs") {
						return nil
					}
					_, err := writer.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), j.ID)
					changed = err == nil
					return err
				}
				original := s.db
				monitored := sql.OpenDB(qqBoundsConnector{Connector: connector, beforeQuery: before, allQueries: true, large: &transferred})
				monitored.SetMaxOpenConns(1)
				s.db = monitored
				defer func() { s.db = original; monitored.Close() }()
				if current {
					var selected Job
					switch view {
					case "list":
						_, _, err = s.VisitReviewPage(0, func(ReviewListItem) {})
					case "links":
						_, err = s.LinkTargets(t.Context(), j, "", 0)
					case "target":
						selected, err = s.ReviewJob(j.ID)
					}
					if view == "target" {
						if err != nil || transferred || selected.Message != j.Message {
							t.Fatalf("target snapshot error=%v transferred=%v", err, transferred)
						}
					} else if err != nil || !transferred {
						t.Fatalf("compatible %s read error=%v transferred=%v", view, err, transferred)
					}
					if view == "list" {
						// The writer inflated an undisplayed message. A later update to
						// another job must not transfer this unchanged body again.
						if _, err := writer.Exec(`INSERT INTO jobs(source,body) VALUES('second','{"ID":2,"Source":"second","State":"review"}')`); err != nil {
							t.Fatal(err)
						}
						transferred = false
						var ids []int64
						next, total, err := s.VisitReviewPage(0, func(item ReviewListItem) { ids = append(ids, item.ID) })
						if err != nil || transferred || total != 2 || next != 0 || !reflect.DeepEqual(ids, []int64{2, j.ID}) {
							t.Fatalf("updated page = %v, total=%d next=%d large transfer=%t error=%v", ids, total, next, transferred, err)
						}
					}
				} else {
					if view == "target" {
						_, err = s.Get(j.ID)
					} else {
						_, err = s.list()
					}
					if err != nil || !transferred {
						t.Fatalf("old error=%v transferred=%v", err, transferred)
					}
				}
				if !changed {
					t.Fatal("writer did not change row")
				}
			})
		}
	}
}

func TestReviewReleaseComparisonBindsDisplayedRow(t *testing.T) {
	for _, field := range []string{"body", "source"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j, _ := releaseReview(t, s)
			displayed, err := s.ReviewJob(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			initial, err := s.ReviewReleaseValuesForJob(displayed)
			if err != nil || initial.Problem != "" || initial.Token == "" {
				t.Fatalf("valid comparison: %+v %v", initial, err)
			}
			writer, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			if field == "body" {
				_, err = writer.Exec("UPDATE jobs SET body=json_set(body,'$.Message','new text') WHERE id=?", j.ID)
			} else {
				_, err = writer.Exec("UPDATE jobs SET source='changed source' WHERE id=?", j.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			// The previous ID-only read still returns a selectable comparison.
			old, err := s.ReviewReleaseValues(j.ID)
			if err != nil || old.Problem != "" || old.Token == "" {
				t.Fatalf("old comparison did not reproduce the misleading view: %+v %v", old, err)
			}
			if _, err = s.ReviewReleaseValuesForJob(displayed); err == nil || !strings.Contains(err.Error(), "displayed review changed") {
				t.Fatalf("comparison did not refuse changed %s: %v", field, err)
			}
		})
	}
}

func TestQQMusicHistoryConcurrentOversizedSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.ChineseAlbumHistory = []ChineseAlbumDecision{{Snapshot: 999}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO chinese_album_snapshots(id,body) VALUES(999,'{}')"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	connector, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	var changed, transferred bool
	before := func(q string) error {
		if changed || !strings.Contains(q, "FROM chinese_album_snapshots") {
			return nil
		}
		_, err := writer.Exec("UPDATE chinese_album_snapshots SET body=? WHERE id=999", strings.Repeat("x", MaxInitialRecordBytes+1))
		changed = err == nil
		return err
	}
	original := s.db
	monitored := sql.OpenDB(qqBoundsConnector{Connector: connector, beforeQuery: before, allQueries: true, large: &transferred})
	monitored.SetMaxOpenConns(1)
	s.db = monitored
	defer func() { s.db = original; monitored.Close() }()
	_, err = s.QQMusicReviewJob(j.ID)
	if !changed || transferred || err == nil || !strings.Contains(err.Error(), "oversized") {
		t.Fatalf("changed=%v transferred=%v error=%v", changed, transferred, err)
	}
	var size int
	if err := writer.QueryRow("SELECT octet_length(body) FROM chinese_album_snapshots WHERE id=999").Scan(&size); err != nil || size != MaxInitialRecordBytes+1 {
		t.Fatalf("snapshot changed: %d %v", size, err)
	}
}

// Opening a pre-index database must derive membership from the saved body,
// even with a separate capacity hold and a display too large for the cache.
func TestReviewListLegacyHoldAndReplacement(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	if err := s.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	j := recordingSearchJob(t, s)
	if _, err := s.db.Exec(`DROP TRIGGER review_list_insert; DROP TRIGGER review_list_update;
 DROP TRIGGER review_list_delete; DROP TABLE review_list`); err != nil {
		t.Fatal(err)
	}
	title := strings.Repeat("legacy title ", maxReviewListItemBytes/10)
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.TITLE',json_array(?)) WHERE id=?`, title, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err := s.db.Exec(`INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,'')`, j.ID, editionBodyDigest(raw)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	var items []ReviewListItem
	next, total, err := s.VisitReviewPage(0, func(item ReviewListItem) { items = append(items, item) })
	if err != nil || next != 0 || total != 0 || len(items) != 0 {
		t.Fatalf("Review lists a song on hold: count=%d total=%d next=%d error=%v", len(items), total, next, err)
	}
	assertHeldEvidence(t, s, j.ID, raw, editionBodyDigest(raw), "")
	if _, err = s.db.Exec("DELETE FROM edition_capacity_holds"); err != nil {
		t.Fatal(err)
	}
	next, total, err = s.VisitReviewPage(0, func(item ReviewListItem) { items = append(items, item) })
	if err != nil || next != 0 || total != 1 || len(items) != 1 || items[0].ID != j.ID || items[0].Title != title || items[0].Artists != "甲, 乙" {
		t.Fatalf("legacy page count=%d total=%d next=%d error=%v", len(items), total, next, err)
	}
	// REPLACE on the unique source can delete the old key implicitly.
	if _, err := s.db.Exec(`INSERT OR REPLACE INTO jobs(id,source,body) VALUES(7,?1,json_object('ID',7,'State','review','Source',?1))`, j.Source); err != nil {
		t.Fatal(err)
	}
	items = nil
	_, total, err = s.VisitReviewPage(0, func(item ReviewListItem) { items = append(items, item) })
	if err != nil || total != 1 || len(items) != 1 || items[0].ID != 7 || items[0].Title != "" {
		t.Fatalf("replacement page=%v total=%d error=%v", items, total, err)
	}
}

// Review list validation must leave the SQLite writer lock free for a separate
// connection. A job changed after its body was read must not install stale data.
func TestReviewListRefreshAllowsSeparateWriter(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, err := s.db.Exec(`WITH RECURSIVE ids(id) AS (VALUES(1) UNION ALL SELECT id+1 FROM ids WHERE id<105)
 INSERT INTO jobs(id,source,body) SELECT id, printf('track-%d',id),
 json_object('ID',id,'State','review','Source',printf('track-%d',id),'Proposed',json_object('Tags',json_object('TITLE',json_array('Original')))) FROM ids`)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	if _, err := writer.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	connector, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	wrote := false
	var writeErr error
	before := func(q string) error {
		if !wrote && strings.Contains(q, "item=?") {
			wrote = true
			_, writeErr = writer.Exec(`UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.TITLE',json_array('Committed')) WHERE id%2=0`)
		}
		return nil
	}
	original := s.db
	monitored := sql.OpenDB(qqBoundsConnector{Connector: connector, beforeExec: before, large: new(bool)})
	monitored.SetMaxOpenConns(1)
	s.db = monitored
	defer func() { s.db = original; monitored.Close() }()
	var items []ReviewListItem
	visit := func(item ReviewListItem) { items = append(items, item) }
	next, total, err := s.VisitReviewPage(0, visit)
	if !wrote || writeErr != nil || err != nil || total != 105 || len(items) != 100 || next != 5 {
		t.Fatalf("wrote=%t write error=%v; page size=%d next=%d total=%d error=%v", wrote, writeErr, len(items), next, total, err)
	}
	next, total, err = s.VisitReviewPage(next, visit)
	if err != nil || next != 0 || total != 105 || len(items) != 105 {
		t.Fatalf("second page next=%d total=%d combined size=%d error=%v", next, total, len(items), err)
	}
	for i, item := range items {
		id := int64(105 - i)
		title := "Original"
		if id%2 == 0 {
			title = "Committed"
		}
		if item.ID != id || item.Title != title {
			t.Fatalf("position %d got (%d, %q), want (%d, %q)", i, item.ID, item.Title, id, title)
		}
	}
}

// The review cache is optional. When a separate writer holds the SQLite lock at
// install time, the page must still show committed rows and install nothing.
func TestReviewListInstallYieldsToHeldWriterLock(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, err := s.db.Exec(`WITH RECURSIVE ids(id) AS (VALUES(1) UNION ALL SELECT id+1 FROM ids WHERE id<3)
 INSERT INTO jobs(id,source,body) SELECT id, printf('track-%d',id),
 json_object('ID',id,'State','review','Source',printf('track-%d',id),'Proposed',json_object('Tags',json_object('TITLE',json_array('Original')))) FROM ids`)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	writer, err := sql.Open("sqlite", sqliteDSN(path, 0, false))
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	connector, err := sqlite.NewConnector(sqliteDSN(path, 0, false))
	if err != nil {
		t.Fatal(err)
	}
	var held *sql.Tx
	var writeErr error
	before := func(q string) error {
		if held == nil && writeErr == nil && strings.Contains(q, "item=?") {
			// Commit a change after the refresh read its bodies, then hold the lock
			// with an uncommitted change that the page must not show.
			if _, writeErr = writer.Exec(`UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.TITLE',json_array('Committed')) WHERE id=2`); writeErr == nil {
				if held, writeErr = writer.Begin(); writeErr == nil {
					_, writeErr = held.Exec(`UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.TITLE',json_array('Uncommitted'))`)
				}
			}
		}
		return nil
	}
	original := s.db
	monitored := sql.OpenDB(qqBoundsConnector{Connector: connector, beforeExec: before, large: new(bool)})
	monitored.SetMaxOpenConns(1)
	s.db = monitored
	defer func() { s.db = original; monitored.Close() }()
	var titles []string
	next, total, err := s.VisitReviewPage(0, func(item ReviewListItem) { titles = append(titles, item.Title) })
	if held == nil || writeErr != nil || err != nil || next != 0 || total != 3 || !reflect.DeepEqual(titles, []string{"Original", "Committed", "Original"}) {
		t.Fatalf("held=%t write error=%v; page=%v next=%d total=%d error=%v", held != nil, writeErr, titles, next, total, err)
	}
	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	var installed int
	if err := s.db.QueryRow(`SELECT count(*) FROM review_list WHERE waiting IS NOT NULL OR item IS NOT NULL`).Scan(&installed); err != nil || installed != 0 {
		t.Fatalf("installed entries=%d error=%v", installed, err)
	}
}

func TestSkipReviewOrder(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := s.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	var id []int64
	for i := range 4 {
		id = append(id, autoQueueJob(t, s, fmt.Sprintf("%d.flac", i)).ID)
	}
	published := getJob(t, s, id[2])
	published.State = "published"
	if err := s.save(&published); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ from, skip, next int64 }{
		{id[3], id[1], id[1]}, {id[1], id[0], id[3]}, {id[0], id[3], id[3]}, {id[2], id[1], id[3]},
	} {
		if got, err := s.SkipReviewID(t.Context(), c.from); err != nil || got != c.skip {
			t.Errorf("skip %d: %d, want %d, %v", c.from, got, c.skip, err)
		}
		if got, err := s.NextReviewID(t.Context(), c.from); err != nil || got != c.next {
			t.Errorf("next after %d: %d, want %d, %v", c.from, got, c.next, err)
		}
	}
	for _, n := range []int64{id[0], id[1]} {
		j := getJob(t, s, n)
		j.State = "published"
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.SkipReviewID(t.Context(), id[3]); err != nil || got != 0 {
		t.Errorf("no other song waits: %d, %v", got, err)
	}
}

func TestChangedSourceMessageOnThePages(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	m := metadata()
	j := Job{Source: "a.flac", SourceHash: "new", State: "review", Proposed: m, Approved: &m, Message: changedSource + " Reported by a scan."}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	var before, after string
	read := func(body *string) {
		t.Helper()
		if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(body); err != nil {
			t.Fatal(err)
		}
	}
	read(&before)
	shown := getJob(t, s, j.ID)
	for _, compact := range []bool{false, true} {
		if got := shown.ReviewMessage(compact); got != changedSourceShown+" Reported by a scan." {
			t.Errorf("compact %t: %s", compact, got)
		}
	}
	if _, _, err := s.VisitReviewPage(0, func(ReviewListItem) {}); err != nil {
		t.Fatal(err)
	}
	if read(&after); after != before || !strings.Contains(after, changedSource) || shown.Message != changedSource+" Reported by a scan." {
		t.Error("the display changed the record")
	}
}
