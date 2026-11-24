package flow

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestProviderAlbumArtistLaterRefreshRejectsUnprovenHistory(t *testing.T) {
	for _, change := range []string{"missing decision", "legacy decision", "null identity", "unknown evidence", "changed values", "changed identity", "imported claim", "manual"} {
		t.Run(change, func(t *testing.T) {
			s, reopen, first, peer, wire := providerApplicationFixture(t)
			defer func() { s.Close() }()
			release := first.Release.ID
			attempt := artistRefreshObservation(t, s, release, wire)
			preview := artistRefreshPreview(t, s, release, attempt)
			if err := s.ApplyProviderAlbumArtist(release, preview, true); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			s.Close()
			s = reopen()
			switch change {
			case "missing decision":
				if _, err := s.db.Exec("DELETE FROM release_album_artist_applications"); err != nil {
					t.Fatal(err)
				}
			case "legacy decision":
				if _, err := s.db.Exec(`UPDATE release_album_artist_applications SET body=json_remove(body,'$.Members[0].IdentityHash')`); err != nil {
					t.Fatal(err)
				}
				if page, err := s.ProviderAlbumArtist(release); err != nil || len(page.Decisions) != 1 {
					t.Fatal("legacy history unreadable", err)
				}
			case "null identity":
				if _, err := s.db.Exec(`UPDATE release_album_artist_applications SET body=json_set(body,'$.Members[0].IdentityHash',null)`); err != nil {
					t.Fatal(err)
				}
			case "unknown evidence":
				if _, err := s.db.Exec(`UPDATE release_album_artist_applications SET body=json_set(body,'$.FutureEvidence',1)`); err != nil {
					t.Fatal(err)
				}
			case "changed values", "changed identity", "imported claim", "manual":
				j := jobAt(t, s, first.Source)
				if change == "changed values" {
					j.Approved.Tags["ALBUMARTIST"] = []string{"Second", "First"}
				}
				if change == "changed identity" {
					j.AcceptedRecordingIdentity.RecordingNote += " updated"
				}
				if change == "imported claim" {
					j.FieldSources["ALBUMARTIST"] = "imported"
				}
				if change == "manual" {
					j.FieldSources["ALBUMARTIST"] = "manual"
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			var prior string
			if change != "missing decision" {
				prior = savedRaw(t, s, "SELECT body FROM release_album_artist_applications LIMIT 1")
			}
			before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
			peerBefore := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
			nextWire := strings.Replace(wire, `"media":`, `"artist-credit":[{"name":"Revised First","joinphrase":" & ","artist":{"id":"11111111-1111-1111-1111-111111111111"}},{"name":"Second","joinphrase":"","artist":{"id":"22222222-2222-2222-2222-222222222222"}}],"media":`, 1)
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(nextWire), nil })
			page := albumTestPage(t, s, release)
			if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
				t.Fatal(err)
			}
			page = albumTestPage(t, s, release)
			if _, err := s.PreviewProviderAlbumArtist(release, page.Latest.Number, "Updated original cover credit", "Updated release remains unmixed", "Updated non-classical evidence", true, true, true); err == nil {
				t.Fatal("unproven history accepted")
			}
			if before != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) || peerBefore != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) {
				t.Fatal("job changed on rejection")
			}
			if change != "missing decision" && prior != savedRaw(t, s, "SELECT body FROM release_album_artist_applications LIMIT 1") {
				t.Fatal("evidence changed on rejection")
			}
			j := jobAt(t, s, first.Source)
			if change == "changed values" && !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"Second", "First"}) {
				t.Fatal("ordered values changed")
			}
		})
	}
}
