package flow

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

type approvalSnapshotCase struct {
	name, action, group string
	bulk                bool
}

// Interleave a second SQLite writer after approval construction and before its transaction.
func TestApprovalTransactionSnapshot(t *testing.T) {
	testApprovalTransactionSnapshots(t, []approvalSnapshotCase{
		{"bulk unchanged", "", "folder", true},
		{"bulk recipient body", "body", "folder", true},
		{"bulk recipient same length body", "same-length", "folder", true},
		{"bulk recipient enlarged", "enlarge", "folder", true},
		{"bulk recipient source", "source", "folder", true},
		{"bulk source mismatch before list", "pre-source", "folder", true},
		{"bulk selected peer body", "peer-body", "folder", true},
		{"bulk recipient hold", "hold", "folder", true},
		{"bulk recipient journal", "journal", "folder", true},
		{"bulk recipient deletion", "remove", "folder", true},
		{"bulk list recipient raw body", "list-raw", "folder", true},
		{"bulk list recipient body", "list-body", "folder", true},
		{"bulk list recipient source", "list-source", "folder", true},
		{"bulk unrelated body", "unrelated", "release", true},
		{"unchanged", "", "folder", false},
		{"recipient body", "body", "folder", false},
		{"recipient same length body", "same-length", "folder", false},
		{"recipient enlarged", "enlarge", "folder", false},
		{"recipient source", "source", "folder", false},
		{"recipient enlarged source", "enlarge-source", "folder", false},
		{"recipient journal", "journal", "folder", false},
		{"recipient unsupported journal", "unsupported", "folder", false},
		{"recipient journal enlarged source", "journal-source", "folder", false},
		{"recipient unsupported enlarged source", "unsupported-source", "folder", false},
		{"recipient hold enlarged source", "hold-source", "folder", false},
		{"recipient journal enlarged body", "journal-enlarge", "folder", false},
		{"large unchanged", "", "folder", false},
		{"large recipient body", "body", "folder", false},
		{"large recipient enlarged", "large-enlarge", "folder", false},
		{"large recipient source", "source", "folder", false},
		{"unrelated body", "unrelated", "release", false},
	})
}

