package flow

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"modernc.org/sqlite"
)

// The DATE evidence read by approval is part of the peer job body. The writer
// changes only that body after construction, before ApplyInitial begins its tx.
func TestBulkReviewedDateWriterRaceProbe(t *testing.T) {
	for _, action := range []string{"unchanged", "change_date", "remove_evidence"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			for i, path := range []string{"Album/one.m4a", "Album/two.m4a"} {
				tags := releaseTags("1/1", []string{"1/2", "2/2"}[i], path)
				tags["DATE"] = []string{"2020"}
				putSource(t, s, path, tags)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			a, b := jobAt(t, s, "Album/one.m4a"), jobAt(t, s, "Album/two.m4a")
			if err := s.SetFirstDate(b.ID, b.Revision, b.SourceHash, "2020", "Synthetic independent edition evidence", true, true); err != nil {
				t.Fatal(err)
			}
			b = jobAt(t, s, b.Source)
			input := initialInput(b)
			if err := s.Approve(b.ID, b.Revision, input.Metadata, input.Note, false, false, false, true, input.Profile); err != nil {
				t.Fatal(err)
			}
			b = jobAt(t, s, b.Source)
			if b.Approved == nil || b.Approved.Value("DATE") != "2020" || !b.hasReviewedDate() {
				t.Fatal("fixture lacks an approved reviewed DATE")
			}
			a = prepareInitial(t, s, a, initialInput(a))
			preview, err := s.PreviewInitial(revisions(a))
			if err != nil {
				t.Fatal(err)
			}
			const allHistory = "SELECT coalesce(json_group_array(json_array(id,job,at,attempt,state,message,profile,source,outputs)),'[]') FROM (SELECT * FROM history ORDER BY id)"
			selectedBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", a.ID)
			peerBody := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", b.ID)
			previewBody := savedRaw(t, s, "SELECT body FROM initial_previews WHERE id=?", preview)
			history := savedRaw(t, s, allHistory)
			selectedSource := savedRaw(t, s, "SELECT source FROM jobs WHERE id=?", a.ID)
			peerSource := savedRaw(t, s, "SELECT source FROM jobs WHERE id=?", b.ID)
			files := make(map[string][]byte)
			for _, path := range []string{a.Source, b.Source} {
				files[path], err = os.ReadFile(filepath.Join(s.InputPath, path))
				if err != nil {
					t.Fatal(err)
				}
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
			var afterWriter string
			wrapped := sql.OpenDB(albumGapConnector{Connector: base, beforeBegin: func() error {
				var err error
				switch action {
				case "change_date":
					_, err = other.Exec(`UPDATE jobs SET body=json_set(body,'$.Approved.Tags.DATE',json('["2021"]'),'$.TrackCorrections.DATE.Before',json('["2020"]'),'$.TrackCorrections.DATE.Values',json('["2021"]'),'$.TrackCorrections.DATE.Note','Later synthetic edition evidence') WHERE id=?`, b.ID)
				case "remove_evidence":
					_, err = other.Exec(`UPDATE jobs SET body=json_remove(body,'$.TrackCorrections.DATE') WHERE id=?`, b.ID)
				}
				if err != nil {
					return err
				}
				wrote = true
				return other.QueryRow("SELECT body FROM jobs WHERE id=?", b.ID).Scan(&afterWriter)
			}})
			wrapped.SetMaxOpenConns(1)
			original := s.db
			defer original.Close()
			s.db = wrapped
			err = s.ApplyInitial(preview, true)
			if !wrote {
				t.Fatalf("writer boundary was not reached: %v", err)
			}
			if (action == "unchanged") != (afterWriter == peerBody) {
				t.Fatal("writer did not make exactly the intended peer body change")
			}
			peer, decodeErr := decodeJob(b.ID, afterWriter)
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}
			if action == "change_date" && (peer.Approved.Value("DATE") != "2021" || !peer.hasReviewedDate() || checkReviewedDateValues([]Job{peer}, a, *b.Approved) == nil) {
				t.Fatal("changed peer did not produce conflicting reviewed DATE evidence")
			}
			if action == "remove_evidence" && peer.hasReviewedDate() {
				t.Fatal("reviewed DATE marker was not removed")
			}
			if savedRaw(t, s, "SELECT source FROM jobs WHERE id=?", a.ID) != selectedSource || savedRaw(t, s, "SELECT source FROM jobs WHERE id=?", b.ID) != peerSource || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", b.ID) != afterWriter {
				t.Fatal("approval changed a source or overwrote the peer")
			}
			for path, before := range files {
				after, readErr := os.ReadFile(filepath.Join(s.InputPath, path))
				if readErr != nil || !bytes.Equal(before, after) {
					t.Fatalf("source bytes changed: %s: %v", path, readErr)
				}
			}
			if action == "unchanged" {
				if err != nil {
					t.Fatalf("unchanged control failed: %v", err)
				}
				got := jobAt(t, s, a.Source)
				if got.Approved == nil || got.Approved.Value("DATE") != "2020" || got.State != "queued" {
					t.Fatal("control did not queue the selected DATE")
				}
				var count int
				if e := s.db.QueryRow("SELECT count(*) FROM initial_previews WHERE id=?", preview).Scan(&count); e != nil || count != 0 {
					t.Fatalf("control did not consume preview: count=%d error=%v", count, e)
				}
				t.Log("unchanged: approved DATE=2020, queued, preview consumed")
				return
			}
			if err == nil || !strings.Contains(err.Error(), "a track changed during review; preview again") {
				t.Fatalf("stale DATE evidence was not rejected by the group guard: %v", err)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", a.ID) != selectedBody || savedRaw(t, s, "SELECT body FROM initial_previews WHERE id=?", preview) != previewBody || savedRaw(t, s, allHistory) != history {
				t.Fatal("rejected approval changed the selected job, preview, or history")
			}
			t.Logf("%s: rejected: %v; selected job, preview, history and sources unchanged", action, err)
		})
	}
}
