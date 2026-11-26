package flow

import (
	"reflect"
	"testing"
	"time"
)

func TestProviderHoldsDistinguishActiveAndInterrupted(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	for _, table := range []string{"lrclib_cooldown", "cover_art_cooldown"} {
		if _, err := s.db.Exec("INSERT INTO " + table + "(id, until) VALUES(1, 'pending')"); err != nil {
			t.Fatal(err)
		}
	}
	if got := heldProviders(s); !reflect.DeepEqual(got, []string{"LRCLIB", "Cover Art Archive"}) {
		t.Fatalf("interrupted requests: %v", got)
	}
	s.LRCLIB.dispatch <- struct{}{}
	if got := heldProviders(s); !reflect.DeepEqual(got, []string{"Cover Art Archive"}) {
		t.Fatalf("active request reported as interrupted: %v", got)
	}
	<-s.LRCLIB.dispatch
	if _, err := s.db.Exec("UPDATE lrclib_cooldown SET until=? WHERE id=1", time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if got := heldProviders(s); !reflect.DeepEqual(got, []string{"Cover Art Archive"}) {
		t.Fatalf("normal timed cooldown reported as hold: %v", got)
	}
	s.LRCLIB.disabled = true
	if got := heldProviders(s); !reflect.DeepEqual(got, []string{"LRCLIB", "Cover Art Archive"}) {
		t.Fatalf("disabled provider not reported: %v", got)
	}
}

func heldProviders(s *Store) []string {
	var names []string
	for _, hold := range s.ProviderHolds() {
		names = append(names, hold.Name)
	}
	return names
}