func testApprovalTransactionSnapshots(t *testing.T, cases []approvalSnapshotCase) {
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, b := initialPair(t, s)
			if tc.action == "same-length" {
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message','aaaa') WHERE id=?", a.ID); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(tc.name, "large ") {
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), a.ID); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
			}
			if tc.group == "release" {
				if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Synthetic edition"); err != nil {
					t.Fatal(err)
				}
				a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			}
			if strings.Contains(tc.name, "approved peer") {
				input := initialInput(b)
				if err := s.Approve(b.ID, b.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile); err != nil {
					t.Fatal(err)
				}
				b = jobAt(t, s, b.Source)
				if b.Approved == nil {
					t.Fatal("peer was not approved")
				}
			}
			if tc.action == "enter" || tc.action == "unrelated" || tc.action == "peer-source-enter" {
				if tc.group == "release" {
					_, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Release',NULL) WHERE id=?", b.ID)
					if err != nil {
						t.Fatal(err)
					}
				} else {
					_, err := s.db.Exec("UPDATE jobs SET source='Other/two.m4a', body=json_set(body,'$.Source','Other/two.m4a') WHERE id=?", b.ID)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			var preview int64
			var previewBody string
			if tc.bulk || strings.HasPrefix(tc.action, "journal") || strings.HasPrefix(tc.action, "unsupported") {
				a = prepareInitial(t, s, a, initialInput(a))
				selected := revisions(a)
				if strings.HasPrefix(tc.name, "bulk selected peer") {
					b = prepareInitial(t, s, b, initialInput(b))
					selected = revisions(a, b)
				}
				var err error
				preview, err = s.PreviewInitial(selected)
				if err != nil {
					t.Fatal(err)
				}
				previewBody = savedRaw(t, s, "SELECT body FROM initial_previews WHERE id=?", preview)
			}
			var peerBody, peerSource string
			if err := s.db.QueryRow("SELECT source, body FROM jobs WHERE id=?", b.ID).Scan(&peerSource, &peerBody); err != nil {
				t.Fatal(err)
			}
			historyQuery := "SELECT json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)) FROM (SELECT * FROM history ORDER BY id)"
			historyBefore := savedRaw(t, s, historyQuery)
			recipientBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", a.ID)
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
			var expectedBody, expectedSource string
			transferred := false
			wrote := false
			begins := 0
			change := func() error {
				var err error
				switch tc.action {
				case "body", "list-body":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.ApprovalNote','Concurrent evidence') WHERE id=?", a.ID)
				case "list-raw":
					_, err = other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", a.ID)
				case "hold":
					_, err = other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", a.ID, editionBodyDigest(recipientBody), "concurrent hold")
				case "journal":
					_, err = other.Exec(`UPDATE jobs SET body=substr(body,1,length(body)-1) || ',"Pending":null,"pending":null}' WHERE id=?`, a.ID)
				case "unsupported":
					_, err = other.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',json('{"FutureField":1}')) WHERE id=?`, a.ID)
				case "enlarge-source":
					_, err = other.Exec("UPDATE jobs SET source=? WHERE id=?", strings.Repeat("s", MaxInitialRecordBytes+1), a.ID)
				case "journal-source":
					_, err = other.Exec(`UPDATE jobs SET source=?, body=substr(body,1,length(body)-1) || ',"Pending":null,"pending":null}' WHERE id=?`, strings.Repeat("s", MaxInitialRecordBytes+1), a.ID)
				case "unsupported-source":
					_, err = other.Exec(`UPDATE jobs SET source=?, body=json_set(body,'$.Pending',json('{"FutureField":1}')) WHERE id=?`, strings.Repeat("s", MaxInitialRecordBytes+1), a.ID)
				case "hold-source":
					if _, err = other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", a.ID, editionBodyDigest(recipientBody), "concurrent hold"); err == nil {
						_, err = other.Exec("UPDATE jobs SET source=? WHERE id=?", strings.Repeat("s", MaxInitialRecordBytes+1), a.ID)
					}
				case "journal-enlarge":
					_, err = other.Exec(`UPDATE jobs SET body=substr(json_set(body,'$.Message',?),1,length(json_set(body,'$.Message',?))-1) || ',"Pending":null,"pending":null}' WHERE id=?`, strings.Repeat("x", MaxInitialRecordBytes+1), strings.Repeat("x", MaxInitialRecordBytes+1), a.ID)
				case "same-length":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Message','bbbb') WHERE id=?", a.ID)
				case "enlarge":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), a.ID)
				case "large-enlarge":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+2), a.ID)
				case "source", "list-source", "pre-source":
					_, err = other.Exec("UPDATE jobs SET source='changed-source' WHERE id=?", a.ID)
				case "remove":
					_, err = other.Exec("DELETE FROM jobs WHERE id=?", a.ID)
				case "peer-body", "unrelated":
					_, err = other.Exec("UPDATE jobs SET body=body || ' ' WHERE id=?", b.ID)
				case "peer-approved-body":
					_, err = other.Exec(`UPDATE jobs SET body=json_set(body,'$.Approved.Tags.ALBUM',json('["Concurrent album"]')) WHERE id=?`, b.ID)
				case "peer-recreate-body", "peer-recreate-source":
					tx, txErr := other.Begin()
					if txErr != nil {
						return txErr
					}
					defer tx.Rollback()
					if _, err = tx.Exec("DELETE FROM jobs WHERE id=?", b.ID); err != nil {
						return err
					}
					if tc.action == "peer-recreate-body" {
						_, err = tx.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", b.ID, peerSource, peerBody+" ")
					} else {
						source := filepath.Join(filepath.Dir(peerSource), "recreated.m4a")
						_, err = tx.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,json_set(?,'$.Source',?))", b.ID, source, peerBody, source)
					}
					if err != nil {
						return err
					}
					err = tx.Commit()
				case "peer-source", "peer-pre-source":
					_, err = other.Exec("UPDATE jobs SET source='Other/peer.m4a' WHERE id=?", b.ID)
				case "peer-source-enter":
					_, err = other.Exec("UPDATE jobs SET source=? WHERE id=?", b.Source, b.ID)
				case "peer-source-enlarge":
					_, err = other.Exec("UPDATE jobs SET source=? WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), b.ID)
				case "peer-enlarge":
					_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), b.ID)
				case "enter":
					if tc.group == "folder" {
						_, err = other.Exec("UPDATE jobs SET source=?, body=json_set(body,'$.Source',?) WHERE id=?", b.Source, b.Source, b.ID)
					} else {
						_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Release',json(?)) WHERE id=?", fmt.Sprintf(`{"ID":%d}`, a.Release.ID), b.ID)
					}
				case "leave":
					if tc.group == "folder" {
						_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Release',json('{\"ID\":999}')) WHERE id=?", b.ID)
					} else {
						_, err = other.Exec("UPDATE jobs SET body=json_set(body,'$.Release',NULL) WHERE id=?", b.ID)
					}
				}
				if err != nil {
					return err
				}
				wrote = true
				if tc.action == "remove" {
					return nil
				}
				if strings.HasPrefix(tc.action, "peer-") || tc.action == "enter" || tc.action == "leave" {
					oldPeer, oldSource := peerBody, peerSource
					if err := other.QueryRow("SELECT source, body FROM jobs WHERE id=?", b.ID).Scan(&peerSource, &peerBody); err != nil {
						return err
					}
					if (tc.action == "peer-body" || tc.action == "peer-enlarge" || tc.action == "peer-approved-body" || tc.action == "peer-recreate-body" || tc.action == "enter" || tc.action == "leave") && oldPeer == peerBody {
						return errors.New("peer mutation did not change its body")
					}
					if tc.action == "peer-recreate-source" && oldSource == peerSource {
						return errors.New("recreated peer did not change its source")
					}
					if tc.action == "peer-approved-body" {
						peer, err := decodeJob(b.ID, peerBody)
						if err != nil || peer.Approved == nil || peer.Approved.Value("ALBUM") != "Concurrent album" {
							return errors.New("approved peer album did not change")
						}
					}
				}
				if tc.action == "peer-approved-body" || strings.HasPrefix(tc.action, "peer-recreate-") {
					if err := other.QueryRow(historyQuery).Scan(&historyBefore); err != nil {
						return err
					}
					if err := other.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&previewBody); err != nil {
						return err
					}
				}
				transferred = false // Count only transfers after the concurrent writer commits.
				return other.QueryRow("SELECT source, body FROM jobs WHERE id=?", a.ID).Scan(&expectedSource, &expectedBody)
			}
			if tc.action == "pre-source" || tc.action == "peer-pre-source" {
				if err := change(); err != nil {
					t.Fatal(err)
				}
			}
			var connector driver.Connector = albumGapConnector{Connector: base, beforeBegin: func() error {
				begins++
				if tc.action == "pre-source" || tc.action == "peer-pre-source" || strings.HasPrefix(tc.action, "list-") || !tc.bulk && begins == 1 {
					return nil
				}
				return change()
			}}
			if strings.HasPrefix(tc.action, "list-") {
				connector = initialListGapConnector{Connector: connector, afterList: change}
			}
			if (!tc.bulk && (tc.action == "enlarge" || strings.HasSuffix(tc.action, "-source") || tc.action == "journal-enlarge" || tc.action == "large-enlarge")) || tc.action == "peer-enlarge" || tc.action == "peer-source-enlarge" {
				connector = initialSourceLimitConnector{Connector: connector, largeTransfer: &transferred}
			}
			wrapped := sql.OpenDB(connector)
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			input := initialInput(a)
			if tc.bulk {
				err = s.ApplyInitial(preview, true)
			} else {
				err = s.Approve(a.ID, a.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
			}
			if !wrote {
				t.Fatalf("transaction boundary not reached: %v", err)
			}
			if transferred {
				t.Error("concurrently enlarged recipient was transferred by the driver")
			}
			if tc.action == "" || tc.action == "unrelated" {
				if err != nil {
					t.Fatal(err)
				}
				if got := jobAt(t, s, a.Source); got.State != "queued" || got.Approved == nil {
					t.Fatal("approval was not queued")
				}
				return
			}
			if err == nil {
				var source, body string
				if e := s.db.QueryRow("SELECT source, body FROM jobs WHERE id=?", a.ID).Scan(&source, &body); e != nil {
					t.Fatal(e)
				}
				t.Fatalf("approved against concurrent %s change; recipient body overwritten=%t source overwritten=%t", tc.action, body != expectedBody, source != expectedSource)
			}
			if (tc.action == "body" || tc.action == "source" || tc.action == "same-length" || tc.action == "enlarge" || tc.action == "large-enlarge" || tc.action == "journal-enlarge") && !tc.bulk && !strings.Contains(err.Error(), "the review changed; reload and try again") {
				t.Fatalf("recipient change failed for another reason: %v", err)
			}
			if tc.action == "enlarge-source" && !strings.Contains(err.Error(), "saved job source exceeds the safe size") {
				t.Fatalf("oversized source was not refused: %v", err)
			}
			var source, body string
			e := s.db.QueryRow("SELECT source, body FROM jobs WHERE id=?", a.ID).Scan(&source, &body)
			if tc.action == "remove" {
				if !errors.Is(e, sql.ErrNoRows) {
					t.Fatalf("deleted recipient was restored: %v", e)
				}
			} else if e != nil || source != expectedSource || body != expectedBody {
				t.Fatalf("stale approval rewrote recipient: %v", e)
			}
			var peerAfter, peerSourceAfter string
			if e := s.db.QueryRow("SELECT source, body FROM jobs WHERE id=?", b.ID).Scan(&peerSourceAfter, &peerAfter); e != nil || peerAfter != peerBody || peerSourceAfter != peerSource {
				t.Fatalf("stale approval changed another job: %v", e)
			}
			if (tc.action == "peer-approved-body" || strings.HasPrefix(tc.action, "peer-recreate-") || tc.bulk && tc.action == "peer-source") && !strings.Contains(err.Error(), "a track changed during review; preview again") {
				t.Fatalf("peer change failed for another reason: %v", err)
			}
			// Sources that already disagree did not change during review. Bulk
			// approval gives the membership refusal that ordinary approval gives.
			if want := fmt.Sprintf("job %d source %q: cannot determine job membership", b.ID, peerSource); tc.bulk && tc.action == "peer-pre-source" && (err.Error() != want || !errors.Is(err, errJobMembership)) {
				t.Fatalf("pre-existing peer source mismatch: got %v, want %s", err, want)
			}
			if savedRaw(t, s, historyQuery) != historyBefore {
				t.Fatal("stale approval changed history")
			}
			if tc.action == "hold" || tc.action == "hold-source" {
				if !strings.Contains(err.Error(), "concurrent hold") {
					t.Fatalf("hold error was hidden: %v", err)
				}
				var hash, cause string
				if e := s.db.QueryRow("SELECT body_hash,cause FROM edition_capacity_holds WHERE job=?", a.ID).Scan(&hash, &cause); e != nil || hash != editionBodyDigest(recipientBody) || cause != "concurrent hold" {
					t.Fatalf("hold was changed: %v", e)
				}
			}
			if preview != 0 {
				var raw string
				if e := s.db.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&raw); e != nil || raw != previewBody {
					t.Fatalf("preview changed or was consumed: %v", e)
				}
			}
			if (tc.action == "journal" || tc.action == "journal-source") && !errors.Is(err, errAmbiguousJournal) {
				t.Errorf("journal error was hidden: %v", err)
			}
			if tc.action == "unsupported" && !errors.Is(err, errUnsupportedPendingJournal) {
				t.Errorf("unsupported journal error was hidden: %v", err)
			}
			if tc.action == "unsupported-source" && !strings.Contains(err.Error(), "saved job source does not match its row key") {
				t.Errorf("unsupported journal identity error was hidden: %v", err)
			}
		})
	}
}

