package flow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func settleNow(t *testing.T) {
	witnessOn(t)
	settle := witnessSettle
	witnessSettle = 0
	t.Cleanup(func() { witnessSettle = settle })
}

// witnessOn admits the file system of the test temp folder, which may be overlay or tmpfs.
func witnessOn(t *testing.T) {
	var st unix.Statfs_t
	if e := unix.Statfs(os.TempDir(), &st); e != nil {
		t.Fatal(e)
	}
	listed := witnessFileSystems
	witnessFileSystems = map[int64]bool{int64(st.Type): true}
	t.Cleanup(func() { witnessFileSystems = listed })
}

func witnessCtx(t *testing.T, s *Store) context.Context {
	return context.WithValue(t.Context(), statWitnessKey{}, &statWitness{db: s.db})
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func countReads(t *testing.T) map[string]int {
	original := digest
	t.Cleanup(func() { digest = original })
	var mu sync.Mutex
	reads := map[string]int{}
	digest = func(r io.Reader) (string, error) {
		if cr, ok := r.(contextReader); ok {
			if f := hashReaderFile(cr.r); f != nil {
				mu.Lock()
				reads[f.Name()]++
				mu.Unlock()
			}
		}
		return original(r)
	}
	return reads
}

func total(reads map[string]int) int {
	n := 0
	for _, c := range reads {
		n += c
	}
	return n
}

// The first start is also the upgrade case: a database from an earlier
// version has no witness rows.
func TestStartupSkipsUnchangedOwnedOutput(t *testing.T) {
	const n = 2000
	settleNow(t)
	s, reopen := testStore(t)
	putSource(t, s, "Seed/Album/01 Seed.m4a", releaseTags("1/1", "1/1", "Seed"))
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	tmpl := approveAndPublish(t, s, "Seed/Album/01 Seed.m4a")
	var raw string
	if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", tmpl.ID).Scan(&raw); e != nil {
		t.Fatal(e)
	}
	var fields map[string]json.RawMessage
	if e := json.Unmarshal([]byte(raw), &fields); e != nil {
		t.Fatal(e)
	}
	set := func(k string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		fields[k] = b
	}
	tx, e := s.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	for i := range n - 1 {
		source := fmt.Sprintf("Seed %05d/Album/01 Seed.m4a", i)
		sum := sha256.Sum256([]byte(source))
		hash := hex.EncodeToString(sum[:])
		owned := make([]OwnedFile, len(tmpl.Owned))
		for k, f := range tmpl.Owned {
			data, err := os.ReadFile(filepath.Join(s.OutputPath, f.Path))
			if err != nil {
				t.Fatal(err)
			}
			rel := filepath.Join("library", "copies", fmt.Sprintf("%05d", i), filepath.Base(f.Path))
			if err = os.MkdirAll(filepath.Join(s.OutputPath, filepath.Dir(rel)), 0750); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(s.OutputPath, rel), data, 0640); err != nil {
				t.Fatal(err)
			}
			owned[k] = OwnedFile{Path: rel, Hash: f.Hash}
		}
		res, err := tx.Exec("INSERT INTO jobs(source, body) VALUES(?, '{}')", source)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		set("ID", id)
		set("Source", source)
		set("SourceHash", hash)
		set("ApprovedSourceHash", hash)
		set("Owned", owned)
		body, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), id); err != nil {
			t.Fatal(err)
		}
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	s.Close()
	reads := countReads(t)
	for start, want := range []int{n * len(tmpl.Owned), 0} {
		clear(reads)
		s = reopen()
		jobs, e := s.List()
		s.Close()
		if e != nil {
			t.Fatal(e)
		}
		published := 0
		for _, j := range jobs {
			if j.State == "published" {
				published++
			}
		}
		if got := total(reads); got != want || published != n {
			t.Fatalf("start %d: %d output files read in full, want %d; %d of %d jobs published", start+1, got, want, published, n)
		}
	}
}

