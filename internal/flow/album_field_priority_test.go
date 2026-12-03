package flow

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// Exercise the ordinary release actions with providers that cannot authorize album fields ahead of them.
func TestAlbumPrioritySkipsIneligibleProviders(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		name := "itunes"
		order := []string{"QQ Music", "Cover Art Archive", "iTunes", "LRCLIB", "MusicBrainz", "NetEase"}
		if fallback {
			name = "musicbrainz_then_itunes"
			order = []string{"QQ Music", "MusicBrainz", "LRCLIB", "Cover Art Archive", "iTunes", "NetEase"}
		}
		t.Run(name, func(t *testing.T) {
			s, j, wire := itunesAlbumPublishedFixture(t)
			if err := s.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
			})
			before := *j.Approved
			var preview int64
			if fallback {
				observeAbsentMusicBrainzTitle(t, s, j)
				preview = albumTitleFallbackPreview(t, s, j)
				if err := s.ApplyAlbumTitleFallback(j.Release.ID, preview, true); err != nil {
					t.Fatal(err)
				}
				page, err := s.AlbumTitleFallback(j.Release.ID)
				if err != nil || len(page.Decisions) != 1 || page.Decisions[0].Review.Attempt.Basis == 0 || !reflect.DeepEqual(page.Decisions[0].Review.Attempt.ITunes.Order, order) {
					t.Fatalf("fallback evidence lost: %+v %v", page.Decisions, err)
				}
			} else {
				page, err := s.ITunesAlbumRefresh(j.Release.ID)
				if err != nil || page.RequestBlocked != nil {
					t.Fatalf("refresh blocked: %v %v", page.RequestBlocked, err)
				}
				if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true); err != nil {
					t.Fatal(err)
				}
				page, err = s.ITunesAlbumRefresh(j.Release.ID)
				if err != nil || page.Latest == nil || !reflect.DeepEqual(page.Latest.Order, order) {
					t.Fatalf("observation lost order: %+v %v", page.Latest, err)
				}
				preview, err = s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single original language", true, true)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			if j.Approved.Value("ALBUM") != "Album <changed>" || j.FieldSources["ALBUM"] != "iTunes" || j.State != "queued" {
				t.Fatalf("album not applied: %+v", j)
			}
			for _, key := range []string{"TITLE", "ARTIST", "ALBUMARTIST", "DISCNUMBER", "TRACKNUMBER"} {
				if !reflect.DeepEqual(before.Tags[key], j.Approved.Tags[key]) {
					t.Fatalf("%s changed", key)
				}
			}
		})
	}
}

func TestAlbumPrioritySkipsIneligibleProvidersPreservesLock(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	order := []string{"QQ Music", "iTunes", "MusicBrainz", "NetEase", "Cover Art Archive", "LRCLIB"}
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFieldPolicies(j.ID, j.Revision, map[string]FieldPolicy{"ALBUM": {Locked: true}}, nil); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	page, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatalf("refresh blocked: %v %v", page.RequestBlocked, err)
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.Latest == nil {
		t.Fatal("observation missing", err)
	}
	preview, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single original language", true, true)
	if err == nil {
		err = s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true)
	}
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "lock") {
		t.Fatalf("locked album was not refused: %v", err)
	}
	if before != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID) {
		t.Fatal("locked job changed")
	}
}