type initialListGapConnector struct {
	driver.Connector
	afterList func() error
}

func (c initialListGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &initialListGapConn{albumGapSQLiteConn: wrapped, afterList: c.afterList}, nil
}

type initialListGapConn struct {
	albumGapSQLiteConn
	afterList func() error
}

func (c *initialListGapConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err == nil && strings.Contains(query, "FROM jobs ORDER BY id DESC") && c.afterList != nil {
		callback := c.afterList
		c.afterList = nil
		return &markerGapRows{Rows: rows, afterMarker: callback}, nil
	}
	return rows, err
}

func TestApprovalUnchangedBlobSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	if _, err := s.db.Exec("UPDATE jobs SET source=CAST(source AS BLOB) WHERE id=?", j.ID); err != nil {
		t.Fatal(err)
	}
	var kind, source string
	if err := s.db.QueryRow("SELECT typeof(source), source FROM jobs WHERE id=?", j.ID).Scan(&kind, &source); err != nil {
		t.Fatal(err)
	}
	var snapshot approvalRecipientSnapshot
	observed, err := s.editionRecipientJobObserved(j.ID, false, &snapshot)
	if err != nil || kind != "blob" || source != j.Source || observed.Source != j.Source || snapshot.source != j.Source {
		t.Fatalf("binary source was not admitted as the original bytes: kind=%s err=%v", kind, err)
	}
	input := initialInput(j)
	if err = s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile); err != nil {
		t.Fatalf("unchanged binary source was rejected: %v", err)
	}
	if got := jobAt(t, s, j.Source); got.State != "queued" || got.Approved == nil {
		t.Fatal("approval was not queued")
	}
}