func TestDiscoverySkipsUnchangedPublishedTrack(t *testing.T) {
	settleNow(t)
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "A/Album/01 A.m4a", releaseTags("1/1", "1/1", "A"))
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	approveAndPublish(t, s, "A/Album/01 A.m4a")
	reads := countReads(t)
	for pass := 1; pass <= 3; pass++ {
		clear(reads)
		if _, e := s.Scan(t.Context()); e != nil {
			t.Fatal(e)
		}
		if j := jobAt(t, s, "A/Album/01 A.m4a"); j.State != "published" {
			t.Fatalf("pass %d: %s: %s", pass, j.State, j.Message)
		}
		if pass > 1 && total(reads) != 0 {
			t.Fatalf("pass %d read unchanged files in full: %v", pass, reads)
		}
	}
}

func TestCancelledScanRetriesFileNextPass(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "A/Album/01 A.m4a", releaseTags("1/1", "1/1", "A"))
	putSource(t, s, "B/Album/01 B.m4a", releaseTags("1/1", "1/1", "B"))
	original := digest
	defer func() { digest = original }()
	entered := make(chan struct{})
	var once sync.Once
	digest = func(r io.Reader) (string, error) {
		if cr, ok := r.(contextReader); ok {
			if f := hashReaderFile(cr.r); f != nil && f.Name() == "A/Album/01 A.m4a" {
				blocked := false
				once.Do(func() { blocked = true })
				if blocked {
					close(entered)
					<-cr.ctx.Done()
				}
			}
		}
		return original(r)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, e := s.Scan(ctx); done <- e }()
	<-entered
	cancel() // SIGTERM cancels this context in cmd/music-flow/main.go.
	if e := <-done; !errors.Is(e, context.Canceled) {
		t.Fatalf("interrupted pass returned %v", e)
	}
	s.Scan(t.Context()) // This pass still reports the stop of the interrupted pass.
	jobs, e := s.List()
	if e != nil {
		t.Fatal(e)
	}
	if len(jobs) != 2 {
		t.Fatalf("after a full second pass %d of 2 files have jobs; the interrupted file was skipped", len(jobs))
	}
}

// ctime changes on every write and cannot be set back, so an edit that keeps
// the size and restores the modification time is still read in full.
func TestWitnessCatchesEditWithRestoredMtime(t *testing.T) {
	settleNow(t)
	s, reopen := testStore(t)
	putSource(t, s, "A/Album/01 A.m4a", releaseTags("1/1", "1/1", "A"))
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := approveAndPublish(t, s, "A/Album/01 A.m4a")
	s.Close()
	reads := countReads(t)
	for range 2 {
		clear(reads)
		reopen().Close()
	}
	if total(reads) != 0 {
		t.Fatalf("the second start read unchanged outputs in full: %v", reads)
	}
	p := filepath.Join(s.OutputPath, j.Owned[0].Path)
	info, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	data[len(data)/2] ^= 0xff
	if e = os.WriteFile(p, data, 0); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(p, info.ModTime(), info.ModTime()); e != nil {
		t.Fatal(e)
	}
	if now, e := os.Stat(p); e != nil || now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
		t.Fatalf("edit did not keep size and modification time: %v", e)
	}
	s = reopen()
	defer s.Close()
	want := fmt.Sprintf("owned output changed or is missing: %s; restore the saved file, or retain the external change with Check outputs while the track is held", j.Owned[0].Path)
	if j = jobAt(t, s, "A/Album/01 A.m4a"); j.State != "held" || j.Message != want {
		t.Fatalf("edited output with restored mtime: %s: %s", j.State, j.Message)
	}
}

