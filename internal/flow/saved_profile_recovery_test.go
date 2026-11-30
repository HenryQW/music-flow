package flow

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func corruptProfile(t *testing.T, s *Store, j Job, replacement string) string {
	t.Helper()
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	field := fmt.Sprintf(`"Profile":%d`, j.Profile)
	if strings.Count(raw, field) != 1 {
		t.Fatal("saved profile is not unique")
	}
	raw = strings.Replace(raw, field, replacement, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	return raw
}

func profileReadyJob(t *testing.T, s *Store) Job {
	t.Helper()
	j := identityApprovalReview(t, s, "independent/b.flac", mbReleaseID, 2)
	j.Proposed.Tags["ALBUM"] = []string{"Independent synthetic album"}
	putSource(t, s, j.Source, j.Proposed.Tags)
	hash, err := rootHash(s.input, j.Source)
	if err != nil {
		t.Fatal(err)
	}
	j.SourceHash = hash
	j.RecordingSearch.SourceHash = hash
	j.RecordingSearch.Selected.SourceHash = hash
	j.RecordingSearch.Selected.ListToken = j.RecordingSearch.ResultToken()
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, saveApprovalIdentity(t, s, jobAt(t, s, j.Source)), false)
	if j.State != "queued" {
		t.Fatalf("ready job state=%s", j.State)
	}
	return j
}

func TestProfileDamageRefusesOrdinarySaveAndRetry(t *testing.T) {
	for _, tc := range []struct{ name, replacement string }{
		{"null", `"Profile":null`}, {"alias", `"profile":0`}, {"duplicate", `"Profile":0,"PROFILE":0`},
	} {
		for _, action := range []string{"save", "retry"} {
			t.Run(tc.name+"/"+action, func(t *testing.T) {
				s, _, j, peer, _ := providerApplicationFixture(t)
				defer s.Close()
				j.State = "failed"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				damaged := corruptProfile(t, s, j, tc.replacement)
				beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
				beforeDate := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
				src, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
				if err != nil {
					t.Fatal(err)
				}
				out, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil {
					t.Fatal(err)
				}
				if action == "save" {
					j.Message = "ordinary synthetic save"
					err = s.save(&j)
				} else {
					err = s.Action(j.ID, j.Revision, "retry")
				}
				if err == nil {
					t.Error("damaged profile was silently saved")
				}
				if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != damaged {
					t.Error("damaged saved bytes changed")
				}
				if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != beforePeer || savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != beforeDate {
					t.Error("unrelated evidence changed")
				}
				srcAfter, e1 := os.ReadFile(filepath.Join(s.InputPath, j.Source))
				outAfter, e2 := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if e1 != nil || e2 != nil || !bytes.Equal(src, srcAfter) || !bytes.Equal(out, outAfter) {
					t.Errorf("source or output changed: %v %v", e1, e2)
				}
			})
		}
	}
}

func TestProfileDamageSurvivesActualRestartWithPendingJournal(t *testing.T) {
	for _, tc := range []struct{ name, replacement string }{{"null", `"Profile":null`}, {"alias", `"profile":0`}, {"duplicate", `"Profile":0,"PROFILE":0`}} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen, j, peer, _ := providerApplicationFixture(t)
			defer func() { s.Close() }()
			j.State = "active"
			j.Pending = &Journal{Directory: ".staging/profile-retained"}
			dir := filepath.Join(s.OutputPath, j.Pending.Directory)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(dir, "synthetic-evidence")
			if err := os.WriteFile(journal, []byte("retained"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			damaged := corruptProfile(t, s, j, tc.replacement)
			peerRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
			observation := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
			s.Close()
			s = reopen()
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != damaged {
				t.Error("startup rewrote damaged job and pending evidence")
			}
			var hash string
			if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
				t.Errorf("no exact hold: %q %v", hash, err)
			}
			s.Close()
			s = reopen()
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != damaged {
				t.Error("second startup rewrote the held job")
			}
			if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
				t.Errorf("held record did not survive second startup: %q %v", hash, err)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != peerRaw || savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != observation {
				t.Error("startup changed unrelated evidence")
			}
			if b, err := os.ReadFile(journal); err != nil || string(b) != "retained" {
				t.Errorf("journal file changed: %q %v", b, err)
			}
		})
	}
}

func TestProfileDamageDoesNotStopIndependentReadyJob(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	if err := s.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	ready := profileReadyJob(t, s)
	damaged := corruptProfile(t, s, j, fmt.Sprintf(`"Profile":%d`, len(Profiles)))
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var workerErr error
	workerFinished := false
	published := false
loop:
	for {
		select {
		case workerErr = <-done:
			workerFinished = true
			break loop
		case <-ctx.Done():
			break loop
		case <-ticker.C:
			got, err := s.Get(ready.ID)
			if err != nil {
				t.Error(err)
				break loop
			}
			if got.State == "published" {
				if len(got.Owned) == 0 {
					t.Error("independent publication has no owned output")
				} else if info, err := os.Stat(filepath.Join(s.OutputPath, got.Owned[0].Path)); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
					t.Errorf("independent output is missing or empty: %v", err)
				} else {
					published = true
				}
				break loop
			}
		}
	}
	cancel()
	if !published {
		t.Errorf("independent job did not publish; worker error=%v context=%v", workerErr, ctx.Err())
	}
	if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != damaged {
		t.Error("bad queued job bytes changed")
	}
	var hash string
	if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
		t.Errorf("no exact hold: %q %v", hash, err)
	}
	// Wait for the worker before closing the store.
	if !workerFinished {
		<-done
	}
}

