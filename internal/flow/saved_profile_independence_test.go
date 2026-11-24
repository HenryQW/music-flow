package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestHeldNonIntegerProfileDoesNotBlockIndependentJournalRecovery(t *testing.T) {
	s, reopen, target := recoveryFixture(t, true)
	defer func() { s.Close() }()
	if _, _, blocked, err := s.JournalRecovery(target.ID); err != nil || blocked != nil {
		t.Fatalf("initial journal recovery: blocked=%v error=%v", blocked, err)
	}
	other := identityApprovalReview(t, s, "unrelated/track.flac", mbReleaseID, 1)
	other.State = "queued"
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	damaged := corruptProfile(t, s, other, `"Profile":"broken"`)
	pending := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID)
	files := recoveryFiles(t, s)
	s.Close()
	s = reopen()
	var hash string
	if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", other.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
		t.Fatalf("expected exact hold: %q %v", hash, err)
	}
	_, tags, blocked, err := s.JournalRecovery(target.ID)
	if err != nil || blocked != nil || len(tags) == 0 {
		t.Errorf("independent journal recovery: tags=%v blocked=%v error=%v", tags, blocked, err)
	}
	if err := s.checkOtherPublications(other.ID); err == nil {
		t.Error("publication ignored the independent pending journal")
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != damaged || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID) != pending || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("journal, source, output or damaged bytes changed")
	}
	if err := s.ArchiveJournal(target.ID, target.Revision, true); err != nil {
		t.Fatalf("archive independent journal: %v", err)
	}
	if got := savedRaw(t, s, "SELECT body FROM journal_archives WHERE job=?", target.ID); got != pending || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != damaged || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("archive did not retain the original journal, other job and files")
	}
}

func TestHeldNonIntegerProfileDoesNotBlockIndependentProviderObservations(t *testing.T) {
	s, _, first, second, wire := providerApplicationFixture(t)
	defer s.Close()
	second = albumTestSecondPublished(t, s, second)
	albumTestPriority(t, s)
	release := first.Release.ID
	datePage := observationPage(t, s, release)
	albumPage := albumTestPage(t, s, release)
	otherRelease := "12345678-1234-4234-8234-123456789abc"
	other := identityApprovalReview(t, s, "different/a.flac", otherRelease, 1)
	otherPeer := identityApprovalReview(t, s, "different/b.flac", otherRelease, 2)
	if err := s.Join([]int64{other.ID, otherPeer.ID}, revisions(other, otherPeer), true, "Different synthetic edition"); err != nil {
		t.Fatal(err)
	}
	other, otherPeer = jobAt(t, s, other.Source), jobAt(t, s, otherPeer.Source)
	if other.Release == nil || other.Release.ID == release {
		t.Fatal("expected separate release")
	}
	other.State = "queued"
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	damaged := corruptProfile(t, s, other, `"Profile":"broken"`)
	beforeOtherPeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", otherPeer.ID)
	beforeFirst := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
	beforeSecond := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID)
	source, err := os.ReadFile(filepath.Join(s.InputPath, first.Source))
	if err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(filepath.Join(s.OutputPath, first.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcessOne(context.Background()); err != nil {
		t.Fatalf("create hold: %v", err)
	}
	var hash string
	if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", other.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
		t.Fatalf("expected exact hold: %q %v", hash, err)
	}
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(wire), nil
	})
	if err := s.ObserveProviderDate(t.Context(), release, datePage.Token, true); err != nil {
		t.Errorf("independent DATE observation: %v", err)
	}
	if err := s.ObserveProviderAlbum(t.Context(), release, albumPage.Token, true); err != nil {
		t.Errorf("independent ALBUM observation: %v", err)
	}
	if calls != 2 {
		t.Errorf("provider calls = %d, want 2", calls)
	}
	afterDate, err := s.ProviderDate(release)
	if err != nil || afterDate.MembershipUnknown || afterDate.Attempt == nil || afterDate.Attempt.Observation == nil || afterDate.Attempt.Observation.Generation != 2 || len(afterDate.Attempt.History) != 1 || afterDate.Attempt.History[0].Response != wire {
		t.Errorf("DATE observation did not retain earlier evidence: %+v %v", afterDate.Attempt, err)
	}
	afterAlbum, err := s.ProviderAlbum(release)
	if err != nil || afterAlbum.Latest == nil || afterAlbum.Latest.Status != "observed" || string(afterAlbum.Latest.Response) != wire {
		t.Errorf("ALBUM observation was not retained: %+v %v", afterAlbum.Latest, err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != damaged || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", otherPeer.ID) != beforeOtherPeer || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) != beforeFirst || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID) != beforeSecond {
		t.Error("saved jobs changed")
	}
	if got, e := os.ReadFile(filepath.Join(s.InputPath, first.Source)); e != nil || !reflect.DeepEqual(got, source) {
		t.Errorf("source changed: %v", e)
	}
	if got, e := os.ReadFile(filepath.Join(s.OutputPath, first.Owned[0].Path)); e != nil || !reflect.DeepEqual(got, output) {
		t.Errorf("output changed: %v", e)
	}
}

