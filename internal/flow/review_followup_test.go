package flow

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestReviewLidarrReceiptAndHintsBounded(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	large := strings.Repeat("x", MaxInitialRecordBytes+1)
	if _, err := s.db.Exec("INSERT INTO lidarr_receipt(id,body) VALUES(1,?)", large); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", "report", large); err != nil {
		t.Fatal(err)
	}
	base, err := sqlite.NewConnector(filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	var transferred bool
	original := s.db
	wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, allQueries: true, large: &transferred})
	wrapped.SetMaxOpenConns(1)
	s.db = wrapped
	defer func() { s.db = original; wrapped.Close() }()
	status, err := s.LidarrStatus()
	if transferred {
		t.Fatal("oversized receipt transferred before refusal")
	}
	if err != nil || status.ReceiptProblem == "" || len(status.Hints) != 1 || !status.Hints[0].Invalid {
		t.Fatalf("oversized receipt or held report not visible: %+v %v", status, err)
	}
	if _, err = original.Exec("DELETE FROM lidarr_receipt WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	status, err = s.LidarrStatus()
	if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid || status.Hints[0].State != "held" {
		t.Fatalf("held report lost: %+v %v", status, err)
	}
}

func TestInitialReviewComparisonConcurrentOversize(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j, _ := releaseReview(t, s)
	other := Job{Source: "unrelated"}
	if err := s.save(&other); err != nil {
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
	var changed, transferred bool
	before := func(q string) error {
		if changed || !strings.Contains(q, "FROM release_composers") {
			return nil
		}
		_, err := writer.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), other.ID)
		changed = err == nil
		return err
	}
	original := s.db
	wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: before, allQueries: true, large: &transferred})
	wrapped.SetMaxOpenConns(1)
	s.db = wrapped
	defer func() { s.db = original; wrapped.Close() }()
	view, err := s.InitialReviewView(j.ID, j.Revision, j.SourceHash)
	if !changed || transferred {
		t.Fatalf("changed=%v transferred=%v err=%v", changed, transferred, err)
	}
	if err != nil {
		t.Fatalf("view failed: %v", err)
	}
	if view.ReleaseValues.Token == "" && view.ReleaseValues.Problem == "" {
		t.Fatal("comparison neither complete nor explicitly incomplete")
	}
}

func TestInitialReviewComparisonMatchesDisplayedJob(t *testing.T) {
	for _, field := range []string{"body", "source"} {
		t.Run(field, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j, _ := releaseReview(t, s)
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
				if changed || !strings.Contains(q, "FROM release_composers") {
					return nil
				}
				query := "UPDATE jobs SET body=json_set(body,'$.Message','changed') WHERE id=?"
				if field == "source" {
					query = "UPDATE jobs SET source='changed source' WHERE id=?"
				}
				_, err := writer.Exec(query, j.ID)
				changed = err == nil
				return err
			}
			original := s.db
			wrapped := sql.OpenDB(qqBoundsConnector{Connector: base, beforeQuery: before, allQueries: true, large: &transferred})
			wrapped.SetMaxOpenConns(1)
			s.db = wrapped
			defer func() { s.db = original; wrapped.Close() }()
			p, err := s.InitialReviewView(j.ID, j.Revision, j.SourceHash)
			if err != nil || !changed || p.ReleaseValues.Problem == "" || p.ReleaseValues.Token != "" {
				t.Fatalf("changed=%v view=%+v err=%v", changed, p.ReleaseValues, err)
			}
		})
	}
}

func TestReviewLidarrHintStorageClasses(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	h := LidarrHint{Revision: 1, ReportedPath: "/synthetic/one.flac", Prefix: "/synthetic", Relative: "one.flac", State: "pending"}
	body, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", []byte(h.ReportedPath), body); err != nil {
		t.Fatal(err)
	}
	oversized := []byte(strings.Repeat("界", MaxInitialRecordBytes/3+1))
	if _, err = s.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", oversized, []byte("{}")); err != nil {
		t.Fatal(err)
	}
	status, err := s.LidarrStatus()
	if err != nil || len(status.Hints) != 2 || status.Hints[0].Invalid || status.Hints[0].ReportedPath != h.ReportedPath || !status.Hints[1].Invalid || status.Hints[1].State != "held" {
		t.Fatalf("blob evidence or held diagnostic lost: %+v %v", status, err)
	}
	other := h
	other.ReportedPath, other.Relative = "/synthetic/nested/one.flac", "nested/one.flac"
	body, err = json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("INSERT INTO lidarr_hints(path,body) VALUES(?,?)", other.ReportedPath, string(body)); err != nil {
		t.Fatal(err)
	}
	status, err = s.ReviewLidarrStatus(h.Relative)
	if err != nil || len(status.Hints) != 1 || status.Hints[0].ReportedPath != h.ReportedPath {
		t.Fatalf("scoped read lost the legacy mapping or included an unrelated path: %+v %v", status, err)
	}
}
