package flow

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"time"
)

// ProviderHold names one provider whose saved cooldown needs investigation.
// Observed is the saved marker that the administrator sees. Unreadable means
// the marker could not be read, so recovery is not offered.
type ProviderHold struct {
	Provider, Name, Observed string
	Unreadable               bool
}

// providerCooldown is the durable and in-process cooldown state of one
// provider family. The dispatch slot serializes every access to disabled.
type providerCooldown struct {
	key, name, table string
	dispatch         chan struct{}
	disabled         *bool
	pace             *pace
}

func (s *Store) providerCooldowns() []providerCooldown {
	return []providerCooldown{
		{"qq-music", "QQ Music", "qq_music_cooldown", s.QQMusic.dispatch, &s.QQMusic.disabled, &s.QQMusic.pace},
		{"lrclib", "LRCLIB", "lrclib_cooldown", s.LRCLIB.dispatch, &s.LRCLIB.disabled, &s.LRCLIB.pace},
		{"cover-art-archive", "Cover Art Archive", "cover_art_cooldown", s.coverArt.dispatch, &s.coverArt.disabled, &s.coverArt.pace},
	}
}

func (s *Store) providerCooldown(key string) (providerCooldown, bool) {
	for _, p := range s.providerCooldowns() {
		if p.key == key {
			return p, true
		}
	}
	return providerCooldown{}, false
}

// ProviderHolds reports providers whose saved cooldown needs investigation.
// An active request is omitted because its pending marker is not yet a hold.
func (s *Store) ProviderHolds() []ProviderHold {
	var holds []ProviderHold
	for _, p := range s.providerCooldowns() {
		if hold, ok := p.held(s.db); ok {
			holds = append(holds, hold)
		}
	}
	return holds
}

func (p providerCooldown) held(db *sql.DB) (ProviderHold, bool) {
	select {
	case p.dispatch <- struct{}{}:
		defer func() { <-p.dispatch }()
	default:
		return ProviderHold{}, false
	}
	hold := ProviderHold{Provider: p.key, Name: p.name}
	err := db.QueryRow("SELECT until FROM " + p.table + " WHERE id=1").Scan(&hold.Observed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		hold.Unreadable = true
		return hold, true
	}
	if *p.disabled || hold.Observed == "pending" {
		return hold, true
	}
	if err != nil {
		return hold, false
	}
	_, err = time.Parse(time.RFC3339Nano, hold.Observed)
	return hold, err != nil
}

// providerRecoveryPause replaces a provider backoff that never arrived. The
// real backoff is unknown, so the pause is deliberately conservative.
const providerRecoveryPause = time.Hour

// RecoverProviderCooldown replaces an interrupted, invalid or disabled
// cooldown with a pause of at least one hour, or the longer backoff the
// provider announced in this process, and records the change. It sends no provider
// request and grants no provider permission. It refuses while a request is
// active, when the saved marker differs from observed, and while a valid
// cooldown has not ended. It returns a notice for the administrator.
func (s *Store) RecoverProviderCooldown(provider, observed string, consent bool) (string, error) {
	if !consent {
		return "", errors.New("confirm the separate cooldown recovery consent; nothing was changed")
	}
	p, ok := s.providerCooldown(provider)
	if !ok {
		return "", errors.New("choose one listed provider; nothing was changed")
	}
	select {
	case p.dispatch <- struct{}{}:
		defer func() { <-p.dispatch }()
	default:
		return "", fmt.Errorf("%s has a request in progress; nothing was changed. Reload Repair after it ends", p.name)
	}
	until := time.Now().Add(providerRecoveryPause).UTC()
	// A backoff the provider announced but that could not be saved is still
	// known in memory. Never save a shorter pause than that backoff.
	p.pace.mu.Lock()
	if p.pace.next.After(until) {
		until = p.pace.next.UTC()
	}
	p.pace.mu.Unlock()
	if err := p.recover(s.db, observed, until); err != nil {
		return "", err
	}
	// The saved pause is committed, so requests may run again after it.
	*p.disabled = false
	notice := fmt.Sprintf("%s cooldown recovered. Its next request waits until %s UTC. No provider request was sent.", p.name, until.Format("2006-01-02 15:04:05"))
	if p.key == "qq-music" {
		notice += " QQ Music permission and rights stay unverified, and each search still needs its own consent."
	}
	return notice, nil
}

// recover saves until and an audit record in one transaction. The caller holds
// the dispatch slot.
func (p providerCooldown) recover(db *sql.DB, observed string, until time.Time) error {
	failed := func(err error) error {
		log.Printf("%s cooldown recovery failed: %v", p.name, err)
		return fmt.Errorf("%s cooldown could not be recovered; the hold stays", p.name)
	}
	tx, err := db.Begin()
	if err != nil {
		return failed(err)
	}
	defer tx.Rollback()
	// Take the SQLite writer lock before comparing and saving.
	if _, err = tx.Exec("UPDATE " + p.table + " SET until=until WHERE 0"); err != nil {
		return failed(err)
	}
	var saved string
	err = tx.QueryRow("SELECT until FROM " + p.table + " WHERE id=1").Scan(&saved)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return failed(err)
	}
	absent := err != nil
	at, invalid := time.Parse(time.RFC3339Nano, saved)
	switch {
	case saved != observed:
		return fmt.Errorf("%s cooldown changed after Repair showed it; nothing was changed. Reload Repair and check it again", p.name)
	case invalid == nil && at.After(time.Now()):
		return fmt.Errorf("%s cooldown runs until %s UTC and is never shortened; nothing was changed", p.name, at.UTC().Format("2006-01-02 15:04:05"))
	case !*p.disabled && (absent || invalid == nil):
		return fmt.Errorf("%s has no interrupted cooldown; nothing was changed", p.name)
	}
	value := until.Format(time.RFC3339Nano)
	if _, err = tx.Exec("INSERT INTO "+p.table+"(id,until) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET until=excluded.until", value); err != nil {
		return failed(err)
	}
	if _, err = tx.Exec("INSERT INTO provider_cooldown_recoveries(provider,at,observed,until) VALUES(?,?,?,?)", p.key, time.Now().UTC().Format(time.RFC3339Nano), saved, value); err != nil {
		return failed(err)
	}
	if err = tx.Commit(); err != nil {
		return failed(err)
	}
	return nil
}