func TestWitnessNotWrittenForFileChangedDuringHash(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const rel = "witness.bin"
	p := filepath.Join(s.OutputPath, rel)
	if e := os.WriteFile(p, []byte("first bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	witnessOn(t)
	ctx := witnessCtx(t, s)
	reads := countReads(t)
	check := func(step string, wantReads int) error {
		t.Helper()
		clear(reads)
		_, _, e := scanHash(ctx, s.output, rel)
		if reads[rel] != wantReads {
			t.Fatalf("%s: %d full reads, want %d", step, reads[rel], wantReads)
		}
		return e
	}
	for _, step := range []string{"fresh file", "fresh file again"} {
		if e := check(step, 1); e != nil {
			t.Fatal(e)
		}
	}
	settleNow(t)
	inner := digest
	digest = func(r io.Reader) (string, error) {
		f, e := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		if e == nil {
			_, e = f.WriteString(" grown")
			e = errors.Join(e, f.Close())
		}
		if e != nil {
			return "", e
		}
		return inner(r)
	}
	if e := check("changed during hash", 1); !errors.Is(e, errFileChangedDuringScan) {
		t.Fatalf("a file changed during its hash returned %v", e)
	}
	digest = inner
	if e := check("after the change", 1); e != nil {
		t.Fatal(e)
	}
	if e := check("settled and unchanged", 0); e != nil {
		t.Fatal(e)
	}
}

func TestRepeatedParentStopAtSameFileMovesOn(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	putSource(t, s, "A/Album/01 A.m4a", releaseTags("1/1", "1/1", "A"))
	putSource(t, s, "B/Album/01 B.m4a", releaseTags("1/1", "1/1", "B"))
	original := digest
	defer func() { digest = original }()
	var stop context.CancelFunc
	digest = func(r io.Reader) (string, error) {
		if cr, ok := r.(contextReader); ok {
			if f := hashReaderFile(cr.r); f != nil && f.Name() == "A/Album/01 A.m4a" {
				stop()
				<-cr.ctx.Done()
			}
		}
		return original(r)
	}
	for pass := 1; pass <= 3; pass++ {
		var ctx context.Context
		ctx, stop = context.WithCancel(t.Context())
		s.Scan(ctx)
		stop()
	}
	if j := jobAt(t, s, "B/Album/01 B.m4a"); j.ID == 0 {
		t.Fatal("after 3 passes stopped at A, B has no job: the scan stalls at A")
	}
}

func TestWitnessComparesEveryStatValue(t *testing.T) {
	settleNow(t)
	s, _ := testStore(t)
	defer s.Close()
	p := filepath.Join(s.OutputPath, "witness.bin")
	data := []byte("saved bytes")
	if e := os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	ctx := witnessCtx(t, s)
	if _, _, e := scanHash(ctx, s.output, "witness.bin"); e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"", "dev", "ino", "size", "mtime_ns", "ctime_ns"} {
		t.Run("changed "+field, func(t *testing.T) {
			// The row vouches for other bytes; only a full read returns the real hash.
			q := "UPDATE file_witness SET hash='stale'"
			if field != "" {
				q += fmt.Sprintf(", %s=%s+1", field, field)
			}
			if _, e := s.db.Exec(q); e != nil {
				t.Fatal(e)
			}
			got, _, e := scanHash(ctx, s.output, "witness.bin")
			if e != nil {
				t.Fatal(e)
			}
			want := sha(data)
			if field == "" {
				want = "stale"
			}
			if got != want {
				t.Fatalf("row with %q changed returned %q, want %q", field, got, want)
			}
		})
	}
	t.Run("stat of the open file, not the path", func(t *testing.T) {
		if e := os.WriteFile(filepath.Join(s.OutputPath, "other.bin"), []byte("other"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, _, e := scanHash(ctx, s.output, "witness.bin"); e != nil {
			t.Fatal(e)
		}
		f, e := openRegular(s.output, "other.bin")
		if e != nil {
			t.Fatal(e)
		}
		// The path still matches its row, but the open file is another one.
		got, _, e := (&statWitness{db: s.db}).hash(t.Context(), s.output, "witness.bin", f)
		if e != nil || got != sha([]byte("other")) {
			t.Fatalf("open file other.bin at the witness.bin row: %q, %v", got, e)
		}
	})
}

func TestWitnessOnlyOnListedFileSystems(t *testing.T) {
	settleNow(t)
	witnessFileSystems = map[int64]bool{}
	s, _ := testStore(t)
	defer s.Close()
	if e := os.WriteFile(filepath.Join(s.OutputPath, "witness.bin"), []byte("bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	ctx := witnessCtx(t, s)
	reads := countReads(t)
	for range 2 {
		if _, _, e := scanHash(ctx, s.output, "witness.bin"); e != nil {
			t.Fatal(e)
		}
	}
	var rows int
	if e := s.db.QueryRow("SELECT count(*) FROM file_witness").Scan(&rows); e != nil {
		t.Fatal(e)
	}
	if reads["witness.bin"] != 2 || rows != 0 {
		t.Fatalf("unlisted file system: %d full reads of 2, %d rows", reads["witness.bin"], rows)
	}
}

// A write to a mapped page that is still dirty changes bytes without a new ctime.
func TestWitnessReadsDirtyMappedPage(t *testing.T) {
	witnessOn(t)
	s, _ := testStore(t)
	defer s.Close()
	p := filepath.Join(s.OutputPath, "mapped.bin")
	if e := os.WriteFile(p, make([]byte, 64<<10), 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(p, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	m, e := unix.Mmap(int(f.Fd()), 0, 64<<10, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if e != nil {
		t.Fatal(e)
	}
	defer unix.Munmap(m)
	m[100] = 'X'
	info, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	time.Sleep(time.Until(time.Unix(0, info.Sys().(*syscall.Stat_t).Ctim.Nano()).Add(2100 * time.Millisecond)))
	ctx := witnessCtx(t, s)
	if _, _, e = scanHash(ctx, s.output, "mapped.bin"); e != nil {
		t.Fatal(e)
	}
	m[100] = 'Y'
	got, _, e := scanHash(ctx, s.output, "mapped.bin")
	if e != nil {
		t.Fatal(e)
	}
	if want := sha(m); got != want {
		t.Fatal("a second write to a dirty mapped page returned the hash of the earlier bytes")
	}
}

// A write that started before the read can still change bytes without a new
// ctime. A dirty mapped page has the same effect as a write call that never ends.
func TestWitnessNotWrittenWhileFileIsOpenForWriting(t *testing.T) {
	settleNow(t)
	s, _ := testStore(t)
	defer s.Close()
	const rel = "witness.bin"
	p := filepath.Join(s.OutputPath, rel)
	if e := os.WriteFile(p, []byte("first bytes"), 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.OpenFile(p, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	page, e := unix.Mmap(int(f.Fd()), 0, len("first bytes"), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if e = errors.Join(e, f.Close()); e != nil {
		t.Fatal(e)
	}
	copy(page, "early")
	ctx := witnessCtx(t, s)
	if _, _, e = scanHash(ctx, s.output, rel); e != nil {
		t.Fatal(e)
	}
	copy(page, "later")
	if got, _, e := scanHash(ctx, s.output, rel); e != nil || got != sha([]byte("later bytes")) {
		t.Fatalf("a write that was still open left an old hash: %q %v", got, e)
	}
	if e = unix.Munmap(page); e != nil {
		t.Fatal(e)
	}
	if _, _, e = scanHash(ctx, s.output, rel); e != nil {
		t.Fatal(e)
	}
	reads := countReads(t)
	if _, _, e = scanHash(ctx, s.output, rel); e != nil || total(reads) != 0 {
		t.Fatalf("a closed file did not get a witness row: %v %v", reads, e)
	}
}

// A pass that reads the file clears the earlier stop, so a later stop at the
// same file keeps the cursor before it again.
func TestCompletedPassClearsEarlierStop(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const rel = "A/Album/01 A.m4a"
	putSource(t, s, rel, releaseTags("1/1", "1/1", "A"))
	original := digest
	defer func() { digest = original }()
	stopped := func() {
		t.Helper()
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		digest = func(r io.Reader) (string, error) {
			if cr, ok := r.(contextReader); ok {
				if f := hashReaderFile(cr.r); f != nil && f.Name() == rel {
					stop()
					<-cr.ctx.Done()
				}
			}
			return original(r)
		}
		if _, e := s.Scan(ctx); !errors.Is(e, context.Canceled) {
			t.Fatalf("stopped pass returned %v", e)
		}
		digest = original
		if cursor := s.Discovery().Cursor; cursor == rel {
			t.Fatal("a stopped pass moved past the file that it did not read")
		}
	}
	stopped()
	s.Scan(t.Context()) // This pass still reports the stop of the earlier pass.
	if jobAt(t, s, rel).ID == 0 {
		t.Fatal("the second pass did not read the file")
	}
	stopped()
}
