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
		if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
			t.Fatalf("malformed job ran or stopped the queue: %v %v", ran, err)
		}
		requireRecordHeld(t, s, j.ID)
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
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("unreadable publication journal ran or stopped the queue: %v %v", ran, err)
	}
	requireRecordHeld(t, s, j.ID)
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("unreadable publication journal changed")
	}
	raw = fmt.Sprintf(`{"ID":%d,"RecordingSearch":1,"ID":"bad","Pending":"bad"}`, j.ID)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("DELETE FROM edition_capacity_holds"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatalf("job with an invalid identifier ran or stopped the queue: %v %v", ran, err)
	}
	requireRecordHeld(t, s, j.ID)
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("job with invalid identifier changed")
	}
}
