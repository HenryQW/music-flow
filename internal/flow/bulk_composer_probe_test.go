package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// Inspect actual database results, including the writer-locked query.
type bulkComposerLimitConnector struct {
	driver.Connector
	beforeBegin func() error
	tooLarge    *bool
}

func (c bulkComposerLimitConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("missing SQLite interfaces")
	}
	return &bulkComposerLimitConn{albumGapConn: albumGapConn{albumGapSQLiteConn: base, beforeBegin: c.beforeBegin}, tooLarge: c.tooLarge}, nil
}

type bulkComposerLimitConn struct {
	albumGapConn
	tooLarge *bool
}

func (c *bulkComposerLimitConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	rows, err := c.albumGapSQLiteConn.QueryContext(ctx, query, args)
	if err != nil || !strings.Contains(query, "FROM release_composers WHERE release=") {
		return rows, err
	}
	return &bulkComposerLimitRows{Rows: rows, tooLarge: c.tooLarge}, nil
}

type bulkComposerLimitRows struct {
	driver.Rows
	tooLarge *bool
}

func (r *bulkComposerLimitRows) Next(dest []driver.Value) error {
	err := r.Rows.Next(dest)
	if err == nil {
		for _, v := range dest {
			switch x := v.(type) {
			case string:
				if len(x) > maxComposerBytes {
					*r.tooLarge = true
				}
			case []byte:
				if len(x) > maxComposerBytes {
					*r.tooLarge = true
				}
			}
		}
	}
	return err
}

