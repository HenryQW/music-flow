package flow

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestDiscoveryStartupPeriodicAndImportConsent(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if e := s.SetSettings(0, true); e != nil {
		t.Fatal(e)
	}
	src := source(t, s, "flac")
	before, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.discover(ctx, 10*time.Millisecond) }()
	defer func() { cancel(); <-done }()
	waitFor(t, func() bool { jobs, e := s.List(); return e == nil && len(jobs) == 1 })
	j := mustJob(t, s)
	if j.State != "review" || j.Approved != nil || j.ApprovedSourceHash != "" || j.Lookup != nil || j.MusicBrainz != nil || j.AcoustID != nil {
		t.Fatal("discovery established approval or provider evidence", j)
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, false, j.Profile); e == nil {
		t.Fatal("approval accepted no completed-import confirmation")
	}
	if !reflect.DeepEqual(j, mustJob(t, s)) {
		t.Fatal("refused consent changed the job")
	}
	// The next scheduled pass discovers a later file, even while paused.
	if e = os.WriteFile(filepath.Join(s.InputPath, "later.flac"), before, 0600); e != nil {
		t.Fatal(e)
	}
	waitFor(t, func() bool { jobs, e := s.List(); return e == nil && len(jobs) == 2 })
	cancel()
	<-done
	if e = os.WriteFile(src, []byte("changed after discovery"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e == nil {
		t.Fatal("consent bypassed changed-source check")
	}
	if e = os.WriteFile(src, before, 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(j.ID, j.Revision-1, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e == nil {
		t.Fatal("consent bypassed revision check")
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("paused worker processed discovery", e)
	}
	if after, e := os.ReadFile(src); e != nil || string(after) != string(before) {
		t.Fatal("source changed", e)
	}
}

func TestDiscoveryScansDuringDryRun(t *testing.T) {
	for _, timer := range []bool{true, false} {
		name, interval := "timer", 25*time.Millisecond
		if !timer {
			name, interval = "wake", time.Hour
		}
		t.Run(name, func(t *testing.T) {
			f := newDryRunFixture(t)
			s := f.s
			startDryRun(t, s)
			ctx, cancel := context.WithCancel(t.Context())
			entered, cancelled, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
			s.MusicBrainz.client.Transport = dispatchTransport(func(req *http.Request) (*http.Response, error) {
				close(entered)
				<-req.Context().Done()
				close(cancelled)
				<-release
				return nil, req.Context().Err()
			})
			go func() {
				defer close(done)
				_ = s.discover(ctx, interval)
			}()
			defer func() {
				cancel()
				close(release)
				<-done
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("dry run did not reach the provider")
			}
			if err := copyDryRunSource(f.src, "later.flac"); err != nil {
				t.Fatal(err)
			}
			if !timer {
				s.scanWake <- struct{}{}
			}
			waitFor(t, func() bool { jobs, err := s.List(); return err == nil && len(jobs) == 2 })
			cancel()
			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("shutdown did not cancel the provider request")
			}
			select {
			case <-done:
				t.Fatal("discovery stopped before its dry run returned")
			case <-time.After(25 * time.Millisecond):
			}
		})
	}
}

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !ready() {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for scan")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestDiscoveryBoundedContinuationFailuresAndRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	b, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(src); e != nil {
		t.Fatal(e)
	}
	// Five hundred early paths include one invalid source and 499 unchanged
	// synthetic records. Later valid files must not starve after restart.
	if e = os.WriteFile(filepath.Join(s.InputPath, "0000.flac"), nil, 0); e != nil {
		t.Fatal(e)
	}
	var records []*Job
	for i := 1; i < 500; i++ {
		rel := fmt.Sprintf("%04d.flac", i)
		if e = os.WriteFile(filepath.Join(s.InputPath, rel), b, 0600); e != nil {
			t.Fatal(e)
		}
		records = append(records, &Job{Source: rel, SourceHash: digestText(string(b)), State: "skipped", SkippedSourceHash: digestText(string(b))})
	}
	if e = s.save(records...); e != nil {
		t.Fatal(e)
	}
	for _, rel := range []string{"z/last.flac", "z.flac"} {
		if e = os.MkdirAll(filepath.Dir(filepath.Join(s.InputPath, rel)), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(s.InputPath, rel), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if n, e := s.Scan(t.Context()); n != 0 || !errors.Is(e, errScanPartial) {
		t.Fatal("first pass was not bounded", n, e)
	}
	d := s.Discovery()
	if d.State != "partial" || d.Cursor != "z" || d.Visited != 500 || d.Errors != 1 || !d.LastComplete.IsZero() {
		t.Fatalf("wrong partial status: %+v", d)
	}
	// A process can stop after saving running progress, before finishing a pass.
	d.State = "running"
	if e = s.saveDiscovery(d); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if got := s.Discovery(); got.State != "partial" || got.Cursor != d.Cursor {
		t.Fatal("interrupted continuation lost", got)
	}
	if n, e := s.Scan(t.Context()); n != 2 || e == nil {
		t.Fatal("continuation lost later files or earlier failure", n, e)
	}
	d = s.Discovery()
	if d.State != "error" || d.Visited != 502 || d.Cursor != "" || !d.LastComplete.IsZero() || len(d.Problem) > 1100 {
		t.Fatalf("failed traversal marked complete: %+v", d)
	}
	for _, rel := range []string{"z/last.flac", "z.flac"} {
		j := jobAt(t, s, rel)
		if j.State != "review" || j.Approved != nil {
			t.Fatal("later source not found for review", j)
		}
	}
	if e = os.Remove(filepath.Join(s.InputPath, "0000.flac")); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); !errors.Is(e, errScanPartial) {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	if d = s.Discovery(); d.State != "complete" || d.LastComplete.IsZero() {
		t.Fatal("clean traversal not recorded", d)
	}
	if j := jobAt(t, s, "0001.flac"); j.Revision != 1 || j.SkippedSourceHash != j.SourceHash {
		t.Fatal("unchanged skip changed", j)
	}
}

// Hold the native inspection command, not the store lock. Real inspection
// still runs on the private copy after release; no production hook is needed.
func holdScanInspection(t *testing.T) (entered func() bool, release func()) {
	t.Helper()
	probe, e := exec.LookPath("ffprobe")
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	marker, resume := filepath.Join(dir, "entered"), filepath.Join(dir, "resume")
	script := fmt.Sprintf("#!/bin/sh\n: > %q\nwhile [ ! -f %q ]; do sleep 0.01; done\nexec %q \"$@\"\n", marker, resume, probe)
	if e = os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(script), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() bool { _, e := os.Stat(marker); return e == nil }, func() {
		if e := os.WriteFile(resume, nil, 0600); e != nil {
			t.Error(e)
		}
	}
}

func TestDiscoveryDiscardsConcurrentSourceAndDecisions(t *testing.T) {
	for _, decision := range []string{"source", "skip", "approval", "membership", "link", "cancel"} {
		t.Run(decision, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			// Change valid bytes so the next pass needs private inspection.
			if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed source"}}, 0); e != nil {
				t.Fatal(e)
			}
			var approvedBytes []byte
			if decision == "approval" || decision == "link" {
				// These actions need the current source version.
				if _, e := s.Scan(t.Context()); e != nil {
					t.Fatal(e)
				}
				j = mustJob(t, s)
				var e error
				approvedBytes, e = os.ReadFile(src)
				if e != nil {
					t.Fatal(e)
				}
				// A scan also inspects a changed record whose original source
				// returns while inspection waits. Approval/link then succeeds.
				if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"Temporary version"}}, 0); e != nil {
					t.Fatal(e)
				}
			}
			var old Job
			if decision == "link" {
				_, old = linkPair(t, s)
			}
			entered, release := holdScanInspection(t)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { _, e := s.Scan(ctx); done <- e }()
			defer cancel()
			waitFor(t, entered)
			if s.Discovery().State != "running" {
				t.Fatal("running scan not visible")
			}
			if _, e := s.Scan(t.Context()); e == nil || !strings.Contains(e.Error(), "already running") {
				t.Fatal("overlapping scan admitted", e)
			}
			switch decision {
			case "source":
				if e := os.WriteFile(src, []byte("changed again"), 0600); e != nil {
					t.Fatal(e)
				}
			case "skip":
				if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
					t.Fatal(e)
				}
			case "membership":
				// Membership changes use save under the same lock, without
				// changing state. The revision must still reject this result.
				s.mu.Lock()
				j.Release = &Membership{ID: 42, Note: "Concurrent decision"}
				e := s.save(&j)
				s.mu.Unlock()
				if e != nil {
					t.Fatal(e)
				}
			case "approval", "link":
				if e := os.WriteFile(src, approvedBytes, 0600); e != nil {
					t.Fatal(e)
				}
				if decision == "approval" {
					if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
						t.Fatal(e)
					}
				} else if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same edition"); e != nil {
					t.Fatal(e)
				}
			case "cancel":
				cancel()
			}
			want, e := s.Get(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			release()
			select {
			case e = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("scan did not stop")
			}
			if e == nil {
				t.Fatal("stale or cancelled scan reported success")
			}
			got, e := s.Get(j.ID)
			if e != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("scan overwrote a concurrent decision", e, got)
			}
			entries, e := os.ReadDir(filepath.Join(s.OutputPath, ".staging"))
			if e != nil {
				t.Fatal(e)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "scan-") {
					t.Fatal("scan copy leaked")
				}
			}
		})
	}
}

