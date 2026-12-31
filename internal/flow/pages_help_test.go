package flow

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestSongSearchFindsBothChineseSpellings(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for i, title := range []string{"虚构测试乐园", "虛構測試樂園", "Other"} {
		m := metadata()
		m.Tags["TITLE"] = []string{title}
		if err := s.save(&Job{Source: strings.Repeat("x", i+1) + ".flac", SourceHash: "h", State: "review", Proposed: m}); err != nil {
			t.Fatal(err)
		}
	}
	for _, term := range []string{"测试乐园", "測試樂園"} {
		if hits, _, err := s.SearchTrackVersions(t.Context(), term, 0); err != nil || len(hits) != 2 {
			t.Errorf("%s: %d hits, %v", term, len(hits), err)
		}
	}
}

// The scan already hashed the source, so an approval must not read it again.
func TestApprovalReusesTheHashOfAnUnchangedSource(t *testing.T) {
	settleNow(t)
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	// A second scan fills the table for a file that the first one imported.
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	approve := func() error {
		return s.Approve(j.ID, j.Revision, metadata(), "Synthetic evidence", false, false, false, true, 1)
	}
	mark := func(hash string) {
		if r, err := s.db.Exec("UPDATE file_witness SET hash=? WHERE path=?", hash, j.Source); err != nil {
			t.Fatal(err)
		} else if n, _ := r.RowsAffected(); n != 1 {
			t.Fatal("the scan saved no hash")
		}
	}
	mark("marked")
	if err := approve(); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("the approval read the whole source again: %v", err)
	}
	mark(j.SourceHash)
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(src, append(b, 0), 0600); err != nil {
		t.Fatal(err)
	}
	if err = approve(); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("a changed source was approved: %v", err)
	}
	if err = os.WriteFile(src, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = approve(); err != nil {
		t.Fatal(err)
	}
}