func TestHeldProfileIndependenceRejectsAmbiguousEvidence(t *testing.T) {
	s, _, target, _, _ := providerApplicationFixture(t)
	defer s.Close()
	other := identityApprovalReview(t, s, "different/a.flac", "12345678-1234-4234-8234-123456789abc", 1)
	peer := identityApprovalReview(t, s, "different/b.flac", "12345678-1234-4234-8234-123456789abc", 2)
	if err := s.Join([]int64{other.ID, peer.ID}, revisions(other, peer), true, "Different edition"); err != nil {
		t.Fatal(err)
	}
	other = jobAt(t, s, other.Source)
	raw := corruptProfile(t, s, other, `"Profile":"broken"`)
	membership, err := json.Marshal(other.Release)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		body   func(string) string
		source string
		stale  bool
	}{
		{"wrong-id", func(v string) string {
			return strings.Replace(v, fmt.Sprintf(`"ID":%d`, other.ID), fmt.Sprintf(`"ID":%d`, other.ID+100), 1)
		}, "", false},
		{"wrong-source", func(v string) string { return v }, "different/wrong.flac", false},
		{"empty-source", func(v string) string {
			return strings.Replace(v, fmt.Sprintf(`"Source":%q`, other.Source), `"Source":""`, 1)
		}, "", false},
		{"duplicate-id", func(v string) string { return strings.TrimSuffix(v, "}") + fmt.Sprintf(`,"id":%d}`, other.ID) }, "", false},
		{"duplicate-source", func(v string) string { return strings.TrimSuffix(v, "}") + fmt.Sprintf(`,"source":%q}`, other.Source) }, "", false},
		{"duplicate-pending", func(v string) string { return strings.TrimSuffix(v, "}") + `,"pending":null}` }, "", false},
		{"duplicate-release", func(v string) string { return strings.TrimSuffix(v, "}") + `,"release":null}` }, "", false},
		{"unsupported-membership", func(v string) string {
			return strings.Replace(v, `"Release":`+string(membership), `"Release":{"ID":7,"Note":"other","At":"2026-01-01T00:00:00Z","Future":1}`, 1)
		}, "", false},
		{"invalid-pending", func(v string) string { return strings.Replace(v, `"Pending":null`, `"Pending":{"Directory":null}`, 1) }, "", false},
		{"invalid-attempt", func(v string) string {
			return strings.Replace(v, fmt.Sprintf(`"Attempt":%d`, other.Attempt), `"Attempt":"broken"`, 1)
		}, "", false},
		{"unknown-state", func(v string) string { return strings.Replace(v, `"State":"review"`, `"State":"future-active"`, 1) }, "", false},
		{"null-state", func(v string) string { return strings.Replace(v, `"State":"review"`, `"State":null`, 1) }, "", false},
		{"missing-state", func(v string) string { return strings.Replace(v, `"State":"review",`, "", 1) }, "", false},
		{"unsafe-key", func(v string) string { return strings.TrimSuffix(v, "}") + `,"extra":{"x\u0000y":1}}` }, "", false},
		{"stale-hold", func(v string) string { return v }, "", true},
		{"missing-hold", func(v string) string { return v }, "", false},
		{"invalid-hold-cause", func(v string) string { return v }, "", false},
	}
	beforeTarget := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body(raw)
			if body == raw && tc.source == "" && !tc.stale && tc.name != "missing-hold" && tc.name != "invalid-hold-cause" {
				t.Fatal("test did not change the saved body")
			}
			source := other.Source
			if tc.source != "" || tc.name == "empty-source" {
				source = tc.source
			}
			hash := editionBodyDigest(body)
			if tc.stale {
				hash = editionBodyDigest(body + " ")
			}
			if _, err := s.db.Exec("UPDATE jobs SET source=?,body=? WHERE id=?", source, body, other.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("DELETE FROM edition_capacity_holds WHERE job=?", other.ID); err != nil {
				t.Fatal(err)
			}
			if tc.name != "missing-hold" {
				cause := "prior held evidence"
				if tc.name == "invalid-hold-cause" {
					cause = strings.Repeat("x", 3013)
				}
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", other.ID, hash, cause); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.checkRecoveryActiveJobs(); err == nil {
				t.Error("recovery accepted ambiguous evidence")
			}
			if _, _, err := s.dateSnapshot(context.Background(), target.Release.ID, false); err == nil {
				t.Error("release scan accepted ambiguous evidence")
			}
			if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID); got != body || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID) != beforeTarget {
				t.Error("saved evidence changed")
			}
		})
	}
}

