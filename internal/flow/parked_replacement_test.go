package flow

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

func TestParkedReplacement(t *testing.T) {
	for _, tc := range []struct {
		name, dest, stage, parked string
		allowed, direct, hold     bool
	}{
		{"start", "old", "new", "", true, true, false},
		{"parked", "", "new", "old", true, false, false},
		{"published", "new", "", "old", true, false, false},
		{"complete retry", "new", "old", "", true, false, false},
		{"old journal external deletion", "", "new", "old", false, false, true},
		{"changed parked", "", "new", "edit", true, false, true},
		{"changed stage", "", "edit", "old", true, false, true},
		{"changed destination", "edit", "", "old", true, false, true},
		{"missing stage", "", "", "old", true, false, true},
		{"missing parked", "", "new", "", true, false, true},
		{"duplicate stage", "new", "new", "old", true, false, true},
		{"collision", "old", "new", "old", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			for _, dir := range []string{"library", ".staging/job"} {
				if err := root.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for path, value := range map[string]string{"library/a.mp3": tc.dest, ".staging/job/audio.mp3": tc.stage, ".staging/job/audio.mp3.previous": tc.parked} {
				if value != "" {
					if err := root.WriteFile(path, []byte(value), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := root.WriteFile(".staging/job/hash-old", []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile(".staging/job/hash-new", []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			old, err := rootHash(root, ".staging/job/hash-old")
			if err != nil {
				t.Fatal(err)
			}
			next, err := rootHash(root, ".staging/job/hash-new")
			if err != nil {
				t.Fatal(err)
			}
			f := NewFile{Path: "library/a.mp3", Stage: ".staging/job/audio.mp3", Hash: next}
			if tc.direct {
				dest, err := openPublicationEntry(root, f.Path)
				if err != nil {
					t.Fatal(err)
				}
				defer dest.parent.Close()
				stage, err := openPublicationEntry(root, f.Stage)
				if err != nil {
					t.Fatal(err)
				}
				defer stage.parent.Close()
				err = publishParked(root, f, old, dest, stage, publicationEntry{path: f.Stage + ".previous", parent: stage.parent})
			} else {
				err = publishFile(root, f, old, tc.allowed)
			}
			if tc.hold {
				var hold safetyHold
				if !errors.As(err, &hold) {
					t.Fatalf("want safety hold, got %v", err)
				}
				for path, want := range map[string]string{f.Path: tc.dest, f.Stage: tc.stage, f.Stage + ".previous": tc.parked} {
					got, err := root.ReadFile(path)
					if want == "" && errors.Is(err, os.ErrNotExist) {
						continue
					}
					if err != nil || string(got) != want {
						t.Fatalf("%s changed: %q, %v", path, got, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for path, want := range map[string]string{f.Path: "new", f.Stage: "old"} {
				got, err := root.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatalf("%s: %q, %v", path, got, err)
				}
			}
			if _, err := root.Lstat(f.Stage + ".previous"); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("parked remains: %v", err)
			}
			if err := publishFile(root, f, old, tc.allowed); err != nil {
				t.Fatalf("retry: %v", err)
			}
		})
	}
}

func TestParkedReplacementUnsupportedExchange(t *testing.T) {
	if value := os.Getenv("MUSIC_FLOW_EXCHANGE_ERRNO"); value != "" {
		code, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		for _, dir := range []string{"library", ".staging/job"} {
			if err := root.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if err := root.WriteFile("library/a.mp3", []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := root.WriteFile(".staging/job/audio.mp3", []byte("new"), 0600); err != nil {
			t.Fatal(err)
		}
		old, err := rootHash(root, "library/a.mp3")
		if err != nil {
			t.Fatal(err)
		}
		next, err := rootHash(root, ".staging/job/audio.mp3")
		if err != nil {
			t.Fatal(err)
		}
		f := NewFile{Path: "library/a.mp3", Stage: ".staging/job/audio.mp3", Hash: next}
		filter := []unix.SockFilter{
			{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
			{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_RENAMEAT2, Jf: 3},
			{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 48},
			{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.RENAME_EXCHANGE, Jf: 1},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(code)},
			{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
		}
		prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			t.Fatal(err)
		}
		if err := unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&prog)), 0, 0); err != nil {
			t.Fatal(err)
		}
		allowed := os.Getenv("MUSIC_FLOW_ALLOW_PARKING") == "true"
		err = publishFile(root, f, old, allowed)
		wantFallback := allowed && unix.Errno(code) != unix.EPERM
		if wantFallback && err != nil {
			t.Fatal(err)
		}
		if !wantFallback && !errors.Is(err, unix.Errno(code)) {
			t.Fatalf("want exchange error %d, got %v", code, err)
		}
		wantDest, wantStage := "old", "new"
		if wantFallback {
			wantDest, wantStage = "new", "old"
		}
		for path, want := range map[string]string{f.Path: wantDest, f.Stage: wantStage} {
			got, err := root.ReadFile(path)
			if err != nil || string(got) != want {
				t.Fatalf("%s: %q, %v", path, got, err)
			}
		}
		return
	}
	for _, code := range []unix.Errno{unix.EINVAL, unix.EOPNOTSUPP, unix.ENOSYS, unix.EPERM} {
		for _, allowed := range []bool{false, true} {
			t.Run(code.Error()+"/"+strconv.FormatBool(allowed), func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestParkedReplacementUnsupportedExchange$")
				cmd.Env = append(os.Environ(), "MUSIC_FLOW_EXCHANGE_ERRNO="+strconv.Itoa(int(code)), "MUSIC_FLOW_ALLOW_PARKING="+strconv.FormatBool(allowed))
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("subprocess: %v\n%s", err, out)
				}
			})
		}
	}
}

func TestParkedReplacementMixedAudioAndSidecar(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, dir := range []string{"library", ".staging/job"} {
		if err := root.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, value := range map[string]string{
		"library/a.mp3": "new audio", ".staging/job/audio.mp3.previous": "old audio",
		".staging/job/lyrics.lrc": "new lyrics", ".staging/job/lyrics.lrc.previous": "old lyrics",
	} {
		if err := root.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash := func(path string) string {
		t.Helper()
		h, err := rootHash(root, path)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	j := Journal{Directory: ".staging/job", ParkedReplacement: true,
		Old: []OwnedFile{
			{Path: "library/a.mp3", Hash: hash(".staging/job/audio.mp3.previous")},
			{Path: "library/a.lrc", Hash: hash(".staging/job/lyrics.lrc.previous")},
		},
		New: []NewFile{
			{Path: "library/a.mp3", Stage: ".staging/job/audio.mp3", Hash: hash("library/a.mp3")},
			{Path: "library/a.lrc", Stage: ".staging/job/lyrics.lrc", Hash: hash(".staging/job/lyrics.lrc")},
		}}
	if err := publish(root, j); err != nil {
		t.Fatal(err)
	}
	if err := publish(root, j); err != nil {
		t.Fatalf("retry: %v", err)
	}
	for path, want := range map[string]string{
		"library/a.mp3": "new audio", ".staging/job/audio.mp3": "old audio",
		"library/a.lrc": "new lyrics", ".staging/job/lyrics.lrc": "old lyrics",
	} {
		got, err := root.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q, %v", path, got, err)
		}
	}
}

func TestParkedReplacementCleanupOwnership(t *testing.T) {
	for _, external := range []bool{false, true} {
		t.Run(strconv.FormatBool(external), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if err := s.output.MkdirAll(".staging/job", 0700); err != nil {
				t.Fatal(err)
			}
			for path, value := range map[string]string{".staging/job/audio.mp3": "new", ".staging/job/audio.mp3.previous": "old"} {
				if err := s.output.WriteFile(path, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			old, err := rootHash(s.output, ".staging/job/audio.mp3.previous")
			if err != nil {
				t.Fatal(err)
			}
			next, err := rootHash(s.output, ".staging/job/audio.mp3")
			if err != nil {
				t.Fatal(err)
			}
			j := Journal{Directory: ".staging/job", ParkedReplacement: true,
				Old: []OwnedFile{{Path: "library/a.mp3", Hash: old, External: external}},
				New: []NewFile{{Path: "library/a.mp3", Stage: ".staging/job/audio.mp3", Hash: next}}}
			if err := publish(s.output, j); err != nil {
				t.Fatal(err)
			}
			s.cleanupStage(t.Context(), j, "source.mp3", "")
			got, err := s.output.ReadFile(j.New[0].Stage)
			if external && (err != nil || string(got) != "old") {
				t.Fatalf("external bytes not retained: %q, %v", got, err)
			}
			if !external && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("owned backup not removed: %q, %v", got, err)
			}
		})
	}
}

func TestParkedReplacementSidecarAndUnsafeParent(t *testing.T) {
	for _, unsafe := range []bool{false, true} {
		t.Run(map[bool]string{false: "sidecar", true: "unsafe parent"}[unsafe], func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err := root.MkdirAll("library", 0700); err != nil {
				t.Fatal(err)
			}
			if err := root.MkdirAll(".staging/job", 0700); err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile(".staging/job/lyrics.lrc", []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := root.WriteFile(".staging/job/lyrics.lrc.previous", []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			old, err := rootHash(root, ".staging/job/lyrics.lrc.previous")
			if err != nil {
				t.Fatal(err)
			}
			next, err := rootHash(root, ".staging/job/lyrics.lrc")
			if err != nil {
				t.Fatal(err)
			}
			f := NewFile{Path: "library/a.lrc", Stage: ".staging/job/lyrics.lrc", Hash: next}
			if unsafe {
				if err := os.Rename(filepath.Join(dir, "library"), filepath.Join(dir, "moved")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("moved", filepath.Join(dir, "library")); err != nil {
					t.Fatal(err)
				}
			}
			err = publishFile(root, f, old, true)
			if unsafe {
				var hold safetyHold
				if !errors.As(err, &hold) {
					t.Fatalf("unsafe parent accepted: %v", err)
				}
				if _, err := root.Lstat(".staging/job/lyrics.lrc.previous"); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got, err := root.ReadFile(f.Path)
			if err != nil || string(got) != "new" {
				t.Fatalf("sidecar: %q, %v", got, err)
			}
		})
	}
}

func TestParkedReplacementReservesNewSidecarBackup(t *testing.T) {
	s, _, job := recoveryFixture(t, true)
	defer s.Close()
	j := *job.Pending
	j.ParkedReplacement = true
	backup := j.New[1].Stage + ".previous"
	if err := s.output.WriteFile(backup, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, check := range []func(*os.Root, Journal) error{preflight, unusedJournal} {
		var hold safetyHold
		if err := check(s.output, j); !errors.As(err, &hold) || !strings.Contains(err.Error(), backup) {
			t.Fatalf("expected refusal for occupied sidecar backup, got %v", err)
		}
	}
}
