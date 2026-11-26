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

func TestReviewBoundsConcurrentTransfer(t *testing.T) {
	for _, part := range []string{"release", "relationship"} {
		for _, phase := range []string{"before", "after"} {
			t.Run(part+"/"+phase, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingSearchJob(t, s)
				otherJob := Job{Source: "unrelated"}
				if err := s.save(&otherJob); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
				writer, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				defer writer.Close()
				base, err := sqlite.NewConnector(path)
				if err != nil {
					t.Fatal(err)
				}
				changed, transferred := false, false
				before := func(q string) error {
					trigger := strings.Contains(q, "FROM jobs")
					if phase == "after" {
						trigger = strings.Contains(q, "SELECT CASE WHEN octet_length(body)")
						if part == "release" {
							trigger = trigger && strings.Contains(q, "ORDER BY id DESC")
						}
					}
					if changed || !trigger {
						return nil
					}
					id := j.ID
					if part == "release" {
						id = otherJob.ID
					}
					_, err := writer.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), id)
					changed = err == nil
					return err
				}
				original := s.db
				wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: before, allQueries: true, large: &transferred})
				wrapped.SetMaxOpenConns(1)
				s.db = wrapped
				defer func() { s.db = original; wrapped.Close() }()
				if part == "release" {
					_, err = s.ReviewReleaseValues(j.ID)
				} else {
					err = s.CheckQQMusicRelationshipDraftReview(j.ID, j.Revision, j.SourceHash)
				}
				if !changed || transferred || (phase == "before" && err == nil) || (phase == "after" && err != nil) {
					t.Fatalf("changed=%v transferred=%v error=%v", changed, transferred, err)
				}
				var n int
				if err := writer.QueryRow("SELECT length(json_extract(body,'$.Message')) FROM jobs WHERE id=?", map[string]int64{"release": otherJob.ID, "relationship": j.ID}[part]).Scan(&n); err != nil || n != MaxInitialRecordBytes+1 {
					t.Fatalf("saved bytes changed: %d %v", n, err)
				}
			})
		}
	}
}

func TestReviewReleaseComparisonBudgetPreservesJobs(t *testing.T) {
	for _, matching := range []bool{false, true} {
		t.Run(fmt.Sprint(matching), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			target := Job{Source: "target", State: "review", Release: &Membership{ID: 1}}
			if err := s.save(&target); err != nil {
				t.Fatal(err)
			}
			want, err := s.ReviewReleaseValues(target.ID)
			if err != nil {
				t.Fatal(err)
			}
			release := ""
			if matching {
				release = `,"Release":{"ID":1}`
			}
			body := `{"Source":"unrelated","Message":"` + strings.Repeat("x", MaxInitialRecordBytes-120) + `"` + release + `}`
			for i := 0; i < MaxInitialJobBytes/len(body)+2; i++ {
				if _, err := s.db.Exec("INSERT INTO jobs(source,body) VALUES(?,?)", fmt.Sprintf("unrelated-%d", i), body); err != nil {
					t.Fatal(err)
				}
			}
			var count, total int
			if err := s.db.QueryRow("SELECT count(*),sum(length(body)) FROM jobs").Scan(&count, &total); err != nil {
				t.Fatal(err)
			}
			got, err := s.ReviewReleaseValues(target.ID)
			if matching && (err == nil || !strings.Contains(err.Error(), "incomplete")) {
				t.Fatalf("missing explicit incomplete result: %v", err)
			}
			if !matching && (err != nil || !reflect.DeepEqual(got, want)) {
				t.Fatalf("unrelated jobs changed comparison: %v", err)
			}
			var afterCount, afterTotal int
			if err := s.db.QueryRow("SELECT count(*),sum(length(body)) FROM jobs").Scan(&afterCount, &afterTotal); err != nil {
				t.Fatal(err)
			}
			if count != afterCount || total != afterTotal {
				t.Fatal("comparison changed saved jobs")
			}
			if !matching {
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE source=?", `{"Attempt":"invalid"}`, "unrelated-0"); err != nil {
					t.Fatal(err)
				}
				_, err := s.ReviewReleaseValues(target.ID)
				if err == nil || !strings.Contains(err.Error(), "cannot unmarshal string into Go struct field Job.Attempt") {
					t.Fatalf("older decode error lost after large unrelated library: %v", err)
				}
			}
		})
	}
}
