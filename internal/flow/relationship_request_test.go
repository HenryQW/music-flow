package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Close runs after fetch's body-read cancellation check, before acceptance.
type relationshipResponseBody struct {
	io.Reader
	close func()
}

func (b relationshipResponseBody) Close() error { b.close(); return nil }

func TestRelationshipRequestFreshness(t *testing.T) {
	for _, path := range []string{"draft", "published"} {
		for _, phase := range []string{"release", "recording"} {
			for _, stop := range []struct{ when, change string }{
				{"pacing", "source"}, {"pacing", "review"},
				{"retry", "source"}, {"retry", "review"},
				{"response", "cancel"},
			} {
				t.Run(path+"/"+phase+"/"+stop.when+"/"+stop.change, func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					var j Job
					var src string
					if path == "draft" {
						j, src, _ = reviewedRelationships(t, s, "manual")
						j = selectDraftRelationships(t, s, previewDraftRelationships(t, s, j), "WORK")
					} else {
						var f *fakeMusicBrainz
						j, src, f = publishedTitle(t, s)
						offerRelationships(t, f, syntheticRelationships(t), nil)
						if err := s.PreviewRelationshipRefresh(t.Context(), j.ID, j.Revision); err != nil {
							t.Fatal(err)
						}
						j = mustJob(t, s)
					}
					release, err := json.Marshal(titleRelease(t))
					if err != nil {
						t.Fatal(err)
					}
					recording, err := json.Marshal(syntheticRelationships(t))
					if err != nil {
						t.Fatal(err)
					}
					sourceBefore, err := os.ReadFile(src)
					if err != nil {
						t.Fatal(err)
					}
					synctest.Test(t, func(t *testing.T) {
						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()
						state := j.State
						mutate := func() {
							var err error
							if stop.change == "source" {
								err = os.WriteFile(src, []byte("changed synthetic source"), 0600)
							} else {
								current := mustJob(t, s)
								if path == "draft" {
									err = s.SaveDraft(j.ID, current.Revision, map[string]string{NoteField: "Later review"})
								} else {
									err = s.Action(j.ID, current.Revision, "rebuild")
									state = "queued"
								}
							}
							if err != nil {
								t.Error(err)
							}
						}
						calls := 0
						s.MusicBrainz.client = &http.Client{Transport: dispatchTransport(func(r *http.Request) (*http.Response, error) {
							calls++
							body := release
							if strings.Contains(r.URL.Path, "/recording/") {
								body = recording
							}
							response := &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}
							if strings.Contains(r.URL.Path, "/"+phase+"/") {
								if stop.when == "retry" {
									mutate()
									response.StatusCode = 500
								} else if stop.when == "response" {
									response.Body = relationshipResponseBody{bytes.NewReader(body), cancel}
								}
							}
							return response, nil
						})}
						// Only the targeted request is paced. Virtual time cannot pass
						// until the test changes the source or review and waits below.
						s.MusicBrainz.next = time.Time{}
						if stop.when == "pacing" {
							if phase == "release" {
								s.MusicBrainz.next = time.Now().Add(time.Second)
							} else {
								s.MusicBrainz.interval = time.Second
							}
						}
						done := make(chan error, 1)
						go func() {
							if path == "draft" {
								_, err := s.PreviewRelationshipDraft(ctx, j.ID, j.Revision, j.SourceHash, nil)
								done <- err
							} else {
								done <- s.PreviewRelationshipRefresh(ctx, j.ID, j.Revision)
							}
						}()
						want := 0
						if phase == "recording" {
							want++
						}
						if stop.when == "pacing" {
							synctest.Wait()
							if len(s.MusicBrainz.dispatch) != 1 || calls != want {
								t.Fatal("request did not enter the targeted pacing wait", calls)
							}
							mutate()
						} else {
							want++
						}
						err := <-done
						if err == nil || calls != want {
							t.Fatal("stale request sent or accepted", calls, want, err)
						}
						if stop.change == "cancel" && !errors.Is(err, context.Canceled) {
							t.Fatal("response cancellation lost", err)
						}
						current := mustJob(t, s)
						if current.State != state || !reflect.DeepEqual(current.Approved, j.Approved) || !reflect.DeepEqual(current.Owned, j.Owned) || current.Pending != nil {
							t.Fatal("preview changed approval, ownership or queued work")
						}
						if path == "draft" {
							if current.DraftRelationships != nil || current.RelationshipPreview.Failure == "" || len(current.RelationshipDraftFields()) != 0 {
								t.Fatal("stopped draft revived earlier choices")
							}
						} else if current.Refresh.Failure == "" || current.Refresh.Relationships != nil || len(current.RefreshFields()) != 0 {
							t.Fatal("stopped refresh revived earlier values")
						}
						if err := checkOwned(s.output, j.Owned); err != nil {
							t.Fatal("preview changed published files", err)
						}
						wantSource := sourceBefore
						if stop.change == "source" {
							wantSource = []byte("changed synthetic source")
						}
						if got, err := os.ReadFile(src); err != nil || !bytes.Equal(got, wantSource) {
							t.Fatal("preview changed source bytes", err)
						}
					})
				})
			}
		}
	}
}
