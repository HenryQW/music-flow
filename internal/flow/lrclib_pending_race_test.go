package flow

import (
	"database/sql"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestLRCLIBPendingPermissionChanges(t *testing.T) {
	for _, published := range []bool{false, true} {
		for _, phase := range []string{"dispatch", "response", "save"} {
			for _, changeKind := range []string{"permission", "evidence", "remove"} {
				t.Run(fmt.Sprintf("published=%t/%s/%s", published, phase, changeKind), func(t *testing.T) {
					var s *Store
					var j Job
					if published {
						s, j, _, _ = publishedLRCLIBFixture(t)
					} else {
						s, _ = testStore(t)
						t.Cleanup(s.Close)
						j = recordingSearchJob(t, s)
						j.LRCLIBSearch = &LRCLIBSearch{Source: j.Source, SourceHash: j.SourceHash, Number: 1, Status: "results", Title: "Synthetic", Artist: "Artist", Results: []LRCLIBResult{lanternResult}, ResultTitle: "Synthetic", ResultArtist: "Artist", ResultAt: time.Now().UTC(), ResultRevision: j.Revision}
						if err := s.save(&j); err != nil {
							t.Fatal(err)
						}
						s.LRCLIB.interval = 0
						s.LRCLIB.client = lrclibFixtureClient(lrclibFixtures)
					}
					path := "$.LRCLIBLyrics.Basis"
					if published {
						path = "$.PublishedLRCLIB.Status"
					}
					if changeKind == "evidence" {
						path = "$.LRCLIBLyrics.Selection.Record.Title"
						if published {
							path = "$.PublishedLRCLIB.Evidence.Basis"
						}
					}
					if changeKind == "remove" {
						path = "$.LRCLIBLyrics"
						if published {
							path = "$.PublishedLRCLIB"
						}
					}
					change := func(db *sql.DB) error {
						if changeKind == "remove" {
							_, err := db.Exec("UPDATE jobs SET body=json_set(body, ?, NULL) WHERE id=?", path, j.ID)
							return err
						}
						_, err := db.Exec("UPDATE jobs SET body=json_set(body, ?, 'changed') WHERE id=?", path, j.ID)
						return err
					}
					other, err := sql.Open("sqlite", filepath.Join(filepath.Dir(s.InputPath), "data", "music-flow.sqlite"))
					if err != nil {
						t.Fatal(err)
					}
					defer other.Close()
					calls := 0
					original := s.LRCLIB.client.Transport
					s.LRCLIB.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
						calls++
						response, err := original.RoundTrip(r)
						if err == nil && phase != "dispatch" {
							response.Body = &lrclibChangeOnRead{ReadCloser: response.Body, change: func() {
								if phase == "save" {
									fallbackGapStore(t, s, change)
								} else if err := change(other); err != nil {
									t.Error(err)
								}
							}}
						}
						return response, err
					})
					if phase == "dispatch" {
						s.LRCLIB.dispatch <- struct{}{}
					}
					done := make(chan error, 1)
					go func() {
						if published {
							done <- s.PreviewPublishedLRCLIBLyrics(t.Context(), j.ID, j.Revision)
						} else {
							_, err := s.RetrieveLRCLIBLyrics(t.Context(), j.ID, j.Revision, j.SourceHash, 4101, "Synthetic permission", true)
							done <- err
						}
					}()
					if phase == "dispatch" {
						deadline := time.Now().Add(5 * time.Second)
						for {
							current, err := s.Get(j.ID)
							if err != nil {
								t.Fatal(err)
							}
							if current.LRCLIBLyrics != nil || current.PublishedLRCLIB != nil {
								break
							}
							if time.Now().After(deadline) {
								<-s.LRCLIB.dispatch
								t.Fatal("permission was not saved")
							}
							time.Sleep(time.Millisecond)
						}
						if err := change(other); err != nil {
							t.Fatal(err)
						}
						<-s.LRCLIB.dispatch
					}
					if err := <-done; err == nil {
						t.Fatal("changed permission accepted")
					}
					if phase == "dispatch" && calls != 0 || phase != "dispatch" && calls != 1 {
						t.Fatalf("provider calls: %d", calls)
					}
					var got sql.NullString
					if err := other.QueryRow("SELECT json_extract(body, ?) FROM jobs WHERE id=?", path, j.ID).Scan(&got); err != nil {
						t.Fatal(err)
					}
					if changeKind == "remove" && got.Valid || changeKind != "remove" && (!got.Valid || got.String != "changed") {
						t.Fatalf("change overwritten: %v", got)
					}
				})
			}
		}
	}
}
