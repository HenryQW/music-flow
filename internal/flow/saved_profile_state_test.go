package flow

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// linkPair uses synthetic source and output bytes and creates a real Link.
func linkedReplacedJob(t *testing.T, s *Store) Job {
	t.Helper()
	incoming, old := linkPair(t, s)
	// The independent link is outside the release used by these tests.
	old.Release, old.Correction = nil, nil
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if err := s.Link(incoming.ID, incoming.Revision, old.ID, old.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if old.State != "replaced" || old.ReplacedBy != incoming.ID {
		t.Fatalf("link did not replace source: %+v", old)
	}
	return old
}

func holdDamagedStateProfile(t *testing.T, s *Store, j Job, profile string, alter func(string) string) string {
	t.Helper()
	body := corruptProfile(t, s, j, profile)
	if alter != nil {
		changed := alter(body)
		if changed == body {
			t.Fatal("state mutation did not change body")
		}
		body = changed
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", body, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.initializeQueue(); err != nil {
		t.Fatalf("create hold from saved jobs: %v", err)
	}
	var hash string
	if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(body) {
		t.Fatalf("hold does not match saved bytes: %q %v", hash, err)
	}
	return body
}

func TestReplacedHeldProfileAllowsIndependentJournalRecovery(t *testing.T) {
	s, _, target := recoveryFixture(t, true)
	defer s.Close()
	old := linkedReplacedJob(t, s)
	body := holdDamagedStateProfile(t, s, old, `"Profile":"broken"`, nil)
	pending := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID)
	files := recoveryFiles(t, s)
	_, _, blocked, err := s.JournalRecovery(target.ID)
	if err != nil || blocked != nil {
		t.Errorf("independent journal preview: blocked=%v err=%v", blocked, err)
	}
	if err := s.ArchiveJournal(target.ID, target.Revision, true); err != nil {
		t.Errorf("independent archive: %v", err)
	} else if got := savedRaw(t, s, "SELECT body FROM journal_archives WHERE job=?", target.ID); got != pending {
		t.Error("archive did not retain exact target bytes")
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID) != body || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("held body or files changed")
	}
}

func TestReplacedHeldProfileAllowsIndependentProviderObservations(t *testing.T) {
	s, _, first, second, wire := providerApplicationFixture(t)
	defer s.Close()
	second = albumTestSecondPublished(t, s, second)
	albumTestPriority(t, s)
	release := first.Release.ID
	datePage := observationPage(t, s, release)
	albumPage := albumTestPage(t, s, release)
	old := linkedReplacedJob(t, s)
	body := holdDamagedStateProfile(t, s, old, `"Profile":"broken"`, nil)
	firstRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
	secondRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID)
	files := recoveryFiles(t, s)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(wire), nil
	})
	if err := s.ObserveProviderDate(t.Context(), release, datePage.Token, true); err != nil {
		t.Errorf("independent DATE: %v", err)
	}
	if err := s.ObserveProviderAlbum(t.Context(), release, albumPage.Token, true); err != nil {
		t.Errorf("independent ALBUM: %v", err)
	}
	if calls != 2 {
		t.Errorf("provider calls = %d, want 2", calls)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID) != body || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) != firstRaw || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID) != secondRaw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("held body, release jobs or files changed")
	}
}

func TestHeldNullProfileAmbiguousStateBlocksJournalArchive(t *testing.T) {
	cases := []struct {
		name, profile, replacement string
	}{
		{"null", `"Profile":null`, `"State":null`},
		{"duplicate-active-first", `"Profile":null`, `"State":"active","state":"held"`},
		{"duplicate-active-last", `"Profile":null`, `"state":"active","State":"held"`},
		{"alias", `"Profile":null`, `"state":"held"`},
		{"unknown", `"Profile":null`, `"State":"future-active"`},
		{"missing", `"Profile":null`, ""},
		{"active", `"Profile":null`, `"State":"active"`},
		{"out-of-range-null-state", `"Profile":999`, `"State":null`},
		{"alias-profile-duplicate-state", `"profile":0`, `"State":"active","state":"held"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, target := recoveryFixture(t, true)
			defer s.Close()
			other := identityApprovalReview(t, s, "unrelated/track.flac", mbReleaseID, 1)
			body := holdDamagedStateProfile(t, s, other, tc.profile, func(v string) string {
				if tc.name == "missing" {
					return strings.Replace(v, `"State":"review",`, "", 1)
				}
				return strings.Replace(v, `"State":"review"`, tc.replacement, 1)
			})
			pending := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID)
			files := recoveryFiles(t, s)
			_, _, blocked, err := s.JournalRecovery(target.ID)
			if blocked == nil && err == nil {
				t.Error("journal preview accepted unsafe held state")
			}
			if err := s.ArchiveJournal(target.ID, target.Revision, true); err == nil {
				t.Error("archive accepted unsafe held state")
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != body || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID) != pending || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Error("refused recovery changed saved or file evidence")
			}
		})
	}
}

func TestHeldNullProfileValidStateAllowsIndependentArchive(t *testing.T) {
	s, _, target := recoveryFixture(t, true)
	defer s.Close()
	other := identityApprovalReview(t, s, "unrelated/track.flac", mbReleaseID, 1)
	body := holdDamagedStateProfile(t, s, other, `"Profile":null`, nil)
	pending := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID)
	files := recoveryFiles(t, s)
	if _, _, blocked, err := s.JournalRecovery(target.ID); err != nil || blocked != nil {
		t.Fatalf("valid held state blocked preview: blocked=%v err=%v", blocked, err)
	}
	if err := s.ArchiveJournal(target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != body || savedRaw(t, s, "SELECT body FROM journal_archives WHERE job=?", target.ID) != pending || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("archive changed held body or retained files")
	}
}

func TestReplacedHeldProfileStillBlocksConflictingJournal(t *testing.T) {
	s, _, target := recoveryFixture(t, true)
	defer s.Close()
	old := linkedReplacedJob(t, s)
	old.Pending = &Journal{Directory: target.Pending.Directory}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	body := holdDamagedStateProfile(t, s, old, `"Profile":"broken"`, nil)
	pending := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID)
	files := recoveryFiles(t, s)
	if _, _, blocked, err := s.JournalRecovery(target.ID); err == nil && blocked == nil {
		t.Error("conflicting pending journal did not block preview")
	}
	if err := s.ArchiveJournal(target.ID, target.Revision, true); err == nil {
		t.Error("conflicting pending journal did not block archive")
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", old.ID) != body || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", target.ID) != pending || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Error("conflicting journal check changed saved or file evidence")
	}
}
