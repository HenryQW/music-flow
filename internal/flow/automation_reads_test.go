package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// newDryRunAlbum makes a complete synthetic album in Review that passes each
// rule once its quiet period is over.
func newDryRunAlbum(t *testing.T, tracks int) (*Store, func(func())) {
	t.Helper()
	s, _ := testStore(t)
	t.Cleanup(s.Close)
	mb := newFakeMusicBrainz(t)
	s.MusicBrainz.Base, s.MusicBrainz.interval = mb.URL, 0
	f := dryRunFixture{s: s, mb: mb, lidarr: &atomic.Int32{}}
	f.useLidarr(t, []queueItem{{"Other", otherGroup}})
	credit := []any{map[string]any{"name": "Artist", "joinphrase": ""}}
	id := func(kind, n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%06d%06d", kind, n) }
	var listed []any
	for n := 1; n <= tracks; n++ {
		title := fmt.Sprintf("Song %d", n)
		position := fmt.Sprintf("%d/%d", n, tracks)
		putSource(t, s, fmt.Sprintf("Album/%02d.m4a", n), releaseTags("1/1", position, title, "MUSICBRAINZ_ALBUMID", mbReleaseID,
			"MUSICBRAINZ_RELEASETRACKID", id(1, n), "MUSICBRAINZ_TRACKID", id(2, n), "MUSICBRAINZ_RELEASEGROUPID", queueGroup))
		listed = append(listed, map[string]any{"id": id(1, n), "position": n, "title": title, "length": 1000, "artist-credit": credit,
			"recording": map[string]any{"id": id(2, n), "title": title, "artist-credit": credit}})
	}
	during := func() {}
	mb.respond(func(w http.ResponseWriter, _ *http.Request) bool {
		during()
		json.NewEncoder(w).Encode(map[string]any{"id": mbReleaseID, "title": "Album", "artist-credit": credit, "release-group": map[string]string{"id": queueGroup},
			"media": []any{map[string]any{"position": 1, "track-count": tracks, "tracks": listed}}})
		return true
	})
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil || len(jobs) != tracks {
		t.Fatalf("%d jobs: %v", len(jobs), err)
	}
	for _, j := range jobs {
		j.AcoustID = &Fingerprint{Number: 1, SourceHash: j.SourceHash, At: time.Now().UTC(), Seconds: 1,
			Results: []Match{{ID: "synthetic", Score: 0.95, Recordings: []string{j.Proposed.Value("MUSICBRAINZ_TRACKID")}}}}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
	}
	return s, func(f func()) { during = f }
}

// Each source is read once, however often the album is checked. The files here
// are new, so the file witness of the scan cannot help: the worst case.
func TestAutomationDryRunReadsEachSourceOnce(t *testing.T) {
	const tracks = 4
	s, _ := newDryRunAlbum(t, tracks)
	startDryRun(t, s)
	reads := countReads(t)
	evaluate(t, s, tracks)
	matureAutomationWitness(t, s)
	for range 3 {
		if r := evaluate(t, s, tracks); r.Approve != tracks {
			t.Fatalf("%d of %d tracks pass: %v", r.Approve, tracks, failedRules(r.Runs[0]))
		}
	}
	t.Logf("%d source reads for %d tracks in 4 passes", total(reads), tracks)
	if total(reads) != tracks {
		t.Fatalf("%d source reads for %d tracks in 4 passes: %v", total(reads), tracks, reads)
	}

	// A changed file is read again, and stays out of an approval.
	changed := filepath.Join(s.InputPath, "Album", "02.m4a")
	b, err := os.ReadFile(changed)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 0xff
	if err := os.WriteFile(changed, b, 0600); err != nil {
		t.Fatal(err)
	}
	r := evaluate(t, s, tracks)
	if r.Approve != 0 || total(reads) != tracks+1 {
		t.Fatalf("after a change: %d tracks pass, %d reads", r.Approve, total(reads))
	}
}

// A job that changes during each pass, as in a conversion, discards the
// results of the pass, but not the knowledge of the file.
func TestAutomationDryRunKeepsReadsWhenAJobChanges(t *testing.T) {
	s, during := newDryRunAlbum(t, 2)
	startDryRun(t, s)
	reads := countReads(t)
	during(func() {
		if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Message',hex(randomblob(4))) WHERE id=(SELECT max(id) FROM jobs)"); err != nil {
			t.Error(err)
		}
		if _, err := s.db.Exec("DELETE FROM musicbrainz_cache"); err != nil {
			t.Error(err)
		}
	})
	for range 5 {
		if _, err := s.db.Exec("DELETE FROM musicbrainz_cache"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EvaluateAutomation(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d source reads in 5 discarded passes", total(reads))
	if total(reads) > 2 {
		t.Fatalf("%d source reads in 5 passes that a changed job discarded: %v", total(reads), reads)
	}
}

// A dirty mapped page can change bytes without a new time or size, so a file
// that a process can write is read each time.
func TestAutomationReadsDoNotRememberAWritableFile(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	p := filepath.Join(s.InputPath, "mapped.bin")
	if err := os.WriteFile(p, make([]byte, 64<<10), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(t.Context(), statWitnessKey{}, &statWitness{db: s.db, seen: map[string]earlyHash{}})
	check := func(want []byte) {
		t.Helper()
		if got, _, err := scanHash(ctx, s.input, "mapped.bin"); err != nil || got != sha(want) {
			t.Fatalf("the hash of earlier bytes was returned: %v", err)
		}
	}
	check(make([]byte, 64<<10)) // Nobody writes: this read is remembered.
	f, err := os.OpenFile(p, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := unix.Mmap(int(f.Fd()), 0, 64<<10, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(m)
	for _, b := range []byte("XYZ") {
		m[100] = b
		check(m)
	}
}
