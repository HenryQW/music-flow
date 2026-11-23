package flow

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func artistRefreshObservation(t *testing.T, s *Store, release int64, wire string) int64 {
	t.Helper()
	albumTestPriority(t, s)
	wire = strings.Replace(wire, `"media":`, `"artist-credit":[{"name":"First","joinphrase":" & ","artist":{"id":"11111111-1111-1111-1111-111111111111"}},{"name":"Second","joinphrase":"","artist":{"id":"22222222-2222-2222-2222-222222222222"}}],"media":`, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	page := albumTestPage(t, s, release)
	if err := s.ObserveProviderAlbum(t.Context(), release, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page = albumTestPage(t, s, release)
	return page.Latest.Number
}

func artistRefreshPreview(t *testing.T, s *Store, release, attempt int64) int64 {
	t.Helper()
	id, err := s.PreviewProviderAlbumArtist(release, attempt, "Original cover credit", "The complete release is unmixed", "Non-classical original issue", true, true, true)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestProviderAlbumArtistApplicationAndRestart(t *testing.T) {
	s, reopen, first, second, wire := providerApplicationFixture(t)
	defer func() { s.Close() }()
	second = albumTestSecondPublished(t, s, second)
	first = jobAt(t, s, first.Source)
	release := first.Release.ID
	attempt := artistRefreshObservation(t, s, release, wire)
	for _, c := range [][3]bool{{false, true, true}, {true, false, true}, {true, true, false}} {
		if _, err := s.PreviewProviderAlbumArtist(release, attempt, "Original cover credit", "The complete release is unmixed", "Non-classical original issue", c[0], c[1], c[2]); err == nil {
			t.Fatal("missing independent consent accepted")
		}
	}
	if _, err := s.PreviewProviderAlbumArtist(release, attempt, "same", "same", "same", true, true, true); err == nil {
		t.Fatal("duplicate notes accepted")
	}
	preview := artistRefreshPreview(t, s, release, attempt)
	if err := s.ApplyProviderAlbumArtist(release, preview, false); err == nil {
		t.Fatal("missing application consent")
	}
	beforeFirst := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
	beforeSecond := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID)
	beforeOutput, err := os.ReadFile(filepath.Join(s.OutputPath, first.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	trigger := fmt.Sprintf(`CREATE TRIGGER album_artist_fail BEFORE UPDATE ON jobs WHEN NEW.id=%d BEGIN SELECT RAISE(ABORT,'synthetic failure'); END`, second.ID)
	if _, err := s.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyProviderAlbumArtist(release, preview, true); err == nil {
		t.Fatal("failed write accepted")
	}
	if beforeFirst != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) || beforeSecond != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", second.ID) {
		t.Fatal("failed update was not atomic")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM release_album_artist_applications").Scan(&count); err != nil || count != 0 {
		t.Fatal("decision survived rollback", err, count)
	}
	if _, err := s.db.Exec("DROP TRIGGER album_artist_fail"); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyProviderAlbumArtist(release, preview, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyProviderAlbumArtist(release, preview, true); err == nil {
		t.Fatal("replayed application")
	}
	for _, old := range []Job{first, second} {
		j := jobAt(t, s, old.Source)
		if j.State != "queued" || !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"First", "Second"}) || j.FieldSources["ALBUMARTIST"] != "MusicBrainz" || !reflect.DeepEqual(j.Approved.Tags["ALBUM"], old.Approved.Tags["ALBUM"]) {
			t.Fatal("incorrect approved update", j.State, j.Approved.Tags, j.FieldSources)
		}
	}
	if after, err := os.ReadFile(filepath.Join(s.OutputPath, first.Owned[0].Path)); err != nil || !reflect.DeepEqual(beforeOutput, after) {
		t.Fatal("old output changed before processing", err)
	}
	s.Close()
	s = reopen()
	page, err := s.ProviderAlbumArtist(release)
	if err != nil || len(page.Decisions) != 1 || len(page.Credit) != 2 || page.Credit[0].Joinphrase != " & " {
		t.Fatal("evidence lost on restart", err)
	}
	for _, old := range []Job{first, second} {
		if ran, err := s.ProcessOne(context.Background()); !ran || err != nil {
			t.Fatal("replacement", err)
		}
		j := jobAt(t, s, old.Source)
		tags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
		if err != nil || j.State != "published" || !reflect.DeepEqual(tags["ALBUMARTIST"], []string{"First", "Second"}) {
			t.Fatal("wrong published tags", j.State, tags, err)
		}
	}
}

func TestProviderAlbumArtistRejectsStaleOrProtectedEvidence(t *testing.T) {
	for _, change := range []string{"manual", "reviewed", "historical", "member", "priority", "source", "output", "pending"} {
		t.Run(change, func(t *testing.T) {
			s, _, first, _, wire := providerApplicationFixture(t)
			defer s.Close()
			release := first.Release.ID
			if change == "manual" || change == "reviewed" || change == "historical" {
				j := jobAt(t, s, first.Source)
				if change == "manual" {
					j.FieldSources["ALBUMARTIST"] = "manual"
				} else if change == "reviewed" {
					j.FieldSources["ALBUMARTIST"] = "iTunes"
				} else {
					j.HistoricalAlbumArtists = []HistoricalAlbumArtistDecision{{Credit: &ReleaseArtistChoice{Note: "Earlier review"}}}
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			attempt := artistRefreshObservation(t, s, release, wire)
			if change == "manual" || change == "reviewed" || change == "historical" {
				if _, err := s.PreviewProviderAlbumArtist(release, attempt, "Original cover credit", "The complete release is unmixed", "Non-classical original issue", true, true, true); err == nil {
					t.Fatal("protected correction accepted")
				}
				return
			}
			preview := artistRefreshPreview(t, s, release, attempt)
			j := jobAt(t, s, first.Source)
			switch change {
			case "member":
				j.Approved.Tags["ALBUMARTIST"] = []string{"Changed"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			case "priority":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				if err := os.WriteFile(filepath.Join(s.OutputPath, j.Owned[0].Path), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "pending":
				j.Pending = &Journal{}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
			if err := s.ApplyProviderAlbumArtist(release, preview, true); err == nil {
				t.Fatal("stale evidence accepted", change)
			}
			if before != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) {
				t.Fatal("rejection rewrote job")
			}
		})
	}
}