// A slow disk must not hold the lock, and the check under the lock must use the
// early read also on a file system without a saved hash.
func TestApprovalReadsTheSourceBeforeTheLock(t *testing.T) {
	settleNow(t)
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	j := mustJob(t, s)
	rows := func() (n int) {
		if err := s.db.QueryRow("SELECT COUNT(*) FROM file_witness WHERE path=?", j.Source).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := s.db.Exec("DELETE FROM file_witness"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	s.mu.Lock()
	go func() {
		done <- s.Approve(j.ID, j.Revision, metadata(), "Synthetic evidence", false, false, false, true, 1)
	}()
	for end := time.Now().Add(20 * time.Second); rows() == 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	read := rows()
	s.mu.Unlock()
	if err := <-done; err != nil || read != 1 {
		t.Fatalf("%d reads before the lock, %v", read, err)
	}
	early, _ := s.earlySourceHash(j.ID).Value(earlyHashesKey{}).(earlyHashes)
	if early.root != s.input || early.files[j.Source].hash != j.SourceHash {
		t.Fatalf("the early read is not handed over: %+v", early)
	}
}

// Exactly one page of hits must not offer an older page that is empty.
func TestJobFilterEndsAtTheLastHit(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := s.SetAutoMatchEnabled(false, 0); err != nil { // Nothing is searching.
		t.Fatal(err)
	}
	for i := range 130 {
		j := Job{Source: strings.Repeat("a", i+1) + ".flac", SourceHash: "h", State: "skipped", Proposed: metadata()}
		if i >= 30 {
			j.State = "review"
		}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	next, matching, _, err := s.VisitSongs(t.Context(), 0, JobFilter{State: "review"}, func(Job, string, string, string, string) { n++ })
	if err != nil || n != 100 || matching != 100 || next != 0 {
		t.Fatalf("%d jobs, next page %d, %v", n, next, err)
	}
}

func TestJobFilterCountsAndPages(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := s.SetAutoMatchEnabled(false, 0); err != nil { // Nothing is searching.
		t.Fatal(err)
	}
	for i := range 230 {
		j := Job{Source: "folder/" + strings.Repeat("a", i+1) + ".flac", SourceHash: "h", State: "review", Proposed: metadata()}
		if i%2 == 0 {
			j.State = "skipped"
		}
		if i == 7 {
			j.Proposed.Tags["ALBUM"], j.Draft = []string{"Plain"}, map[string]string{"ALBUM": "虛構專輯"}
		}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	if counts, err := s.SongCounts(); err != nil || counts.States["review"] != 115 || counts.States["skipped"] != 115 {
		t.Fatal(counts, err)
	}
	// A held job counts once, and SQLite answers from the index of the states.
	if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(2,'x')"); err != nil {
		t.Fatal(err)
	}
	if counts, err := s.SongCounts(); err != nil || counts.States["review"]+counts.States["skipped"] != 229 || counts.States["held"] != 1 || len(counts.States) != 3 || counts.Total != 230 {
		t.Fatal(counts, err)
	}
	if _, err := s.db.Exec("DELETE FROM edition_capacity_holds"); err != nil {
		t.Fatal(err)
	}
	var id, parent, unused int
	var plan string
	if err := s.db.QueryRow("EXPLAIN QUERY PLAN SELECT "+savedState+", id FROM jobs ORDER BY 1").Scan(&id, &parent, &unused, &plan); err != nil || !strings.Contains(plan, "COVERING INDEX jobs_state") {
		t.Fatalf("the count reads each job: %q %v", plan, err)
	}
	seen := map[int64]bool{}
	pages := 0
	for at := int64(0); ; pages++ {
		next, _, _, err := s.VisitSongs(t.Context(), at, JobFilter{State: "review"}, func(j Job, _, _, _, _ string) {
			if j.State != "review" || seen[j.ID] {
				t.Errorf("job %d in state %s", j.ID, j.State)
			}
			seen[j.ID] = true
		})
		if err != nil {
			t.Fatal(err)
		}
		if at = next; at == 0 {
			break
		}
	}
	if len(seen) != 115 || pages != 1 {
		t.Fatalf("%d jobs on %d pages", len(seen), pages+1)
	}
	for filter, want := range map[JobFilter]int{{Text: "虚构专辑"}: 1, {State: "skipped", Text: "虚构专辑"}: 0, {Text: "folder/"}: 100, {Text: "none"}: 0} {
		n := 0
		if _, _, _, err := s.VisitSongs(t.Context(), 0, filter, func(Job, string, string, string, string) { n++ }); err != nil || n != want {
			t.Errorf("%+v: %d jobs, %v", filter, n, err)
		}
	}
}

func TestITunesFieldsBecomeManualEdits(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "a.flac", SourceHash: "h", State: "review", Proposed: metadata(), FieldPolicies: map[string]FieldPolicy{"ALBUM": {Locked: true, CoreValue: "Locked album"}}}
	j.Selected = &Selection{SourceHash: "h", Candidate: Candidate{Title: "Catalogue title", Artist: "Catalogue artist", Album: "Catalogue album", Track: 4, Tracks: 9}, AlbumArtist: "Catalogue artist"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.UseITunesFields(j.ID, j.Revision, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"TITLE": "Catalogue title", "ARTIST": "Catalogue artist", "ALBUMARTIST": "Catalogue artist", "TRACKNUMBER": "4/9", "DISCNUMBER": "2/3", "ALBUM": "Locked album"} {
		if got.Shown(k) != want {
			t.Errorf("%s is %q, want %q", k, got.Shown(k), want)
		}
	}
	if got.Approved != nil || got.State != "review" {
		t.Fatal("the copy approved the track")
	}
	if err = s.UseITunesFields(got.ID, got.Revision, nil); err == nil {
		t.Error("nothing was left to copy")
	}
}

func TestSourceCoverShowsOnlyTheScannedPicture(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	art := writeTestArtwork(t, src, 16, 1)
	if n, err := s.Scan(t.Context()); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	j := mustJob(t, s)
	if got, kind, err := s.SourceCover(j.ID); err != nil || kind != "image/png" || !bytes.Equal(got, art) {
		t.Fatalf("%d bytes, %s, %v", len(got), kind, err)
	}
	writeTestArtwork(t, src, 16, 2)
	if got, _, err := s.SourceCover(j.ID); err == nil || got != nil {
		t.Fatal("a picture that no scan checked was shown")
	}
	// Another folder at the path of the input is not the folder that the app opened.
	writeTestArtwork(t, src, 16, 1)
	moved := s.InputPath + "-moved"
	if err := os.Rename(s.InputPath, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(src), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("another file"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.SourceCover(j.ID); err != nil || !bytes.Equal(got, art) {
		t.Fatalf("the cover does not come from the opened folder: %d bytes, %v", len(got), err)
	}
	src = filepath.Join(moved, j.Source)
	outside := filepath.Join(t.TempDir(), "outside.flac")
	if err := os.Rename(src, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, src); err != nil {
		t.Fatal(err)
	}
	if got, _, err := s.SourceCover(j.ID); err == nil || got != nil {
		t.Fatal("a link was followed")
	}
}

func TestSourceCoverOfEachFormat(t *testing.T) {
	for _, ext := range []string{"m4a", "mp3", "wav"} {
		s, _ := testStore(t)
		art := writeTestArtwork(t, source(t, s, ext), 16, 1)
		if n, err := s.Scan(t.Context()); err != nil || n != 1 {
			t.Fatal(ext, n, err)
		}
		if got, _, err := s.SourceCover(mustJob(t, s).ID); err != nil || !bytes.Equal(got, art) {
			t.Errorf("%s: %d bytes, %v", ext, len(got), err)
		}
		s.Close()
	}
}

func TestFutureReleaseDateNeedsAPerson(t *testing.T) {
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	j := Job{State: "review", Proposed: metadata()}
	for date, want := range map[string]string{"2027": "2027", "2041-01-01": "2041-01-01", "2026": "", "1999": "", "": "", "unknown": ""} {
		j.Proposed.Tags["DATE"] = []string{date}
		if got := j.FutureDate(now); got != want {
			t.Errorf("%q gives %q", date, got)
		}
	}
	// The reviewed date counts, not the tag that it replaces.
	draft := &RecordingObservation{DateChoice: &ReleaseDateChoice{Date: "2019"}}
	j.RecordingSearch = &RecordingSearch{Selected: draft}
	j.Proposed.Tags["DATE"] = []string{"2099"}
	if got := j.FutureDate(now); got != "" {
		t.Errorf("the MusicBrainz date replaces %q", got)
	}
	draft.ITunesDateReview = &ITunesDateReview{Date: "2098", Resolution: &ITunesDateResolution{Winner: "iTunes"}}
	if got := j.FutureDate(now); got != "2098" || !j.DateFromITunes() {
		t.Errorf("iTunes date: %q", got)
	}
	draft.ITunesDateReview.Resolution.Winner = "MusicBrainz"
	draft.DateChoice.Date, j.Proposed.Tags["DATE"] = "2097", []string{"2019"}
	if got := j.FutureDate(now); got != "2097" || j.DateFromITunes() {
		t.Errorf("MusicBrainz date: %q", got)
	}
	j.RecordingSearch = nil
	j.Proposed.Tags["DATE"] = []string{"2999"}
	if r := coreRule(j, slices.Clone(defaultPriorityOrder)); r.Pass || !strings.Contains(r.Reason, "2999 is in the future") {
		t.Errorf("automatic approval accepts the date: %+v", r)
	}
}
