package flow

import (
	"fmt"
	"testing"
)

func TestRecordingMalformedJobFailsClosed(t *testing.T) {
	for _, raw := range []string{
		`{"RecordingSearch":{"Selected":`,
		`{"RecordingSearch":{"Selected":{"Inspection":{"Number":"wrong"}}}}`,
	} {
		s, _ := testStore(t)
		j := Job{Source: "broken.flac", State: "queued"}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ProcessOne(t.Context()); err == nil {
			t.Fatalf("malformed job was accepted: %s", raw)
		}
		if got := recoveryBody(t, s, j.ID); got != raw {
			t.Fatal("malformed job changed")
		}
		s.Close()
	}
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "pending.flac", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf(`{"ID":%d,"RecordingSearch":{},"Pending":"unknown"}`, j.ID)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcessOne(t.Context()); err == nil {
		t.Fatal("unreadable publication journal was accepted")
	}
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("unreadable publication journal changed")
	}
	raw = fmt.Sprintf(`{"ID":%d,"RecordingSearch":1,"ID":"bad","Pending":"bad"}`, j.ID)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProcessOne(t.Context()); err == nil {
		t.Fatal("later invalid job identifier was hidden by recording error")
	}
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("job with invalid identifier changed")
	}
}
