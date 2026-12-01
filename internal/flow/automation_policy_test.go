package flow

import (
	"strings"
	"testing"
)

// The policy is the single approval for automation. Refusals must save
// nothing, a stale form must not overwrite a newer decision, and every saved
// change keeps the exact consent text that was shown.
func TestAutomationPolicyChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	changes := func() int {
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM automation_policy_changes").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	p, err := s.AutomationPolicy()
	if err != nil || p.Revision != 0 || p.Mode != AutomationOff {
		t.Fatalf("new store policy = %+v, %v", p, err)
	}
	for _, c := range []struct {
		mode    string
		consent bool
		want    string
	}{
		{AutomationDryRun, false, "confirm the dry-run"},
		{AutomationActive, false, "confirm the active automation"},
		{"Dry-Run", true, "supported automation mode"},
	} {
		if _, err := s.SetAutomationPolicy(c.mode, 0, c.consent); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s consent=%t: %v", c.mode, c.consent, err)
		}
	}
	if changes() != 0 {
		t.Fatal("a refused change was saved")
	}
	p, err = s.SetAutomationPolicy(AutomationDryRun, 0, true)
	if err != nil || p.Revision != 1 || !p.DryRun() || p.Rules != AutomationRuleVersion {
		t.Fatalf("start dry-run = %+v, %v", p, err)
	}
	if _, err := s.SetAutomationPolicy(AutomationOff, 0, false); err == nil || !strings.Contains(err.Error(), "reload") {
		t.Fatalf("stale form accepted: %v", err)
	}
	if p, err = s.SetAutomationPolicy(AutomationOff, 1, false); err != nil || p.Revision != 2 || p.DryRun() {
		t.Fatalf("turn off = %+v, %v", p, err)
	}
	var consent string
	if err := s.db.QueryRow("SELECT consent FROM automation_policy_changes WHERE revision=1").Scan(&consent); err != nil || consent != AutomationDryRunConsent {
		t.Fatalf("saved consent %q, %v", consent, err)
	}
	if changes() != 2 {
		t.Fatalf("changes = %d, want 2", changes())
	}
	if _, err := s.db.Exec("UPDATE automation_policy SET mode='dry-run', rules=?", AutomationRuleVersion-1); err != nil {
		t.Fatal(err)
	}
	if p, err := s.AutomationPolicy(); err != nil || p.DryRun() {
		t.Fatalf("dry-run saved under other rules runs: %+v, %v", p, err)
	}
	if _, err := s.db.Exec("DELETE FROM automation_policy"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AutomationPolicy(); err == nil {
		t.Fatal("removed policy with history read as a fresh start")
	}
	if _, err := s.db.Exec("INSERT INTO automation_policy(id,revision,mode,rules,at) VALUES(1,2,'off',?,'2026-01-01T00:00:00Z')", AutomationRuleVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("UPDATE automation_policy SET at='damaged'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AutomationPolicy(); err == nil {
		t.Fatal("damaged policy read as valid")
	}
	if _, err := s.SetAutomationPolicy(AutomationDryRun, 2, true); err == nil {
		t.Fatal("damaged policy overwritten")
	}
}
