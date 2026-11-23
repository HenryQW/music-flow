package flow

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestSettingsReviewRejectIncompleteAndAcceptHistorical(t *testing.T) {
	t.Run("incomplete saved order", func(t *testing.T) {
		s, _ := testStore(t)
		const raw = `{"Priority":["iTunes"]}`
		if _, err := s.db.Exec("INSERT INTO settings VALUES(1,?)", raw); err != nil {
			t.Fatal(err)
		}
		if err := s.SetSettings(0, true); err == nil {
			t.Fatal("incomplete priority saved")
		}
		if got := savedRaw(t, s, "SELECT body FROM settings WHERE id=?", 1); got != raw {
			t.Fatal("saved settings were changed")
		}
	})
	t.Run("historical defaults", func(t *testing.T) {
		s, _ := testStore(t)
		const raw = `{"Profile":0,"Paused":false}`
		if _, err := s.db.Exec("INSERT INTO settings VALUES(1,?)", raw); err != nil {
			t.Fatal(err)
		}
		if err := s.checkITunesAlbumRefreshPriority(); err != nil {
			t.Fatal("historical defaults rejected:", err)
		}
		if got := savedRaw(t, s, "SELECT body FROM settings WHERE id=?", 1); got != raw {
			t.Fatal("settings were rewritten")
		}
	})
}

func TestSettingsReviewVersionSurvivesRestart(t *testing.T) {
	s, reopen := testStore(t)
	old := s.Settings().SettingsVersion()
	oldPriority := s.Settings().PriorityVersion()
	order := slices.Clone(s.Settings().Priority)
	slices.Reverse(order)
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(1, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSettings(0, false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	defer s.Close()
	if err := s.SetSettingsReviewed(1, false, old); err == nil {
		t.Fatal("stale pre-restart version accepted")
	}
	if s.Settings().Profile != 0 {
		t.Fatal("stale version changed profile")
	}
	if err := s.SetPriorityReviewed(s.Settings().Priority, oldPriority); err == nil {
		t.Fatal("stale pre-restart priority accepted")
	}
}

func TestSettingsReviewHistoricalAlbumRefresh(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	const raw = `{"Profile":0,"Paused":false}`
	if _, err := s.db.Exec("INSERT INTO settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", raw); err != nil {
		t.Fatal(err)
	}
	calls := 0
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	page, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.RequestBlocked != nil {
		t.Fatal("historical settings blocked request", err, page.RequestBlocked)
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, false); err == nil || calls != 0 {
		t.Fatal("request consent bypassed")
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.Latest == nil {
		t.Fatal("observation missing", err)
	}
	preview, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet identifies original title", "Booklet confirms one language", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, false); err == nil {
		t.Fatal("application consent bypassed")
	}
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err != nil {
		t.Fatal(err)
	}
	if got := savedRaw(t, s, "SELECT body FROM settings WHERE id=?", 1); got != raw {
		t.Fatal("historical settings rewritten")
	}
}