func TestDiscoveryUnchangedSourceWithoutOutputsReadsOnce(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	const contents = "synthetic unchanged source"
	j := Job{Source: "unchanged.flac", SourceHash: digestText(contents), State: "review"}
	if err := s.input.WriteFile(j.Source, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	original := digest
	defer func() { digest = original }()
	reads := 0
	digest = func(r io.Reader) (string, error) {
		if cr, ok := r.(contextReader); ok {
			if f := hashReaderFile(cr.r); f != nil && f.Name() == j.Source {
				reads++
			}
		}
		return original(r)
	}
	if saved, err := s.scanFile(t.Context(), j.Source, ".flac"); err != nil || saved || reads != 1 {
		t.Fatalf("unchanged scan: saved=%t, source reads=%d, error=%v", saved, reads, err)
	}
}

func TestDiscoveryUnchangedLinkQueueAndJournalAreInert(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same edition"); e != nil {
		t.Fatal(e)
	}
	before, _ := s.List()
	for range 2 {
		if _, e := s.Scan(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	after, _ := s.List()
	if !reflect.DeepEqual(before, after) {
		t.Fatal("unchanged scan invalidated link cancellation")
	}
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if e := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	for _, state := range []string{"queued", "active", "held"} {
		j.State = state
		j.Pending = nil
		if state == "held" {
			j.Pending = &Journal{Directory: ".staging/saved", Old: old.Owned}
		}
		if e := s.save(&j); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("new bytes must not replace queued or journalled source"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := s.Scan(t.Context()); e != nil {
			t.Fatal(e)
		}
		if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
			t.Fatal("scan changed work or journal", got)
		}
	}
	s.Close()
	s = reopen()
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
		t.Fatal("journal changed on restart", got)
	}
}

func TestDiscoveryChangedSourceKeepsOutputHoldAndDeletion(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" {
		t.Fatal(j.Message)
	}
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	queued := mustJob(t, s)
	if e := s.Action(queued.ID, queued.Revision, "cancel"); e != nil {
		t.Fatal(e)
	}
	if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"New source title"}}, 0); e != nil {
		t.Fatal(e)
	}
	if e := s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	got := mustJob(t, s)
	if got.State != "held" || got.SourceHash == j.SourceHash || got.ApprovedSourceHash != j.ApprovedSourceHash || got.SkippedSourceHash != "" || !reflect.DeepEqual(got.Owned, j.Owned) || !reflect.DeepEqual(got.Approved, j.Approved) {
		t.Fatal("changed source lost hold, ownership or approval", got)
	}
	if e := os.Remove(src); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(got, mustJob(t, s)) {
		t.Fatal("source deletion changed the job")
	}
	if b, e := s.output.ReadFile(j.Owned[0].Path); e != nil || string(b) != "external edit" {
		t.Fatal("external output changed", e)
	}
}

