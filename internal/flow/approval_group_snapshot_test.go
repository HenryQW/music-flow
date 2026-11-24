package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

func TestOrdinaryApprovalGroupSnapshot(t *testing.T) {
	testApprovalTransactionSnapshots(t, []approvalSnapshotCase{
		{"folder member leaves", "leave", "folder", false},
		{"release member leaves", "leave", "release", false},
		{"folder member enters", "enter", "folder", false},
		{"release member enters", "enter", "release", false},
		{"folder member edited", "peer-body", "folder", false},
		{"release member edited", "peer-body", "release", false},
	})
}

func TestOrdinaryApprovalDateEvidenceChangeAndRestore(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "one.flac", "2020", 1)), false)
	j := saveDate(t, s, dateReview(t, s, "two.flac", "2020", 3))
	before := recoveryBody(t, s, j.ID)
	var historyBefore int
	if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyBefore); err != nil {
		t.Fatal(err)
	}
	hit := dateEvidenceGap(t, s, peer.ID, "SELECT body FROM jobs WHERE id=?")
	err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile)
	if !*hit {
		t.Fatalf("date evidence reread was not reached: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("approval accepted changed date evidence: %v", err)
	}
	var historyAfter int
	if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyAfter); err != nil || historyAfter != historyBefore || recoveryBody(t, s, j.ID) != before {
		t.Fatalf("refusal changed recipient or history: %v", err)
	}
}

// Change the recipient just for the group read, and restore it before approval.
type approvalGroupGapConnector struct {
	driver.Connector
	other    *sql.DB
	id       int64
	original string
	hit      *bool
}

type approvalGroupGapConn struct {
	albumGapSQLiteConn
	gap approvalGroupGapConnector
}

func (c approvalGroupGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, fmt.Errorf("SQLite connection lacks expected interfaces")
	}
	return &approvalGroupGapConn{albumGapSQLiteConn: base, gap: c}, nil
}

