package flow

import (
	"reflect"
	"strings"
	"testing"
)

// An identifier verified after the journal was staged is absent from the
// staged copy. Recovery must hold instead of publishing without it.
func TestStagedRecoveryHoldsMissingVerifiedIdentifier(t *testing.T) {
	s, _, j := retryFixture(t, true)
	defer s.Close()
	const id = "8f0e0b6d-2c3c-4a59-9a0e-3f4b5a6c7d8e"
	j.Approved.Tags["MUSICBRAINZ_TRACKID"] = []string{id}
	j.Approved.Verified["MUSICBRAINZ_TRACKID"] = Verification{Values: []string{id}, Evidence: "Synthetic later decision"}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	files := recoveryFiles(t, s)
	got := runJob(t, s)
	if got.State != "held" || !strings.Contains(got.Message, "MUSICBRAINZ_TRACKID (approved value missing") {
		t.Fatalf("published without the verified identifier: %s %s", got.State, got.Message)
	}
	if !reflect.DeepEqual(got.Pending, j.Pending) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("hold changed the journal or files")
	}
}
