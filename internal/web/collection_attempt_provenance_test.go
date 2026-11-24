package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestCollectionReviewSeparatesRecordedAttemptsFromCandidates(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[{"wrapperType":"collection","collectionId":20,"collectionName":"Album","artistName":"Credit","trackCount":1},{"wrapperType":"track","kind":"song","trackId":30,"collectionId":20,"trackName":"Title","artistName":"Artist","collectionName":"Album","discNumber":1,"trackNumber":1}]}`)
	}))
	defer provider.Close()
	previous := http.DefaultTransport
	transport := &http.Transport{}
	http.DefaultTransport = transport
	t.Cleanup(func() { http.DefaultTransport = previous; transport.CloseIdleConnections() })
	f.store.Catalogue.Base = provider.URL
	if w := f.request("POST", "/review/collection", collectionWebForm(t, f).Encode(), ""); w.Code != http.StatusSeeOther {
		t.Fatalf("collection discovery: %d", w.Code)
	}
	// Older seals intentionally exclude Attempts; they can describe another request.
	if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Lookup.Attempts',json('[{"Store":"TW","Status":"failed"}]')) WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/review?id=1", "", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "numeric collection 20; not title search") || !strings.Contains(w.Body.String(), "TW — failed") || !strings.Contains(w.Body.String(), "Recorded search attempts may describe a different search from the saved candidates.") {
		t.Fatalf("recorded attempts were not distinguished from saved candidates: %d", w.Code)
	}
}

func TestITunesFailureDisplayReflectsLaterSelection(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	candidate := flow.Candidate{TrackID: 30, CollectionID: 20, Store: "HK", Title: "Title", Artist: "Artist", Album: "Album"}
	j := f.job
	j.Lookup = &flow.Lookup{SourceHash: j.SourceHash, Store: "HK", By: "artist", At: at, Candidates: []flow.Candidate{candidate}, Failure: "Synthetic provider failure", FailedAt: at.Add(time.Second)}
	j.Selected = &flow.Selection{Candidate: candidate, SourceHash: j.SourceHash, CollectionAlbum: "Album", AlbumArtist: "Artist", UniqueTrack: true, At: at.Add(2 * time.Second)}
	for _, tc := range []struct {
		name    string
		failed  time.Time
		earlier bool
	}{
		{"known earlier failure", at.Add(time.Second), true},
		{"failure without a timestamp", time.Time{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j.Lookup.FailedAt = tc.failed
			body, err := json.Marshal(j)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec("UPDATE jobs SET body=? WHERE id=1", string(body)); err != nil {
				t.Fatal(err)
			}
			w := f.request("GET", "/review?id=1", "", "")
			page := w.Body.String()
			if w.Code != http.StatusOK || !strings.Contains(page, "Synthetic provider failure") || strings.Contains(page, "Earlier recorded iTunes failure") != tc.earlier {
				t.Fatal("saved failure did not show its known or uncertain order", w.Code)
			}
		})
	}
}
