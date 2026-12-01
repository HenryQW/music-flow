package flow

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"modernc.org/sqlite"
)

// databaseContains reports whether any stored text in the database contains
// text. It is independent of where the evidence is kept.
func databaseContains(t *testing.T, s *Store, text string) bool {
	t.Helper()
	rows, err := s.db.Query("SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	for _, table := range tables {
		rows, err := s.db.Query(fmt.Sprintf("SELECT * FROM %q", table))
		if err != nil {
			t.Fatal(err)
		}
		columns, _ := rows.Columns()
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		for rows.Next() {
			if err = rows.Scan(pointers...); err != nil {
				t.Fatal(err)
			}
			for _, v := range values {
				switch v := v.(type) {
				case string:
					if strings.Contains(v, text) {
						rows.Close()
						return true
					}
				case []byte:
					if strings.Contains(string(v), text) {
						rows.Close()
						return true
					}
				}
			}
		}
		rows.Close()
	}
	return false
}

// correctedRelease publishes two synthetic members of release 1 and applies
// an album correction with the first note.
func correctedRelease(t *testing.T, s *Store) (Job, Job) {
	t.Helper()
	putSource(t, s, "R/01.m4a", releaseTags("1/1", "1/2", "One"))
	putSource(t, s, "R/02.m4a", releaseTags("1/1", "2/2", "Two"))
	if _, e := s.Scan(context.Background()); e != nil {
		t.Fatal(e)
	}
	a, b := approveAndPublish(t, s, "R/01.m4a"), approveAndPublish(t, s, "R/02.m4a")
	joinAll(t, s, a.Source, b.Source)
	if e := s.ApplyCorrection(1, preview(t, s, deluxe), deluxe, "First note: booklet album credit"); e != nil {
		t.Fatal(e)
	}
	return runAt(t, s, a.Source), runAt(t, s, b.Source)
}

var guestArtists = map[string][]string{"ALBUM": {"Album (deluxe)"}, "ALBUMARTIST": {"Artist", "Guest"}}

// A later correction of a different field keeps the earlier note.
func TestReleaseCorrectionNotesSurviveLaterCorrections(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	a, b := correctedRelease(t, s)
	if e := s.ApplyCorrection(1, preview(t, s, guestArtists), guestArtists, "Second note: back cover artist credit"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	for _, j := range []Job{jobAt(t, s, a.Source), jobAt(t, s, b.Source)} {
		if j.Correction == nil || j.Correction.Note != "Second note: back cover artist credit" || j.FieldSources["ALBUM"] != "manual" || j.FieldSources["ALBUMARTIST"] != "manual" {
			t.Fatalf("%s lost the latest correction: %+v", j.Source, j.Correction)
		}
	}
	if !databaseContains(t, s, "First note: booklet album credit") {
		t.Fatal("the second correction erased the first note")
	}
	for _, j := range []Job{a, b} {
		got := noteSummary(t, s, j.ID)
		want := []string{"applied ALBUMARTIST Second note: back cover artist credit", "applied ALBUM First note: booklet album credit"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("job %d notes = %q, want %q", j.ID, got, want)
		}
	}
}

// A source observation is distinct even when its correction note is unchanged.
func TestReleaseCorrectionHistoryPreservesSourceObservations(t *testing.T) {
	for _, mode := range []string{"source changed", "damaged ledger hash", "matching hash"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, _ := correctedRelease(t, s)
			oldHash := a.SourceHash
			if mode == "source changed" {
				putSource(t, s, a.Source, releaseTags("1/1", "1/2", "Different recording"))
				if _, err := s.Scan(context.Background()); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
				if a.SourceHash == oldHash || a.Correction == nil {
					t.Fatalf("source change did not preserve the correction: %+v", a)
				}
			} else if mode == "damaged ledger hash" {
				oldHash = "different but valid stored hash"
				if _, err := s.db.Exec("UPDATE release_correction_notes SET source_hash=? WHERE job=?", oldHash, a.ID); err != nil {
					t.Fatal(err)
				}
			}
			_, notes, err := s.CorrectionHistoryJob(a.ID, 0, 0)
			if err != nil || len(notes.Notes) != 1 || notes.Notes[0].SourceHash != oldHash {
				t.Fatalf("history did not show saved ledger evidence: %+v, %v", notes, err)
			}
			if mode == "matching hash" {
				if notes.Current != nil {
					t.Errorf("matching observation shown twice: %+v", notes.Current)
				}
			} else if notes.Current == nil || notes.Current.SourceHash != a.SourceHash || notes.Current.Note != a.Correction.Note {
				t.Errorf("current source observation hidden: %+v", notes.Current)
			}
			if mode == "source changed" {
				if err := s.DecideIdentity(a.ID, a.Revision, true, nil, "Different recording"); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
				if err := s.Approve(a.ID, a.Revision, a.Proposed, "Different recording", false, false, false, true, a.Profile); err != nil {
					t.Fatal(err)
				}
			} else if err := s.ApplyCorrection(1, preview(t, s, guestArtists), guestArtists, "Second note"); err != nil {
				t.Fatal(err)
			}
			_, notes, err = s.CorrectionHistoryJob(a.ID, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "matching hash" {
				if len(notes.Notes) != 2 || notes.Notes[1].SourceHash != oldHash || notes.Notes[1].Kind != "applied" {
					t.Errorf("matching observation duplicated: %+v", notes.Notes)
				}
				return
			}
			var prior, original bool
			for _, n := range notes.Notes {
				if n.Note == "First note: booklet album credit" && n.Kind == "prior" && n.SourceHash == a.SourceHash {
					prior = true
				}
				if n.Note == "First note: booklet album credit" && n.Kind == "applied" && n.SourceHash == oldHash {
					original = true
				}
			}
			if !prior || !original {
				t.Errorf("source observations not retained: %+v", notes.Notes)
			}
		})
	}
}

