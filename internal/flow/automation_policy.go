package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Automation modes. Active approval requires explicit consent.
const (
	AutomationOff    = "off"
	AutomationDryRun = "dry-run"
	AutomationActive = "active"
)

// AutomationRuleVersion names the completion and identity rules that a dry-run
// evaluates. Change it whenever a rule or threshold changes, so recorded
// results from older rules are never read as current.
const AutomationRuleVersion = 6

const automationPolicySchema = `
CREATE TABLE IF NOT EXISTS automation_policy(id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision > 0),
 mode TEXT NOT NULL CHECK(mode IN ('off','dry-run')), rules INTEGER NOT NULL, at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS automation_active_policy(id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS automation_policy_changes(id INTEGER PRIMARY KEY, revision INTEGER NOT NULL UNIQUE, mode TEXT NOT NULL,
 rules INTEGER NOT NULL, at TEXT NOT NULL, consent TEXT NOT NULL);`

// AutomationDryRunConsent is the exact text the administrator confirms before
// a dry-run starts. History of each change keeps the text that was confirmed.
const AutomationDryRunConsent = "Check each song in Review with the rules of automatic approval. The app can send requests to MusicBrainz, and it can ask Lidarr for its download queue. For a song that the rules allow, it uses the saved AcoustID result, or it sends the audio fingerprint and the length to AcoustID. It saves the result of each check. It approves nothing, queues nothing and publishes nothing."

const AutomationActiveConsent = "The app approves songs and puts them in the queue without asking you, when they pass the present rules for a complete import, the match and the audio. The app can send requests to MusicBrainz, ask Lidarr for its download queue, and send the audio fingerprint and the length to AcoustID. You can check and correct each decision later. Files that do not change and an empty queue do not prove that no other program still writes them."

// AutomationPolicy is the saved automation decision. Revision 0 means no
// decision was ever saved; the mode is then off.
type AutomationPolicy struct {
	Revision int64
	Mode     string
	Rules    int
	At       time.Time
}

// DryRun reports a dry-run that the administrator started under the current
// rules. A dry-run saved under other rules is not run; it needs new consent.
func (p AutomationPolicy) DryRun() bool {
	return p.Mode == AutomationDryRun && p.Rules == AutomationRuleVersion
}

func (p AutomationPolicy) Active() bool {
	return p.Mode == AutomationActive && p.Rules == AutomationRuleVersion
}

func (p AutomationPolicy) evaluates() bool { return p.DryRun() || p.Active() }

func readAutomationPolicy(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (AutomationPolicy, error) {
	var p AutomationPolicy
	var at string
	err := q.QueryRowContext(ctx, "SELECT revision, mode, rules, at FROM automation_policy WHERE id=1").Scan(&p.Revision, &p.Mode, &p.Rules, &at)
	if errors.Is(err, sql.ErrNoRows) {
		// No saved decision is off, unless changes were recorded: then the
		// policy record was removed and must not read as a fresh start.
		var changes int
		if err = q.QueryRowContext(ctx, "SELECT count(*) FROM automation_policy_changes").Scan(&changes); err != nil {
			return AutomationPolicy{}, err
		}
		if changes > 0 {
			return AutomationPolicy{}, errors.New("saved automation policy is missing although its history exists; it was not replaced")
		}
		return AutomationPolicy{Mode: AutomationOff, Rules: AutomationRuleVersion}, nil
	}
	if err != nil {
		return AutomationPolicy{}, err
	}
	if p.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
		return AutomationPolicy{}, errors.New("saved automation policy is damaged; it was preserved")
	}
	var active int
	if err := q.QueryRowContext(ctx, "SELECT count(*) FROM automation_active_policy WHERE id=1 AND revision=?", p.Revision).Scan(&active); err != nil {
		return AutomationPolicy{}, err
	}
	if active == 1 {
		if p.Mode != AutomationDryRun {
			return AutomationPolicy{}, errors.New("saved automation policy is damaged; it was preserved")
		}
		p.Mode = AutomationActive
	}
	if p.Mode != AutomationOff && p.Mode != AutomationDryRun && p.Mode != AutomationActive {
		return AutomationPolicy{}, errors.New("saved automation policy is damaged; it was preserved")
	}
	return p, nil
}

// AutomationPolicy returns the saved policy. A read error is returned, never
// treated as off, so a damaged record stays visible.
func (s *Store) AutomationPolicy() (AutomationPolicy, error) {
	return readAutomationPolicy(context.Background(), s.db)
}

// SetAutomationPolicy saves a new mode when the caller saw the current
// revision. Starting a dry-run needs consent to the exact displayed text.
// Turning automation off needs no consent. A damaged saved policy refuses
// every change, so it stays visible; it is never evaluated as a dry-run.
func (s *Store) SetAutomationPolicy(mode string, observed int64, consent bool) (AutomationPolicy, error) {
	switch mode {
	case AutomationOff, AutomationDryRun, AutomationActive:
	default:
		return AutomationPolicy{}, errors.New("select a supported automation mode")
	}
	if mode == AutomationActive && !consent {
		return AutomationPolicy{}, errors.New("confirm the active automation statement before starting it")
	}
	if mode == AutomationDryRun && !consent {
		return AutomationPolicy{}, errors.New("confirm the dry-run statement before starting it")
	}
	// Let an admitted request reach response headers before committing a
	// policy change. Waiting providers have not acquired the read lock.
	s.automationDispatch.Lock()
	defer s.automationDispatch.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	var saved AutomationPolicy
	err := s.update(func(tx *sql.Tx) error {
		current, err := readAutomationPolicy(context.Background(), tx)
		if err != nil {
			return err
		}
		if current.Revision != observed {
			return errors.New("automation policy changed; reload before saving")
		}
		if current.Mode == mode && current.Rules == AutomationRuleVersion && current.Revision > 0 {
			saved = current
			return nil
		}
		saved = AutomationPolicy{Revision: current.Revision + 1, Mode: mode, Rules: AutomationRuleVersion, At: time.Now().UTC()}
		at := saved.At.Format(time.RFC3339Nano)
		storedMode := saved.Mode
		if storedMode == AutomationActive {
			storedMode = AutomationDryRun
		}
		if _, err := tx.Exec("DELETE FROM automation_active_policy"); err != nil {
			return err
		}
		if mode == AutomationActive {
			if _, err := tx.Exec("INSERT INTO automation_active_policy(id,revision) VALUES(1,?)", saved.Revision); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("INSERT INTO automation_policy(id,revision,mode,rules,at) VALUES(1,?,?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision, mode=excluded.mode, rules=excluded.rules, at=excluded.at", saved.Revision, storedMode, saved.Rules, at); err != nil {
			return err
		}
		text := ""
		if mode == AutomationDryRun {
			text = AutomationDryRunConsent
		} else if mode == AutomationActive {
			text = AutomationActiveConsent
		}
		_, err = tx.Exec("INSERT INTO automation_policy_changes(revision,mode,rules,at,consent) VALUES(?,?,?,?,?)", saved.Revision, saved.Mode, saved.Rules, at, text)
		return err
	})
	if err != nil {
		return AutomationPolicy{}, fmt.Errorf("save automation policy: %w", err)
	}
	return saved, nil
}

// automationDispatchKey carries the policy check of one dry-run pass.
type automationDispatchKey struct{}

func lockAutomationDispatch(ctx context.Context) (func(), error) {
	if lock, ok := ctx.Value(automationDispatchKey{}).(func(context.Context) (func(), error)); ok {
		return lock(ctx)
	}
	return func() {}, nil
}
