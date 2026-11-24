package flow

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func retainedProfileTestJournal(t *testing.T, s *Store) (Job, string, []byte) {
	t.Helper()
	other := Job{Source: "unrelated-pending.flac", SourceHash: digestText("unrelated"), State: "held", Proposed: metadata(), Pending: &Journal{Directory: ".staging/unrelated-retained"}}
	dir := filepath.Join(s.OutputPath, other.Pending.Directory)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "retained")
	content := []byte("synthetic held journal evidence")
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	return other, path, content
}

func TestProviderDateSavedProfileSafety(t *testing.T) {
	cases := []struct{ name, replacement string }{
		{"null", `"Profile":null`},
		{"negative", `"Profile":-1`},
		{"too-large", fmt.Sprintf(`"Profile":%d`, len(Profiles))},
		{"alias", `"profile":0`},
		{"duplicate", `"Profile":0,"Profile":1`},
	}
	for _, tc := range cases {
		for _, stage := range []string{"request", "preview", "apply"} {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				s, _, j, peer, wire := providerApplicationFixture(t)
				defer s.Close()
				release := j.Release.ID
				other, journalPath, journalContent := retainedProfileTestJournal(t, s)
				beforeOther := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID)
				calls := 0
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return recordingSearchResponse(wire), nil })
				var preview int64
				if stage == "apply" {
					var err error
					preview, err = s.PreviewProviderDate(release, 1)
					if err != nil {
						t.Fatal(err)
					}
				}
				raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
				field := fmt.Sprintf(`"Profile":%d`, j.Profile)
				if strings.Count(raw, field) != 1 {
					t.Fatal("missing unique saved profile")
				}
				damaged := strings.Replace(raw, field, tc.replacement, 1)
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", damaged, j.ID); err != nil {
					t.Fatal(err)
				}
				beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
				beforeObservation := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)
				queued := maps.Clone(s.queued)
				var beforePreview string
				if stage == "apply" {
					beforePreview = savedRaw(t, s, "SELECT body FROM release_date_application_previews WHERE id=?", preview)
				}
				sourcePath := filepath.Join(s.InputPath, j.Source)
				outputPath := filepath.Join(s.OutputPath, j.Owned[0].Path)
				source, err := os.ReadFile(sourcePath)
				if err != nil {
					t.Fatal(err)
				}
				output, err := os.ReadFile(outputPath)
				if err != nil {
					t.Fatal(err)
				}
				var operationErr error
				switch stage {
				case "request":
					p, err := s.ProviderDate(release)
					if err != nil {
						operationErr = err
					} else {
						operationErr = s.ObserveProviderDate(t.Context(), release, p.Token, true)
					}
					if operationErr == nil {
						p, e := s.ProviderDate(release)
						if e == nil {
							var n int64
							n, e = s.PreviewProviderDate(release, p.Attempt.Observation.Generation)
							if e == nil {
								e = s.ApplyProviderDate(release, n, true)
							}
						}
						got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
						t.Errorf("unsafe observation accepted; preview/application error=%v; job rewritten=%v; queued=%v", e, got != damaged, strings.Contains(got, `"State":"queued"`))
					}
				case "preview":
					_, operationErr = s.PreviewProviderDate(release, 1)
				case "apply":
					operationErr = s.ApplyProviderDate(release, preview, true)
				}
				if operationErr == nil {
					t.Error("corrupt profile accepted")
				}
				if calls != 0 {
					t.Errorf("provider called %d times", calls)
				}
				if got := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); got != damaged {
					t.Error("damaged job bytes changed")
				}
				if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != beforePeer || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != beforeOther || savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release) != beforeObservation {
					t.Error("peer, unrelated pending journal, or prior observation changed")
				}
				if journal, err := os.ReadFile(journalPath); err != nil || !bytes.Equal(journal, journalContent) || !maps.Equal(queued, s.queued) {
					t.Errorf("journal file or queue projection changed: %v", err)
				}
				if stage == "apply" && savedRaw(t, s, "SELECT body FROM release_date_application_previews WHERE id=?", preview) != beforePreview {
					t.Error("prior preview changed")
				}
				var decisions int
				if err := s.db.QueryRow("SELECT count(*) FROM release_date_applications WHERE release=?", release).Scan(&decisions); err != nil || decisions != 0 {
					t.Errorf("application count=%d err=%v", decisions, err)
				}
				afterSource, e1 := os.ReadFile(sourcePath)
				afterOutput, e2 := os.ReadFile(outputPath)
				if e1 != nil || e2 != nil || !bytes.Equal(source, afterSource) || !bytes.Equal(output, afterOutput) {
					t.Errorf("source or output changed: %v %v", e1, e2)
				}
			})
		}
	}
}

