package flow

import (
	"strings"
	"testing"
)

func TestSearchMarkerIgnoresUnrelatedTagNames(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Job{Source: "synthetic.flac", State: "review", Message: strings.Repeat("x", MaxInitialRecordBytes), Proposed: Metadata{Tags: map[string][]string{"SearchAttempt": {"ordinary tag"}}}}
	if err := s.save(&j); err != nil {
		t.Errorf("unrelated tag imposed search limit: %v", err)
	}
	small := Job{Source: "small.flac", State: "review", Proposed: Metadata{Verified: map[string]Verification{"SearchAttempt": {Evidence: "ordinary identifier"}}}}
	if err := s.save(&small); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,?,json_object('SearchAttempt',json_object('future',1))) WHERE id=?`, "$."+strings.Repeat("x", 257), small.ID); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	marked, err := storedSearchVariantMarker(tx, small.ID)
	if err != nil {
		t.Fatal(err)
	}
	if marked {
		t.Fatal("unrelated identifier was treated as saved search evidence")
	}
}

func TestEditionTimestampDoesNotBlockRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "synthetic.flac", State: "queued", AcceptedEditionReuse: &AcceptedEditionReuse{}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedEditionReuse.ApprovedAt','bad') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	other := Job{Source: "independent.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("edition evidence changed")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated job blocked: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
}

func TestScalarSearchEvidenceAfterEarlierTimeErrorDoesNotBlockRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "synthetic.flac", State: "queued", Retry: &PublicationRetry{}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Retry.Due','bad','$.SearchAttempt','future') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	other := Job{Source: "independent.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("saved evidence changed")
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatalf("unrelated job blocked: %v %v", ran, err)
	}
	assertCapacityHold(t, s, j.ID, true)
}
