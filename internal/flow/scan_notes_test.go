package flow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func TestReasonKeepsRealFileNames(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for _, rel := range []string{"Live.staging.flac", "Tour.staging/Song one.flac", "a .staging/job-list.flac"} {
		path := filepath.Join(s.InputPath, rel)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0700), os.WriteFile(path, []byte("no audio"), 0600)); err != nil {
			t.Fatal(err)
		}
		s.Scan(t.Context())
		if got := s.Discovery().Problem; !strings.HasPrefix(got, fmt.Sprintf("%q: ", rel)) {
			t.Errorf("the problem of %q changed its name: %s", rel, got)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	op, err := newScanOperation()
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"open Tour.staging/Song one.flac: denied":                            "open Tour.staging/Song one.flac: denied",
		"open Demo.staging/job-1-2.flac: denied":                             "open Demo.staging/job-1-2.flac: denied",
		"mkdirat .staging/scan-" + op + ": denied":                           "mkdirat the private copy: denied",
		"open " + s.OutputPath + "/.staging/job-7-123/source.flac: denied":   "open the private copy: denied",
		"[flac @ 0xaaab23d3fcd0] " + s.OutputPath + "/.staging/x/a.mp3: bad": "[flac] the private copy: bad",
	} {
		if got := s.withoutPrivate(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}

func TestIdlePassKeepsLatestError(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	limit := scanPassLimit
	defer func() { scanPassLimit = limit }()
	broken := filepath.Join(s.InputPath, "a.flac")
	if err := errors.Join(os.WriteFile(broken, []byte("no audio"), 0600), os.Mkdir(filepath.Join(s.InputPath, "m"), 0700)); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if err := os.WriteFile(filepath.Join(s.InputPath, "m", strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pass := func(duration time.Duration, idle, shown bool) {
		t.Helper()
		scanPassLimit = duration
		s.Scan(t.Context())
		d := s.Discovery()
		if strings.Contains(d.Problem, scanIdle) != idle || strings.Contains(d.Problem, `"a.flac": `) != shown || strings.Count(d.Problem, "a.flac") > 1 {
			t.Fatalf("idle %v, error shown %v: %+v", idle, shown, d)
		}
	}
	pass(limit, false, true) // Stops in the folder, after the refused file.
	pass(time.Nanosecond, true, true)
	pass(time.Nanosecond, true, true)
	pass(limit, false, true) // Reaches the end.
	pass(time.Nanosecond, true, true)
	if err := os.WriteFile(filepath.Join(s.InputPath, "0.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	good := source(t, s, "flac")
	if err := os.Rename(good, broken); err != nil {
		t.Fatal(err)
	}
	pass(limit, false, false) // Reads the repaired file; the traversal is still partial.
	if d := s.Discovery(); d.State != "partial" {
		t.Fatalf("the traversal ended early: %+v", d)
	}
}

func TestPublicationFailureHasNoPrivateDetail(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("scan: %d %v", n, err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic release and listening evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	fakeTool(t, "ffmpeg", `for last; do :; done
echo "[mp4 @ 0xaaab23d3fcd0] $last: synthetic failure" >&2; exit 1`)
	j = runJob(t, s)
	if j.State != "failed" || !strings.Contains(j.Message, "synthetic failure") {
		t.Fatalf("publication: %s: %s", j.State, j.Message)
	}
	for _, private := range []string{"0x", ".staging", "job-", s.OutputPath} {
		if strings.Contains(j.Message, private) {
			t.Errorf("the message shows %q: %s", private, j.Message)
		}
	}
}

func fakeTool(t *testing.T, name, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func countCopies(t *testing.T, s *Store) func() int {
	t.Helper()
	if _, err := s.db.Exec("CREATE TABLE copies(id); CREATE TRIGGER copied AFTER INSERT ON scan_intents BEGIN INSERT INTO copies VALUES(1); END"); err != nil {
		t.Fatal(err)
	}
	return func() (n int) {
		if err := s.db.QueryRow("SELECT count(*) FROM copies").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
}

func TestUnchangedRefusedFileCostsNoCopy(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	broken := filepath.Join(s.InputPath, "broken.flac")
	if err := os.WriteFile(broken, []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	copies := countCopies(t, s)
	scan := func(want int) string {
		t.Helper()
		s.Scan(t.Context())
		list, _, err := s.ScanRefusals(2)
		if err != nil || len(list) != 1 || s.Discovery().Errors != 1 {
			t.Fatalf("refused files: %+v %v", list, err)
		}
		if got := copies(); got != want {
			t.Fatalf("%d copies, want %d", got, want)
		}
		return list[0].Reason
	}
	first := scan(1)
	if again := scan(1); again != first {
		t.Fatalf("the reason changed: %q, then %q", first, again)
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(broken, later, later); err != nil {
		t.Fatal(err)
	}
	scan(2) // The time changed.
	scan(2)
	if err := os.WriteFile(broken, []byte("still no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	scan(3)
	good := source(t, s, "flac")
	if err := os.Rename(good, broken); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Scan(t.Context()); n != 1 || err != nil {
		t.Fatalf("scan after the repair: %d %v", n, err)
	}
	if len(s.refused) != 0 {
		t.Fatalf("the service still remembers %d repaired files", len(s.refused))
	}
}

func TestToolFailureIsNoRememberedRefusal(t *testing.T) {
	for name, script := range map[string]string{
		"killed": "kill -9 $$",
		"denied": "echo 'audio: Permission denied' >&2; exit 1",
		// The tool can read the private copy, but TagLib then cannot.
		"copy":    `for last; do :; done; PATH=${PATH#*:} ffprobe "$@"; chmod 000 "$last"`,
		"missing": "exit 127",
		"memory":  "echo 'audio: Cannot allocate memory' >&2; exit 1",
		"handle":  "echo 'audio: Stale file handle' >&2; exit 1",
		"cover":   `case "$*" in *webp_pipe*) echo "$0: Input/output error" >&2; exit 1;; esac; PATH=${PATH#*:} exec ffprobe "$@"`,
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			if name == "cover" {
				art := filepath.Join(t.TempDir(), "a.webp")
				_, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=64x48", "-frames:v", "1", art)
				b, readErr := os.ReadFile(art)
				if err = errors.Join(err, readErr, taglib.WriteImage(src, b)); err != nil {
					t.Fatal(err)
				}
			}
			path := os.Getenv("PATH")
			fakeTool(t, "ffprobe", script)
			n, err := s.Scan(t.Context())
			if _, ok := err.(ScanRefused); ok || n != 0 || err == nil {
				t.Errorf("scan with a broken tool: %d %v", n, err)
			}
			t.Setenv("PATH", path)
			if n, err := s.Scan(t.Context()); n != 1 || err != nil {
				t.Fatalf("scan with a working tool: %d %v", n, err)
			}
		})
	}
}

func TestReasonNamesUnsupportedCover(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	dir := t.TempDir()
	file := func(name string, args ...string) []byte {
		t.Helper()
		path := filepath.Join(dir, name)
		if _, err := tool(t.Context(), "ffmpeg", append(append([]string{"-v", "error", "-f", "lavfi", "-i", "testsrc=s=64x48:d=1:r=4"}, args...), path)...); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	jpg := file("a.jpg", "-frames:v", "1")
	covers := map[string][]byte{
		"animated WebP":   file("a.webp", "-c:v", "libwebp_anim", "-loop", "0"),
		"ICO":             file("a.ico", "-frames:v", "1"),
		"TGA":             file("a.tga", "-frames:v", "1"),
		"PPM":             file("a.ppm", "-frames:v", "1"),
		"leading bytes":   append([]byte("leading"), jpg...),
		"arithmetic JPEG": bytes.Replace(jpg, []byte{0xff, 0xc0}, []byte{0xff, 0xc9}, 1),
	}
	for name, art := range covers {
		if err := taglib.WriteImage(src, art); err != nil {
			t.Fatal(err)
		}
		s.Scan(t.Context())
		list, _, err := s.ScanRefusals(2)
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: refused files: %+v %v", name, list, err)
		}
		for _, want := range []string{"cannot read the embedded cover", "animated WebP", "ICO", "TGA", "PPM", "Embed a normal JPEG or PNG cover"} {
			if !strings.Contains(list[0].Reason, want) {
				t.Errorf("%s: the reason does not say %q: %s", name, want, list[0].Reason)
			}
		}
		if strings.Contains(list[0].Reason, "million pixels") {
			t.Errorf("%s: the reason names a limit that is not the cause: %s", name, list[0].Reason)
		}
	}
}

func TestCoverCheckRemovesItsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.webp")
	if _, err := tool(t.Context(), "ffmpeg", "-v", "error", "-f", "lavfi", "-i", "color=c=red:s=64x48", "-frames:v", "1", path); err != nil {
		t.Fatal(err)
	}
	webp, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	temp, seen := t.TempDir(), filepath.Join(t.TempDir(), "seen")
	t.Setenv("TMPDIR", temp)
	real, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	fakeTool(t, "ffprobe", fmt.Sprintf("ls '%s' >>'%s'\nexec '%s' \"$@\"", temp, seen, real))
	for name, art := range map[string][]byte{"success": webp, "failure": []byte("no picture")} {
		if err := checkSourceArtwork(t.Context(), art); (err == nil) != (name == "success") {
			t.Fatalf("%s: %v", name, err)
		}
		if left, err := os.ReadDir(temp); err != nil || len(left) != 0 {
			t.Errorf("%s left files: %v %v", name, left, err)
		}
	}
	if b, err := os.ReadFile(seen); err != nil || strings.Count(string(b), "cover-") != 2 {
		t.Fatalf("the check wrote no file in the watched folder: %q %v", b, err)
	}
}

func TestScanStopsItsRunningTool(t *testing.T) {
	for name, running := range map[string]string{"audio": "attached_pic", "cover": "webp_pipe"} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			if err := taglib.WriteImage(src, []byte("no picture")); err != nil {
				t.Fatal(err)
			}
			real, err := exec.LookPath("ffprobe")
			if err != nil {
				t.Fatal(err)
			}
			started := filepath.Join(t.TempDir(), "started")
			fakeTool(t, "ffprobe", fmt.Sprintf(`case "$*" in *%s*) echo $$ >'%s.new'; mv '%s.new' '%s'; exec sleep 60;; esac
exec '%s' "$@"`, running, started, started, started, real))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := s.Scan(ctx); done <- err }()
			waitFor(t, func() bool { _, err := os.Stat(started); return err == nil })
			b, err := os.ReadFile(started)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil {
				t.Fatal(err)
			}
			cancel()
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the scan waits for its tool")
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("the stopped scan reports %v", err)
			}
			if err = syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Errorf("the tool still runs: %v", err)
			}
			if list, _, err := s.ScanRefusals(1); err != nil || len(list) != 0 {
				t.Errorf("a stopped scan refused the file: %+v %v", list, err)
			}
		})
	}
}

func TestFinishedScanReportsRefusedFiles(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	source(t, s, "flac")
	for _, name := range []string{"a.flac", "b.flac"} {
		if err := os.WriteFile(filepath.Join(s.InputPath, name), []byte("no audio"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.Scan(t.Context())
	if refused, ok := err.(ScanRefused); n != 1 || !ok || refused.Files != 2 {
		t.Fatalf("scan: %d %v", n, err)
	}
	finished := s.Discovery()
	if finished.State != "complete" || finished.LastComplete.IsZero() || finished.Refused != 2 || !strings.Contains(finished.Problem, "b.flac") {
		t.Fatalf("a finished scan shows as %+v", finished)
	}
	unread := filepath.Join(s.InputPath, "c.flac")
	if err := os.WriteFile(unread, nil, 0); err != nil {
		t.Fatal(err)
	}
	s.Scan(t.Context())
	if d := s.Discovery(); d.State != "error" || !d.LastComplete.Equal(finished.LastComplete) {
		t.Fatalf("a scan with an unread file shows as %+v", d)
	}
	if err := os.Remove(unread); err != nil {
		t.Fatal(err)
	}
	digest = func(io.Reader) (string, error) { return "", errors.New("synthetic") }
	defer func() { digest = digestReader }()
	if _, err = s.db.Exec("CREATE TRIGGER broken BEFORE INSERT ON scan_refusals BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Scan(t.Context()); err == nil {
		t.Fatal("a database failure is no error")
	} else if _, ok := err.(ScanRefused); ok {
		t.Fatalf("a database failure shows as a finished scan: %v", err)
	}
}

func TestUnreadFolderIsNoFinishedScan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Fatal("this test needs a user without root rights")
	}
	s, _ := testStore(t)
	defer s.Close()
	closed := filepath.Join(s.InputPath, "Album.flac")
	if err := os.Mkdir(closed, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(closed, 0700)
	_, err := s.Scan(t.Context())
	if _, ok := err.(ScanRefused); ok || err == nil {
		t.Fatalf("a scan that did not read a folder reports %v", err)
	}
	// The pass that ends the traversal is not the one that met the folder.
	if err := os.Mkdir(filepath.Join(s.InputPath, "m"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if err := os.WriteFile(filepath.Join(s.InputPath, "m", strconv.Itoa(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanPartial) {
		t.Fatal(err)
	}
	_, err = s.Scan(t.Context())
	if _, ok := err.(ScanRefused); ok || err == nil || s.Discovery().State != "error" {
		t.Fatalf("a later pass forgot the unread folder: %v", err)
	}
}

func TestUncheckedFileIsNoFinishedScan(t *testing.T) {
	for name, damage := range map[string]func(t *testing.T, s *Store, src string){
		"unreadable file": func(t *testing.T, _ *Store, src string) {
			if err := os.Chmod(src, 0); err != nil {
				t.Fatal(err)
			}
		},
		"full staging disk": func(t *testing.T, _ *Store, _ string) {
			copyFile := copyScanSource
			t.Cleanup(func() { copyScanSource = copyFile })
			copyScanSource = func(context.Context, *os.Root, string, string) (string, *os.File, error) {
				return "", nil, &os.PathError{Op: "write", Path: "copy", Err: syscall.ENOSPC}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			// A real refusal beside it must not hide the failure.
			if err := os.WriteFile(filepath.Join(s.InputPath, "z.flac"), []byte("no audio"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err == nil {
				t.Fatal("the scan accepted a file without audio")
			}
			damage(t, s, source(t, s, "flac"))
			_, err := s.Scan(t.Context())
			if _, ok := err.(ScanRefused); ok || err == nil || s.Discovery().Errors != 2 {
				t.Fatalf("the scan reports %v: %+v", err, s.Discovery())
			}
		})
	}
}

// Only TagLib refuses this file, with the error that it also gives for a file
// that it cannot open.
func TestDamagedTagsAreRememberedRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	if err := os.WriteFile(filepath.Join(s.InputPath, "a.m4a"), []byte("no audio"), 0600); err != nil {
		t.Fatal(err)
	}
	fakeTool(t, "ffprobe", `echo '{"streams":[{"codec_name":"aac","codec_type":"audio","sample_rate":"44100","channels":2}],"format":{"duration":"1","format_name":"mov"}}'`)
	copies := countCopies(t, s)
	for range 2 {
		_, err := s.Scan(t.Context())
		if refused, ok := err.(ScanRefused); !ok || refused.Files != 1 || !strings.Contains(err.Error(), "invalid file") {
			t.Fatalf("scan: %v", err)
		}
	}
	if n := copies(); n != 1 {
		t.Fatalf("%d copies, want 1", n)
	}
}

// The last error of this traversal is an ordinary refused file, and a restart
// comes between the cause and the end.
func TestScanAnswerNamesWhatStoppedTheCheck(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	in := func(name string) string { return filepath.Join(s.InputPath, name) }
	if err := errors.Join(os.WriteFile(in("a.flac"), nil, 0), os.WriteFile(in("b.flac"), nil, 0), os.Mkdir(in("m"), 0700), os.WriteFile(in("z.flac"), []byte("no audio"), 0600)); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		if err := os.WriteFile(in(filepath.Join("m", strconv.Itoa(i))), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Scan(t.Context()); !errors.Is(err, errScanPartial) {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	_, err := s.Scan(t.Context())
	if err == nil {
		t.Fatal("the scan reports no error")
	}
	for _, want := range []string{"2 problems", `"b.flac": `, "permission denied", "refused files: 1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the answer does not say %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "z.flac") {
		t.Errorf("the answer names an ordinary refused file as the cause: %v", err)
	}
}
