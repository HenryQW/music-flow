package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func itunesDateFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReviewVariant(t, s, "date")
	j.Proposed.Tags["DATE"] = []string{"1999"}
	j.Proposed.Tags["YEAR"] = []string{"1999", "2000"}
	j.Proposed.Tags["CUSTOM"] = []string{"unrelated"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent digital label inventory", "All positions match the documented edition inventory dated 2020-02-07.", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func saveITunesDate(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	_, binding, stamp, day, _, err := s.ITunesDatePage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stamp != "2020-02-07T08:00:00Z" || day != "2020-02-07" {
		t.Fatal(stamp, day)
	}
	if err = s.ReviewITunesDate(j.ID, j.Revision, binding, "The independent edition label confirms its release date was 2020-02-07.", true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func resolveITunesDate(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.ResolveITunesDates(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestITunesDateApprovalsAndRestart(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := itunesDateFixture(t, s)
			_, binding, _, _, _, err := s.ITunesDatePage(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			before := recoveryBody(t, s, j.ID)
			if err = s.ReviewITunesDate(j.ID, j.Revision, binding, "Independent edition date", false); err == nil {
				t.Fatal("missing choice consent")
			}
			if err = s.ReviewITunesDate(j.ID, j.Revision, binding, j.ITunesEditionDraft().Note, true); err == nil {
				t.Fatal("reused edition evidence")
			}
			if err = s.ReviewITunesDate(j.ID, j.Revision, binding, "Independent evidence without the actual date.", true); err == nil {
				t.Fatal("evidence omitted the observed day")
			}
			if recoveryBody(t, s, j.ID) != before {
				t.Fatal("refusal changed the job")
			}
			j = saveITunesDate(t, s, j)
			if j.Approved != nil || j.Pending != nil || len(s.queued) != 0 {
				t.Fatal("choice granted processing authority")
			}
			if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing approval", false, false, false, true, j.Profile); err == nil {
				t.Fatal("missing resolution accepted")
			}
			if err = s.ResolveITunesDates(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), false); err == nil {
				t.Fatal("missing resolution consent")
			}
			j = resolveITunesDate(t, s, j)
			choice := *j.ITunesDateReview()
			wire := append([]byte(nil), j.CollectionObservation.Retained.Wire...)
			j = identityApprove(t, s, j, initial)
			if j.Approved.Value("DATE") != "2020-02-07" || j.FieldSources["DATE"] != "iTunes" || !reflect.DeepEqual(j.Approved.Tags["YEAR"], []string{"1999", "2000"}) || !reflect.DeepEqual(j.Approved.Tags["CUSTOM"], []string{"unrelated"}) {
				t.Fatal("incorrect date, provenance or unrelated metadata")
			}
			if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &choice) || !reflect.DeepEqual([]byte(j.AcceptedITunesEdition.Collection.Retained.Wire), wire) {
				t.Fatal("lost date review or native collection")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &choice) || !reflect.DeepEqual([]byte(j.AcceptedITunesEdition.Collection.Retained.Wire), wire) {
				t.Fatal("restart lost evidence")
			}
		})
	}
}

func TestITunesDatePriorityAndManual(t *testing.T) {
	for _, mode := range []string{"itunes", "musicbrainz", "manual-equal"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := itunesDateFixture(t, s)
			j = saveDate(t, s, j)
			j = saveITunesDate(t, s, j)
			if mode == "manual-equal" {
				if err := s.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2020-02-07", "My independent dated label copy", true, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			order := s.Settings().Priority
			if mode == "musicbrainz" {
				for i, name := range order {
					if name == "MusicBrainz" {
						order[0], order[i] = order[i], order[0]
						break
					}
				}
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			j = resolveITunesDate(t, s, j)
			choice, mb, manual := *j.ITunesDateReview(), *j.RecordingDateChoice(), j.DraftDate
			j = identityApprove(t, s, j, false)
			wantSource, wantDate := "iTunes", "2020-02-07"
			if mode == "musicbrainz" {
				wantSource, wantDate = "MusicBrainz", "2019-12-31"
			}
			if mode == "manual-equal" {
				wantSource = "manual"
			}
			if j.FieldSources["DATE"] != wantSource || j.Approved.Value("DATE") != wantDate || !reflect.DeepEqual(j.AcceptedReleaseDate, &mb) || !reflect.DeepEqual(j.AcceptedITunesEdition.DateReview, &choice) {
				t.Fatal("lost priority, provenance or independent evidence")
			}
			if mode == "manual-equal" && (manual == nil || j.TrackCorrections["DATE"].Note != manual.Correction.Note) {
				t.Fatal("lost manual evidence")
			}
		})
	}
}

