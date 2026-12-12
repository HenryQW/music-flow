package flow

import (
	"bytes"
	"context"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	linkedHash, _ := fileHash(linked)

	write(filepath.Join(staging, "job-"+n+"-superseded", "source.flac"), "copy")
	write(filepath.Join(staging, "job-"+n+"-obsolete", "source.flac"), "copy")
	write(filepath.Join(staging, "job-"+n+"-obsolete", "obsolete-0"), "retired external bytes")
	write(filepath.Join(staging, "job-"+n+"-retained", "audio.m4a"), "replaced external bytes")
	write(filepath.Join(staging, "job-"+n+"-nested", "source.flac"), "copy")
	write(filepath.Join(staging, "job-"+n+"-nested", "source.d", "source.flac"), "copy")
	write(filepath.Join(staging, "job-"+n+"-archived", "source.flac"), "copy")
	link(src, filepath.Join(staging, "job-"+n+"-inner", "source.flac"))
	link(src, filepath.Join(staging, "job-"+n+"-filelink"))
	link(filepath.Dir(linked), filepath.Join(staging, "job-"+n+"-dirlink"))
	write(filepath.Join(staging, "other-"+n+"-x", "source.flac"), "copy")
	write(filepath.Join(staging, "job-0"+n+"-x", "source.flac"), "copy")
	write(filepath.Join(staging, n+"-x", "source.flac"), "copy")
	write(filepath.Join(staging, "job-"+n, "source.flac"), "copy")
	write(filepath.Join(staging, "job-999-x", "source.flac"), "copy")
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
		write(filepath.Join(staging, name, "source.flac"), "copy")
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