func TestBulkComposerWriterGapProbe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mapped bool
		action string
	}{
		{"mapped unchanged", true, "unchanged"},
		{"mapped changed credit", true, "change"},
		{"mapped removed", true, "remove"},
		{"draft unchanged", false, "unchanged"},
		{"binary draft unchanged", false, "blob-unchanged"},
		{"binary draft changed", false, "blob-change"},
		{"malformed binary replacement", false, "blob-malformed"},
		{"truncated binary replacement", false, "blob-truncated"},
		{"unsupported binary replacement", false, "blob-unsupported"},
		{"draft changed evidence", false, "change"},
		{"draft changed same length", false, "same-length"},
		{"absent unchanged", false, "absent"},
		{"draft removed", false, "remove"},
		{"draft oversized", false, "enlarge"},
		{"absent inserted", false, "insert"},
		{"draft changed with hold", false, "hold"},
		{"draft changed with preview", false, "preview"},
		{"unrelated composer changed", false, "unrelated"},
		{"unrelated release zero oversized", false, "unrelated-zero"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			var replacement string
			if tc.mapped {
				a := acceptMappingAuthority(t, s, j)
				j = saveMapping(t, s, j)
				a.Shared = append([]ComposerCredit(nil), a.Shared...)
				a.Shared[0].Name = "Different composer credit"
				if err := completeComposers(a); err != nil {
					t.Fatal(err)
				}
				d := *j.DraftClassical
				d.AuthorityHash = authorityHash(a)
				tags, err := mappingTags(a, d)
				if err != nil || reflect.DeepEqual(tags["ALBUMARTIST"], j.DraftClassical.Tags["ALBUMARTIST"]) {
					t.Fatalf("credit did not change: %v", err)
				}
				b, err := json.Marshal(a)
				if err != nil {
					t.Fatal(err)
				}
				replacement = string(b)
			} else {
				page := completeComposerDraft(t, s, j)
				original, _ := composerSaved(t, s, j)
				assessment := page.Record.Assessment
				assessment.Reason = "Revised independent classification evidence"
				composerEdit(t, s, j, ComposerEdit{Action: "assessment", ReleaseAssessment: assessment})
				replacement, _ = composerSaved(t, s, j)
				if tc.action == "same-length" {
					replacement = strings.Replace(original, "Booklet", "booklet", 1)
					if len(replacement) != len(original) {
						t.Fatal("same-length fixture changed size")
					}
				}
				if replacement == original {
					t.Fatal("real draft edit did not change authority")
				}
				if _, err := s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", original, j.Release.ID); err != nil {
					t.Fatal(err)
				}
			}
			if strings.HasPrefix(tc.action, "blob-") {
				if _, err := s.db.Exec("UPDATE release_composers SET body=CAST(body AS BLOB) WHERE release=?", j.Release.ID); err != nil {
					t.Fatal(err)
				}
			}
			if tc.action == "insert" || tc.action == "absent" {
				if _, err := s.db.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID); err != nil {
					t.Fatal(err)
				}
			}
			if tc.action == "unrelated-zero" {
				if _, err := s.db.Exec("INSERT INTO releases(id) VALUES(0)"); err != nil {
					t.Fatal(err)
				}
				if _, err := s.db.Exec("INSERT INTO release_composers(release,body) VALUES(0,?)", strings.Repeat("x", maxComposerBytes+1)); err != nil {
					t.Fatal(err)
				}
			}
			j = prepareInitial(t, s, jobAt(t, s, j.Source), initialInput(jobAt(t, s, j.Source)))
			number, err := s.PreviewInitial(revisions(j))
			if err != nil {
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
			var before []string
			interleaved := false
			tooLarge := false
			tables := []string{"jobs", "initial_previews", "history"}
			wrapped := sql.OpenDB(bulkComposerLimitConnector{Connector: base, tooLarge: &tooLarge, beforeBegin: func() error {
				var result sql.Result
				var e error
				switch tc.action {
				case "change", "hold", "preview", "same-length":
					result, e = other.Exec("UPDATE release_composers SET body=? WHERE release=?", replacement, j.Release.ID)
				case "blob-change":
					result, e = other.Exec("UPDATE release_composers SET body=? WHERE release=?", []byte(replacement), j.Release.ID)
				case "blob-malformed":
					result, e = other.Exec("UPDATE release_composers SET body=? WHERE release=?", []byte("{broken"), j.Release.ID)
				case "blob-truncated":
					result, e = other.Exec("UPDATE release_composers SET body=? WHERE release=?", []byte(`{"Version":1`), j.Release.ID)
				case "blob-unsupported":
					result, e = other.Exec("UPDATE release_composers SET body=? WHERE release=?", []byte(`{"Version":99}`), j.Release.ID)
				case "remove":
					result, e = other.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID)
				case "insert":
					result, e = other.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", j.Release.ID, replacement)
				case "enlarge":
					result, e = other.Exec("UPDATE release_composers SET body=? WHERE release=?", strings.Repeat("x", maxComposerBytes+1), j.Release.ID)
				case "unrelated":
					_, e = other.Exec("INSERT INTO releases DEFAULT VALUES")
					if e == nil {
						_, e = other.Exec("INSERT INTO release_composers(release,body) VALUES(last_insert_rowid(),?)", replacement)
					}
				case "unrelated-zero":
					_, e = other.Exec("UPDATE release_composers SET body=? WHERE release=0", strings.Repeat("y", maxComposerBytes+1))
				}
				if e != nil {
					return e
				}
				if result != nil {
					n, e := result.RowsAffected()
					if e != nil || n != 1 {
						return fmt.Errorf("composer mutation affected %d rows: %v", n, e)
					}
				}
				if tc.action == "preview" {
					if _, e = other.Exec("UPDATE initial_previews SET body=body || ' ' WHERE id=?", number); e != nil {
						return e
					}
				}
				if tc.action == "hold" {
					var body string
					if e = other.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); e != nil {
						return e
					}
					if _, e = other.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(body), "concurrent hold"); e != nil {
						return e
					}
				}
				for _, table := range tables {
					before = append(before, initialPreviewTableSnapshot(t, other, table))
				}
				interleaved = true
				return nil
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			err = s.ApplyInitial(number, true)
			if !interleaved {
				t.Fatalf("transaction boundary not reached: %v", err)
			}
			var after []string
			for _, table := range tables {
				after = append(after, initialPreviewTableSnapshot(t, other, table))
			}
			if tooLarge {
				t.Fatal("SQL transferred an oversized composer body")
			}
			if tc.action == "unchanged" || tc.action == "unrelated" || tc.action == "unrelated-zero" || tc.action == "absent" || tc.action == "blob-unchanged" {
				if err != nil {
					t.Fatalf("unchanged authority refused: %v", err)
				}
				got := jobAt(t, s, j.Source)
				if got.State != "queued" || got.Approved == nil || (tc.mapped && (got.Classical == nil || !reflect.DeepEqual(got.Classical.Tags, j.DraftClassical.Tags))) {
					t.Fatal("unchanged authority was not queued with reviewed mapping")
				}
				if before[0] == after[0] || before[1] == after[1] || before[2] == after[2] {
					t.Fatal("approval did not update recipient and history and consume preview")
				}
				t.Log("unchanged: queued; recipient and history changed; preview consumed")
				return
			}
			if err == nil {
				got := jobAt(t, s, j.Source)
				t.Errorf("STALE AUTHORITY ACCEPTED: state=%s approved=%t jobsChanged=%t previewChanged=%t historyChanged=%t", got.State, got.Approved != nil, before[0] != after[0], before[1] != after[1], before[2] != after[2])
				return
			}
			if !tc.mapped {
				switch tc.action {
				case "change", "same-length", "blob-change", "remove", "insert":
					if !errors.Is(err, errInitialComposerChanged) {
						t.Errorf("expected stale composer diagnostic, got %v", err)
					}
				case "enlarge":
					if !errors.Is(err, ErrInitialCapacity) {
						t.Errorf("expected composer capacity diagnostic, got %v", err)
					}
				case "blob-malformed", "blob-truncated":
					// A draft that no longer decodes changed after preview. Keep the
					// decoder error for logs behind the stale-review refusal.
					var syntax *json.SyntaxError
					var decode composerDecodeError
					if !errors.Is(err, errInitialComposerChanged) || !errors.As(err, &decode) || !strings.HasPrefix(err.Error(), errInitialComposerChanged.Error()+": ") || tc.action == "blob-malformed" && !errors.As(err, &syntax) {
						t.Errorf("expected stale composer diagnostic with decoder cause, got %v", err)
					}
				case "blob-unsupported":
					if !errors.Is(err, errInitialComposerChanged) || !strings.Contains(err.Error(), "unsupported composer record version or revision") {
						t.Errorf("expected stale composer diagnostic with unsupported-record cause, got %v", err)
					}
				}
			}
			if tc.action == "preview" && !strings.Contains(err.Error(), "preview is no longer current") {
				t.Errorf("preview diagnostic was hidden: %v", err)
			}
			if tc.action == "hold" && !strings.Contains(err.Error(), "concurrent hold") {
				t.Errorf("hold diagnostic was hidden: %v", err)
			}
			if tc.mapped && !strings.Contains(err.Error(), "accepted composer authority changed or is unsupported; mapping is refused") {
				t.Errorf("unexpected mapped refusal: %v", err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Errorf("refusal changed complete jobs, preview or history tables")
			}
			t.Logf("refused: %v; complete jobs, preview and history unchanged", err)
		})
	}
}