func TestApprovalConcurrentComposerAcceptance(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	draft := completeComposerDraft(t, s, j)
	draftBody, _ := composerSaved(t, s, j)
	if err := acceptComposer(s, draft); err != nil {
		t.Fatal(err)
	}
	acceptedBody, _ := composerSaved(t, s, j)
	if _, err := s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", draftBody, j.Release.ID); err != nil {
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
	wrote := false
	begins := 0
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		begins++
		if begins == 1 {
			return nil
		}
		_, err := other.Exec("UPDATE release_composers SET body=? WHERE release=?", acceptedBody, j.Release.ID)
		wrote = err == nil
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	defer original.Close()
	s.db = wrapped
	err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent identity", false, false, false, true, 0)
	if !wrote {
		t.Fatalf("transaction boundary not reached: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "accepted Classical release requires an individual mapped approval") {
		t.Fatalf("concurrent composer acceptance was not rejected by the mapping guard: %v", err)
	}
	if got := jobAt(t, s, j.Source); got.Approved != nil || got.State != "review" {
		t.Fatal("stale approval changed the recipient")
	}
}

func TestApprovalRejectsRecipientSourceMismatch(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	if _, err := s.db.Exec("UPDATE jobs SET source='different-sql-source' WHERE id=?", j.ID); err != nil {
		t.Fatal(err)
	}
	body := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	var before int
	if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	input := initialInput(j)
	err := s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
	if err == nil {
		t.Fatal("approved a recipient whose SQL and body sources differ")
	}
	var after int
	if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != body || before != after {
		t.Fatal("source mismatch changed the recipient or history")
	}
}

// markerGapConnector changes the body after the oversized marker query closes.
type markerGapConnector struct {
	driver.Connector
	afterMarker func() error
}

func (c markerGapConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &markerGapConn{albumGapSQLiteConn: wrapped, afterMarker: c.afterMarker}, nil
}

type markerGapConn struct {
	albumGapSQLiteConn
	afterMarker func() error
}

func (c *markerGapConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err == nil && strings.Contains(query, "WITH fields AS (SELECT id,parent,key FROM json_tree((SELECT body FROM jobs WHERE id=?)))") {
		return &markerGapRows{Rows: rows, afterMarker: c.afterMarker}, nil
	}
	return rows, err
}

type markerGapRows struct {
	driver.Rows
	afterMarker func() error
}

func (r *markerGapRows) Close() error {
	if err := r.Rows.Close(); err != nil {
		return err
	}
	if r.afterMarker == nil {
		return nil
	}
	f := r.afterMarker
	r.afterMarker = nil
	return f()
}

func TestApprovalOversizedMarkerReadSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), j.ID); err != nil {
		t.Fatal(err)
	}
	originalBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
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
	wrote := false
	wrapped := sql.OpenDB(markerGapConnector{Connector: base, afterMarker: func() error {
		_, err := other.Exec("UPDATE jobs SET body=json_set(body,'$.DraftEditionReuse',json('null')) WHERE id=?", j.ID)
		wrote = err == nil
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	defer original.Close()
	s.db = wrapped
	var snapshot approvalRecipientSnapshot
	_, err = s.editionRecipientJobObserved(j.ID, false, &snapshot)
	if !wrote {
		t.Fatalf("marker boundary not reached: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.body != sha256.Sum256([]byte(originalBody)) {
		t.Fatal("decoded an oversized body different from the marker-checked body")
	}
}

func TestApprovalConcurrentRecipientRemovalOrHold(t *testing.T) {
	for _, action := range []string{"remove", "hold"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := initialPair(t, s)
			body := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			var historyBefore int
			if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyBefore); err != nil {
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
				if action == "remove" {
					_, err = other.Exec("DELETE FROM jobs WHERE id=?", j.ID)
				} else {
					_, err = other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(body), "concurrent hold")
				}
				wrote = err == nil
				return err
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			input := initialInput(j)
			err = s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
			if !wrote {
				t.Fatalf("transaction boundary not reached: %v", err)
			}
			want := "the review changed; reload and try again"
			if action == "hold" {
				want = "Processing is held"
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("concurrent %s was not rejected: %v", action, err)
			}
			var historyAfter, count int
			if err = s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyAfter); err != nil || historyAfter != historyBefore {
				t.Fatalf("history changed: %d -> %d: %v", historyBefore, historyAfter, err)
			}
			if err = s.db.QueryRow("SELECT count(*) FROM jobs WHERE id=?", j.ID).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if action == "remove" && count != 0 {
				t.Fatal("deleted recipient was recreated")
			}
			if action == "hold" {
				if count != 1 || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != body {
					t.Fatal("held recipient was changed")
				}
				var hash, cause string
				if err = s.db.QueryRow("SELECT body_hash,cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash, &cause); err != nil || hash != editionBodyDigest(body) || cause != "concurrent hold" {
					t.Fatalf("hold was changed: %v", err)
				}
			}
		})
	}
}

