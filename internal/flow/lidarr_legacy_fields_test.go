package flow

import (
	"encoding/json"
	"testing"
)

func TestLidarrLegacyFieldsSurviveRetry(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	_, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_set(json_remove(body,'$.State'),'$.state','error','$.FutureEvidence',json_object('keep',42))`)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.LidarrAction(1, 1, "retry"); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if string(got["FutureEvidence"]) != `{"keep":42}` {
		t.Fatalf("unknown evidence lost: %s", raw)
	}
}

func TestLidarrLegacyLowercaseStateIsInspected(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/absent.flac")
	if _, err := s.db.Exec(`UPDATE lidarr_hints SET body=json_set(json_remove(body,'$.State'),'$.state','pending')`); err != nil {
		t.Fatal(err)
	}
	if err := s.drainLidarrHints(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := hintStatus(t, s).Hints[0]; got.State != "deferred" || got.MissingRetryDue.IsZero() {
		t.Fatalf("legacy report was not inspected: %+v", got)
	}
}

func TestLidarrAmbiguousLegacyFieldsStayHeld(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	recordReport(t, s, "/reported/synthetic.flac")
	const raw = `{"State":"error","ſtate":"pending","FutureEvidence":42}`
	if _, err := s.db.Exec("UPDATE lidarr_hints SET body=?", raw); err != nil {
		t.Fatal(err)
	}
	status, err := s.LidarrStatus()
	if err != nil || len(status.Hints) != 1 || !status.Hints[0].Invalid {
		t.Fatalf("ambiguous keys were accepted: %+v %v", status, err)
	}
	if err := s.LidarrAction(1, 1, "retry"); err == nil {
		t.Fatal("ambiguous report changed")
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM lidarr_hints WHERE id=1").Scan(&after); err != nil || after != raw {
		t.Fatalf("evidence changed: %q %v", after, err)
	}
}
