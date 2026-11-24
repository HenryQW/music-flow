package flow

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestLinkedGenreJournalDiagnosticBoundaries(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := acceptedChineseGenre(t, s)
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, _, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	evidence, err := json.Marshal(linked.LinkPrior.Review.FirstChineseGenre)
	if err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, linked.ID)
	needle := `"FirstChineseGenre":` + string(evidence)
	if strings.Count(raw, needle) != 1 || strings.Count(raw, `"Pending":null`) != 1 {
		t.Fatal("fixture lacks unique genre or journal")
	}
	bad := strings.Replace(raw, needle, `"FirstChineseGenre":{"Unsupported":"retain",`+string(evidence[1:]), 1)
	bad = strings.Replace(bad, `"Pending":null`, `"Pending":{"Directory":".staging/synthetic"}`, 1)
	for name, candidate := range map[string]string{
		"link":   strings.Replace(bad, `"LinkPrior":`, `"linkprior":`, 1),
		"review": strings.Replace(bad, `"Review":`, `"review":`, 1),
		"genre":  strings.Replace(bad, `"FirstChineseGenre":`, `"firstchinesegenre":`, 1),
	} {
		t.Run("case variant "+name, func(t *testing.T) {
			_, err := checkRawPendingJournal(s.db, linked.ID, candidate)
			if !errors.Is(err, errUnsupportedPendingJournal) {
				t.Fatalf("valid case variant refused journal hold: %v", err)
			}
		})
	}
	for name, corrupt := range map[string]string{
		"additional unknown bridge field": strings.Replace(bad, `"Unsupported":"retain"`, `"Unsupported":"retain","OtherUnknown":true`, 1),
		"unsafe unknown key":              strings.Replace(bad, `"Unsupported":"retain"`, `"Bad\u0000Key":"retain"`, 1),
		"unsafe nested key":               strings.Replace(bad, `"Unsupported":"retain"`, `"Unsupported":{"Bad\u0000Key":true}`, 1),
		"invalid bridge value":            titleWireSet(t, s.db, bad, "$.LinkPrior.Review.FirstChineseGenre.Phase", "null"),
		"duplicate ancestor":              strings.Replace(bad, `"LinkPrior":`, `"LinkPrior":null,"LinkPrior":`, 1),
		"invalid revision":                titleWireSet(t, s.db, bad, "$.Revision", `"invalid"`),
		"wrong source":                    titleWireSet(t, s.db, bad, "$.Source", `"wrong.flac"`),
		"wrong id":                        titleWireSet(t, s.db, bad, "$.ID", "-1"),
		"invalid state":                   titleWireSet(t, s.db, bad, "$.State", `"invalid"`),
		"invalid profile":                 titleWireSet(t, s.db, bad, "$.Profile", `"invalid"`),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := checkRawPendingJournal(s.db, linked.ID, corrupt)
			if err == nil || errors.Is(err, errUnsupportedPendingJournal) {
				t.Fatalf("unrelated error accepted as journal hold: %v", err)
			}
			if recoveryBody(t, s, linked.ID) != raw {
				t.Fatal("diagnostic changed the saved job")
			}
		})
	}
	editionRawStore(t, s, linked, bad)
	if err := s.initializeQueue(); err != nil {
		t.Fatal(err)
	}
	assertCapacityHold(t, s, linked.ID, true)
	if recoveryBody(t, s, linked.ID) != bad || s.checkOtherPublications(99999) == nil {
		t.Fatal("journal or evidence changed, or publication was not blocked")
	}
	s.Close()
	s = reopen()
	if recoveryBody(t, s, linked.ID) != bad || s.checkOtherPublications(99999) == nil {
		t.Fatal("restart changed evidence or allowed publication")
	}
	_, err = checkRawPendingJournal(s.db, linked.ID, bad+" ")
	if err == nil || errors.Is(err, errUnsupportedPendingJournal) {
		t.Fatalf("changed held body was accepted: %v", err)
	}
}
