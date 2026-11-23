package flow

import (
	"strings"
	"testing"
)

func TestHeldCompleteDuplicateJournalBlocksNativePolicyAndSurvivesRestart(t *testing.T) {
	s, reopen, j, _ := lyricPolicyReviewFixture(t, "changed")
	defer func() { s.Close() }()
	j.State = "held"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	p, err := s.PreviewLyricPolicy(j.ID)
	if err != nil || p.Blocked != "" {
		t.Fatalf("preview: %v %s", err, p.Blocked)
	}
	var base string
	if err := s.db.QueryRow(`SELECT json_remove(body,'$.Pending') FROM jobs WHERE id=?`, j.ID).Scan(&base); err != nil {
		t.Fatal(err)
	}
	raw := strings.TrimSuffix(base, "}") + `,"Pending":{"Old":null,"New":null,"Directory":".staging/old"},"Pending":null}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	p, err = s.PreviewLyricPolicy(j.ID)
	if err != nil || !strings.Contains(p.Blocked, "ambiguous duplicate") {
		t.Fatalf("preview did not block ambiguous journal: %v %s", err, p.Blocked)
	}
	if err := s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); err == nil || !strings.Contains(err.Error(), "ambiguous duplicate") {
		t.Fatalf("native policy did not refuse the ambiguous journal: %v", err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("native policy update changed the saved journal")
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart changed the saved journal")
	}
	assertCapacityHold(t, s, j.ID, true)
}
