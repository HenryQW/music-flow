package flow

import (
	"context"
	"net/http"
	"path/filepath"
	"reflect"

	"go.senan.xyz/taglib"
	"strings"
	"testing"
)

func TestProviderAlbumArtistSeparateLaterRefresh(t *testing.T) {
	s, reopen, first, peer, wire := providerApplicationFixture(t)
	peerBefore := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID)
	defer func() { s.Close() }()
	release := first.Release.ID
	attempt := artistRefreshObservation(t, s, release, wire)
	preview := artistRefreshPreview(t, s, release, attempt)
	if err := s.ApplyProviderAlbumArtist(release, preview, true); err != nil {
		t.Fatal("first application:", err)
	}
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("first publication:", ran, err)
	}
	first = jobAt(t, s, first.Source)
	if first.State != "published" || !reflect.DeepEqual(first.Approved.Tags["ALBUMARTIST"], []string{"First", "Second"}) {
		t.Fatal("first output:", first.State, first.Approved.Tags)
	}
	firstDecision := savedRaw(t, s, "SELECT body FROM release_album_artist_applications ORDER BY id LIMIT 1")
	s.Close()
	s = reopen()
	nextWire := strings.Replace(wire, `"media":`, `"artist-credit":[{"name":"Revised First","joinphrase":" & ","artist":{"id":"11111111-1111-1111-1111-111111111111"}},{"name":"Second","joinphrase":"","artist":{"id":"22222222-2222-2222-2222-222222222222"}}],"media":`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(nextWire), nil })
	page := albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal("second observation:", err)
	}
	page = albumTestPage(t, s, release)
	for _, consent := range [][3]bool{{false, true, true}, {true, false, true}, {true, true, false}} {
		if _, err := s.PreviewProviderAlbumArtist(release, page.Latest.Number, "Updated original cover credit", "Updated release remains unmixed", "Updated non-classical evidence", consent[0], consent[1], consent[2]); err == nil {
			t.Fatal("second preview accepted missing consent")
		}
	}
	preview, err := s.PreviewProviderAlbumArtist(release, page.Latest.Number, "Updated original cover credit", "Updated release remains unmixed", "Updated non-classical evidence", true, true, true)
	if err != nil {
		t.Fatal("second independently reviewed preview:", err)
	}
	if err := s.ApplyProviderAlbumArtist(release, preview, false); err == nil {
		t.Fatal("second application accepted missing consent")
	}
	if err := s.ApplyProviderAlbumArtist(release, preview, true); err != nil {
		t.Fatal("second separate consent:", err)
	}
	if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
		t.Fatal("second publication:", ran, err)
	}
	final := jobAt(t, s, first.Source)
	if final.State != "published" || !reflect.DeepEqual(final.Approved.Tags["ALBUMARTIST"], []string{"Revised First", "Second"}) {
		t.Fatal("second output:", final.State, final.Approved.Tags)
	}
	tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, final.Owned[0].Path))
	if err != nil || !reflect.DeepEqual(tags["ALBUMARTIST"], []string{"Revised First", "Second"}) {
		t.Fatal("second published credit:", tags, err)
	}
	if firstDecision != savedRaw(t, s, "SELECT body FROM release_album_artist_applications ORDER BY id LIMIT 1") || peerBefore != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", peer.ID) {
		t.Fatal("earlier decision or unapproved peer changed")
	}
	s.Close()
	s = reopen()
	pageArtist, err := s.ProviderAlbumArtist(release)
	if err != nil || len(pageArtist.Decisions) != 2 {
		t.Fatal("retained decisions:", err, len(pageArtist.Decisions))
	}
	firstCredit, _, err := providerAlbumArtistCredit(pageArtist.Decisions[0].Review.Attempt.Response)
	if err != nil || firstCredit[0].Name != "First" || firstCredit[0].Joinphrase != " & " || pageArtist.Decisions[1].Members[0].Source != "MusicBrainz" || !reflect.DeepEqual(pageArtist.Decisions[1].Members[0].Before, []string{"First", "Second"}) {
		t.Fatal("previous ordered credit or provenance lost", err)
	}
	if _, err := s.db.Exec(`UPDATE release_album_artist_applications SET body=json_set(body,'$.Members[0].Source','imported') WHERE id=(SELECT max(id) FROM release_album_artist_applications)`); err != nil {
		t.Fatal(err)
	}
	tampered := savedRaw(t, s, "SELECT body FROM release_album_artist_applications ORDER BY id DESC LIMIT 1")
	if _, err := s.ProviderAlbumArtist(release); err == nil || tampered != savedRaw(t, s, "SELECT body FROM release_album_artist_applications ORDER BY id DESC LIMIT 1") {
		t.Fatal("tampered repeat provenance was accepted or rewritten", err)
	}
}