func TestApprovalOversizedMarkedSafetyErrors(t *testing.T) {
	for _, tc := range []struct{ name, update, want string }{
		{"held", "", "Processing is held"},
		{"profile", "'$.Profile','invalid',", "cannot unmarshal string into Go struct field Job.Profile"},
		{"journal", "'$.Pending',json('{\"FutureField\":1}'),", "saved journal cannot be safely isolated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := initialPair(t, s)
			query := "UPDATE jobs SET body=json_set(body," + tc.update + "'$.Message',?,'$.DraftEditionReuse',json('null')) WHERE id=?"
			if _, err := s.db.Exec(query, strings.Repeat("x", MaxInitialRecordBytes+1), j.ID); err != nil {
				t.Fatal(err)
			}
			body := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			if tc.name == "held" {
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(body), "existing hold"); err != nil {
					t.Fatal(err)
				}
			}
			_, err := s.ApprovalJob(j.ID)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != body {
				t.Fatal("refusal changed the recipient")
			}
		})
	}
}

func TestApprovalWriterBusy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	body := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	var historyBefore int
	if err := s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyBefore); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetMaxOpenConns(1)
	base, err := sqlite.NewConnector(path)
	if err != nil {
		t.Fatal(err)
	}
	begins, locked := 0, false
	wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
		begins++
		if begins == 1 {
			return nil
		}
		_, err := other.Exec("BEGIN IMMEDIATE")
		locked = err == nil
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	defer original.Close()
	s.db = wrapped
	if _, err = s.db.Exec("PRAGMA busy_timeout=0"); err != nil {
		t.Fatal(err)
	}
	input := initialInput(j)
	err = s.Approve(j.ID, j.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile)
	if !locked {
		t.Fatalf("writer boundary not reached: %v", err)
	}
	if _, rollbackErr := other.Exec("ROLLBACK"); rollbackErr != nil {
		t.Fatal(rollbackErr)
	}
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code() != 5 {
		t.Fatalf("expected SQLITE_BUSY, got %v", err)
	}
	var historyAfter int
	if err = s.db.QueryRow("SELECT count(*) FROM history WHERE job=?", j.ID).Scan(&historyAfter); err != nil || historyAfter != historyBefore {
		t.Fatalf("history changed: %d -> %d: %v", historyBefore, historyAfter, err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != body {
		t.Fatal("busy approval changed the recipient")
	}
}

// Track large values returned by the driver, not only the final refusal.
type initialSourceLimitConnector struct {
	driver.Connector
	beforeList, afterList, beforeDate func() error
	largeTransfer                     *bool
}

func (c initialSourceLimitConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	wrapped, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("SQLite connection lacks expected interfaces")
	}
	return &initialSourceLimitConn{albumGapSQLiteConn: wrapped, beforeList: c.beforeList, afterList: c.afterList, beforeDate: c.beforeDate, largeTransfer: c.largeTransfer}, nil
}

