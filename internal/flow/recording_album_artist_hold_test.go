package flow

import (
	"strings"
	"testing"
)

func TestReleaseAlbumArtistOversizedHold(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := identityApprove(t, s, chooseAlbumArtists(t, s, albumArtistReview(t, s, "held.flac", 1, releaseCreditFixture)), false)
	raw := recoveryBody(t, s, j.ID)
	oversized := strings.Replace(raw, `"AcceptedAlbumArtist":{`, `"AcceptedAlbumArtist":{"FutureEvidence":"`+strings.Repeat("x", MaxInitialRecordBytes)+`",`, 1)
	if oversized == raw {
		t.Fatal("accepted evidence missing")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", oversized, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("held job ran=%v err=%v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != oversized {
		t.Fatal("hold rewrote evidence")
	}
}