func (c *approvalGroupGapConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if *c.gap.hit || query != "SELECT id, source, body FROM jobs ORDER BY id DESC" {
		return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	}
	if _, err := c.gap.other.ExecContext(ctx, "UPDATE jobs SET body=? WHERE id=?", c.gap.original+" ", c.gap.id); err != nil {
		return nil, err
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	return &approvalGroupGapRows{Rows: rows, gap: c.gap}, nil
}

type approvalGroupGapRows struct {
	driver.Rows
	gap approvalGroupGapConnector
}

func (r *approvalGroupGapRows) Close() error {
	if err := r.Rows.Close(); err != nil {
		return err
	}
	if _, err := r.gap.other.Exec("UPDATE jobs SET body=? WHERE id=?", r.gap.original, r.gap.id); err != nil {
		return err
	}
	*r.gap.hit = true
	return nil
}

func TestOrdinaryApprovalRecipientGroupChangeAndRestore(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	before := recoveryBody(t, s, j.ID)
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
	var hit bool
	wrapped := sql.OpenDB(approvalGroupGapConnector{Connector: base, other: other, id: j.ID, original: before, hit: &hit})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	defer original.Close()
	s.db = wrapped
	input := initialInput(j)
	err = s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
	if !hit || err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("recipient/group read mismatch accepted: hit=%v error=%v", hit, err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("refusal changed recipient")
	}
}

func TestOrdinaryApprovalDifferentIdentityGroups(t *testing.T) {
	for _, action := range []string{"unchanged", "release edit", "release leave", "folder edit", "folder leave", "folder enter", "unrelated", "same identity folder edit", "same identity release edit"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, b := initialPair(t, s)
			putSource(t, s, "Album/three.m4a", releaseTags("1/1", "3/3", "three"))
			putSource(t, s, "Other/four.m4a", releaseTags("1/1", "1/1", "four"))
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			folder, unrelated := jobAt(t, s, "Album/three.m4a"), jobAt(t, s, "Other/four.m4a")
			if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Synthetic edition"); err != nil {
				t.Fatal(err)
			}
			a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			approved := a.Proposed
			a.Approved, a.ApprovedSourceHash, a.NewIdentity = &approved, "older source", a.SourceHash
			sameIdentity := strings.HasPrefix(action, "same identity")
			if sameIdentity {
				a.NewIdentity = ""
			}
			if err := s.save(&a); err != nil {
				t.Fatal(err)
			}
			a = jobAt(t, s, a.Source)
			before := recoveryBody(t, s, a.ID)
			var historyBefore int
			if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", a.ID).Scan(&historyBefore); err != nil {
				t.Fatal(err)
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
			begins, wrote := 0, false
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				begins++
				if begins == 1 {
					return nil
				}
				var err error
				switch action {
				case "release edit", "same identity release edit":
					_, err = other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", b.ID)
				case "release leave":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Release',NULL) WHERE id=?", b.ID)
				case "folder edit", "same identity folder edit":
					_, err = other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", folder.ID)
				case "folder leave":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Release',json('{\"ID\":999}')) WHERE id=?", folder.ID)
				case "folder enter":
					_, err = other.Exec("UPDATE jobs SET source='Album/four.m4a',body=json_set(body,'$.Source','Album/four.m4a') WHERE id=?", unrelated.ID)
				case "unrelated":
					_, err = other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", unrelated.ID)
				}
				wrote = err == nil
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			input := initialInput(a)
			err = s.Approve(a.ID, a.Revision, input.Metadata, input.Note, sameIdentity, false, false, true, input.Profile)
			if !wrote {
				t.Fatalf("transaction boundary not reached: %v", err)
			}
			if action == "unchanged" || action == "unrelated" || action == "same identity folder edit" {
				if err != nil {
					t.Fatal(err)
				}
				got := jobAt(t, s, a.Source)
				if got.State != "queued" || (got.Release != nil) != sameIdentity {
					t.Fatal("approval changed the wrong release membership")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatalf("accepted %s: %v", action, err)
			}
			var historyAfter int
			if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", a.ID).Scan(&historyAfter); err != nil || historyAfter != historyBefore || recoveryBody(t, s, a.ID) != before {
				t.Fatalf("refusal changed recipient or history: %v", err)
			}
		})
	}
}

func TestOrdinaryApprovalDifferentIdentityDateEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	peer := identityApprove(t, s, saveDate(t, s, dateReview(t, s, "one.flac", "2020", 1)), false)
	j := dateReview(t, s, "two.flac", "2020", 3)
	if err := s.Join([]int64{j.ID}, revisions(j), true, "Synthetic earlier release"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	approved := j.Proposed
	j.Proposed.Tags["DATE"] = []string{"2020"}
	j.Approved, j.ApprovedSourceHash, j.NewIdentity = &approved, "older source", j.SourceHash
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := recoveryBody(t, s, j.ID)
	hit := dateEvidenceGap(t, s, peer.ID, "SELECT body FROM jobs WHERE id=?")
	err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile)
	if !*hit || err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("destination date reread accepted: hit=%v error=%v", *hit, err)
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("refusal changed recipient")
	}
}

func TestApprovalGroupSnapshotEmptyRootFolder(t *testing.T) {
	for _, entering := range []string{"release", "folder", "unrelated"} {
		t.Run(entering, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`CREATE TABLE jobs(id INTEGER PRIMARY KEY, source TEXT, body TEXT); CREATE TABLE job_changes(id INTEGER)`); err != nil {
				t.Fatal(err)
			}
			s := &Store{db: db}
			jobs, bodies, err := s.listWithGroupBodies(7, ".", true)
			if err != nil || len(jobs) != 0 || len(bodies) != 0 {
				t.Fatalf("empty groups: %v", err)
			}
			body, source := `{"ID":1,"Source":"else/track","Release":{"ID":7}}`, "else/track"
			if entering == "folder" {
				body, source = `{"ID":1,"Source":"track","Release":null}`, "track"
			}
			if entering == "unrelated" {
				body = `{"ID":1,"Source":"else/track","Release":null}`
			}
			if _, err = db.Exec("INSERT INTO jobs VALUES(1,?,?)", source, body); err != nil {
				t.Fatal(err)
			}
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			err = checkGroupBodies(tx, bodies, 7, ".", true)
			if (err != nil) != (entering != "unrelated") {
				t.Fatalf("wrong membership result: %v", err)
			}
		})
	}
}