func TestHeldProfileJournalRecoveryChecksOtherPendingDirectory(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprint(same), func(t *testing.T) {
			s, _, target := recoveryFixture(t, true)
			defer s.Close()
			other := identityApprovalReview(t, s, "unrelated/track.flac", mbReleaseID, 1)
			dir := ".staging/other-journal"
			if same {
				dir = target.Pending.Directory
			} else {
				if err := os.MkdirAll(filepath.Join(s.OutputPath, dir), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(s.OutputPath, dir, "retained"), []byte("synthetic journal"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			other.Pending = &Journal{Directory: dir}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			body := corruptProfile(t, s, other, `"Profile":"broken"`)
			if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", other.ID, editionBodyDigest(body), "prior held evidence"); err != nil {
				t.Fatal(err)
			}
			before := recoveryFiles(t, s)
			_, _, blocked, err := s.JournalRecovery(target.ID)
			if err != nil || (blocked != nil) != same {
				t.Errorf("recovery: blocked=%v err=%v", blocked, err)
			}
			archiveErr := s.ArchiveJournal(target.ID, target.Revision, true)
			if (archiveErr != nil) != same {
				t.Errorf("archive: same=%t err=%v", same, archiveErr)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != body || !reflect.DeepEqual(before, recoveryFiles(t, s)) {
				t.Error("journal evidence changed")
			}
		})
	}
}

func TestHeldProfileStillBlocksItsOwnReleaseAndActiveRecovery(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	j.State = "active"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	body := corruptProfile(t, s, j, `"Profile":"broken"`)
	if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(body), "prior held evidence"); err != nil {
		t.Fatal(err)
	}
	if err := s.checkRecoveryActiveJobs(); err == nil {
		t.Error("active held job was omitted from recovery safety")
	}
	if _, _, err := s.dateSnapshot(context.Background(), j.Release.ID, false); err == nil {
		t.Error("held member was omitted from its own release")
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != body {
		t.Error("held member changed")
	}
}