func TestProfileHoldPreservesPendingPublication(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Pending = &Journal{Directory: ".staging/profile-journal"}
	dir := filepath.Join(s.OutputPath, j.Pending.Directory)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(dir, "synthetic-evidence")
	if err := os.WriteFile(journal, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	ready := profileReadyJob(t, s)
	readyTarget := filepath.Join(s.OutputPath, "library", strings.TrimSuffix(ready.Source, filepath.Ext(ready.Source))+"."+Profiles[ready.Profile].Format)
	if _, err := os.Lstat(readyTarget); !os.IsNotExist(err) {
		t.Fatalf("unexpected existing independent output: %v", err)
	}
	beforeOutput, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if strings.Count(raw, `"Pending":`) != 1 {
		t.Fatal("missing unique pending journal")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Replace(raw, `"Pending":`, `"pending":`, 1), j.ID); err != nil {
		t.Fatal(err)
	}
	damaged := corruptProfile(t, s, j, `"Profile":null`)
	if ran, err := s.ProcessOne(context.Background()); err != nil || !ran {
		t.Fatalf("worker: ran=%v err=%v", ran, err)
	}
	got, err := s.Get(ready.ID)
	if err != nil || got.State != "held" || len(got.Owned) != 0 || !strings.Contains(got.Message, "journal") {
		t.Fatalf("pending journal failed to block publication: state=%s message=%q err=%v", got.State, got.Message, err)
	}
	if _, err := os.Lstat(readyTarget); !os.IsNotExist(err) {
		t.Errorf("independent output appeared despite the pending journal: %v", err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged {
		t.Error("held job or journal bytes changed")
	}
	if b, err := os.ReadFile(journal); err != nil || string(b) != "retained" {
		t.Errorf("journal file changed: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path)); err != nil || !bytes.Equal(b, beforeOutput) {
		t.Errorf("existing output changed: %v", err)
	}
}

func TestProfileHoldDoesNotHideOtherErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(string, Job) string
		held   bool
	}{
		{"bad-attempt", func(raw string, j Job) string {
			return strings.Replace(raw, fmt.Sprintf(`"Attempt":%d`, j.Attempt), `"Attempt":"bad"`, 1)
		}, false},
		{"bad-attempt-existing-hold", func(raw string, j Job) string {
			return strings.Replace(raw, fmt.Sprintf(`"Attempt":%d`, j.Attempt), `"Attempt":"bad"`, 1)
		}, true},
		{"duplicate-id", func(raw string, j Job) string { return strings.TrimSuffix(raw, "}") + fmt.Sprintf(`,"id":%d}`, j.ID) }, false},
		{"duplicate-source", func(raw string, j Job) string {
			return strings.TrimSuffix(raw, "}") + fmt.Sprintf(`,"source":%q}`, j.Source)
		}, false},
		{"duplicate-pending", func(raw string, _ Job) string { return strings.TrimSuffix(raw, "}") + `,"pending":null}` }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, j, _, _ := providerApplicationFixture(t)
			defer s.Close()
			if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw := corruptProfile(t, s, j, `"Profile":null`)
			damaged := tc.change(raw, j)
			if damaged == raw {
				t.Fatal("failed to add unrelated damage")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", damaged, j.ID); err != nil {
				t.Fatal(err)
			}
			if tc.held {
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(damaged), "prior evidence"); err != nil {
					t.Fatal(err)
				}
			}
			_, originalErr := decodeJob(j.ID, damaged)
			_, err := s.ProcessOne(context.Background())
			if err == nil {
				t.Error("unrelated error was hidden")
			}
			if originalErr != nil && (err == nil || err.Error() != originalErr.Error()) {
				t.Errorf("unrelated decode error changed: got %v, want %v", err, originalErr)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged {
				t.Error("damaged record changed")
			}
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&n); err != nil {
				t.Fatal(err)
			}
			want := 0
			if tc.held {
				want = 1
			}
			if n != want {
				t.Errorf("hold count=%d want=%d", n, want)
			}
		})
	}
}

func TestProfileDamageRefusesNativeJournalArchive(t *testing.T) {
	s, _, j := recoveryFixture(t, true)
	defer s.Close()
	files := recoveryFiles(t, s)
	damaged := corruptProfile(t, s, j, `"Profile":null`)
	err := s.ArchiveJournal(j.ID, j.Revision, true)
	if err == nil || !strings.Contains(err.Error(), "saved output profile") {
		t.Errorf("expected profile refusal before journal archive: %v", err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged {
		t.Error("native journal archive rewrote damaged bytes")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE job=?", j.ID).Scan(&count); err != nil || count != 0 {
		t.Errorf("journal archive changed: count=%d err=%v", count, err)
	}
	if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("native journal action changed source, output or staged files")
	}
}
