package flow

import (
	"strings"
	"testing"
)

func TestNativePolicyRejectsNULRootAlias(t *testing.T) {
	s, reopen, j, _ := lyricPolicyReviewFixture(t, "changed")
	defer func() { s.Close() }()
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Approved":`, `"Approved\u0000alias":{"keep":"original"},"Approved":`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	p, err := s.PreviewLyricPolicy(j.ID)
	if err != nil || !strings.Contains(p.Blocked, "unsafe") {
		t.Fatalf("preview failed to reject unsafe root key: %v %s", err, p.Blocked)
	}
	if err := s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); err == nil {
		t.Fatal("native policy accepted an unsafe SQLite path")
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("native policy changed raw evidence")
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart changed unsafe saved evidence")
	}
	var held bool
	if err := s.VisitJobs(func(row Job, _ string) {
		if row.ID == j.ID {
			held = row.CapacityHold
		}
	}); err != nil || !held {
		t.Fatalf("unsafe saved evidence not held after restart: %v", err)
	}
}
