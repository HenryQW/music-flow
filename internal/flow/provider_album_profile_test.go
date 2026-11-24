package flow

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderAlbumRejectsCorruptSavedProfile(t *testing.T) {
	cases := []struct {
		name, replacement string
		stages            []string
	}{
		{"null", `"Profile":null`, []string{"request", "preview", "apply"}},
		{"negative", `"Profile":-1`, []string{"request", "preview", "apply"}},
		{"too-large", fmt.Sprintf(`"Profile":%d`, len(Profiles)), []string{"request", "preview", "apply"}},
		{"duplicate", `"Profile":0,"Profile":1`, []string{"request"}},
		{"alias", `"profile":0`, []string{"request"}},
		{"type", `"Profile":"0"`, []string{"request"}},
	}
	for _, tc := range cases {
		for _, stage := range tc.stages {
			t.Run(tc.name+"/"+stage, func(t *testing.T) {
				s, _, j, peer, wire := providerApplicationFixture(t)
				defer s.Close()
				albumTestPriority(t, s)
				release := j.Release.ID
				calls := 0
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return recordingSearchResponse(wire), nil })
				var preview int64
				if stage != "request" {
					p := albumTestPage(t, s, release)
					if err := s.ObserveProviderAlbum(t.Context(), release, p.Token, true); err != nil {
						t.Fatal(err)
					}
					if stage == "apply" {
						p = albumTestPage(t, s, release)
						var err error
						preview, err = s.PreviewProviderAlbum(release, p.Latest.Number, "Original sleeve", "Release is not mixed", true, true)
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
				field := fmt.Sprintf(`"Profile":%d`, j.Profile)
				if strings.Count(raw, field) != 1 {
					t.Fatalf("expected one profile field %s", field)
				}
				damaged := strings.Replace(raw, field, tc.replacement, 1)
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", damaged, j.ID); err != nil {
					t.Fatal(err)
				}
				peerRaw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
				dateRaw := savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release)
				var observationRaw, previewRaw string
				if stage != "request" {
					observationRaw = savedRaw(t, s, "SELECT body FROM release_album_observations WHERE release=?", release)
				}
				if stage == "apply" {
					previewRaw = savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", preview)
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
				var observationsBefore, previewsBefore int
				if err := s.db.QueryRow("SELECT count(*) FROM release_album_observations WHERE release=?", release).Scan(&observationsBefore); err != nil {
					t.Fatal(err)
				}
				if err := s.db.QueryRow("SELECT count(*) FROM release_album_previews WHERE release=?", release).Scan(&previewsBefore); err != nil {
					t.Fatal(err)
				}
				callsBefore := calls
				var operationErr error
				switch stage {
				case "request":
					p := albumTestPage(t, s, release)
					operationErr = s.ObserveProviderAlbum(t.Context(), release, p.Token, true)
					// Continue an unexpectedly accepted observation to demonstrate queueing.
					if operationErr == nil {
						p = albumTestPage(t, s, release)
						n, e := s.PreviewProviderAlbum(release, p.Latest.Number, "Original sleeve", "Release is not mixed", true, true)
						if e == nil {
							e = s.ApplyProviderAlbum(release, n, true)
						}
						got := jobAt(t, s, j.Source)
						t.Errorf("unsafe request accepted; subsequent preview/application error: %v; job state=%s profile=%d", e, got.State, got.Profile)
					}
				case "preview":
					p := albumTestPage(t, s, release)
					_, operationErr = s.PreviewProviderAlbum(release, p.Latest.Number, "Original sleeve", "Release is not mixed", true, true)
				case "apply":
					operationErr = s.ApplyProviderAlbum(release, preview, true)
				}
				if operationErr == nil {
					t.Error("corrupt profile accepted")
				}
				if stage == "request" && calls != callsBefore {
					t.Error("provider called with corrupt profile")
				}
				if savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) != damaged || savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) != peerRaw {
					t.Error("saved job bytes changed")
				}
				if savedRaw(t, s, "SELECT body FROM release_date_observations WHERE release=?", release) != dateRaw {
					t.Error("existing date observation changed")
				}
				if stage != "request" && savedRaw(t, s, "SELECT body FROM release_album_observations WHERE release=?", release) != observationRaw {
					t.Error("album observation changed")
				}
				if stage == "apply" && savedRaw(t, s, "SELECT body FROM release_album_previews WHERE id=?", preview) != previewRaw {
					t.Error("album preview changed")
				}
				var observationsAfter, previewsAfter int
				if err := s.db.QueryRow("SELECT count(*) FROM release_album_observations WHERE release=?", release).Scan(&observationsAfter); err != nil || observationsAfter != observationsBefore {
					t.Errorf("observation count changed: %d to %d, %v", observationsBefore, observationsAfter, err)
				}
				if err := s.db.QueryRow("SELECT count(*) FROM release_album_previews WHERE release=?", release).Scan(&previewsAfter); err != nil || previewsAfter != previewsBefore {
					t.Errorf("preview count changed: %d to %d, %v", previewsBefore, previewsAfter, err)
				}
				var applications int
				if err := s.db.QueryRow("SELECT count(*) FROM release_album_applications WHERE release=?", release).Scan(&applications); err != nil || applications != 0 {
					t.Errorf("unsafe application saved: %d, %v", applications, err)
				}
				afterSource, sourceErr := os.ReadFile(sourcePath)
				afterOutput, outputErr := os.ReadFile(outputPath)
				if sourceErr != nil || outputErr != nil || !bytes.Equal(source, afterSource) || !bytes.Equal(output, afterOutput) {
					t.Errorf("source or output changed: %v %v", sourceErr, outputErr)
				}
			})
		}
	}
}

func TestProviderAlbumAcceptsValidSavedProfile(t *testing.T) {
	for _, tc := range []struct {
		name    string
		profile int
		absent  bool
	}{
		{"zero", 0, false}, {"last", len(Profiles) - 1, false}, {"legacy-absent", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, j, _, wire := providerApplicationFixture(t)
			defer s.Close()
			albumTestPriority(t, s)
			raw := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			field := fmt.Sprintf(`"Profile":%d,`, j.Profile)
			if strings.Count(raw, field) != 1 {
				t.Fatal("missing saved profile field")
			}
			replacement := fmt.Sprintf(`"Profile":%d,`, tc.profile)
			if tc.absent {
				replacement = ""
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", strings.Replace(raw, field, replacement, 1), j.ID); err != nil {
				t.Fatal(err)
			}
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
			p := albumTestPage(t, s, j.Release.ID)
			if err := s.ObserveProviderAlbum(t.Context(), j.Release.ID, p.Token, true); err != nil {
				t.Fatal(err)
			}
			p = albumTestPage(t, s, j.Release.ID)
			n, err := s.PreviewProviderAlbum(j.Release.ID, p.Latest.Number, "Original sleeve", "Release is not mixed", true, true)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.ApplyProviderAlbum(j.Release.ID, n, true); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.State != "queued" || got.Profile != tc.profile {
				t.Fatalf("wrong queued profile: %s %d", got.State, got.Profile)
			}
		})
	}
}