func TestBulkComposerInvalidBeforeApply(t *testing.T) {
	for _, tc := range []struct{ name, body, cause string }{
		{"malformed", "{broken", "invalid character 'b' looking for beginning of value"},
		{"truncated", `{"Version":1`, "unexpected end of JSON input"},
		{"unsupported", `{"Version":99}`, "unsupported composer record version or revision"},
		{"missing layout", `{"Version":1,"Revision":1}`, "saved composer review lacks its layout or position record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			completeComposerDraft(t, s, j)
			j = prepareInitial(t, s, jobAt(t, s, j.Source), initialInput(jobAt(t, s, j.Source)))
			number, err := s.PreviewInitial(revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE release_composers SET body=? WHERE release=?", tc.body, j.Release.ID); err != nil {
				t.Fatal(err)
			}
			tables := []string{"jobs", "history", "initial_previews"}
			before := make([]string, len(tables))
			for i, table := range tables {
				before[i] = initialPreviewTableSnapshot(t, s.db, table)
			}
			err = s.ApplyInitial(number, true)
			var syntax *json.SyntaxError
			var decode composerDecodeError
			if !errors.Is(err, errInitialComposerChanged) || !strings.Contains(err.Error(), tc.cause) || tc.name == "malformed" && (!errors.As(err, &syntax) || !errors.As(err, &decode)) {
				t.Errorf("expected stale composer refusal with original cause, got %v", err)
			}
			for i, table := range tables {
				if got := initialPreviewTableSnapshot(t, s.db, table); got != before[i] {
					t.Errorf("refusal changed %s", table)
				}
			}
		})
	}
}