type initialSourceLimitConn struct {
	albumGapSQLiteConn
	beforeList, afterList, beforeDate func() error
	candidateReads                    int
	largeTransfer                     *bool
}

func (c *initialSourceLimitConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	list := strings.Contains(query, "FROM jobs ORDER BY id DESC")
	if strings.Contains(query, "octet_length(source) <= ? THEN source END, CASE WHEN octet_length(body) = ? THEN body END FROM jobs WHERE id=?") {
		c.candidateReads++
	}
	if (query == "SELECT body FROM jobs WHERE id=?" || query == "SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?") && c.candidateReads >= 2 && c.beforeDate != nil {
		change := c.beforeDate
		c.beforeDate = nil
		if err := change(); err != nil {
			return nil, err
		}
	}
	if list && c.beforeList != nil {
		change := c.beforeList
		c.beforeList = nil
		if err := change(); err != nil {
			return nil, err
		}
	}
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil {
		return nil, err
	}
	if list && c.afterList != nil {
		change := c.afterList
		c.afterList = nil
		rows = &markerGapRows{Rows: rows, afterMarker: change}
	}
	return &initialSourceLimitRows{Rows: rows, largeTransfer: c.largeTransfer}, nil
}

type initialSourceLimitRows struct {
	driver.Rows
	largeTransfer *bool
}

func (r *initialSourceLimitRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if err == nil {
		for _, value := range dest {
			switch v := value.(type) {
			case string:
				*r.largeTransfer = *r.largeTransfer || len(v) > MaxInitialRecordBytes
			case []byte:
				*r.largeTransfer = *r.largeTransfer || len(v) > MaxInitialRecordBytes
			}
		}
	}
	return err
}