func TestITunesDateStaleSourceAndPriority(t *testing.T) {
	for _, stale := range []string{"source", "order", "date", "year", "decision"} {
		t.Run(stale, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := resolveITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
			switch stale {
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
					t.Fatal(err)
				}
			case "order":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "decision":
				j = saveDate(t, s, j)
			case "date", "year":
				j.Proposed.Tags[strings.ToUpper(stale)] = []string{"changed"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			before := recoveryBody(t, s, j.ID)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing approval", false, false, false, true, j.Profile); err == nil {
				t.Fatal("accepted stale", stale)
			}
			if recoveryBody(t, s, j.ID) != before {
				t.Fatal("refusal changed evidence")
			}
		})
	}
}

func approvedITunesDate(t *testing.T, s *Store) Job {
	t.Helper()
	return identityApprove(t, s, resolveITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s))), false)
}

func conflictingImportedDate(t *testing.T, s *Store, path string) Job {
	t.Helper()
	j := dateReview(t, s, path, "2021", 3)
	j.Proposed.Tags["DATE"] = []string{"2021"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, path)
}

func markPublishedForDateLink(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	j.State, j.PublishedStem = "published", "library/a"
	if err := s.output.WriteFile("library/a.m4a", []byte("synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "library/a.m4a", Hash: digestText("synthetic output")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestITunesDateGroupOperations(t *testing.T) {
	for _, action := range []string{"approve", "join", "leave", "link", "cancel"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := approvedITunesDate(t, s)
			var b Job
			switch action {
			case "approve":
				b = conflictingImportedDate(t, s, "Album/two.flac")
			case "join":
				a.State = "published"
				if err := s.save(&a); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
				// A legacy approved peer has no recorded inventory, but its tags
				// agree with the accepted two-position inventory except for DATE.
				m := *a.Approved
				m.Tags = cloneTags(a.Approved.Tags)
				m.Tags["TRACKNUMBER"], m.Tags["DATE"] = []string{"2/2"}, []string{"2021"}
				m.Verified = nil
				b = Job{Source: "other/two.flac", SourceHash: digestText("synthetic legacy source"), ApprovedSourceHash: digestText("synthetic legacy source"), State: "published", Approved: &m}
				if err := s.save(&b); err != nil {
					t.Fatal(err)
				}
				b = jobAt(t, s, b.Source)
			case "leave":
				a.State = "published"
				if err := s.save(&a); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
				if err := s.Join([]int64{a.ID}, revisions(a), false, "Same edition"); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
				identityApprove(t, s, conflictingImportedDate(t, s, "Album/two.flac"), false)
			case "link":
				b = markPublishedForDateLink(t, s, identityApprove(t, s, conflictingImportedDate(t, s, "other/two.flac"), false))
			case "cancel":
				a = markPublishedForDateLink(t, s, a)
				b = identityApprovalReview(t, s, "other/new.flac", mbReleaseID, 1)
				if err := s.Link(b.ID, b.Revision, a.ID, a.Revision, "Same exact edition"); err != nil {
					t.Fatal(err)
				}
				b, a = jobAt(t, s, b.Source), jobAt(t, s, a.Source)
				identityApprove(t, s, conflictingImportedDate(t, s, "Album/two.flac"), false)
			}
			if action == "link" {
				b = jobAt(t, s, b.Source)
				a = identityApprovalReview(t, s, "Album/new.flac", mbReleaseID, 1)
			}
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			var err error
			switch action {
			case "approve":
				err = s.Approve(b.ID, b.Revision, shownMetadata(b), "Separate processing approval", false, false, false, true, b.Profile)
			case "join":
				err = s.Join([]int64{a.ID, b.ID}, revisions(a, b), false, "Same edition")
			case "leave":
				err = s.Leave(a.ID, a.Revision)
			case "link":
				err = s.Link(a.ID, a.Revision, b.ID, b.Revision, "Same exact edition")
			case "cancel":
				err = s.CancelLink(b.ID, b.Revision, a.ID, a.Revision, true)
			}
			if err == nil || !strings.Contains(err.Error(), "release date conflicts") {
				t.Fatalf("%s ignored iTunes date conflict: %v", action, err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("refusal changed evidence or files")
			}
		})
	}
}

func TestITunesDateDuplicateSavedEvidenceHolds(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	peer := approvedITunesDate(t, s)
	j := conflictingImportedDate(t, s, "Album/two.flac")
	raw := strings.TrimSuffix(editionReviewRaw(t, s, peer.ID), "}") + `,"AcceptedITunesEdition":null}`
	editionRawStore(t, s, peer, raw)
	before, files := initialRawState(t, s), recoveryFiles(t, s)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing approval", false, false, false, true, j.Profile); err == nil {
		t.Fatal("duplicate iTunes evidence did not hold approval")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || editionReviewRaw(t, s, peer.ID) != raw {
		t.Fatal("hold changed raw evidence")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, peer.ID, true)
	if recoveryBody(t, s, peer.ID) != raw {
		t.Fatal("restart changed malformed evidence")
	}
}

func TestITunesDateLinkedEvidenceAndJournalHold(t *testing.T) {
	t.Run("link cancellation", func(t *testing.T) {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		j := resolveITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
		decision, collection := *j.ITunesDateReview(), *j.CollectionObservation
		old := markPublishedForDateLink(t, s, identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other/old.flac", mbReleaseID, 1)), false))
		if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
			t.Fatal(err)
		}
		linked, replaced, blocked, err := s.LinkCancellation(j.ID)
		if err != nil || blocked != nil {
			t.Fatal(err, blocked)
		}
		if linked.LinkPrior == nil || linked.LinkPrior.Review.RecordingSearch == nil || !reflect.DeepEqual(linked.LinkPrior.Review.RecordingSearch.Selected.ITunesDateReview, &decision) {
			t.Fatal("link lost date evidence")
		}
		s.Close()
		s = reopen()
		if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if !reflect.DeepEqual(j.ITunesDateReview(), &decision) || !reflect.DeepEqual(j.CollectionObservation, &collection) {
			t.Fatal("cancellation lost native review")
		}
	})
	t.Run("frozen and queued malformed review", func(t *testing.T) {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		j := resolveITunesDate(t, s, saveITunesDate(t, s, itunesDateFixture(t, s)))
		raw := recoveryBody(t, s, j.ID)
		damaged := strings.Replace(raw, `"ITunesDateReview":{`, `"ITunesDateReview":{"Note":"duplicate",`, 1)
		damaged = strings.Replace(damaged, `"State":"review"`, `"State":"queued"`, 1)
		if damaged == raw {
			t.Fatal("missing date review fixture")
		}
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", damaged, j.ID); err != nil {
			t.Fatal(err)
		}
		_, cause := s.Get(j.ID)
		if cause == nil || checkHeldObservationJournal(j.ID, damaged, cause) != nil {
			t.Fatal("cannot safely inspect held date journal", cause)
		}
		ambiguous := damaged[:len(damaged)-1] + `,"Pending":null}`
		if checkHeldObservationJournal(j.ID, ambiguous, cause) == nil {
			t.Fatal("ambiguous pending journal accepted")
		}
		initial := []byte(fmt.Sprintf(`{"Members":[{"Before":%s,"After":%s}]}`, damaged, damaged))
		if err := checkInitialInspectionWires(initial); err == nil {
			t.Fatal("initial snapshot accepted malformed date review")
		}
		s.Close()
		s = reopen()
		assertCapacityHold(t, s, j.ID, true)
		if recoveryBody(t, s, j.ID) != damaged {
			t.Fatal("queue hold changed evidence")
		}
	})
}

func TestITunesDateCapacityRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := itunesDateFixture(t, s)
	j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{}
	b, err := json.Marshal(j.RecordingSearch.Selected)
	if err != nil {
		t.Fatal(err)
	}
	j.RecordingSearch.Selected.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(b)-500)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	_, binding, _, _, _, err := s.ITunesDatePage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	note := "The documented edition date is 2020-02-07. " + strings.Repeat("x", 1000)
	if err := s.ReviewITunesDate(j.ID, j.Revision, binding, note, true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("oversized review changed evidence", err)
	}
}