func TestOrdinaryApprovalRejectsMalformedUnrelatedMembership(t *testing.T) {
	for _, phase := range []string{"group scan", "writer lock"} {
		t.Run(phase, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := initialPair(t, s)
			const source = "Other/quoted \"track\"\n.flac"
			const secret = "synthetic-secret-must-not-appear"
			valid := fmt.Sprintf(`{"ID":999,"Source":%q,"Release":null,"Private":%q}`, source, secret)
			invalid := strings.Replace(valid, `"Release":null`, `"Release":{"ID":0}`, 1)
			body := invalid
			if phase == "writer lock" {
				body = valid
			}
			if _, err := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(999, ?, ?)", source, body); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("INSERT INTO history(job, at, attempt, state, message, profile, source, outputs) VALUES(?, 'before', 1, 'review', 'evidence', 0, 'synthetic', '[]')", j.ID); err != nil {
				t.Fatal(err)
			}
			before := recoveryBody(t, s, j.ID)
			history := func() string {
				t.Helper()
				var result string
				if err := s.db.QueryRow("SELECT json_group_array(json_array(id, job, at, attempt, state, message, profile, source, outputs)) FROM history WHERE job=?", j.ID).Scan(&result); err != nil {
					t.Fatal(err)
				}
				return result
			}
			historyBefore := history()
			wrote := false
			if phase == "writer lock" {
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
				begins := 0
				wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
					begins++
					if begins == 1 {
						return nil
					}
					_, err := other.Exec("UPDATE jobs SET body=? WHERE id=999", invalid)
					wrote = err == nil
					return err
				}})
				wrapped.SetMaxOpenConns(1)
				original := s.db
				defer original.Close()
				s.db = wrapped
			}
			input := initialInput(j)
			err := s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
			want := fmt.Sprintf("job 999 source %q: cannot determine job membership", source)
			if err == nil || !strings.Contains(err.Error(), want) || errors.Unwrap(err) == nil || strings.Contains(err.Error(), secret) {
				t.Fatalf("wrong membership error: %v", err)
			}
			if phase == "writer lock" && !wrote {
				t.Fatal("writer-lock boundary was not reached")
			}
			if recoveryBody(t, s, j.ID) != before || history() != historyBefore {
				t.Fatal("refusal changed recipient or history")
			}
		})
	}
}

func TestOrdinaryApprovalRejectsAmbiguousMember(t *testing.T) {
	for _, body := range []string{
		`{"ID":0,"Source":"Album/ambiguous"}`,
		`{"ID":999,"Source":"Album/ambiguous","Release":{"ID":0}}`,
		`{"ID":999,"Source":"Album/ambiguous","Release":null,"release":{"ID":1}}`,
	} {
		t.Run(body, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := initialPair(t, s)
			if _, err := s.db.Exec("INSERT INTO jobs(id, source, body) VALUES(999, 'Album/ambiguous', ?)", body); err != nil {
				t.Fatal(err)
			}
			before := recoveryBody(t, s, j.ID)
			input := initialInput(j)
			if err := s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile); err == nil {
				t.Fatal("ambiguous group member was accepted")
			}
			if recoveryBody(t, s, j.ID) != before {
				t.Fatal("refusal changed recipient")
			}
		})
	}
}