func TestBulkComposerUnassociatedJobMovesToInvalidRelease(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := initialPair(t, s)
	if j.Release != nil {
		t.Fatal("fixture must start without release membership")
	}
	j = prepareInitial(t, s, j, initialInput(j))
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", 12345, "{broken"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Release',json(?)) WHERE id=?", `{"ID":12345}`, j.ID); err != nil {
		t.Fatal(err)
	}
	tables := []string{"jobs", "history", "initial_previews"}
	before := make([]string, len(tables))
	for i, table := range tables {
		before[i] = initialPreviewTableSnapshot(t, s.db, table)
	}
	page, err := s.Initial()
	if err != nil || page.Problem != "release membership changed; preview again" {
		t.Errorf("saved preview reported %q: %v", page.Problem, err)
	}
	if err := s.ApplyInitial(number, true); err == nil || err.Error() != "release membership changed; preview again" || errors.Is(err, errInitialComposerChanged) {
		t.Errorf("apply reported wrong refusal: %v", err)
	}
	for i, table := range tables {
		if got := initialPreviewTableSnapshot(t, s.db, table); got != before[i] {
			t.Errorf("refusal changed %s", table)
		}
	}
}

// Change a previously absent record between the initial composer read and a
// conditional artist check. Restore it after refusal, as a separate writer can.
type bulkComposerRereadConnector struct {
	driver.Connector
	beforeReread func() error
}

func (c bulkComposerRereadConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	base, ok := conn.(albumGapSQLiteConn)
	if !ok {
		conn.Close()
		return nil, errors.New("missing SQLite interfaces")
	}
	return &bulkComposerRereadConn{albumGapSQLiteConn: base, beforeReread: c.beforeReread}, nil
}

type bulkComposerRereadConn struct {
	albumGapSQLiteConn
	beforeReread func() error
	reads        int
}

func (c *bulkComposerRereadConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM release_composers") {
		c.reads++
		if c.reads == 2 {
			if err := c.beforeReread(); err != nil {
				return nil, err
			}
		}
	}
	return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
}

func TestBulkComposerConditionalReread(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := albumArtistReview(t, s, "album-artist.flac", 1, releaseCreditFixture)
	peer := identityApprovalReview(t, s, "imported-album-peer.flac", mbReleaseID, 2)
	if err := s.Join([]int64{j.ID, peer.ID}, revisions(j, peer), true, "Synthetic exact release membership"); err != nil {
		t.Fatal(err)
	}
	j = chooseAlbumArtists(t, s, jobAt(t, s, j.Source))
	j = prepareInitial(t, s, j, initialInput(j))
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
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
	before := []string{}
	for _, table := range []string{"jobs", "initial_previews", "history"} {
		before = append(before, initialPreviewTableSnapshot(t, other, table))
	}
	interleaved := false
	wrapped := sql.OpenDB(bulkComposerRereadConnector{Connector: base, beforeReread: func() error {
		interleaved = true
		_, err := other.Exec("INSERT INTO release_composers(release,body) VALUES(?,?)", j.Release.ID, "{}")
		return err
	}})
	wrapped.SetMaxOpenConns(1)
	original := s.db
	defer original.Close()
	s.db = wrapped
	err = s.ApplyInitial(number, true)
	var invalid composerInvalidError
	if !interleaved || !errors.Is(err, errInitialComposerChanged) || errors.As(err, &invalid) {
		t.Fatalf("conditional reread did not refuse changed observation before decoding: interleaved=%t err=%v", interleaved, err)
	}
	if _, err := other.Exec("DELETE FROM release_composers WHERE release=?", j.Release.ID); err != nil {
		t.Fatal(err)
	}
	for i, table := range []string{"jobs", "initial_previews", "history"} {
		if got := initialPreviewTableSnapshot(t, other, table); got != before[i] {
			t.Errorf("refusal changed %s", table)
		}
	}
}