// A damaged matching row cannot stand in for the note that a correction replaces.
func TestReleaseCorrectionRetainsNoteWhenMatchingRowDamaged(t *testing.T) {
	for _, tc := range []struct {
		name, update string
		value        any
	}{
		{"kind", "kind=?", "unsupported"},
		{"preview", "preview=?", "invalid"},
		{"captured", "captured_at=?", "invalid"},
		{"source hash", "source_hash=?", strings.Repeat("x", maxCorrectionNoteTextBytes+1)},
		{"source hash invalid UTF-8", "source_hash=?", string([]byte{0x80})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, _ := correctedRelease(t, s)
			if _, err := s.db.Exec("UPDATE release_correction_notes SET "+tc.update+" WHERE job=?", tc.value, a.ID); err != nil {
				t.Fatal(err)
			}
			number := preview(t, s, guestArtists)
			before, count := jobBodies(t, s), countRows(t, s, "release_correction_notes")
			if _, err := s.db.Exec("CREATE TRIGGER synthetic_ledger_failure BEFORE INSERT ON release_correction_notes WHEN NEW.kind='applied' BEGIN SELECT RAISE(ABORT, 'synthetic ledger failure'); END"); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyCorrection(1, number, guestArtists, "Second note"); err == nil || !strings.Contains(err.Error(), "synthetic ledger failure") {
				t.Fatalf("ledger failure was not reported: %v", err)
			}
			if !reflect.DeepEqual(jobBodies(t, s), before) || countRows(t, s, "release_correction_notes") != count {
				t.Fatal("failed correction changed a job or ledger row")
			}
			if _, err := s.db.Exec("DROP TRIGGER synthetic_ledger_failure"); err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyCorrection(1, number, guestArtists, "Second note"); err != nil {
				t.Fatal(err)
			}
			job, notes, err := s.CorrectionHistoryJob(a.ID, 0, 0)
			if !errors.Is(err, ErrHistoryLedgerUnavailable) || notes.Damaged == nil {
				t.Fatalf("History did not report the damaged row: %+v, %v", notes, err)
			}
			if job.Correction == nil || job.Correction.Note != "Second note" || len(notes.Notes) < 2 || notes.Notes[0].Note != "Second note" || notes.Notes[1].Kind != "prior" || notes.Notes[1].Note != "First note: booklet album credit" || notes.Notes[1].SourceHash != a.SourceHash {
				t.Fatalf("History lost the replaced note: job=%+v notes=%+v", job.Correction, notes)
			}
		})
	}
}

func TestCorrectionHistoryLedgerTextUnicode(t *testing.T) {
	for _, tc := range []struct {
		name, column, value string
		damaged             bool
	}{
		{"kind", "kind", string([]byte{0x80}), true},
		{"fields", "fields", "[\"" + string([]byte{0x80}) + "\"]", true},
		{"fields surrogate", "fields", `["\ud800"]`, true},
		{"note", "note", "note" + string([]byte{0x80}), true},
		{"at", "at", string([]byte{0x80}), true},
		{"source hash", "source_hash", string([]byte{0x80}), true},
		{"captured", "captured_at", string([]byte{0x80}), true},
		{"empty source hash", "source_hash", "", false},
		{"unicode source hash", "source_hash", "来源�", false},
		{"unicode note", "note", "旧注�", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic','{"ID":1,"Source":"synthetic"}');
 INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','safe note','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE release_correction_notes SET "+tc.column+"=?", tc.value); err != nil {
				t.Fatal(err)
			}
			_, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if tc.damaged {
				if !errors.Is(err, ErrHistoryLedgerUnavailable) || notes.Damaged == nil || len(notes.Notes) != 0 {
					t.Fatalf("damaged text was accepted: notes=%+v err=%v", notes, err)
				}
			} else {
				if err != nil || notes.Damaged != nil || len(notes.Notes) != 1 {
					t.Fatalf("valid text was rejected: notes=%+v err=%v", notes, err)
				}
				if tc.column == "source_hash" && notes.Notes[0].SourceHash != tc.value || tc.column == "note" && notes.Notes[0].Note != tc.value {
					t.Fatalf("valid text changed: notes=%+v", notes)
				}
			}
		})
	}
}

func TestReleaseCorrectionRetainDatabaseFailuresRollBack(t *testing.T) {
	for _, mode := range []string{"recent query", "note validation"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			correctedRelease(t, s)
			number := preview(t, s, guestArtists)
			before, count := jobBodies(t, s), countRows(t, s, "release_correction_notes")
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			original := s.db
			s.db = sql.OpenDB(historyFailureConnector{Connector: base, mode: mode})
			err = s.ApplyCorrection(1, number, guestArtists, "Second note")
			s.db.Close()
			s.db = original
			if !errors.Is(err, errSyntheticHistoryDatabase) {
				t.Fatalf("database failure was not reported: %v", err)
			}
			if !reflect.DeepEqual(jobBodies(t, s), before) || countRows(t, s, "release_correction_notes") != count {
				t.Fatal("database failure changed a job or ledger row")
			}
			if err := s.ApplyCorrection(1, number, guestArtists, "Second note"); err != nil {
				t.Fatalf("preview did not survive database failure: %v", err)
			}
		})
	}
}

// noteSummary lists the ledger notes of a job, newest first.
func noteSummary(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	notes, e := s.ReleaseCorrectionNotes(id)
	if e != nil {
		t.Fatal(e)
	}
	var out []string
	for _, n := range notes.Notes {
		if n.At.IsZero() || n.Captured.IsZero() || n.SourceHash == "" || n.Release != 1 || (n.Kind == "applied") != (n.Preview > 0) {
			t.Fatalf("incomplete note: %+v", n)
		}
		out = append(out, n.Kind+" "+strings.Join(n.Fields, ",")+" "+n.Note)
	}
	return out
}

func countRows(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if e := s.db.QueryRow(fmt.Sprintf("SELECT count(*) FROM %q", table)).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func jobBodies(t *testing.T, s *Store) map[int64]string {
	t.Helper()
	rows, e := s.db.Query("SELECT id, body FROM jobs")
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var body string
		if e = rows.Scan(&id, &body); e != nil {
			t.Fatal(e)
		}
		out[id] = body
	}
	return out
}