func TestProviderDateAcceptsSavedProfileControls(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile int
		absent  bool
	}{{"zero", 0, false}, {"last", len(Profiles) - 1, false}, {"legacy-absent", 0, true}} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, j, _, wire := providerApplicationFixture(t)
			defer s.Close()
			raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			field := fmt.Sprintf(`"Profile":%d,`, j.Profile)
			if strings.Count(raw, field) != 1 {
				t.Fatal("missing unique profile")
			}
			replacement := fmt.Sprintf(`"Profile":%d,`, tc.profile)
			if tc.absent {
				replacement = ""
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Replace(raw, field, replacement, 1), j.ID); err != nil {
				t.Fatal(err)
			}
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
			p := observationPage(t, s, j.Release.ID)
			if err := s.ObserveProviderDate(t.Context(), j.Release.ID, p.Token, true); err != nil {
				t.Fatal(err)
			}
			p = observationPage(t, s, j.Release.ID)
			n, err := s.PreviewProviderDate(j.Release.ID, p.Attempt.Observation.Generation)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ApplyProviderDate(j.Release.ID, n, true); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.State != "queued" || got.Profile != tc.profile {
				t.Fatalf("state=%s profile=%d", got.State, got.Profile)
			}
		})
	}
}

func TestQueuedSavedProfileFailsClosed(t *testing.T) {
	for _, tc := range []struct{ name, replacement string }{
		{"null", `"Profile":null`},
		{"negative", `"Profile":-1`},
		{"too-large", fmt.Sprintf(`"Profile":%d`, len(Profiles))},
		{"alias", `"profile":0`},
		{"duplicate", `"Profile":0,"PROFILE":0`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, j, peer, _ := providerApplicationFixture(t)
			defer s.Close()
			n, err := s.PreviewProviderDate(j.Release.ID, 1)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.ApplyProviderDate(j.Release.ID, n, true); err != nil {
				t.Fatal(err)
			}
			raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			field := fmt.Sprintf(`"Profile":%d`, j.Profile)
			if strings.Count(raw, field) != 1 {
				t.Fatal("missing unique profile")
			}
			damaged := strings.Replace(raw, field, tc.replacement, 1)
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", damaged, j.ID); err != nil {
				t.Fatal(err)
			}
			other, journalPath, journalContent := retainedProfileTestJournal(t, s)
			beforeOther := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID)
			beforePeer := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
			beforeObservation := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID)
			beforeDecision := savedRaw(t, s, "SELECT body FROM release_date_applications WHERE release=?", j.Release.ID)
			var beforeHistory int
			if err = s.db.QueryRow("SELECT count(*) FROM history").Scan(&beforeHistory); err != nil {
				t.Fatal(err)
			}
			sourcePath := filepath.Join(s.InputPath, j.Source)
			outputPath := filepath.Join(s.OutputPath, j.Owned[0].Path)
			source, err := os.ReadFile(sourcePath)
			if err != nil {
				t.Fatal(err)
			}
			output, err := os.ReadFile(outputPath)
			if err != nil {
				t.Fatal(err)
			}
			var panicValue any
			func() { defer func() { panicValue = recover() }(); _, err = s.ProcessOne(context.Background()) }()
			if panicValue != nil {
				t.Errorf("worker panicked: %v", panicValue)
			}
			if err != nil {
				t.Errorf("could not isolate damaged profile: %v", err)
			}
			var hash string
			if err := s.db.QueryRow("SELECT body_hash FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&hash); err != nil || hash != editionBodyDigest(damaged) {
				t.Errorf("no exact saved profile hold: %q %v", hash, err)
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged {
				t.Error("worker rewrote damaged job")
			}
			if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != beforePeer || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", other.ID) != beforeOther || savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", j.Release.ID) != beforeObservation || savedRaw(t, s, "SELECT body FROM release_date_applications WHERE release=?", j.Release.ID) != beforeDecision {
				t.Error("worker changed unrelated evidence")
			}
			if journal, err := os.ReadFile(journalPath); err != nil || !bytes.Equal(journal, journalContent) {
				t.Errorf("worker changed held journal file: %v", err)
			}
			var afterHistory int
			if err = s.db.QueryRow("SELECT count(*) FROM history").Scan(&afterHistory); err != nil || afterHistory != beforeHistory+1 {
				t.Errorf("expected one hold history event: %v", err)
			}
			if _, stillQueued := s.queued[j.ID]; stillQueued {
				t.Error("held job remains queued")
			}
			afterSource, e1 := os.ReadFile(sourcePath)
			afterOutput, e2 := os.ReadFile(outputPath)
			if e1 != nil || e2 != nil || !bytes.Equal(source, afterSource) || !bytes.Equal(output, afterOutput) {
				t.Errorf("source or output changed: %v %v", e1, e2)
			}
		})
	}
}

func TestQueuedLegacyAbsentProfileProcesses(t *testing.T) {
	s, _, j, _, _ := providerApplicationFixture(t)
	defer s.Close()
	n, err := s.PreviewProviderDate(j.Release.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyProviderDate(j.Release.ID, n, true); err != nil {
		t.Fatal(err)
	}
	raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	field := fmt.Sprintf(`"Profile":%d,`, j.Profile)
	if strings.Count(raw, field) != 1 {
		t.Fatal("missing unique profile")
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Replace(raw, field, "", 1), j.ID); err != nil {
		t.Fatal(err)
	}
	processed, err := s.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("legacy job did not process: processed=%v err=%v", processed, err)
	}
	got := jobAt(t, s, j.Source)
	if got.State != "published" || got.Profile != 0 {
		t.Fatalf("state=%s profile=%d message=%s", got.State, got.Profile, got.Message)
	}
}
