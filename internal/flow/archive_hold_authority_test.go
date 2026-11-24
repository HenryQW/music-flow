package flow

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestArchiveJournalPreservesCaseVariantFields(t *testing.T) {
	s, _, j := recoveryFixture(t, false)
	defer s.Close()
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"Revision":`, `"revision":`, 1)
	raw = strings.Replace(raw, `"Message":`, `"message":`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveJournal(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Revision", "Message"} {
		if _, ok := fields[name]; ok {
			t.Errorf("archive duplicated case-variant field %s", name)
		}
		if _, ok := fields[strings.ToLower(name)]; !ok {
			t.Errorf("archive removed case-variant field %s", name)
		}
	}
	var revision int
	var message string
	if err := json.Unmarshal(fields["revision"], &revision); err != nil || revision != j.Revision+1 {
		t.Errorf("revision=%d, error=%v", revision, err)
	}
	if err := json.Unmarshal(fields["message"], &message); err != nil || !strings.Contains(message, "Publication journal archived") {
		t.Errorf("message=%q, error=%v", message, err)
	}
	if string(fields["Pending"]) != "null" {
		t.Errorf("journal not cleared: %s", fields["Pending"])
	}
	var archived string
	if err := s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); err != nil || archived != raw {
		t.Errorf("archive evidence changed: %v", err)
	}
}

func TestArchiveUnusedJournalWithCaseVariantPeerState(t *testing.T) {
	s, _, target := recoveryFixture(t, false)
	defer s.Close()
	data := audio(t, metadata().Tags)
	if err := s.output.WriteFile(target.Pending.New[0].Stage, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	target.Pending.New[0].Hash, err = rootHash(s.output, target.Pending.New[0].Stage)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.save(&target); err != nil {
		t.Fatal(err)
	}
	peer := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other"}}
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	peerRaw := strings.Replace(recoveryBody(t, s, peer.ID), `"State":`, `"state":`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", peerRaw, peer.ID); err != nil {
		t.Fatal(err)
	}
	_, tags, blocked, err := s.JournalRecovery(target.ID)
	if err != nil || blocked != nil || len(tags) != 0 {
		t.Fatalf("preview: tags=%v blocked=%v error=%v", tags, blocked, err)
	}
	if err := s.ArchiveJournal(target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	if recoveryBody(t, s, peer.ID) != peerRaw {
		t.Fatal("peer evidence changed")
	}
}

func TestArchiveJournalRefusesInvalidOtherHold(t *testing.T) {
	for _, scenario := range []string{"invalid-hash", "stale-hash", "invalid-cause", "missing-body"} {
		t.Run(scenario, func(t *testing.T) {
			s, _, target := recoveryFixture(t, false)
			defer s.Close()
			peer := Job{Source: "other.flac", State: "held", Pending: &Journal{Directory: ".staging/other"}}
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			peerRaw := recoveryBody(t, s, peer.ID)
			targetRaw := recoveryBody(t, s, target.ID)
			hash, cause := editionBodyDigest(peerRaw), "synthetic prior evidence"
			holdID := peer.ID
			wantError := ""
			switch scenario {
			case "invalid-hash":
				hash, wantError = "invalid", "invalid edition capacity hold"
			case "stale-hash":
				hash, wantError = strings.Repeat("0", 64), "held job evidence does not match"
			case "invalid-cause":
				cause, wantError = strings.Repeat("x", 3013), "invalid edition capacity hold cause"
			case "missing-body":
				holdID, wantError = peer.ID+1000000, "held job evidence has no saved body"
			}
			if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash,cause) VALUES(?,?,?)", holdID, hash, cause); err != nil {
				t.Fatal(err)
			}
			err := s.ArchiveJournal(target.ID, target.Revision, true)
			if err == nil || !strings.Contains(err.Error(), wantError) {
				t.Errorf("expected %q, got %v", wantError, err)
			}
			if recoveryBody(t, s, target.ID) != targetRaw || recoveryBody(t, s, peer.ID) != peerRaw {
				t.Error("job evidence changed")
			}
			var savedHash, savedCause string
			if err := s.db.QueryRow("SELECT body_hash,cause FROM edition_capacity_holds WHERE job=?", holdID).Scan(&savedHash, &savedCause); err != nil || savedHash != hash || savedCause != cause {
				t.Errorf("hold evidence changed: %v", err)
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM journal_archives WHERE job=?", target.ID).Scan(&count); err != nil || count != 0 {
				t.Errorf("archive rows=%d error=%v", count, err)
			}
		})
	}
}