// A failed job save rolls back the captured notes and keeps the preview, so
// the same preview can still be applied once.
func TestReleaseCorrectionNotesRollBackWithFailedSave(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := correctedRelease(t, s)
	number := preview(t, s, guestArtists)
	before, notes, lifetimes := jobBodies(t, s), countRows(t, s, "release_correction_notes"), countRows(t, s, "job_lifetimes")
	if _, e := s.db.Exec("CREATE TRIGGER synthetic_save_failure BEFORE UPDATE OF body ON jobs BEGIN SELECT RAISE(ABORT, 'synthetic save failure'); END"); e != nil {
		t.Fatal(e)
	}
	if e := s.ApplyCorrection(1, number, guestArtists, "Second note: back cover artist credit"); e == nil || !strings.Contains(e.Error(), "synthetic save failure") {
		t.Fatal("the failed save was not reported:", e)
	}
	if _, e := s.db.Exec("DROP TRIGGER synthetic_save_failure"); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(jobBodies(t, s), before) || countRows(t, s, "release_correction_notes") != notes || countRows(t, s, "job_lifetimes") != lifetimes {
		t.Fatal("a failed save left job or ledger changes")
	}
	if e := s.ApplyCorrection(1, number, guestArtists, "Second note: back cover artist credit"); e != nil {
		t.Fatal("the preview did not survive the failed save:", e)
	}
	if got := noteSummary(t, s, a.ID); len(got) != 2 {
		t.Fatalf("notes after retry = %q", got)
	}
}

// A database written before the ledger opens with unchanged jobs and no
// invented notes. The next correction keeps the note saved on the job.
func TestReleaseCorrectionLedgerMigratesOldDatabase(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	a, b := correctedRelease(t, s)
	if _, e := s.db.Exec(`DROP TRIGGER job_lifetimes_insert; DROP TRIGGER job_lifetimes_delete; DROP TRIGGER job_lifetimes_no_renumber;
 DROP TABLE job_lifetimes; DROP TABLE release_correction_notes`); e != nil {
		t.Fatal(e)
	}
	before := jobBodies(t, s)
	s.Close()
	s = reopen()
	if !reflect.DeepEqual(jobBodies(t, s), before) || countRows(t, s, "release_correction_notes") != 0 || countRows(t, s, "job_lifetimes") != 0 {
		t.Fatal("opening an old database changed jobs or invented notes")
	}
	if got := noteSummary(t, s, a.ID); got != nil {
		t.Fatalf("old job shows invented notes: %q", got)
	}
	if e := s.ApplyCorrection(1, preview(t, s, guestArtists), guestArtists, "Second note: back cover artist credit"); e != nil {
		t.Fatal(e)
	}
	want := []string{"applied ALBUMARTIST Second note: back cover artist credit", "prior ALBUM First note: booklet album credit"}
	for _, j := range []Job{a, b} {
		if got := noteSummary(t, s, j.ID); !reflect.DeepEqual(got, want) {
			t.Fatalf("job %d notes = %q, want %q", j.ID, got, want)
		}
	}
}

