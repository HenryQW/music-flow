package flow

import (
	"fmt"
	"reflect"
	"testing"
)

func TestProviderAlbumArtistLocksAndPreservesRawEvidence(t *testing.T) {
	for _, mode := range []string{"concurrent", "raw"} {
		t.Run(mode, func(t *testing.T) {
			s, _, first, _, wire := providerApplicationFixture(t)
			defer s.Close()
			release := first.Release.ID
			attempt := artistRefreshObservation(t, s, release, wire)
			preview := artistRefreshPreview(t, s, release, attempt)
			before := savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID)
			if mode == "concurrent" {
				trigger := fmt.Sprintf(`CREATE TRIGGER artist_concurrent AFTER INSERT ON release_album_artist_applications BEGIN UPDATE jobs SET body=body || ' ' WHERE id=%d; END`, first.ID)
				if _, err := s.db.Exec(trigger); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err := s.db.Exec(`UPDATE release_album_artist_previews SET body=json_set(body,'$.UnsupportedEvidence',1) WHERE id=?`, preview); err != nil {
					t.Fatal(err)
				}
			}
			raw := savedRaw(t, s, "SELECT body FROM release_album_artist_previews WHERE id=?", preview)
			if err := s.ApplyProviderAlbumArtist(release, preview, true); err == nil {
				t.Fatal("unsafe evidence accepted")
			}
			if raw != savedRaw(t, s, "SELECT body FROM release_album_artist_previews WHERE id=?", preview) || before != savedRaw(t, s, "SELECT body FROM jobs WHERE id=?", first.ID) {
				t.Fatal("unsafe operation rewrote evidence")
			}
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM release_album_artist_applications").Scan(&n); err != nil || n != 0 {
				t.Fatal("application was not rolled back", err, n)
			}
		})
	}
}

func TestProviderAlbumArtistRetainsApprovedStates(t *testing.T) {
	for _, state := range []string{"skipped", "failed"} {
		t.Run(state, func(t *testing.T) {
			s, _, first, second, wire := providerApplicationFixture(t)
			defer s.Close()
			second = albumTestSecondPublished(t, s, second)
			second.State = state
			if err := s.save(&second); err != nil {
				t.Fatal(err)
			}
			attempt := artistRefreshObservation(t, s, first.Release.ID, wire)
			preview := artistRefreshPreview(t, s, first.Release.ID, attempt)
			if err := s.ApplyProviderAlbumArtist(first.Release.ID, preview, true); err != nil {
				t.Fatal(err)
			}
			after := jobAt(t, s, second.Source)
			if after.State != state || !reflect.DeepEqual(after.Approved.Tags["ALBUMARTIST"], []string{"First", "Second"}) {
				t.Fatal("state or values changed incorrectly", after.State, after.Approved.Tags)
			}
		})
	}
}
