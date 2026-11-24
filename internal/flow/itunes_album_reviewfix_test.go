package flow

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestITunesAlbumRefreshNativeUnknownFields(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	jobs, _, err := s.albumSnapshot(t.Context(), j.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{
		strings.Replace(wire, `"collectionId":20`, `"collectionId":20,"collectionExplicitness":"explicit"`, 1),
		strings.Replace(wire, `"resultCount":`, `"unknown":{"x":9007199254740993},"resultCount":`, 1),
		strings.Replace(wire, `"collectionId":20`, `"collectionId":20,"collectionId":20`, 1),
	} {
		if changed == wire {
			t.Fatal("fixture not changed")
		}
		if _, _, _, err := checkITunesAlbumLayout([]byte(changed), jobs); err == nil {
			t.Fatal("changed or duplicate native field accepted")
		}
	}
	// Opaque numbers must retain their exact value even beyond float64 precision.
	old := []byte(`{"resultCount":1,"results":[{"collectionName":"old","opaque":9007199254740992}]}`)
	next := []byte(`{"resultCount":1,"results":[{"collectionName":"new","opaque":9007199254740993}]}`)
	if sameITunesAlbumNativeExceptTitle(old, next) {
		t.Fatal("large native number lost precision")
	}
}

func TestSettingsSavePreservesUnsupportedAndConcurrentChanges(t *testing.T) {
	for _, raw := range []string{`{"FutureConfig":"keep"}`, `{"Profile":0,"profile":0}`, `{"Priority":null}`, `{"Priority":["iTunes","iTunes"]}`, `{`} {
		t.Run(raw, func(t *testing.T) {
			s, _ := testStore(t)
			if _, err := s.db.Exec("INSERT INTO settings VALUES(1,?)", raw); err != nil {
				t.Fatal(err)
			}
			for _, save := range []func() error{func() error { return s.SetPriority(s.Settings().Priority) }, func() error { return s.SetSettings(0, true) }} {
				if err := save(); err == nil {
					t.Fatal("unsupported settings accepted")
				}
				var after string
				if err := s.db.QueryRow("SELECT body FROM settings WHERE id=1").Scan(&after); err != nil || after != raw {
					t.Fatalf("settings changed: %q %v", after, err)
				}
			}
		})
	}
	t.Run("historical and unrelated changes", func(t *testing.T) {
		s, _ := testStore(t)
		if _, err := s.db.Exec(`INSERT INTO settings VALUES(1,'{"Profile":0,"Paused":false}')`); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPriority(s.Settings().Priority); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE settings SET body=json_set(body,'$.Paused',json('true')) WHERE id=1`); err != nil {
			t.Fatal(err)
		}
		if err := s.SetPriority(s.Settings().Priority); err != nil {
			t.Fatal(err)
		}
		if !s.Settings().Paused {
			t.Fatal("unrelated saved change was lost")
		}
		if _, err := s.db.Exec(`UPDATE settings SET body=json_set(body,'$.PriorityEpoch',7) WHERE id=1`); err != nil {
			t.Fatal(err)
		}
		if err := s.SetSettings(0, false); err != nil {
			t.Fatal(err)
		}
		if s.Settings().PriorityEpoch != 7 {
			t.Fatal("unrelated generation was lost")
		}
	})
	t.Run("conflicting concurrent change", func(t *testing.T) {
		s, _ := testStore(t)
		if err := s.SetPriority(s.Settings().Priority); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE settings SET body=json_set(body,'$.PriorityEpoch',7) WHERE id=1`); err != nil {
			t.Fatal(err)
		}
		before := savedRaw(t, s, "SELECT body FROM settings WHERE id=?", 1)
		if err := s.SetPriority(s.Settings().Priority); err == nil {
			t.Fatal("stale priority accepted")
		}
		if after := savedRaw(t, s, "SELECT body FROM settings WHERE id=?", 1); after != before {
			t.Fatal("conflicting change was lost")
		}
	})
	t.Run("database error", func(t *testing.T) {
		s, _ := testStore(t)
		if _, err := s.db.Exec("DROP TABLE settings"); err != nil {
			t.Fatal(err)
		}
		if err := s.SetSettings(0, true); err == nil {
			t.Fatal("database error hidden")
		}
	})
}

func TestITunesAlbumRefreshAbsentDefaultSettings(t *testing.T) {
	s, j, wire := itunesAlbumPublishedFixture(t)
	if _, err := s.db.Exec("DELETE FROM settings WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(s.settings, defaultSettings()) {
		t.Fatal("fixture is not default")
	}
	if err := s.checkITunesAlbumRefreshPriority(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM settings").Scan(&count); err != nil || count != 0 {
		t.Fatal("priority check saved settings", err)
	}
	page, err := s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || len(page.Order) == 0 {
		t.Fatal("default order unavailable", err)
	}
	calls := 0
	s.Catalogue.client.Transport = dispatchTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(wire)), Header: make(http.Header)}, nil
	})
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, false); err == nil || calls != 0 {
		t.Fatal("default order bypassed request consent")
	}
	if err := s.ObserveITunesAlbumRefresh(t.Context(), j.Release.ID, page.Token, true); err != nil {
		t.Fatal(err)
	}
	page, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || page.Latest == nil {
		t.Fatal("observation missing", err)
	}
	preview, err := s.PreviewITunesAlbumRefresh(j.Release.ID, page.Latest.Number, "Booklet confirms original title", "Booklet confirms one language", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, false); err == nil {
		t.Fatal("default order bypassed application consent")
	}
	if err := s.ApplyITunesAlbumRefresh(j.Release.ID, preview, true); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM settings").Scan(&count); err != nil || count != 0 {
		t.Fatal("refresh saved settings", err)
	}
	s.settings.Paused = true
	if err := s.checkITunesAlbumRefreshPriority(); err == nil {
		t.Fatal("non-default memory accepted")
	}
	page, err = s.ITunesAlbumRefresh(j.Release.ID)
	if err != nil || len(page.Order) != 0 {
		t.Fatal("unavailable order displayed", err)
	}
}