// A job that reuses a deleted job's ID does not inherit its notes, and the
// deleted job's notes stay stored.
func TestReleaseCorrectionNotesFollowJobLifetime(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, b := correctedRelease(t, s)
	var old int64
	if e := s.db.QueryRow("SELECT id FROM job_lifetimes WHERE job=?", b.ID).Scan(&old); e != nil {
		t.Fatal(e)
	}
	if _, e := s.db.Exec("DELETE FROM jobs WHERE id=?", b.ID); e != nil {
		t.Fatal(e)
	}
	r, e := s.db.Exec("INSERT INTO jobs(source, body) VALUES('R/reused.m4a', json_object('ID', ?))", b.ID)
	if e != nil {
		t.Fatal(e)
	}
	if id, _ := r.LastInsertId(); id != b.ID {
		t.Fatalf("setup: SQLite assigned %d, not the reused ID %d", id, b.ID)
	}
	if got := noteSummary(t, s, b.ID); got != nil {
		t.Fatalf("the reused ID inherited notes: %q", got)
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if lifetime, e := jobLifetime(tx, b.ID); e != nil || lifetime == old {
		t.Fatalf("reused ID lifetime = %d (%v), earlier lifetime %d", lifetime, e, old)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if got := noteSummary(t, s, b.ID); got != nil {
		t.Fatalf("the new lifetime inherited notes: %q", got)
	}
	var kept int
	if e = s.db.QueryRow("SELECT count(*) FROM release_correction_notes WHERE lifetime=?", old).Scan(&kept); e != nil || kept != 1 {
		t.Fatalf("deleted job notes = %d (%v), want 1", kept, e)
	}
	if got := noteSummary(t, s, a.ID); len(got) != 1 {
		t.Fatalf("unrelated job notes = %q", got)
	}
}

// One read returns at most the latest 64 notes and refuses an oversized row
// instead of loading or hiding it.
func TestReleaseCorrectionNotesReadIsBounded(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if _, e := s.db.Exec(`INSERT INTO jobs(id, source, body) VALUES(42, 'test', '{"ID":42}'); INSERT INTO job_lifetimes(id, job) VALUES(7, 42)`); e != nil {
		t.Fatal(e)
	}
	insert := func(note string) {
		t.Helper()
		if _, e := s.db.Exec(`INSERT INTO release_correction_notes(lifetime, job, kind, release, preview, fields, note, at, source_hash, captured_at)
 VALUES(7, 42, 'applied', 1, 3, '["ALBUM"]', ?, '2026-01-02T03:04:05Z', 'hash', '2026-01-02T03:04:05Z')`, note); e != nil {
			t.Fatal(e)
		}
	}
	for i := 1; i <= 70; i++ {
		insert(fmt.Sprintf("note %d", i))
	}
	notes, e := s.ReleaseCorrectionNotes(42)
	if e != nil || len(notes.Notes) != maxShownCorrectionNotes || !notes.More || notes.Notes[0].Note != "note 70" || notes.Notes[63].Note != "note 7" {
		t.Fatalf("bounded read = %d notes, more %t, error %v", len(notes.Notes), notes.More, e)
	}
	_, older, err := s.CorrectionHistoryJob(42, notes.NextBefore, notes.Lifetime)
	if err != nil || older.More || len(older.Notes) != 6 || older.Notes[5].Note != "note 1" {
		t.Fatalf("older page = %+v (%v)", older, err)
	}
	if _, _, err = s.CorrectionHistoryJob(42, notes.NextBefore, notes.Lifetime+1); err == nil {
		t.Fatal("a cursor from another lifetime was accepted")
	}
	insert(strings.Repeat("x", maxCorrectionNoteBytes+1))
	if _, e = s.ReleaseCorrectionNotes(42); e == nil || !strings.Contains(e.Error(), "size limit") {
		t.Fatal("an oversized note was not refused:", e)
	}
}

// A legacy note must survive a different-identity approval even when no later
// release correction has captured it.
func TestReleaseCorrectionLegacyNoteSurvivesIdentityApproval(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := correctedRelease(t, s)
	putSource(t, s, a.Source, releaseTags("1/1", "1/2", "Different recording"))
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := jobAt(t, s, a.Source)
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, a.Source)
	// Simulate the legacy database at approval time. Scanning and saving the
	// identity decision can already create lifetimes for version history.
	if _, err := s.db.Exec("DELETE FROM release_correction_notes; DELETE FROM job_lifetimes"); err != nil {
		t.Fatal(err)
	}
	before := jobBodies(t, s)
	if _, err := s.db.Exec("CREATE TRIGGER synthetic_identity_failure BEFORE UPDATE OF body ON jobs BEGIN SELECT RAISE(ABORT, 'synthetic identity failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Different recording", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "synthetic identity failure") {
		t.Fatalf("failed approval was not reported: %v", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER synthetic_identity_failure"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(jobBodies(t, s), before) || countRows(t, s, "release_correction_notes") != 0 || countRows(t, s, "job_lifetimes") != 0 {
		t.Fatal("failed approval left job or ledger changes")
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Different recording", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = jobAt(t, s, a.Source); j.Correction != nil {
		t.Fatal("old correction became authority for a different identity")
	}
	want := []string{"prior ALBUM First note: booklet album credit"}
	if got := noteSummary(t, s, j.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("legacy note lost on different-identity approval: got %q, want %q", got, want)
	}
}

// Cancellation removes the incoming copy of a legacy note. Preserve that
// observation and leave the original target's note intact.
func TestReleaseCorrectionLegacyNoteSurvivesLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := correctedRelease(t, s)
	if _, err := s.db.Exec("DELETE FROM release_correction_notes; DELETE FROM job_lifetimes"); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, "Upgrade/01.m4a", releaseTags("1/1", "1/2", "One"))
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	incoming := jobAt(t, s, "Upgrade/01.m4a")
	a = jobAt(t, s, a.Source)
	if err := s.Link(incoming.ID, incoming.Revision, a.ID, a.Revision, "Same edition"); err != nil {
		t.Fatal(err)
	}
	incoming, a = jobAt(t, s, incoming.Source), jobAt(t, s, a.Source)
	if err := s.CancelLink(incoming.ID, incoming.Revision, a.ID, a.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming, a = jobAt(t, s, incoming.Source), jobAt(t, s, a.Source)
	if incoming.Correction != nil || a.Correction == nil || a.Correction.Note != "First note: booklet album credit" {
		t.Fatal("cancellation failed to restore both sides")
	}
	want := []string{"prior ALBUM First note: booklet album credit"}
	if got := noteSummary(t, s, incoming.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("incoming link note = %q, want %q", got, want)
	}
}

// A link may replace an incoming legacy correction even when that job has no
// approval. Both its prior note and the copied target note must survive.
func TestReleaseCorrectionLegacyNoteSurvivesLinkReplacement(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := correctedRelease(t, s)
	putSource(t, s, "Upgrade/01.m4a", releaseTags("1/1", "1/2", "One"))
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	incoming := jobAt(t, s, "Upgrade/01.m4a")
	incoming.Correction = &Correction{Release: 1, Fields: []string{"ALBUM"}, Note: "Incoming legacy credit", At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := s.update(nil, &incoming); err != nil {
		t.Fatal(err)
	}
	incoming, a = jobAt(t, s, incoming.Source), jobAt(t, s, a.Source)
	if err := s.Link(incoming.ID, incoming.Revision, a.ID, a.Revision, "Same edition"); err != nil {
		t.Fatal(err)
	}
	want := []string{"prior ALBUM Incoming legacy credit"}
	if got := noteSummary(t, s, incoming.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("incoming note after link = %q, want %q", got, want)
	}
	incoming, a = jobAt(t, s, incoming.Source), jobAt(t, s, a.Source)
	if err := s.CancelLink(incoming.ID, incoming.Revision, a.ID, a.Revision, true); err != nil {
		t.Fatal(err)
	}
	want = []string{"prior ALBUM First note: booklet album credit", "prior ALBUM Incoming legacy credit"}
	if got := noteSummary(t, s, incoming.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("incoming notes after cancellation = %q, want %q", got, want)
	}
}

func TestReleaseCorrectionJobRenumberRejected(t *testing.T) {
	for _, alias := range []string{"id", "rowid", "_rowid_", "oid"} {
		t.Run(alias, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, _ := correctedRelease(t, s)
			if _, err := s.db.Exec("UPDATE jobs SET "+alias+"=? WHERE id=?", a.ID+100, a.ID); err == nil {
				t.Fatalf("renumber through %s was accepted", alias)
			}
			if got := noteSummary(t, s, a.ID); len(got) != 1 {
				t.Fatalf("renumber lost notes: %q", got)
			}
		})
	}
}

func TestReleaseCorrectionLegacyNoteVisibleBeforeChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := correctedRelease(t, s)
	if _, err := s.db.Exec("DELETE FROM release_correction_notes; DELETE FROM job_lifetimes"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReleaseCorrectionNotes(a.ID)
	if err != nil || got.Current == nil || got.Current.Note != "First note: booklet album credit" {
		t.Fatalf("saved legacy note is not visible: %+v (%v)", got, err)
	}
	if countRows(t, s, "release_correction_notes") != 0 || countRows(t, s, "job_lifetimes") != 0 {
		t.Fatal("reading a legacy note created ledger rows")
	}
}

func TestReleaseCorrectionReplacementDoesNotInheritNotes(t *testing.T) {
	for _, conflict := range []string{"id", "source"} {
		t.Run(conflict, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, _ := correctedRelease(t, s)
			newID, source := a.ID, "replacement.m4a"
			if conflict == "source" {
				newID, source = a.ID+100, a.Source
			}
			body := fmt.Sprintf(`{"ID":%d,"Source":%q}`, newID, source)
			if _, err := s.db.Exec("INSERT OR REPLACE INTO jobs(id,source,body) VALUES(?,?,?)", newID, source, body); err != nil {
				t.Fatal(err)
			}
			if got := noteSummary(t, s, newID); len(got) != 0 {
				t.Fatalf("replacement inherited notes: %q", got)
			}
		})
	}
}