func TestDiscoveryDirectoryBudgetContinues(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if e := os.Rename(src, filepath.Join(s.InputPath, "zz-last.flac")); e != nil {
		t.Fatal(e)
	}
	for i := range 2000 {
		if e := os.Mkdir(filepath.Join(s.InputPath, fmt.Sprintf("dir-%04d", i)), 0700); e != nil {
			t.Fatal(e)
		}
	}
	if n, e := s.Scan(t.Context()); n != 0 || !errors.Is(e, errScanPartial) {
		t.Fatal("directory pass was not bounded", n, e)
	}
	if d := s.Discovery(); d.Cursor == "" || d.State != "partial" || !d.LastComplete.IsZero() {
		t.Fatal("directory continuation lost", d)
	}
	s.Close()
	s = reopen()
	if n, e := s.Scan(t.Context()); n != 1 || e != nil {
		t.Fatal("later source starved behind directories", n, e)
	}
	if j := mustJob(t, s); j.State != "review" || j.Approved != nil {
		t.Fatal("directory traversal approved a source", j)
	}
}

func TestDiscoveryCursorKeepsFilenameBytesAcrossRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	audio, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(src, filepath.Join(s.InputPath, "音.flac")); e != nil {
		t.Fatal(e)
	}
	// These raw names sort before the Unicode source. Replacing their invalid
	// byte with the Unicode replacement character would sort after it.
	for i := range 2001 {
		if e = os.WriteFile(filepath.Join(s.InputPath, fmt.Sprintf("\x80%04d.txt", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	// Both are valid audio, but neither invalid path may become a Job.Source.
	for _, name := range []string{"\x80!early.flac", "\x81late.flac"} {
		if e = os.WriteFile(filepath.Join(s.InputPath, name), audio, 0600); e != nil {
			t.Fatal(e)
		}
	}
	entries, e := os.ReadDir(s.InputPath)
	if e != nil {
		t.Fatal(e)
	}
	foundRawName := false
	for _, entry := range entries {
		if entry.Name() == "\x80!early.flac" {
			foundRawName = true
			break
		}
	}
	if !foundRawName {
		t.Skip("filesystem does not preserve invalid UTF-8 filename bytes")
	}
	if n, e := s.Scan(t.Context()); n != 0 || !errors.Is(e, errScanPartial) {
		t.Fatal("first pass was not bounded", n, e)
	}
	before := s.Discovery()
	if !strings.HasPrefix(before.Cursor, "\x80") || before.Errors != 1 || before.Visited != 1 || !before.LastComplete.IsZero() || !strings.Contains(before.Problem, "not valid UTF-8") || !strings.Contains(before.Problem, `\x80`) {
		t.Fatalf("invalid source or continuation not reported: %+v", before)
	}
	if jobs, e := s.List(); e != nil || len(jobs) != 0 {
		t.Fatal("invalid source path was saved", jobs, e)
	}
	s.Close()
	s = reopen()
	if got := s.Discovery(); got.Cursor != before.Cursor || got.Errors != before.Errors {
		t.Fatalf("cursor bytes or errors lost: %q -> %q", before.Cursor, got.Cursor)
	}
	if n, e := s.Scan(t.Context()); n != 1 || e == nil {
		t.Fatal("valid Unicode file starved or errors hidden", n, e)
	}
	if d := s.Discovery(); d.State != "complete" || d.Errors != 2 || d.Refused != 2 || d.Visited != 3 || d.LastComplete.IsZero() || d.Cursor != "" {
		t.Fatalf("finished traversal with refused files: %+v", d)
	}
	if j := mustJob(t, s); j.Source != "音.flac" || j.State != "review" || j.Approved != nil {
		t.Fatal("wrong source persisted", j)
	}
	if b, e := os.ReadFile(filepath.Join(s.InputPath, "\x81late.flac")); e != nil || string(b) != string(audio) {
		t.Fatal("invalid-name source changed", e)
	}
}

func TestApprovalProfileIsExplicitAndDiscoveryKeepsSavedProfile(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if e := s.SetSettings(2, false); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(j, mustJob(t, s)) {
		t.Fatal("settings or unchanged scan changed the job")
	}
	for _, profile := range []int{-1, len(Profiles)} {
		if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, profile); e == nil {
			t.Fatal("invalid profile approved", profile)
		}
		if !reflect.DeepEqual(j, mustJob(t, s)) {
			t.Fatal("invalid profile changed the job")
		}
	}
	if e := s.Approve(j.ID, j.Revision-1, j.Proposed, "Synthetic identity", false, false, false, true, 1); e == nil {
		t.Fatal("profile bypassed revision check")
	}
	original, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(src, []byte("unscanned source"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, 1); e == nil {
		t.Fatal("profile bypassed source check")
	}
	if !reflect.DeepEqual(j, mustJob(t, s)) {
		t.Fatal("refused source or revision changed profile")
	}
	if e = os.WriteFile(src, original, 0600); e != nil {
		t.Fatal(e)
	}
	if e = s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, 1); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Profile != 1 || j.State != "queued" {
		t.Fatal("approval substituted settings or scan profile", j)
	}
	s.Close()
	s = reopen()
	j = runJob(t, s)
	if j.State != "published" || j.Profile != 1 || !strings.HasSuffix(j.Owned[0].Path, ".mp3") {
		t.Fatal("explicit profile not published after restart", j)
	}
	if e = s.SetSettings(3, false); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(j, mustJob(t, s)) {
		t.Fatal("unchanged scan replaced approved profile")
	}
	if e = taglib.WriteTags(src, map[string][]string{"TITLE": {"Changed bytes"}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	review := mustJob(t, s)
	if review.State != "review" || review.Profile != 1 || !reflect.DeepEqual(j.Approved, review.Approved) || !reflect.DeepEqual(j.Owned, review.Owned) {
		t.Fatal("changed source replaced approved profile or output", review)
	}
	if e = s.Approve(review.ID, review.Revision, *review.Approved, "Same synthetic edition", true, false, false, true, 4); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Profile != 4 {
		t.Fatal("explicit reapproval did not select its profile", j)
	}
	if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	if got := mustJob(t, s); got.Profile != 3 || got.State != "queued" {
		t.Fatal("explicit rebuild did not use Settings", got)
	}
}

func TestDiscoveryTextCheckpointRestartsTraversal(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	if e := os.Rename(src, filepath.Join(s.InputPath, "音.flac")); e != nil {
		t.Fatal(e)
	}
	// An older text cursor can already have lost its original bytes. It must
	// not skip a valid source that sorts before the replacement character.
	if _, e := s.db.Exec(`INSERT INTO discovery VALUES(1, '{"State":"partial","Cursor":"\ufffd"}')`); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if n, e := s.Scan(t.Context()); n != 1 || e != nil {
		t.Fatal("old text checkpoint skipped source", n, e)
	}
	if j := mustJob(t, s); j.Source != "音.flac" {
		t.Fatal("wrong source after checkpoint upgrade", j)
	}
}

func TestScanPassTimeLimitIsNoError(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	limit := scanPassLimit
	defer func() { digest, scanPassLimit = digestReader, limit }()
	scanPassLimit = 200 * time.Millisecond
	digest = func(r io.Reader) (string, error) {
		time.Sleep(2 * scanPassLimit)
		return digestReader(r)
	}
	if n, err := s.Scan(t.Context()); n != 0 || !errors.Is(err, errScanPartial) {
		t.Fatalf("scan at the time limit: %d %v", n, err)
	}
	if d := s.Discovery(); d.State != "partial" || d.Errors != 0 || d.Problem != "" {
		t.Fatalf("the time limit shows as an error: %+v", d)
	}
	digest, scanPassLimit = digestReader, limit
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("next pass: %d %v", n, err)
	}
	if d := s.Discovery(); d.State != "complete" || d.LastComplete.IsZero() {
		t.Fatalf("the traversal did not complete: %+v", d)
	}
}

func TestScanListsEachRefusedFile(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	broken, pretend := filepath.Join(s.InputPath, "broken.flac"), filepath.Join(s.InputPath, "folder.mp3")
	if err := os.WriteFile(broken, []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pretend, nil, 0); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 1 || err == nil {
		t.Fatalf("scan: %d %v", n, err)
	}
	list, total, err := s.ScanRefusals(1)
	if err != nil || total != 2 || len(list) != 1 || list[0].Path != "broken.flac" || !strings.Contains(list[0].Reason, "expected one audio stream") {
		t.Fatalf("limited list: %d %+v %v", total, list, err)
	}
	list, _, err = s.ScanRefusals(10)
	if err != nil || len(list) != 2 || list[1].Path != "folder.mp3" || list[1].Reason == "" || list[1].Reason == list[0].Reason {
		t.Fatalf("complete list: %+v %v", list, err)
	}
	good, err := os.ReadFile(filepath.Join(s.InputPath, "Artist/Album/03 Track.flac"))
	if err = errors.Join(err, os.WriteFile(broken, good, 0600), os.Remove(pretend)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("scan after the repair: %d %v", n, err)
	}
	if list, total, err = s.ScanRefusals(10); err != nil || total != 0 || len(list) != 0 {
		t.Fatalf("list after the repair: %+v %v", list, err)
	}
}

// A partial pass keeps the refusals that it did not reach, and drops a
// repaired file at once.
func TestPartialPassKeepsRefusalList(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	good := source(t, s, "flac")
	first, last := filepath.Join(s.InputPath, "a.flac"), filepath.Join(s.InputPath, "z.flac")
	if err := errors.Join(os.WriteFile(first, []byte("no audio"), 0600), os.WriteFile(last, []byte("no audio"), 0600), os.Mkdir(filepath.Join(s.InputPath, "m"), 0700)); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if err := os.WriteFile(filepath.Join(s.InputPath, "m", strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	list := func(want ...string) {
		t.Helper()
		refused, _, err := s.ScanRefusals(10)
		var got []string
		for _, r := range refused {
			got = append(got, r.Path)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("refused files: %q, want %q: %v", got, want, err)
		}
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanPartial) {
		t.Fatal(err)
	}
	list("a.flac")
	if _, err := s.Scan(t.Context()); err == nil || s.Discovery().State != "complete" {
		t.Fatalf("the traversal did not end: %v", err)
	}
	list("a.flac", "z.flac")
	if err := os.Rename(good, first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanPartial) {
		t.Fatal(err)
	}
	list("z.flac")
}

func TestScanPassWithoutProgressIsAProblem(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	limit := scanPassLimit
	defer func() { scanPassLimit = limit }()
	scanPassLimit = time.Nanosecond
	for range 2 {
		if n, err := s.Scan(t.Context()); n != 0 || !errors.Is(err, errScanPartial) {
			t.Fatalf("scan without time: %d %v", n, err)
		}
		if d := s.Discovery(); d.State != "partial" || d.Errors != 0 || !strings.Contains(d.Problem, "no new file or folder") {
			t.Fatalf("a pass without progress shows no problem: %+v", d)
		}
	}
	scanPassLimit = limit
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("next pass: %d %v", n, err)
	}
	if d := s.Discovery(); d.State != "complete" || d.Problem != "" {
		t.Fatalf("the problem stayed after progress: %+v", d)
	}
}

func TestRefusalReasonHasNoPrivateDetail(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := os.WriteFile(filepath.Join(s.InputPath, "broken.m4a"), []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Scan(t.Context())
	list, _, err := s.ScanRefusals(1)
	if err != nil || len(list) != 1 {
		t.Fatalf("refused files: %+v %v", list, err)
	}
	for _, text := range []string{list[0].Reason, s.Discovery().Problem} {
		if !strings.Contains(text, "Invalid data found") {
			t.Errorf("the reason lost its cause: %s", text)
		}
		for _, private := range []string{"0x", ".staging", "scan-", s.OutputPath} {
			if strings.Contains(text, private) {
				t.Errorf("the reason shows %q: %s", private, text)
			}
		}
	}
}

func TestHealthFollowsDatabase(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	scan := func(healthy, held bool) {
		t.Helper()
		if _, err := s.Scan(t.Context()); s.Healthy() != healthy || (err == nil) != (healthy && !held) {
			t.Fatalf("healthy: %v, want %v: %v", s.Healthy(), healthy, err)
		}
	}
	exec := func(query string) {
		t.Helper()
		if _, err := s.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	scan(true, false)
	exec("PRAGMA query_only = 1")
	scan(false, false)
	exec("PRAGMA query_only = 0")
	scan(true, false)
	// The read of the scan records comes before each other database use.
	exec("ALTER TABLE scan_intents RENAME TO unreadable")
	scan(false, false)
	exec("ALTER TABLE unreadable RENAME TO scan_intents")
	// A held pass saves no progress, but the answer must still recover.
	exec("INSERT INTO scan_intents(body) VALUES('{}')")
	exec("PRAGMA query_only = 1")
	scan(false, true)
	exec("PRAGMA query_only = 0")
	scan(true, true)
	exec("DELETE FROM scan_intents")
	scan(true, false)
	source(t, s, "flac")
	// A later write that works does not hide an earlier failure of the pass.
	for _, trigger := range []string{
		"UPDATE ON discovery WHEN json_extract(NEW.body, '$.Outputs.State')='running'",
		"INSERT ON jobs",
	} {
		exec("DELETE FROM jobs") // The source is new in each pass.
		exec("CREATE TRIGGER broken BEFORE " + trigger + " BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END")
		scan(false, false)
		exec("DROP TRIGGER broken")
		scan(true, false)
	}
}
