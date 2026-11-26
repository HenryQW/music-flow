package flow

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// A provider announced a backoff longer than the recovery pause, but saving it
// failed. Recovery must not save a shorter pause than the known backoff.
func TestCooldownRecoveryKeepsKnownBackoff(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	s.LRCLIB.interval = 0
	if _, err := s.db.Exec(`INSERT INTO lrclib_cooldown(id,until) VALUES(1,'2000-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`CREATE TRIGGER reject BEFORE UPDATE ON lrclib_cooldown WHEN NEW.until <> 'pending' BEGIN SELECT RAISE(FAIL,'synthetic'); END`); err != nil {
		t.Fatal(err)
	}
	s.LRCLIB.client.Transport = dispatchTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {"7200"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if _, _, err := s.LRCLIB.search(t.Context(), "t", "a"); err == nil {
		t.Fatal("failed cooldown save accepted")
	}
	if _, err := s.db.Exec("DROP TRIGGER reject"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecoverProviderCooldown("lrclib", "pending", true); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, savedCooldown(t, s, "lrclib_cooldown"))
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(at) < 119*time.Minute {
		t.Fatalf("recovery saved %v, shorter than the announced 2h backoff", time.Until(at).Round(time.Minute))
	}
}