func TestCorrectionHistoryOversizedJobReadsAreBounded(t *testing.T) {
	for _, scenario := range []string{"body", "body-held", "source", "source-held", "source-huge-hold-cause", "source-duplicate-journal"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := testStore(t)
			defer func() { s.Close() }()
			body, source := `{"ID":1,"Source":"synthetic"}`, "synthetic"
			if strings.HasPrefix(scenario, "body") {
				body = `{"ID":1,"Source":"synthetic","padding":"` + strings.Repeat("x", MaxInitialRecordBytes) + `"}`
			} else {
				source = strings.Repeat("s", MaxInitialRecordBytes+1)
			}
			if scenario == "source-duplicate-journal" {
				body = `{"ID":1,"Pending":null,"Pending":null}`
			}
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", source, body); err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(scenario, "held") || scenario == "source-huge-hold-cause" {
				cause := "synthetic hold"
				if scenario == "source-huge-hold-cause" {
					cause = strings.Repeat("h", MaxInitialRecordBytes+1)
				}
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(1,?,?)", editionBodyDigest(body), cause); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			largeTransfer := false
			wrapped := sql.OpenDB(initialSourceLimitConnector{Connector: base, largeTransfer: &largeTransfer})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			job, _, err := s.CorrectionHistoryJob(1, 0, 0)
			if largeTransfer {
				t.Fatal("history transferred an oversized body or source")
			}
			if err == nil || job.ID != 1 {
				t.Fatalf("history did not return a bounded partial job: job=%+v error=%v", job, err)
			}
			if strings.HasSuffix(scenario, "held") && !strings.Contains(strings.ToLower(err.Error()), "hold") {
				t.Fatalf("hold diagnostic lost: %v", err)
			}
			if scenario == "source-duplicate-journal" && !strings.Contains(err.Error(), "journal") {
				t.Fatalf("journal diagnostic lost: %v", err)
			}
			if strings.HasPrefix(scenario, "body") && !strings.Contains(err.Error(), "journal") {
				t.Fatalf("unchecked journal limitation lost: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryRejectsAmbiguousCurrentAndKeepsLedger(t *testing.T) {
	for _, scenario := range []string{"duplicate correction", "oversized note", "invalid timestamp", "mismatched id", "mismatched id with oversized source"} {
		t.Run(scenario, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			correction := `{"Release":1,"Fields":["ALBUM"],"Note":"legacy","At":"2026-01-02T03:04:05Z"}`
			body := `{"ID":1,"Source":"synthetic","Correction":` + correction + `}`
			if scenario == "duplicate correction" {
				body = `{"ID":1,"Source":"synthetic","Correction":` + correction + `,"correction":null}`
			} else if scenario == "oversized note" {
				body = `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":"` + strings.Repeat("x", maxCorrectionNoteBytes+1) + `","At":"2026-01-02T03:04:05Z"}}`
			} else if scenario == "invalid timestamp" {
				body = `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":"legacy","At":"invalid"}}`
			} else {
				body = `{"ID":2,"Source":"synthetic"}`
			}
			source := "synthetic"
			if scenario == "mismatched id with oversized source" {
				source = strings.Repeat("s", MaxInitialRecordBytes+1)
			}
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", source, body); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','safe ledger note','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`); err != nil {
				t.Fatal(err)
			}
			job, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if err == nil {
				t.Fatalf("%s was accepted", scenario)
			}
			if strings.HasPrefix(scenario, "mismatched id") {
				if job.ID != 0 || len(notes.Notes) != 0 {
					t.Fatalf("mismatched evidence returned: %+v %+v", job, notes)
				}
			} else if job.ID != 1 || len(notes.Notes) != 1 || notes.Notes[0].Note != "safe ledger note" {
				t.Fatalf("valid ledger hidden: job=%+v notes=%+v err=%v", job, notes, err)
			}
		})
	}
}

var errSyntheticHistoryDatabase = errors.New("synthetic history database failure")

type historyFailureConnector struct {
	driver.Connector
	mode string
}

func (c historyFailureConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &historyFailureConn{albumGapSQLiteConn: conn.(albumGapSQLiteConn), mode: c.mode}, nil
}

type historyFailureConn struct {
	albumGapSQLiteConn
	mode string
}

func (c *historyFailureConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if c.mode == "hold query" && strings.Contains(query, "FROM edition_capacity_holds h JOIN jobs") || (c.mode == "ledger query" || c.mode == "warning query") && strings.Contains(query, "FROM release_correction_notes WHERE lifetime=") || c.mode == "recent query" && strings.HasPrefix(query, "SELECT id FROM release_correction_notes") || c.mode == "note validation" && strings.Contains(query, "CASE WHEN octet_length(kind)") {
		return nil, errSyntheticHistoryDatabase
	}
	return c.albumGapSQLiteConn.QueryContext(ctx, query, args)
}
func (c *historyFailureConn) BeginTx(ctx context.Context, opts driver.TxOptions) (driver.Tx, error) {
	tx, err := c.albumGapSQLiteConn.(driver.ConnBeginTx).BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return historyFailureTx{Tx: tx, fail: c.mode == "commit" || c.mode == "malformed commit" || c.mode == "warning commit"}, nil
}

type historyFailureTx struct {
	driver.Tx
	fail bool
}

func (tx historyFailureTx) Commit() error {
	if tx.fail {
		_ = tx.Tx.Rollback()
		return errSyntheticHistoryDatabase
	}
	return tx.Tx.Commit()
}
func TestCorrectionHistoryDatabaseFailuresAreNotPartial(t *testing.T) {
	for _, mode := range []string{"hold query", "commit", "ledger query", "malformed commit", "warning query", "warning commit"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			source, body := "synthetic", `{"ID":1,"Source":"synthetic"}`
			if mode == "hold query" || mode == "commit" {
				source, body = strings.Repeat("s", MaxInitialRecordBytes+1), `{"ID":1}`
			}
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", source, body); err != nil {
				t.Fatal(err)
			}
			if mode == "ledger query" || mode == "malformed commit" || mode == "warning query" || mode == "warning commit" {
				if _, err := s.db.Exec(`INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','note','invalid','hash','2026-01-02T03:04:05Z')`); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			original := s.db
			defer original.Close()
			s.db = sql.OpenDB(historyFailureConnector{Connector: base, mode: mode})
			var job Job
			var notes CorrectionNotes
			if mode == "warning query" || mode == "warning commit" {
				bad := int64(1)
				job, notes, err = s.CorrectionHistoryPage(1, 1, 7, nil, &bad)
			} else {
				job, notes, err = s.CorrectionHistoryJob(1, 0, 0)
			}
			if !errors.Is(err, errSyntheticHistoryDatabase) || errors.Is(err, ErrHistoryJobUnavailable) || errors.Is(err, ErrHistoryLedgerUnavailable) || job.ID != 0 || len(notes.Notes) != 0 {
				t.Fatalf("database failure appeared partial: job=%+v notes=%+v err=%v", job, notes, err)
			}
		})
	}
}

