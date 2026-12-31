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
		if got := superseded(t, func() { s.removeSupersededStaging(0) }); slices.Contains(got, name) {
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
		s.removeSupersededStaging(0)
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
	s.removeSupersededStaging(0)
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

// Unfinished conversions are private work of one attempt. Only the verified
// source copy beside them decides whether the folder can go.
func TestSupersededStagingRemovesUnfinishedConversions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	good, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(s.OutputPath, ".staging")
	stage := func(suffix string, files map[string]string) string {
		t.Helper()
		name := "job-" + strconv.FormatInt(j.ID, 10) + "-" + suffix
		if err := os.MkdirAll(filepath.Join(staging, name), 0700); err != nil {
			t.Fatal(err)
		}
		for f, text := range files {
			if err := os.WriteFile(filepath.Join(staging, name, f), []byte(text), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return name
	}
	left := func() (names []string) {
		t.Helper()
		entries, err := os.ReadDir(staging)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "job-") {
				names = append(names, strings.SplitN(e.Name(), "-", 3)[2])
			}
		}
		return names
	}
	fill := func() {
		stage("killed", map[string]string{"source.flac": string(good), "clean.flac": "cut", "partial.m4a": "cut"})
		stage("source", map[string]string{"source.flac": string(good)})
		stage("cut", map[string]string{"source.flac": string(good[:len(good)/2])})
		stage("empty", map[string]string{"source.flac": ""})
		// A cut copy that is no exact start of the approved source proves nothing.
		stage("keep-cut", map[string]string{"source.flac": string(good[:len(good)/2]) + "\x00\x00"})
		// These can hold the only copy of some bytes.
		stage("keep-audio", map[string]string{"source.flac": string(good), "clean.flac": "cut", "audio.m4a": "external bytes"})
		stage("keep-other", map[string]string{"source.flac": "another source", "clean.flac": "cut"})
		stage("keep-unknown", map[string]string{"source.flac": string(good), "partial.flac": "unknown"})
	}
	fill()
	link := stage("keep-link", nil)
	if err := os.Symlink(src, filepath.Join(staging, link, "clean.flac")); err != nil {
		t.Fatal(err)
	}
	// A new attempt cleans up after the earlier ones, before the job is published.
	breakEncoder(t)
	path := os.Getenv("PATH")
	for range 3 {
		if j = runJob(t, s); j.State != "failed" {
			t.Fatal(j.State, j.Message)
		}
		names := slices.DeleteFunc(left(), func(name string) bool { return strings.HasPrefix(name, "keep-") })
		if len(names) != 1 {
			t.Fatalf("repeated failures keep %v, want one stage", names)
		}
		if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", path[strings.Index(path, ":")+1:])
	if j = runJob(t, s); j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	if got := left(); !slices.Equal(got, []string{"keep-audio", "keep-cut", "keep-link", "keep-other", "keep-unknown"}) {
		t.Fatalf("the retry kept %v", got)
	}
	fill()
	s.removeSupersededStaging(0)
	// Startup has no verified copy beside a cut one, so it proves nothing.
	if got := left(); !slices.Equal(got, []string{"cut", "empty", "keep-audio", "keep-cut", "keep-link", "keep-other", "keep-unknown"}) {
		t.Fatalf("startup kept %v", got)
	}
	// The owner sees what stays, with its size.
	kept, bytes, err := s.StagedCopies()
	if err != nil || len(kept) != 7 || kept[0].Job != j.ID || kept[0].Source != j.Source || kept[0].Bytes != int64(len(good)/2) || kept[1].Bytes != 0 || bytes < kept[0].Bytes {
		t.Fatalf("shown copies %+v, %d bytes, %v", kept, bytes, err)
	}
	if b, err := os.ReadFile(filepath.Join(staging, "job-"+strconv.FormatInt(j.ID, 10)+"-keep-audio", "audio.m4a")); err != nil || string(b) != "external bytes" {
		t.Fatal("kept bytes changed", err)
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		t.Fatal(err)
	}
}

// The published copy can be lossy. Without the original, a private source copy
// can be the last whole one, whatever else is in its folder.
func TestStagingKeepsTheLastWholeCopy(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	good, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	staging := filepath.Join(s.OutputPath, ".staging")
	folder := func(suffix string) string { return "job-" + strconv.FormatInt(j.ID, 10) + "-" + suffix }
	fill := func() {
		t.Helper()
		for suffix, files := range map[string][]string{"own": {"source.flac"}, "plain": {"source.flac"}, "stopped": {"source.flac", "clean.flac"}} {
			for _, f := range files {
				if err := errors.Join(os.MkdirAll(filepath.Join(staging, folder(suffix)), 0700), os.WriteFile(filepath.Join(staging, folder(suffix), f), good, 0600)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// Each way that removes a source copy: the end of a publication, and a start.
	clean := func() {
		t.Helper()
		s.mu.Lock()
		s.cleanupStage(s.earlySourceHash(j.ID), Journal{Directory: ".staging/" + folder("own")}, j.Source, j.ApprovedSourceHash)
		s.mu.Unlock()
		s.removeSupersededStaging(j.ID)
		s.Close()
		s = reopen()
	}
	kept := func(want int, why string) {
		t.Helper()
		list, _, err := s.StagedCopies()
		if err != nil || len(list) != want {
			t.Fatalf("%d folders stay, want %d: %v", len(list), want, err)
		}
		for _, c := range list {
			if c.Original != why {
				t.Fatalf("%s: original %q, want %q", c.Folder, c.Original, why)
			}
			if b, err := os.ReadFile(filepath.Join(staging, c.Folder, "source.flac")); err != nil || !bytes.Equal(b, good) {
				t.Fatalf("%s: the source copy changed: %v", c.Folder, err)
			}
		}
	}
	fill()
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	clean()
	kept(3, "missing")
	if err := os.WriteFile(src, append(bytes.Clone(good), "changed"...), 0600); err != nil {
		t.Fatal(err)
	}
	clean()
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	kept(3, "changed")
	if err := os.Chmod(src, 0); err != nil {
		t.Fatal(err)
	}
	clean()
	kept(3, "not readable")
	if err := os.Chmod(src, 0600); err != nil {
		t.Fatal(err)
	}
	// The original is back. The scan read other content before, so the track waits
	// in Review, and the copies stay until it is approved and published again.
	if err := os.WriteFile(src, good, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	kept(3, "")
	if j = mustJob(t, s); j.State != "review" {
		t.Fatal(j.State, j.Message)
	}
	if err := s.Approve(j.ID, j.Revision, *j.Approved, "The same recording and edition", true, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if j = runJob(t, s); j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	kept(0, "")
	// A damage that the scan refuses changes no saved hash. The refusal names the
	// reason, and the track stays published, so a start is enough afterwards.
	fill()
	if err := os.WriteFile(src, []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _ = s.Scan(t.Context())
	clean()
	kept(3, "one that the last scan refused or could not check")
	if err := os.WriteFile(src, good, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if j = mustJob(t, s); j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	clean()
	kept(0, "")
}

// A rebuild without the source file must say so in plain words.
func TestRebuildWithoutTheSourceSaysWhatToDo(t *testing.T) {
	s, _, before := sourceCopyReplacement(t)
	defer s.Close()
	src := filepath.Join(s.InputPath, before.Source)
	if err := os.Rename(src, src+".away"); err != nil {
		t.Fatal(err)
	}
	// The file went away after the rebuild was queued.
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	want := "The source file is missing: " + before.Source + ". Put it back at this path"
	j := mustJob(t, s)
	if j.State != "held" || !strings.Contains(j.Message, want) {
		t.Fatal(j.State, j.Message)
	}
	j.State = "published"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	err := s.Action(j.ID, j.Revision, "rebuild")
	if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "no such file") {
		t.Fatal(err)
	}
	if after := mustJob(t, s); after.State != "published" || after.Revision != j.Revision {
		t.Fatal(after.State, after.Message)
	}
}

// Only published tracks whose approved plain text has a time code in each line
// can get timed lyrics. The filter and the row must agree.
func TestJobsNameTracksThatCanGetTimedLyrics(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const old = "[ver:v1.0]\n[00:01.00]one\n[00:02.00]two"
	want := map[string]bool{}
	for name, c := range map[string]struct {
		text, state string
		timed, want bool
	}{
		"old.flac": {old, "published", false, true}, "bom.flac": {"\ufeff\u3000\n" + old, "published", false, true},
		"timed.flac": {old, "published", true, false}, "plain.flac": {"[Chorus]\none", "published", false, false},
		"review.flac": {old, "review", false, false}, "none.flac": {"", "published", false, false},
	} {
		m := metadata()
		m.Tags["LYRICS"], m.TimedLyrics = []string{c.text}, c.timed
		j := Job{Source: name, State: c.state, SourceHash: "h", ApprovedSourceHash: "h", Proposed: m, Approved: &m}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if j.TimedLyricsPossible() != c.want {
			t.Errorf("%s: want %v", name, c.want)
		}
		if c.want {
			want[name] = true
		}
	}
	for _, f := range []JobFilter{{Lyrics: true}, {Lyrics: true, State: "published"}, {Lyrics: true, Text: "flac"}} {
		got := map[string]bool{}
		if _, _, _, err := s.VisitSongs(t.Context(), 0, f, func(j Job, _, _, _, _ string) { got[j.Source] = true }); err != nil || !maps.Equal(got, want) {
			t.Fatalf("%+v: %v, %v", f, got, err)
		}
	}
}