func TestInitialSourceBoundedReads(t *testing.T) {
	for _, stage := range []string{"list", "candidate", "writer", "writer-hold", "writer-journal", "writer-unsupported", "writer-unsupported-mismatch", "writer-unsupported-unchanged", "writer-body"} {
		t.Run(stage, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, b := initialPair(t, s)
			a = prepareInitial(t, s, a, initialInput(a))
			preview, err := s.PreviewInitial(revisions(a))
			if err != nil {
				t.Fatal(err)
			}
			body := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", a.ID)
			peer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", b.ID)
			previewBody := savedRaw(t, s, "SELECT body FROM initial_previews WHERE id=?", preview)
			var historyBefore int
			if err := s.db.QueryRow("SELECT count(*) FROM history").Scan(&historyBefore); err != nil {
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
			large := strings.Repeat("x", MaxInitialRecordBytes+1)
			if stage == "writer-unsupported-mismatch" {
				large = "different-source"
			} else if stage == "writer-unsupported-unchanged" {
				large = a.Source
			}
			wrote, transferred := false, false
			change := func() error {
				if stage == "writer-hold" {
					if _, err := other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", a.ID, editionBodyDigest(body), "concurrent hold"); err != nil {
						return err
					}
				}
				if stage == "writer-body" {
					if _, err := other.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), a.ID); err != nil {
						return err
					}
					if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", a.ID).Scan(&body); err != nil {
						return err
					}
				}
				if strings.HasPrefix(stage, "writer-unsupported") {
					if _, err := other.Exec(`UPDATE jobs SET body=json_set(body,'$.Pending',json('{"Directory":".staging/other"}')) WHERE id=?`, a.ID); err != nil {
						return err
					}
					if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", a.ID).Scan(&body); err != nil {
						return err
					}
				}
				if stage == "writer-journal" {
					if _, err := other.Exec(`UPDATE jobs SET body=substr(body,1,length(body)-1) || ',"Pending":null,"pending":null}' WHERE id=?`, a.ID); err != nil {
						return err
					}
					if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", a.ID).Scan(&body); err != nil {
						return err
					}
				}
				_, err := other.Exec("UPDATE jobs SET source=? WHERE id=?", large, a.ID)
				wrote = err == nil
				return err
			}
			var connector driver.Connector = base
			if strings.HasPrefix(stage, "writer") {
				connector = albumGapConnector{Connector: connector, beforeBegin: change}
			}
			monitored := initialSourceLimitConnector{Connector: connector, largeTransfer: &transferred}
			if stage == "list" {
				monitored.beforeList = change
			} else if stage == "candidate" {
				monitored.afterList = change
			}
			wrapped := sql.OpenDB(monitored)
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			err = s.ApplyInitial(preview, true)
			if !wrote {
				t.Fatalf("source was not changed: %v", err)
			}
			switch {
			case err == nil:
				t.Error("approval unexpectedly succeeded")
			case stage == "writer-hold" && !strings.Contains(err.Error(), "concurrent hold"):
				t.Errorf("hold error was hidden: %v", err)
			case stage == "writer-journal" && !errors.Is(err, errAmbiguousJournal):
				t.Errorf("ambiguous journal error was hidden: %v", err)
			case stage == "writer-unsupported-unchanged" && !errors.Is(err, errUnsupportedPendingJournal):
				t.Errorf("unsupported journal error was hidden: %v", err)
			case (stage == "writer-unsupported" || stage == "writer-unsupported-mismatch") && !strings.Contains(err.Error(), "saved job source does not match its row key"):
				t.Errorf("source mismatch error was hidden: %v", err)
			case stage == "writer-body" && !errors.Is(err, ErrInitialCapacity):
				t.Errorf("capacity error was hidden: %v", err)
			case stage != "writer-hold" && stage != "writer-journal" && !strings.HasPrefix(stage, "writer-unsupported") && stage != "writer-body" && !strings.Contains(err.Error(), "source"):
				t.Errorf("unexpected refusal: %v", err)
			}
			if transferred {
				t.Error("oversized value was transferred by the driver")
			}
			var gotSource, gotBody, gotPeer, gotPreview string
			if e := other.QueryRow("SELECT source,body FROM jobs WHERE id=?", a.ID).Scan(&gotSource, &gotBody); e != nil || gotSource != large || gotBody != body {
				t.Fatalf("recipient changed on refusal: %v", e)
			}
			if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", b.ID).Scan(&gotPeer); e != nil || gotPeer != peer {
				t.Fatalf("peer changed on refusal: %v", e)
			}
			if e := other.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&gotPreview); e != nil || gotPreview != previewBody {
				t.Fatalf("preview changed on refusal: %v", e)
			}
			var historyAfter int
			if e := other.QueryRow("SELECT count(*) FROM history").Scan(&historyAfter); e != nil || historyAfter != historyBefore {
				t.Fatalf("history changed on refusal: %v", e)
			}
		})
	}
}