func TestCorrectionHistoryMalformedCorrectionDoesNotHideOtherErrors(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	body := `{"ID":1,"Source":"synthetic","Message":42,"Correction":{"Release":1,"Fields":["ALBUM"],"Note":"credit","At":"invalid"}}`
	if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?)", body); err != nil {
		t.Fatal(err)
	}
	job, notes, err := s.CorrectionHistoryJob(1, 0, 0)
	if err == nil || errors.Is(err, ErrHistoryJobUnavailable) || job.ID != 0 || len(notes.Notes) != 0 || !strings.Contains(err.Error(), "Message") {
		t.Fatalf("independent malformed field was hidden: id=%d err=%v", job.ID, err)
	}
	var saved string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
		t.Fatalf("diagnostic changed original job bytes: %v", err)
	}
}

func TestReleaseCorrectionExtremeOffsetRemainsReadable(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := correctedRelease(t, s)
	if _, err := s.db.Exec("DELETE FROM release_correction_notes; DELETE FROM job_lifetimes"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Correction.At','9999-12-31T23:59:59-01:00') WHERE id=?`, a.ID); err != nil {
		t.Fatal(err)
	}
	j := jobAt(t, s, a.Source)
	prior := j.Correction.At
	j.Correction = nil
	if err := s.update(nil, &j); err != nil {
		t.Fatalf("valid offset timestamp could not be preserved: %v", err)
	}
	notes, err := s.ReleaseCorrectionNotes(j.ID)
	if err != nil || len(notes.Notes) != 1 || !notes.Notes[0].At.Equal(prior) || notes.Notes[0].Note != "First note: booklet album credit" {
		t.Fatalf("offset note was not readable: count=%d err=%v", len(notes.Notes), err)
	}
}

func TestCorrectionHistoryMalformedCorrectionDoesNotHideAmbiguousEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	body := `{"ID":1,"Source":"synthetic","Owned":[{"Path":"first","path":"second"}],"Correction":{"Release":1,"Fields":["ALBUM"],"Note":"credit","At":"invalid"}}`
	if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?)", body); err != nil {
		t.Fatal(err)
	}
	_, _, err := s.CorrectionHistoryJob(1, 0, 0)
	if err == nil || errors.Is(err, ErrHistoryJobUnavailable) {
		t.Fatalf("ambiguous raw evidence was hidden: %v", err)
	}
	var saved string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
		t.Fatalf("original job changed: %v", err)
	}
}

