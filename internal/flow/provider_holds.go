package flow

import (
	"database/sql"
	"errors"
	"time"
)

// ProviderHolds reports providers whose saved cooldown needs investigation.
// An active request is omitted because its pending marker is not yet a hold.
func (s *Store) ProviderHolds() []string {
	var holds []string
	if providerCooldownHeld(s.db, s.LRCLIB.dispatch, &s.LRCLIB.disabled, "SELECT until FROM lrclib_cooldown WHERE id=1") {
		holds = append(holds, "LRCLIB")
	}
	if providerCooldownHeld(s.db, s.coverArt.dispatch, &s.coverArt.disabled, "SELECT until FROM cover_art_cooldown WHERE id=1") {
		holds = append(holds, "Cover Art Archive")
	}
	return holds
}

func providerCooldownHeld(db *sql.DB, dispatch chan struct{}, disabled *bool, query string) bool {
	select {
	case dispatch <- struct{}{}:
		defer func() { <-dispatch }()
	default:
		return false
	}
	if *disabled {
		return true
	}
	var saved string
	err := db.QueryRow(query).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil || saved == "pending" {
		return true
	}
	_, err = time.Parse(time.RFC3339Nano, saved)
	return err != nil
}
