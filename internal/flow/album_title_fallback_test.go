package flow

import (
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// albumTitleFallbackFixture publishes one accepted iTunes edition, saves the
// MusicBrainz-first then iTunes order and retains an absent MusicBrainz title
// on the full accepted layout. iTunes answers with the returned response.
func albumTitleFallbackFixture(t *testing.T) (*Store, Job, string, *int, *string) {
	t.Helper()
	s, j, fresh := itunesAlbumPublishedFixture(t)
	albumTestPriority(t, s)
	if order := s.Settings().Priority; order[0] != "MusicBrainz" || order[1] != "iTunes" {
		t.Fatalf("fixture order: %v", order)
	}
	observeAbsentMusicBrainzTitle(t, s, j)
	calls, response := 0, fresh
	s.Catalogue.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.RequestURI() != "/lookup?country=HK&entity=song&id=20&limit=200" {
			t.Errorf("unexpected iTunes request: %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: make(http.Header)}, nil
	})
	return s, j, fresh, &calls, &response
}

// AlbumTitleFallbackWebFixture exposes the synthetic provider-backed fixture to handler tests.
func AlbumTitleFallbackWebFixture(t *testing.T) (*Store, Job, *int) {
	s, j, _, calls, _ := albumTitleFallbackFixture(t)
	return s, j, calls
}

func musicBrainzFixtureLayout() string {
	wire := recordingInspectionLayout(2, "Candidate <title>")
	wire = strings.Replace(wire, `"position":2,"title":"Candidate <title>"`, `"position":2,"title":"Second"`, 1)
	return strings.Replace(wire, `"position":1,"track-count"`, `"position":1,"format":"Digital Media","format-id":"907a28d9-b3b2-3ef6-89a8-7b18d91d4794","track-count"`, 1)
}

func observeAbsentMusicBrainzTitle(t *testing.T, s *Store, j Job) {
	t.Helper()
	absent := strings.Replace(musicBrainzFixtureLayout(), `"title":"Release <observation>",`, "", 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(absent), nil })
	page := albumTestPage(t, s, j.Release.ID)
	if err := s.ObserveProviderAlbum(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal("MusicBrainz request:", err)
	}
	if page = albumTestPage(t, s, j.Release.ID); page.Latest == nil || page.Latest.Status != "absent" {
		t.Fatalf("MusicBrainz title is not absent: %+v", page.Latest)
	}
}

func albumTitleFallbackPreview(t *testing.T, s *Store, j Job) int64 {
	t.Helper()
	page, err := s.AlbumTitleFallback(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatalf("fallback page: %v %v", page.RequestBlocked, err)
	}
	if err := s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal("fallback request:", err)
	}
	if page, err = s.AlbumTitleFallback(j.Release.ID); err != nil || page.Latest == nil || page.Latest.ITunes.Status != "observed" {
		t.Fatalf("fallback observation: %+v %v", page.Latest, err)
	}
	preview, err := s.PreviewAlbumTitleFallback(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single language", true, true)
	if err != nil {
		t.Fatal("fallback preview:", err)
	}
	return preview
}

func TestAlbumTitleFallbackPublishesITunesTitle(t *testing.T) {
	s, j, fresh, calls, _ := albumTitleFallbackFixture(t)
	page, err := s.AlbumTitleFallback(j.Release.ID)
	if err != nil || page.RequestBlocked != nil || page.Basis == nil || page.Basis.Status != "absent" {
		t.Fatalf("fallback page: %+v %v %v", page.Basis, page.RequestBlocked, err)
	}
	basis := page.Basis.Number
	if err := s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, false); err == nil || *calls != 0 {
		t.Fatal("request lacked separate consent")
	}
	preview := albumTitleFallbackPreview(t, s, j)
	if *calls != 1 {
		t.Fatalf("iTunes calls = %d", *calls)
	}
	if err := s.ApplyAlbumTitleFallback(j.Release.ID, preview, false); err == nil {
		t.Fatal("application consent was not required")
	}
	output := filepath.Join(s.OutputPath, j.Owned[0].Path)
	before, err := taglib.ReadTags(output)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyAlbumTitleFallback(j.Release.ID, preview, true); err != nil {
		t.Fatal("fallback application:", err)
	}
	j = jobAt(t, s, j.Source)
	if j.Approved.Value("ALBUM") != "Album <changed>" || j.FieldSources["ALBUM"] != "iTunes" || j.State != "queued" {
		t.Fatalf("applied album: %q source %q state %q", j.Approved.Value("ALBUM"), j.FieldSources["ALBUM"], j.State)
	}
	if kept, err := taglib.ReadTags(output); err != nil || !reflect.DeepEqual(kept["ALBUM"], before["ALBUM"]) {
		t.Fatal("existing output changed before validated replacement", kept["ALBUM"], err)
	}
	page, err = s.AlbumTitleFallback(j.Release.ID)
	if err != nil || len(page.Decisions) != 1 {
		t.Fatal("decision not retained", err)
	}
	review := page.Decisions[0].Review.Attempt
	if review.Basis != basis || len(review.BasisHash) != 64 || string(review.ITunes.Response) != fresh || !page.Decisions[0].Members[0].Applied || page.Decisions[0].Members[0].Source != "imported" {
		t.Fatalf("provenance does not reference both providers: %+v", page.Decisions[0])
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("publish fallback album", ran, err)
	}
	j = jobAt(t, s, j.Source)
	tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if j.State != "published" || err != nil || !reflect.DeepEqual(tags["ALBUM"], []string{"Album <changed>"}) {
		t.Fatalf("published album: %s %v %v", j.State, tags["ALBUM"], err)
	}
	if hash, err := rootHash(s.input, j.Source); err != nil || hash != j.SourceHash {
		t.Fatal("source changed during fallback", err)
	}
	// The applied value is no longer imported, so a repeated fallback refuses.
	if _, err := s.PreviewAlbumTitleFallback(j.Release.ID, review.Number, "Booklet identifies the original title", "Booklet confirms a single language", true, true); err == nil {
		t.Fatal("fallback replaced a provider value")
	}
}

