package flow

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// cooldownProvider sends one synthetic request through a provider family.
type cooldownProvider struct {
	key, table string
	use        func(*Store, http.RoundTripper)
	ask        func(*Store, context.Context) error
}

var cooldownProviders = []cooldownProvider{
	{"qq-music", "qq_music_cooldown",
		func(s *Store, rt http.RoundTripper) { s.QQMusic.Transport = rt },
		func(s *Store, ctx context.Context) error {
			_, err := s.QQMusic.search(ctx, "title", "artist")
			return err
		}},
	{"lrclib", "lrclib_cooldown",
		func(s *Store, rt http.RoundTripper) { s.LRCLIB.client.Transport = rt },
		func(s *Store, ctx context.Context) error {
			_, _, err := s.LRCLIB.search(ctx, "title", "artist")
			return err
		}},
	{"cover-art-archive", "cover_art_cooldown",
		func(s *Store, rt http.RoundTripper) { s.coverArt.client.Transport = rt },
		func(s *Store, ctx context.Context) error {
			_, err := s.coverArt.listing(ctx, "76df3287-6cda-33eb-8e9a-044b5e15ffdd")
			return err
		}},
}

func savedCooldown(t *testing.T, s *Store, table string) string {
	t.Helper()
	var saved string
	if err := s.db.QueryRow("SELECT until FROM " + table + " WHERE id=1").Scan(&saved); err != nil {
		t.Fatal(err)
	}
	return saved
}

func cooldownRecoveries(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM provider_cooldown_recoveries").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A transport failure after dispatch leaves an unknown cooldown that survives
// a restart. Recovery writes a fixed pause, and the next request waits for it.
func TestInterruptedCooldownRecovery(t *testing.T) {
	for _, p := range cooldownProviders {
		t.Run(p.key, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			sent := make(chan time.Time, 3)
			p.use(s, dispatchTransport(func(*http.Request) (*http.Response, error) {
				sent <- time.Now()
				return nil, errors.New("synthetic connection lost after dispatch")
			}))
			if err := p.ask(s, t.Context()); err == nil {
				t.Fatal("transport failure accepted")
			}
			s.Close()
			s = reopen()
			p.use(s, dispatchTransport(func(r *http.Request) (*http.Response, error) {
				sent <- time.Now()
				return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			}))
			if err := p.ask(s, t.Context()); err == nil || len(sent) != 1 {
				t.Fatal("restart bypassed unknown cooldown", err, len(sent))
			}
			<-sent
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				if _, err := s.RecoverProviderCooldown(p.key, "pending", true); err != nil {
					t.Fatal(err)
				}
				if holds := s.ProviderHolds(); len(holds) != 0 || cooldownRecoveries(t, s) != 1 {
					t.Fatal("recovery left a hold or no audit record", holds)
				}
				done := make(chan error, 1)
				go func() { done <- p.ask(s, t.Context()) }()
				synctest.Wait()
				if len(sent) != 0 {
					t.Fatal("request sent before the recovery pause ended")
				}
				time.Sleep(time.Hour)
				<-done
				if len(sent) != 1 {
					t.Fatal("request not sent exactly once after the pause", len(sent))
				}
				if at := <-sent; at.Before(start.Add(time.Hour)) {
					t.Fatal("request sent before the recovery pause ended", at.Sub(start))
				}
			})
		})
	}
}

// Each refusal and a failed write leave the marker, the in-process flag and
// the hold unchanged, and add no audit record.
func TestCooldownRecoveryRefusals(t *testing.T) {
	future := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339Nano)
	refusals := []struct {
		name, saved, observed               string
		consent, busy, disabled, failedSave bool
	}{
		{name: "no consent", saved: "pending", observed: "pending"},
		{name: "active request", saved: "pending", observed: "pending", consent: true, busy: true},
		{name: "changed since viewed", saved: "not-a-time", observed: "pending", consent: true},
		{name: "valid future cooldown", saved: future, observed: future, consent: true, disabled: true},
		{name: "failed write", saved: "pending", observed: "pending", consent: true, disabled: true, failedSave: true},
	}
	for _, p := range cooldownProviders {
		t.Run(p.key, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			c, _ := s.providerCooldown(p.key)
			for _, r := range refusals {
				if _, err := s.db.Exec("INSERT INTO "+p.table+"(id,until) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET until=excluded.until", r.saved); err != nil {
					t.Fatal(err)
				}
				*c.disabled = r.disabled
				if r.failedSave {
					if _, err := s.db.Exec("CREATE TRIGGER reject_recovery BEFORE UPDATE ON " + p.table + " WHEN NEW.until <> 'pending' BEGIN SELECT RAISE(FAIL,'synthetic cooldown failure'); END"); err != nil {
						t.Fatal(err)
					}
				}
				if r.busy {
					c.dispatch <- struct{}{}
				}
				_, err := s.RecoverProviderCooldown(p.key, r.observed, r.consent)
				if r.busy {
					<-c.dispatch
				}
				if err == nil || savedCooldown(t, s, p.table) != r.saved || *c.disabled != r.disabled || !slices.Contains(heldProviders(s), c.name) || cooldownRecoveries(t, s) != 0 {
					t.Errorf("%s: err=%v saved=%q disabled=%t holds=%v", r.name, err, savedCooldown(t, s, p.table), *c.disabled, heldProviders(s))
				}
			}
		})
	}
}