func TestInitialSourceCapacityPrecedence(t *testing.T) {
	for _, capacity := range []string{"body", "count", "total"} {
		t.Run(capacity, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, b := initialPair(t, s)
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
			transferred := false
			change := func() error {
				if _, err := other.Exec("UPDATE jobs SET source=? WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), b.ID); err != nil {
					return err
				}
				if capacity == "body" {
					_, err = other.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), a.ID)
				} else if capacity == "count" {
					_, err = other.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<999) INSERT INTO jobs(id,source,body) SELECT -i,printf('extra-%d',i),printf('{"ID":%d}',-i) FROM n`)
				} else {
					_, err = other.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<17) INSERT INTO jobs(id,source,body) SELECT -i,printf('extra-%d',i),printf('{"ID":%d,"Message":"%.*c"}',-i,500000,'x') FROM n`)
				}
				return err
			}
			wrapped := sql.OpenDB(initialSourceLimitConnector{Connector: base, beforeList: change, largeTransfer: &transferred})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			_, err = s.initialJobs()
			if !errors.Is(err, ErrInitialCapacity) {
				t.Fatalf("capacity error was hidden: %v", err)
			}
			if transferred {
				t.Fatal("oversized value was transferred by the driver")
			}
		})
	}
}

func TestInitialDateEvidenceConcurrentOversize(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for i, path := range []string{"Album/one.m4a", "Album/two.m4a"} {
		putSource(t, s, path, releaseTags("1/1", fmt.Sprintf("%d/2", i+1), path, "DATE", "2001"))
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := jobAt(t, s, "Album/one.m4a")
	b := jobAt(t, s, "Album/two.m4a")
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	preview, err := s.PreviewInitial(revisions(a, b))
	if err != nil {
		t.Fatal(err)
	}
	previewBody := savedRaw(t, s, "SELECT body FROM initial_previews WHERE id=?", preview)
	peerBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", b.ID)
	var historyBefore int
	if err := s.db.QueryRow("SELECT count(*) FROM history").Scan(&historyBefore); err != nil {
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
	var changedBody string
	wrote, transferred := false, false
	change := func() error {
		if _, err := other.Exec("UPDATE jobs SET body=json_set(body,'$.Message',?) WHERE id=?", strings.Repeat("x", MaxInitialRecordBytes+1), a.ID); err != nil {
			return err
		}
		if err := other.QueryRow("SELECT body FROM jobs WHERE id=?", a.ID).Scan(&changedBody); err != nil {
			return err
		}
		wrote = true
		return nil
	}
	wrapped := sql.OpenDB(initialSourceLimitConnector{Connector: base, beforeDate: change, largeTransfer: &transferred})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	defer original.Close()
	s.db = wrapped
	err = s.ApplyInitial(preview, true)
	if !wrote {
		t.Fatalf("date reread was not reached: %v", err)
	}
	if !errors.Is(err, ErrInitialCapacity) {
		t.Errorf("expected capacity refusal, got %v", err)
	}
	if transferred {
		t.Error("oversized body was transferred by the driver")
	}
	var after, peerAfter, previewAfter string
	if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", a.ID).Scan(&after); e != nil || after != changedBody {
		t.Fatalf("recipient changed: %v", e)
	}
	if e := other.QueryRow("SELECT body FROM jobs WHERE id=?", b.ID).Scan(&peerAfter); e != nil || peerAfter != peerBody {
		t.Fatalf("peer changed: %v", e)
	}
	if e := other.QueryRow("SELECT body FROM initial_previews WHERE id=?", preview).Scan(&previewAfter); e != nil || previewAfter != previewBody {
		t.Fatalf("preview changed: %v", e)
	}
	var historyAfter int
	if e := other.QueryRow("SELECT count(*) FROM history").Scan(&historyAfter); e != nil || historyAfter != historyBefore {
		t.Fatalf("history changed: %v", e)
	}
}

func TestInitialDateEvidenceUnchanged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for i, path := range []string{"Album/one.m4a", "Album/two.m4a"} {
		putSource(t, s, path, releaseTags("1/1", fmt.Sprintf("%d/2", i+1), path, "DATE", "2001"))
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := jobAt(t, s, "Album/one.m4a")
	b := jobAt(t, s, "Album/two.m4a")
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	preview, err := s.PreviewInitial(revisions(a, b))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(preview, true); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a.Source, b.Source} {
		j := jobAt(t, s, path)
		if j.Approved == nil || j.Approved.Value("DATE") != "2001" {
			t.Fatalf("date was not preserved for %s", path)
		}
	}
}
