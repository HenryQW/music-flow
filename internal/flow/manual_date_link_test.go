package flow

import (
	"reflect"
	"strings"
	"testing"
)

func TestManualDateLinkRequiresSeparateDiscard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	incoming := saveManualWithITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
	published := identityApprovalReview(t, s, "other/old.flac", mbReleaseID, 1)
	published.Proposed.Tags["DATE"] = []string{"2019-02-03"}
	if err := s.save(&published); err != nil {
		t.Fatal(err)
	}
	published = saveApprovalIdentity(t, s, jobAt(t, s, published.Source))
	published = markPublishedForDateLink(t, s, identityApprove(t, s, published, false))
	before, files := initialRawState(t, s), recoveryFiles(t, s)
	err := s.Link(incoming.ID, incoming.Revision, published.ID, published.Revision, "Independent same recording and edition evidence")
	if err == nil {
		linked := jobAt(t, s, incoming.Source)
		if linked.DraftDate != nil || linked.LinkPrior == nil || linked.LinkPrior.Review.DraftDate == nil {
			t.Fatal("unexpected linked date evidence")
		}
		if err := s.DecideIdentity(linked.ID, linked.Revision, true, nil, "Different identity considered separately"); err != nil {
			t.Fatal(err)
		}
		linked = jobAt(t, s, incoming.Source)
		if _, _, blocked, err := s.LinkCancellation(linked.ID); err != nil || blocked == nil {
			t.Fatalf("later decision did not block cancellation: %v %v", blocked, err)
		}
		if err := s.DecideIdentity(linked.ID, linked.Revision, false, nil, ""); err != nil {
			t.Fatal(err)
		}
		linked = jobAt(t, s, incoming.Source)
		if err := s.Approve(linked.ID, linked.Revision, *linked.Approved, "Separate same identity processing approval", true, false, false, true, linked.Profile); err != nil {
			t.Fatal(err)
		}
		linked = jobAt(t, s, incoming.Source)
		if linked.Approved.Value("DATE") != "2019-02-03" {
			t.Fatalf("unexpected approved date: %s", linked.Approved.Value("DATE"))
		}
		t.Fatalf("link deactivated separately consented 2021-03-04 and later approval used %s", linked.Approved.Value("DATE"))
	}
	if !strings.Contains(err.Error(), "manual DATE") {
		t.Fatalf("unexpected refusal: %v", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("refused link changed saved evidence or files")
	}
	if err := s.SetFirstDate(incoming.ID, incoming.Revision, incoming.SourceHash, "", "", false, false); err == nil {
		t.Fatal("date discarded without consent")
	}
	if err := s.SetFirstDate(incoming.ID, incoming.Revision, incoming.SourceHash, "", "", false, true); err != nil {
		t.Fatal(err)
	}
	incoming = jobAt(t, s, incoming.Source)
	itunes := *incoming.ITunesDateReview()
	if err := s.Link(incoming.ID, incoming.Revision, published.ID, published.Revision, "Independent same recording and edition evidence"); err != nil {
		t.Fatalf("link refused after separate discard: %v", err)
	}
	linked, old, blocked, err := s.LinkCancellation(incoming.ID)
	if err != nil || blocked != nil {
		t.Fatalf("cancellation blocked: %v %v", blocked, err)
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	incoming = jobAt(t, s, incoming.Source)
	if incoming.DraftDate != nil || !reflect.DeepEqual(incoming.ITunesDateReview(), &itunes) || incoming.Approved != nil {
		t.Fatal("cancellation failed to restore independent review")
	}
	incoming = saveManualWithITunesDate(t, s, incoming)
	old = jobAt(t, s, published.Source)
	oldRaw := recoveryBody(t, s, old.ID)
	raw := recoveryBody(t, s, incoming.ID)
	future := strings.Replace(raw, `"ITunesDateReview":{`, `"ITunesDateReview":{"FutureEvidence":"preserve",`, 1)
	if future == raw {
		t.Fatal("missing iTunes review in saved fixture")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", future, incoming.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(incoming.ID, incoming.Revision, old.ID, old.Revision, "Independent identity evidence"); err == nil {
		t.Fatal("unknown saved date evidence was accepted")
	}
	if recoveryBody(t, s, incoming.ID) != future || recoveryBody(t, s, old.ID) != oldRaw {
		t.Fatal("refusal rewrote unknown saved evidence")
	}
}
