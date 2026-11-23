package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNonIntegerProfilePreservedThroughRestartAndQueue(t *testing.T) {
	for _, tc := range []struct{ name, field string }{
		{"string", `"Profile":"broken"`}, {"fraction", `"Profile":1.5`}, {"object", `"Profile":{}`}, {"alias", `"profile":"broken"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen, j, peer, _ := providerApplicationFixture(t)
			defer func() { s.Close() }()
			j.State = "active"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			damaged := corruptProfile(t, s, j, tc.field)
			peerRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
			observation := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
			historyQuery := "SELECT json_group_array(json_object('id',id,'at',at,'attempt',attempt,'state',state,'message',message,'profile',profile,'source',source,'outputs',outputs)) FROM history WHERE job=?"
			history := savedRaw(t, s, historyQuery, j.ID)
			source, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			if err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			for restart := 0; restart < 2; restart++ {
				if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != damaged {
					t.Error("damaged body changed")
				}
				var hash string
				if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
					t.Errorf("hold=%s error=%v", hash, err)
				}
				if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != peerRaw || savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != observation {
					t.Error("peer or observation changed")
				}
				if savedRaw(t, s, historyQuery, j.ID) != history {
					t.Error("hold changed or fabricated history")
				}
				if restart == 0 {
					s.Close()
					s = reopen()
				}
			}
			srcAfter, e1 := os.ReadFile(filepath.Join(s.InputPath, j.Source))
			outAfter, e2 := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if e1 != nil || e2 != nil || string(srcAfter) != string(source) || string(outAfter) != string(output) {
				t.Errorf("source or output changed: %v %v", e1, e2)
			}
		})
	}
}

func TestNonIntegerProfileDoesNotStopIndependentQueue(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	ready := profileReadyJob(t, s)
	damaged := corruptProfile(t, s, j, `"Profile":"broken"`)
	if _, err := s.ProcessOne(context.Background()); err != nil {
		t.Fatalf("worker stopped on isolated profile: %v", err)
	}
	got, err := s.Get(ready.ID)
	if err != nil || got.State != "published" || len(got.Owned) == 0 {
		t.Fatalf("independent job=%s error=%v", got.State, err)
	}
	if info, err := os.Stat(filepath.Join(s.OutputPath, got.Owned[0].Path)); err != nil || info.Size() == 0 {
		t.Errorf("published output missing: %v", err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged {
		t.Error("damaged body changed")
	}
	var hash string
	if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
		t.Errorf("exact hold missing: %s %v", hash, err)
	}
}

func TestNonIntegerProfileDoesNotMaskOtherDamage(t *testing.T) {
	cases := []struct {
		name      string
		change    func(string, Job) string
		rowSource bool
		want      string
	}{
		{"wrong-id", func(raw string, j Job) string {
			return strings.Replace(raw, fmt.Sprintf(`"ID":%d`, j.ID), fmt.Sprintf(`"ID":%d`, j.ID+99), 1)
		}, false, "identifier"},
		{"duplicate-id", func(raw string, j Job) string { return strings.TrimSuffix(raw, "}") + fmt.Sprintf(`,"id":%d}`, j.ID) }, false, "duplicate"},
		{"wrong-source", func(raw string, _ Job) string { return raw }, true, "source"},
		{"duplicate-source", func(raw string, j Job) string {
			return strings.TrimSuffix(raw, "}") + fmt.Sprintf(`,"source":%q}`, j.Source)
		}, false, "duplicate"},
		{"duplicate-pending", func(raw string, _ Job) string { return strings.TrimSuffix(raw, "}") + `,"pending":null}` }, false, "duplicate"},
		{"duplicate-profile", func(raw string, _ Job) string { return strings.TrimSuffix(raw, "}") + `,"profile":0}` }, false, "duplicate"},
		{"duplicate-attempt", func(raw string, _ Job) string { return strings.TrimSuffix(raw, "}") + `,"attempt":0}` }, false, "duplicate"},
		{"invalid-attempt", func(raw string, j Job) string {
			return strings.Replace(raw, fmt.Sprintf(`"Attempt":%d`, j.Attempt), `"Attempt":"broken"`, 1)
		}, false, "Attempt"},
		{"invalid-recording", func(raw string, j Job) string {
			if j.RecordingSearch == nil {
				return strings.TrimSuffix(raw, "}") + `,"RecordingSearch":"broken"}`
			}
			value, _ := json.Marshal(j.RecordingSearch)
			return strings.Replace(raw, `"RecordingSearch":`+string(value), `"RecordingSearch":"broken"`, 1)
		}, false, "RecordingSearch"},
		{"unsafe-key", func(raw string, _ Job) string { return strings.TrimSuffix(raw, "}") + `,"\u0000hidden":1}` }, false, "unsafe"},
		{"unsafe-nested-key", func(raw string, _ Job) string {
			return strings.TrimSuffix(raw, "}") + `,"Other":{"unsafe\u0000key":1}}`
		}, false, "unsafe"},
		{"invalid-unicode", func(raw string, _ Job) string { return strings.TrimSuffix(raw, "}") + `,"other":"\ud800"}` }, false, "Profile"},
	}
	for _, tc := range cases {
		for _, existing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/held=%t", tc.name, existing), func(t *testing.T) {
				s, _, j, peer, _ := providerApplicationFixture(t)
				defer s.Close()
				if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				raw := corruptProfile(t, s, j, `"Profile":"broken"`)
				damaged := tc.change(raw, j)
				if !tc.rowSource && damaged == raw {
					t.Fatal("test did not add damage")
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", damaged, j.ID); err != nil {
					t.Fatal(err)
				}
				if tc.rowSource {
					if _, err := s.db.Exec("UPDATE jobs SET source=? WHERE id=?", "other.flac", j.ID); err != nil {
						t.Fatal(err)
					}
				}
				if existing {
					if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", j.ID, editionBodyDigest(damaged), "prior evidence"); err != nil {
						t.Fatal(err)
					}
				}
				if existing {
					if err := s.checkOtherPublications(peer.ID); err == nil {
						t.Error("publication accepted unsafe held evidence")
					}
				}
				beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
				_, err := s.ProcessOne(context.Background())
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("expected %q failure, got %v", tc.want, err)
				}
				if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != beforePeer {
					t.Error("job evidence changed")
				}
				var count int
				if err := s.db.QueryRow("SELECT count(*) FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if count != map[bool]int{false: 0, true: 1}[existing] {
					t.Errorf("hold count=%d", count)
				}
			})
		}
	}
}

func TestNonIntegerProfilePendingJournalBlocksPublication(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.Pending = &Journal{Directory: ".staging/profile-diagnostic-retained"}
	dir := filepath.Join(s.OutputPath, j.Pending.Directory)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(dir, "journal-evidence")
	if err := os.WriteFile(journal, []byte("retained"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	ready := profileReadyJob(t, s)
	readyTarget := filepath.Join(s.OutputPath, "library", strings.TrimSuffix(ready.Source, filepath.Ext(ready.Source))+"."+Profiles[ready.Profile].Format)
	if _, err := os.Lstat(readyTarget); !os.IsNotExist(err) {
		t.Fatalf("unexpected independent output: %v", err)
	}
	beforeOutput, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	if strings.Count(raw, `"Pending":`) != 1 {
		t.Fatal("pending field missing")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Replace(raw, `"Pending":`, `"pending":`, 1), j.ID); err != nil {
		t.Fatal(err)
	}
	damaged := corruptProfile(t, s, j, `"Profile":"broken"`)
	if ran, err := s.ProcessOne(context.Background()); err != nil || !ran {
		t.Fatalf("worker ran=%t error=%v", ran, err)
	}
	got, err := s.Get(ready.ID)
	if err != nil || got.State != "held" || len(got.Owned) != 0 || !strings.Contains(got.Message, "journal") {
		t.Fatalf("pending journal did not block publication: %+v %v", got, err)
	}
	if got, err := os.Lstat(readyTarget); !os.IsNotExist(err) {
		t.Errorf("independent output appeared despite pending journal: %v %v", got, err)
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged {
		t.Error("journal record changed")
	}
	if b, err := os.ReadFile(journal); err != nil || string(b) != "retained" {
		t.Errorf("journal changed: %q %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(s.OutputPath, j.Owned[0].Path)); err != nil || !bytes.Equal(b, beforeOutput) {
		t.Errorf("output changed: %v", err)
	}
}

func TestNonIntegerProfileRejectsZeroIDWithDuplicateJournal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	raw := `{"ID":0,"Source":"zero.flac","Profile":"broken","Pending":null,"pending":null}`
	if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", 0, "zero.flac", raw); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcessOne(context.Background()); err == nil {
		t.Error("zero identifier bypassed the duplicate journal guard")
	}
	if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", 0) != raw {
		t.Error("zero-ID evidence changed")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM edition_capacity_holds WHERE job=0").Scan(&count); err != nil || count != 0 {
		t.Errorf("unexpected hold: count=%d error=%v", count, err)
	}
}