func TestAlbumTitleFallbackRefusesStaleEvidenceAndSettings(t *testing.T) {
	for _, name := range []string{"musicbrainz", "order", "source"} {
		t.Run(name, func(t *testing.T) {
			s, j, _, _, _ := albumTitleFallbackFixture(t)
			preview := albumTitleFallbackPreview(t, s, j)
			before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID)
			switch name {
			case "musicbrainz":
				// A newer absent request replaces the bound basis.
				observeAbsentMusicBrainzTitle(t, s, j)
			case "order":
				order := s.Settings().Priority
				order[1], order[2] = order[2], order[1]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
				order[1], order[2] = order[2], order[1]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "source":
				putSource(t, s, j.Source, releaseTags("1/1", "1/2", "Changed synthetic source"))
			}
			if err := s.ApplyAlbumTitleFallback(j.Release.ID, preview, true); err == nil {
				t.Fatal("stale preview was applied")
			}
			if after := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", j.ID); after != before {
				t.Fatal("refusal changed the saved job")
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM release_album_fallback_applications").Scan(&count); err != nil || count != 0 {
				t.Fatalf("application history changed: %d %v", count, err)
			}
		})
	}
}

func TestAlbumTitleFallbackRefusesUnsupportedDirections(t *testing.T) {
	t.Run("iTunes not second", func(t *testing.T) {
		s, j, _, calls, _ := albumTitleFallbackFixture(t)
		page, err := s.AlbumTitleFallback(j.Release.ID)
		if err != nil || page.RequestBlocked != nil {
			t.Fatal(err, page.RequestBlocked)
		}
		order := s.Settings().Priority
		order[1], order[2] = order[2], order[1]
		if err := s.SetPriority(order); err != nil {
			t.Fatal(err)
		}
		if err := s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, true); err == nil || *calls != 0 {
			t.Fatal("request ran without MusicBrainz then iTunes order")
		}
		if page, _ = s.AlbumTitleFallback(j.Release.ID); page.RequestBlocked == nil {
			t.Fatal("unsupported order was not shown as blocked")
		}
	})
	t.Run("MusicBrainz title present", func(t *testing.T) {
		s, j, _, calls, _ := albumTitleFallbackFixture(t)
		stale, err := s.AlbumTitleFallback(j.Release.ID)
		if err != nil {
			t.Fatal(err)
		}
		recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
			return recordingSearchResponse(musicBrainzFixtureLayout()), nil
		})
		if err := s.ObserveProviderAlbum(t.Context(), j.Release.ID, albumTestPage(t, s, j.Release.ID).Token, true); err != nil {
			t.Fatal(err)
		}
		if err := s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, stale.Token, true); err == nil || *calls != 0 {
			t.Fatal("fallback ran after MusicBrainz found a title")
		}
	})
}

func TestAlbumTitleFallbackRefusesWrongEdition(t *testing.T) {
	s, j, fresh, calls, response := albumTitleFallbackFixture(t)
	// A different song identifier belongs to another iTunes edition.
	*response = strings.Replace(fresh, `"trackId":31`, `"trackId":32`, 1)
	page, err := s.AlbumTitleFallback(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatal(err, page.RequestBlocked)
	}
	if err := s.ObserveAlbumTitleFallback(t.Context(), j.Release.ID, page.Token, true); err == nil || *calls != 1 {
		t.Fatal("wrong edition was accepted", *calls)
	}
	page, err = s.AlbumTitleFallback(j.Release.ID)
	if err != nil || page.Latest == nil || page.Latest.ITunes.Status != "failed" {
		t.Fatalf("failure not retained: %+v %v", page.Latest, err)
	}
	if _, err := s.PreviewAlbumTitleFallback(j.Release.ID, page.Latest.Number, "Booklet identifies the original title", "Booklet confirms a single language", true, true); err == nil {
		t.Fatal("failed observation was previewed")
	}
}
