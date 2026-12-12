package flow

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var supersededLine = regexp.MustCompile(`superseded publication staging (\S+)(?:: \d+ bytes| failed)`)

func superseded(t *testing.T, f func()) []string {
	t.Helper()
	var b bytes.Buffer
	old := log.Writer()
	log.SetOutput(&b)
	defer log.SetOutput(old)
	f()
	var names []string
	for _, m := range supersededLine.FindAllStringSubmatch(b.String(), -1) {
		names = append(names, m[1])
	}
	return names
}

func staged(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		var content []byte
		switch {
		case d.Type()&os.ModeSymlink != 0:
			target, e := os.Readlink(p)
			content, err = []byte(target), e
		case d.Type().IsRegular():
			content, err = os.ReadFile(p)
		}
		entries[rel] = d.Type().String() + " " + string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestSupersededStagingAtStartup(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatalf("%s: %s", j.State, j.Message)
	}
	n := strconv.FormatInt(j.ID, 10)
	staging := filepath.Join(s.OutputPath, ".staging")
	write := func(p, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	// A linked folder that would qualify if followed.
	linked := filepath.Join(s.InputPath, "linked", "source.flac")
	write(linked, "linked source")
	sourceHash, _ := fileHash(src)
	sourceBytes, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	copied := string(sourceBytes)
	linkedHash, _ := fileHash(linked)

	write(filepath.Join(staging, "job-"+n+"-superseded", "source.flac"), copied)
	write(filepath.Join(staging, "job-"+n+"-obsolete", "source.flac"), copied)
	write(filepath.Join(staging, "job-"+n+"-obsolete", "obsolete-0"), "retired external bytes")
	write(filepath.Join(staging, "job-"+n+"-retained", "audio.m4a"), "replaced external bytes")
	write(filepath.Join(staging, "job-"+n+"-nested", "source.flac"), copied)
	write(filepath.Join(staging, "job-"+n+"-nested", "source.d", "source.flac"), copied)
	write(filepath.Join(staging, "job-"+n+"-archived", "source.flac"), copied)
	link(src, filepath.Join(staging, "job-"+n+"-inner", "source.flac"))
	link(src, filepath.Join(staging, "job-"+n+"-filelink"))
	link(filepath.Dir(linked), filepath.Join(staging, "job-"+n+"-dirlink"))
	write(filepath.Join(staging, "other-"+n+"-x", "source.flac"), copied)
	write(filepath.Join(staging, "job-0"+n+"-x", "source.flac"), copied)
	write(filepath.Join(staging, n+"-x", "source.flac"), copied)
	write(filepath.Join(staging, "job-"+n, "source.flac"), copied)
	write(filepath.Join(staging, "job-999-x", "source.flac"), copied)
	if _, err := s.db.Exec("INSERT INTO journal_archives(job, revision, directory, at, prohibited, body) VALUES(?, ?, ?, ?, '', '{}')",
		j.ID, j.Revision, ".staging/job-"+n+"-archived", time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	before := staged(t, staging)
	if got, want := superseded(t, func() { s = reopen() }), []string{"job-" + n + "-superseded"}; !slices.Equal(got, want) {
		t.Fatalf("startup superseded %v, want %v", got, want)
	}
	delete(before, filepath.Join("job-"+n+"-superseded", "source.flac"))
	delete(before, "job-"+n+"-superseded")
	if after := staged(t, staging); !maps.Equal(after, before) {
		t.Fatalf("staging after startup %v, want %v", after, before)
	}
	if h, err := fileHash(src); err != nil || h != sourceHash {
		t.Fatal("source changed:", err)
	}
	if h, err := fileHash(linked); err != nil || h != linkedHash {
		t.Fatal("linked source changed:", err)
	}

	// A job that is not published keeps every stage, including one that a
	// publication in progress names.
	for _, state := range []string{"active", "queued", "failed"} {
		name := "job-" + n + "-" + state
		write(filepath.Join(staging, name, "source.flac"), copied)
		j = mustJob(t, s)
		j.State, j.Pending = state, nil
		if state == "active" {
			j.Pending = &Journal{Old: j.Owned, Directory: ".staging/" + name}
		}
		s.mu.Lock()
		err := s.save(&j)
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if got := superseded(t, s.removeSupersededStaging); slices.Contains(got, name) {
			t.Fatalf("%s job: superseded %v", state, got)
		}
		if _, err := os.Stat(filepath.Join(staging, name, "source.flac")); err != nil {
			t.Fatalf("%s job: %v", state, err)
		}
	}
}

func TestSupersededStagingKeepsUnverifiedCopies(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatalf("%s: %s", j.State, j.Message)
	}
	sourceBytes, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	n := strconv.FormatInt(j.ID, 10)
	staging := filepath.Join(s.OutputPath, ".staging")
	stage := func(suffix, text string) string {
		t.Helper()
		name := "job-" + n + "-" + suffix
		if err := os.Mkdir(filepath.Join(staging, name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(staging, name, "source.flac"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	save := func(j Job) {
		t.Helper()
		s.mu.Lock()
		err := s.save(&j)
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	pass := func(name string) (removed bool, logged string) {
		t.Helper()
		var b bytes.Buffer
		old := log.Writer()
		log.SetOutput(&b)
		s.removeSupersededStaging()
		log.SetOutput(old)
		_, err := os.Stat(filepath.Join(staging, name))
		return errors.Is(err, fs.ErrNotExist), b.String()
	}

	verified := stage("verified", string(sourceBytes))
	changed := stage("changed", "bytes that differ from the approved source")
	if removed, _ := pass(verified); !removed {
		t.Fatal("copy with the approved source hash was kept")
	}
	if removed, _ := pass(changed); removed {
		t.Fatal("copy that differs from the approved source hash was removed")
	}
	if b, err := os.ReadFile(filepath.Join(staging, changed, "source.flac")); err != nil || string(b) != "bytes that differ from the approved source" {
		t.Fatalf("differing copy changed: %q %v", b, err)
	}

	own := stage("own", string(sourceBytes))
	j.Pending = &Journal{Old: j.Owned, Directory: ".staging/" + own}
	save(j)
	if removed, _ := pass(own); removed {
		t.Fatal("stage of a published job with a pending journal was removed")
	}
	j.Pending = nil
	save(j)

	archive := stage("archive", string(sourceBytes))
	if _, err := s.db.Exec("ALTER TABLE journal_archives RENAME TO journal_archives_away"); err != nil {
		t.Fatal(err)
	}
	removed, logged := pass(archive)
	if _, err := s.db.Exec("ALTER TABLE journal_archives_away RENAME TO journal_archives"); err != nil {
		t.Fatal(err)
	}
	if removed || !strings.Contains(logged, "kept publication staging "+archive+": archive check:") {
		t.Fatalf("archive read failure: removed %t, log %q", removed, logged)
	}

	if os.Geteuid() == 0 {
		t.Fatal("non-root required")
	}
	unreadable := stage("unreadable", string(sourceBytes))
	if err := os.Chmod(filepath.Join(staging, unreadable, "source.flac"), 0); err != nil {
		t.Fatal(err)
	}
	if removed, _ := pass(unreadable); removed {
		t.Fatal("copy that cannot be read was removed")
	}

	// Several folders, so a check order that unlinks early cannot depend on one directory order.
	var mixed []string
	for _, suffix := range []string{"mixed-a", "mixed-b", "mixed-c"} {
		name := stage(suffix, string(sourceBytes))
		for _, f := range []string{"source.m4a", "source.mp3", "source.wav"} {
			if err := os.WriteFile(filepath.Join(staging, name, f), sourceBytes, 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(staging, name, "source.ogg"), []byte("bytes that differ"), 0600); err != nil {
			t.Fatal(err)
		}
		mixed = append(mixed, name)
	}
	s.removeSupersededStaging()
	for _, name := range mixed {
		if entries, err := os.ReadDir(filepath.Join(staging, name)); err != nil || len(entries) != 5 {
			t.Fatalf("mixed folder %s: %d entries left, %v", name, len(entries), err)
		}
	}

	shared := stage("shared", string(sourceBytes))
	source(t, s, "mp3")
	if _, err := s.Scan(context.Background()); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.List()
	if err != nil || len(jobs) != 2 {
		t.Fatalf("jobs %v: %v", jobs, err)
	}
	other := jobs[0]
	if other.ID == j.ID {
		other = jobs[1]
	}
	other.Pending = &Journal{Directory: ".staging/" + shared}
	save(other)
	if removed, _ := pass(shared); removed {
		t.Fatal("stage named by the pending journal of another job was removed")
	}

	unsafe := stage("unsafe", string(sourceBytes))
	if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Pending', 'not an object') WHERE id=?", other.ID); err != nil {
		t.Fatal(err)
	}
	removed, logged = pass(unsafe)
	if removed || !strings.Contains(logged, "kept publication staging "+unsafe+": journal check:") {
		t.Fatalf("journal check failure: removed %t, log %q", removed, logged)
	}
}