func TestCorrectionHistoryMalformedCurrentKeepsPriorCorrectionWireChecks(t *testing.T) {
	for _, tc := range []struct {
		name, evidence string
		valid          bool
	}{
		{"album history null note", `"ChineseAlbumHistory":[{"PriorCorrection":{"Release":1,"Fields":["ALBUM"],"Note":null,"At":"2026-01-02T03:04:05Z"}}]`, false},
		{"linked album history null note", `"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":{"Release":1,"Fields":["ALBUM"],"Note":null,"At":"2026-01-02T03:04:05Z"}}]}}`, false},
		{"valid prior", `"ChineseAlbumHistory":[{"PriorCorrection":{"Release":1,"Fields":["ALBUM"],"Note":"saved","At":"2026-01-02T03:04:05Z"}}]`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":"current","At":"invalid"},` + tc.evidence + `}`
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?)", body); err != nil {
				t.Fatal(err)
			}
			_, _, err := s.CorrectionHistoryJob(1, 0, 0)
			if tc.valid {
				if !errors.Is(err, ErrHistoryJobUnavailable) {
					t.Fatalf("valid prior did not permit bounded history: %v", err)
				}
			} else if !errors.Is(err, ErrEditionUnsupported) || errors.Is(err, ErrHistoryJobUnavailable) {
				t.Fatalf("invalid prior correction was hidden: %v", err)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("diagnostic changed original bytes: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryUnknownCorrectionEvidence(t *testing.T) {
	const valid = `{"Release":1,"Fields":["ALBUM"],"Note":"current","At":"2026-01-02T03:04:05Z"}`
	const unknown = `{"Release":1,"Fields":["ALBUM"],"Note":"prior","At":"2026-01-02T03:04:05Z","Future":"preserve"}`
	for _, tc := range []struct {
		name, fields       string
		malformed, warning bool
	}{
		{"current", `"Correction":` + unknown, false, true},
		{"malformed current", `"Correction":` + strings.Replace(unknown, `2026-01-02T03:04:05Z`, `invalid`, 1), true, true},
		{"album", `"Correction":` + valid + `,"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `}]`, false, true},
		{"linked no current", `"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `}]}}`, false, true},
		{"malformed album", `"Correction":` + strings.Replace(valid, `2026-01-02T03:04:05Z`, `invalid`, 1) + `,"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `}]`, true, true},
		{"malformed linked", `"Correction":` + strings.Replace(valid, `2026-01-02T03:04:05Z`, `invalid`, 1) + `,"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `}]}}`, true, true},
		{"unrelated future", `"Correction":` + valid + `,"Future":{"extension":"ok"}`, false, false},
		{"malformed unrelated future", `"Correction":` + strings.Replace(valid, `2026-01-02T03:04:05Z`, `invalid`, 1) + `,"Future":{"extension":"ok"}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic",` + tc.fields + `}`
			_, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?);
 INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','ledger evidence','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`, body)
			if err != nil {
				t.Fatal(err)
			}
			job, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if len(notes.Notes) != 1 || notes.Notes[0].Note != "ledger evidence" || job.ID != 1 {
				t.Fatalf("ledger lost: job=%d notes=%+v err=%v", job.ID, notes, err)
			}
			if tc.warning && (err == nil || !strings.Contains(err.Error(), "unknown") || !errors.Is(err, ErrEditionUnsupported)) {
				t.Fatalf("unknown correction hidden: %v", err)
			}
			if !tc.warning && !tc.malformed && err != nil {
				t.Fatalf("unrelated field refused: %v", err)
			}
			if !tc.warning && tc.malformed && !errors.Is(err, ErrHistoryJobUnavailable) {
				t.Fatalf("malformed correction not reported: %v", err)
			}
			if tc.warning {
				_, page, pageErr := s.CorrectionHistoryJob(1, 2, 7)
				if !errors.Is(pageErr, ErrEditionUnsupported) || !strings.Contains(pageErr.Error(), "unknown") || len(page.Notes) != 1 {
					t.Fatalf("continuation hides warning or evidence: notes=%+v err=%v", page, pageErr)
				}
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("body changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryUnknownDoesNotHideInvalidEvidence(t *testing.T) {
	const valid = `{"Release":1,"Fields":["ALBUM"],"Note":"saved","At":"2026-01-02T03:04:05Z"}`
	const unknown = `{"Release":1,"Fields":["ALBUM"],"Note":"saved","At":"2026-01-02T03:04:05Z","Future":"preserve"}`
	const invalid = `{"Release":1,"Fields":["ALBUM"],"Note":null,"At":"2026-01-02T03:04:05Z"}`
	both := strings.Replace(unknown, `"Note":"saved"`, `"Note":null`, 1)
	malformed := strings.Replace(valid, `2026-01-02T03:04:05Z`, `invalid`, 1)
	for _, tc := range []struct {
		name, fields string
		malformed    bool
	}{
		{"same current", `"Correction":` + both, false},
		{"same prior", `"Correction":` + valid + `,"ChineseAlbumHistory":[{"PriorCorrection":` + both + `}]`, false},
		{"unknown then invalid", `"Correction":` + valid + `,"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `},{"PriorCorrection":` + invalid + `}]`, false},
		{"invalid then unknown", `"Correction":` + valid + `,"ChineseAlbumHistory":[{"PriorCorrection":` + invalid + `},{"PriorCorrection":` + unknown + `}]`, false},
		{"cross linked", `"Correction":` + valid + `,"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `}],"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":` + invalid + `}]}}`, false},
		{"current unknown prior invalid", `"Correction":` + unknown + `,"ChineseAlbumHistory":[{"PriorCorrection":` + invalid + `}]`, false},
		{"malformed same prior", `"Correction":` + malformed + `,"ChineseAlbumHistory":[{"PriorCorrection":` + both + `}]`, true},
		{"malformed separate prior", `"Correction":` + malformed + `,"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `},{"PriorCorrection":` + invalid + `}]`, true},
		{"malformed unknown current invalid prior", `"Correction":` + strings.Replace(unknown, `2026-01-02T03:04:05Z`, `invalid`, 1) + `,"ChineseAlbumHistory":[{"PriorCorrection":` + invalid + `}]`, true},
		{"malformed linked first invalid", `"Correction":` + malformed + `,"ChineseAlbumHistory":[{"PriorCorrection":` + invalid + `}],"LinkPrior":{"Review":{"ChineseAlbumHistory":[{"PriorCorrection":` + unknown + `}]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic",` + tc.fields + `}`
			_, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?);
 INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','ledger evidence','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`, body)
			if err != nil {
				t.Fatal(err)
			}
			_, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if err == nil || !errors.Is(err, ErrEditionUnsupported) || !strings.Contains(err.Error(), "unknown release correction field") || !strings.Contains(err.Error(), "invalid release correction Note") {
				t.Fatalf("incomplete diagnostic: %v", err)
			}
			if tc.malformed && errors.Is(err, ErrHistoryJobUnavailable) {
				t.Fatalf("invalid prior was treated as an unknown-only warning: %v", err)
			}
			if !tc.malformed && (len(notes.Notes) != 1 || notes.Notes[0].Note != "ledger evidence") {
				t.Fatalf("ledger evidence hidden: %+v", notes)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("body changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryUnknownAndInvalidDoNotHideDatabaseErrors(t *testing.T) {
	for _, mode := range []string{"ledger query", "commit", "malformed commit"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			at, note := "2026-01-02T03:04:05Z", `null`
			if mode == "malformed commit" {
				at, note = "invalid", `"saved"`
			}
			body := `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":` + note + `,"At":"` + at + `","Future":"preserve"}}`
			if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?); INSERT INTO job_lifetimes(id,job) VALUES(7,1)`, body); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			original := s.db
			defer original.Close()
			s.db = sql.OpenDB(historyFailureConnector{Connector: base, mode: mode})
			job, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if !errors.Is(err, errSyntheticHistoryDatabase) || job.ID != 0 || len(notes.Notes) != 0 {
				t.Fatalf("database failure hidden: job=%+v notes=%+v err=%v", job, notes, err)
			}
		})
	}
}

func TestCorrectionHistoryUnknownDoesNotHideDuplicatePrior(t *testing.T) {
	for _, at := range []string{"2026-01-02T03:04:05Z", "invalid"} {
		t.Run(at, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":"current","At":"` + at + `"},"ChineseAlbumHistory":[{"PriorCorrection":{"Release":1,"Fields":["ALBUM"],"Note":"first","note":"second","At":"2026-01-02T03:04:05Z","Future":"preserve"}}]}`
			if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?)`, body); err != nil {
				t.Fatal(err)
			}
			_, _, err := s.CorrectionHistoryJob(1, 0, 0)
			if err == nil || !strings.Contains(err.Error(), "duplicate field") || !strings.Contains(err.Error(), "unknown release correction field") {
				t.Fatalf("incomplete diagnostic: %v", err)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("body changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryUnknownDoesNotHideTypedPriorError(t *testing.T) {
	for _, at := range []string{"2026-01-02T03:04:05Z", "invalid"} {
		t.Run(at, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":"current","At":"` + at + `"},"ChineseAlbumHistory":[{"PriorCorrection":{"Release":1,"Fields":["ALBUM"],"Note":42,"At":"2026-01-02T03:04:05Z","Future":"preserve"}}]}`
			if _, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,'synthetic',?)`, body); err != nil {
				t.Fatal(err)
			}
			_, _, err := s.CorrectionHistoryJob(1, 0, 0)
			if err == nil || !strings.Contains(err.Error(), "cannot unmarshal") || !strings.Contains(err.Error(), "unknown release correction field") {
				t.Fatalf("incomplete diagnostic: %v", err)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("body changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryMalformedCurrentReportsDuplicateNote(t *testing.T) {
	for _, oversizedSource := range []bool{false, true} {
		t.Run(fmt.Sprint(oversizedSource), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":"first","note":null,"At":"invalid"}}`
			source := "synthetic"
			if oversizedSource {
				source = strings.Repeat("s", MaxInitialRecordBytes+1)
			}
			if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(1,?,?)", source, body); err != nil {
				t.Fatal(err)
			}
			_, _, err := s.CorrectionHistoryJob(1, 0, 0)
			if err == nil || !strings.Contains(err.Error(), "duplicate field") {
				t.Fatalf("duplicate evidence was hidden: %v", err)
			}
			if oversizedSource && !errors.Is(err, ErrHistoryJobUnavailable) {
				t.Fatalf("oversized source did not retain partial history: %v", err)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("saved body changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryPartialReportsRawCorrectionIssues(t *testing.T) {
	for _, tc := range []struct {
		name, at, extra string
		oversized       bool
	}{
		{"malformed current", "invalid", "", false},
		{"oversized source", "2026-01-02T03:04:05Z", `,"Future":"preserve"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Source":"synthetic","Correction":{"Release":1,"Fields":["ALBUM"],"Note":null,"At":"` + tc.at + `"` + tc.extra + `}}`
			source := "synthetic"
			if tc.oversized {
				source = strings.Repeat("s", MaxInitialRecordBytes+1)
			}
			_, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,?,?);
 INSERT INTO job_lifetimes(id,job) VALUES(7,1);
 INSERT INTO release_correction_notes(lifetime,job,kind,release,preview,fields,note,at,source_hash,captured_at) VALUES(7,1,'applied',1,3,'["ALBUM"]','ledger evidence','2026-01-02T03:04:05Z','hash','2026-01-02T03:04:05Z')`, source, body)
			if err != nil {
				t.Fatal(err)
			}
			job, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if !errors.Is(err, ErrHistoryJobUnavailable) || !strings.Contains(err.Error(), "invalid release correction Note") || (tc.oversized && !strings.Contains(err.Error(), "unknown release correction field")) || (!tc.oversized && !strings.Contains(err.Error(), "current correction is malformed")) {
				t.Fatalf("incomplete partial warning: %v", err)
			}
			if job.ID != 1 || len(notes.Notes) != 1 || notes.Notes[0].Note != "ledger evidence" {
				t.Fatalf("partial ledger lost: job=%+v notes=%+v", job, notes)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("saved body changed: %v", err)
			}
		})
	}
}

func TestCorrectionHistoryPartialRawIssuesDoNotHideDatabaseFailure(t *testing.T) {
	for _, mode := range []string{"ledger query", "commit"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			body := `{"ID":1,"Correction":{"Release":1,"Fields":["ALBUM"],"Note":null,"At":"invalid","Future":"preserve"}}`
			_, err := s.db.Exec(`INSERT INTO jobs(id,source,body) VALUES(1,?,?); INSERT INTO job_lifetimes(id,job) VALUES(7,1)`, strings.Repeat("s", MaxInitialRecordBytes+1), body)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite")
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			original := s.db
			defer original.Close()
			s.db = sql.OpenDB(historyFailureConnector{Connector: base, mode: mode})
			job, notes, err := s.CorrectionHistoryJob(1, 0, 0)
			if !errors.Is(err, errSyntheticHistoryDatabase) || errors.Is(err, ErrHistoryJobUnavailable) || job.ID != 0 || len(notes.Notes) != 0 {
				t.Fatalf("database failure hidden: job=%+v notes=%+v err=%v", job, notes, err)
			}
			var saved string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=1").Scan(&saved); err != nil || saved != body {
				t.Fatalf("saved body changed: %v", err)
			}
		})
	}
}
