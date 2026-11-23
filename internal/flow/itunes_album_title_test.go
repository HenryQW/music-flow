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

func itunesAlbumFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j := eligibleEditionReview(t, s)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Independent label inventory", "The documented digital edition matches every track and position.", true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}
func saveITunesAlbum(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	_, token, _, order, err := s.ITunesAlbumPage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ReviewITunesAlbum(j.ID, j.Revision, token, strings.Join(order, "|"), "Original album title documented in the edition booklet.", "Independent release inventory confirms one language across the full edition.", true, true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestITunesAlbumApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, manual := range []bool{false, true} {
			t.Run(fmt.Sprintf("initial=%t/manual=%t", initial, manual), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := itunesAlbumFixture(t, s)
				if manual {
					j.Draft = map[string]string{"ALBUM": "My correction"}
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
				}
				j = saveITunesAlbum(t, s, j)
				choice := *j.ITunesAlbumReview()
				if j.Approved != nil || j.AcceptedITunesEdition != nil || len(s.queued) != 0 {
					t.Fatal("field review granted approval")
				}
				j = identityApprove(t, s, j, initial)
				value, provider := choice.Title, "iTunes"
				if manual {
					value, provider = "My correction", "manual"
				}
				if j.Approved.Value("ALBUM") != value || j.FieldSources["ALBUM"] != provider {
					t.Fatalf("album=%q source=%q", j.Approved.Value("ALBUM"), j.FieldSources["ALBUM"])
				}
				if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumReview, &choice) {
					t.Fatal("lost choice evidence")
				}
				s.Close()
				s = reopen()
				j = mustJob(t, s)
				if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.AlbumReview, &choice) {
					t.Fatal("restart lost choice")
				}
			})
		}
	}
}

func TestITunesAlbumManualApprovalProvenance(t *testing.T) {
	for _, source := range []string{"imported", "MusicBrainz"} {
		t.Run(source, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveAlbumChoice(t, s, itunesAlbumFixture(t, s))
			j = saveITunesAlbum(t, s, j)
			value := j.Proposed.Value("ALBUM")
			if source == "MusicBrainz" {
				value = j.RecordingAlbumTitleChoice().Title
			}
			if value == "" || value == j.ITunesAlbumReview().Value {
				t.Fatal("fixture does not exercise a changed proposed title", source, value)
			}
			if _, ok := j.Draft["ALBUM"]; ok {
				t.Fatal("fixture already saved a manual album title draft")
			}
			m := shownMetadata(j)
			m.Tags["ALBUM"] = []string{value}
			if err := s.Approve(j.ID, j.Revision, m, "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.FieldSources["ALBUM"] != "manual" || got.Approved.Value("ALBUM") != value {
				t.Fatalf("manual title provenance = %q, album = %q", got.FieldSources["ALBUM"], got.Approved.Value("ALBUM"))
			}
		})
	}
}

func TestITunesAlbumConsentAndStale(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := itunesAlbumFixture(t, s)
	_, token, _, order, err := s.ITunesAlbumPage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	for _, args := range []struct {
		a, b                  bool
		note, language, token string
	}{{false, true, "booklet", "inventory", token}, {true, false, "booklet", "inventory", token}, {true, true, "", "inventory", token}, {true, true, "booklet", "", token}, {true, true, "same evidence", "same evidence", token}, {true, true, "booklet", "inventory", "stale"}} {
		if err = s.ReviewITunesAlbum(j.ID, j.Revision, args.token, strings.Join(order, "|"), args.note, args.language, args.a, args.b); err == nil {
			t.Fatal("invalid evidence accepted")
		}
		if recoveryBody(t, s, j.ID) != before {
			t.Fatal("refusal changed evidence")
		}
	}
	j = saveITunesAlbum(t, s, j)
	if err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	before = recoveryBody(t, s, j.ID)
	if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("changed source approved")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("source refusal lost evidence")
	}
}

func TestITunesAlbumPriorityAndEditionChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := itunesAlbumFixture(t, s)
	j = saveAlbumChoice(t, s, j)
	j = saveITunesAlbum(t, s, j)
	if j.ITunesAlbumReview().Provider != "iTunes" {
		t.Fatal("wrong initial priority")
	}
	order := s.Settings().Priority
	order[0], order[1] = order[1], order[0]
	if err := s.SetPriority(order); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("stale order accepted")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("stale order lost evidence")
	}
	if err := s.ResolveITunesAlbum(j.ID, j.Revision, strings.Join(order, "|")); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ITunesAlbumReview().Provider != "MusicBrainz" || j.Shown("ALBUM") != j.RecordingAlbumTitleChoice().Title {
		t.Fatal("MusicBrainz priority not applied")
	}
	j = identityApprove(t, s, j, false)
	if j.FieldSources["ALBUM"] != "MusicBrainz" || j.AcceptedITunesEdition.AlbumReview == nil || j.AcceptedAlbumTitle == nil {
		t.Fatal("approval lost competing evidence")
	}
}

func TestITunesAlbumLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	choice := *j.ITunesAlbumReview()
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	data := "synthetic output"
	if err := s.output.WriteFile("library/old.m4a", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText(data)}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil {
		t.Fatal(err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(&choice, j.ITunesAlbumReview()) {
		t.Fatal("link cancellation lost album review")
	}
}

func TestITunesAlbumRetainsUnsupportedEvidence(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.RecordingSearch.Selected.ITunesAlbumReview.Unknown','retain') WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("unsupported album evidence was accepted")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("restart rewrote unsupported album evidence")
	}
}

func TestITunesAlbumDiscardAfterSourceChanges(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.DiscardITunesAlbum(j.ID, j.Revision, false); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("discard without consent changed evidence", err)
	}
	if err := s.DiscardITunesAlbum(j.ID, j.Revision, true); err != nil {
		t.Fatal("cannot discard stale album decision", err)
	}
	j = mustJob(t, s)
	if j.ITunesAlbumReview() != nil || j.ITunesEditionDraft() == nil || j.Approved != nil {
		t.Fatal("discard changed independent decisions")
	}
	if err := s.DiscardITunesEditionDraft(j.ID, j.Revision, true); err != nil {
		t.Fatal("cannot discard the separate stale edition decision", err)
	}
}

func TestITunesAlbumRejectsStaleEdition(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.RecordingSearch.Selected.ITunesEditionDraft.Binding',?) WHERE id=?`, strings.Repeat("0", 64), j.ID); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("stale edition accepted")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("stale edition lost evidence")
	}
}

func TestITunesAlbumIdentityRetirementPreservesEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	choice := *j.ITunesAlbumReview()
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(&choice, j.ITunesAlbumReview()) {
		t.Fatal("identity change lost album evidence")
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("stale album evidence approved")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("stale identity changed evidence")
	}
	if err := s.DiscardITunesAlbum(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ITunesAlbumReview() != nil || j.ITunesEditionDraft() == nil {
		t.Fatal("discard affected separate edition decision")
	}
}

func TestITunesAlbumObservationSizeRefusal(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := itunesAlbumFixture(t, s)
	j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{}
	b, err := json.Marshal(j.RecordingSearch.Selected)
	if err != nil {
		t.Fatal(err)
	}
	j.RecordingSearch.Selected.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(b)-500)
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	_, token, _, order, err := s.ITunesAlbumPage(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err = s.ReviewITunesAlbum(j.ID, j.Revision, token, strings.Join(order, "|"), strings.Repeat("a", 1000), "Independent full release language inventory", true, true); err == nil {
		t.Fatal("oversized album evidence accepted")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("size refusal changed evidence")
	}
}

func TestITunesAlbumRefusesConflictingConversion(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	choice := *j.ITunesAlbumReview()
	j.FirstChineseAlbumTitle = &FirstChineseAlbumTitle{}
	if _, err := j.resolveITunesAlbum(choice, s.Settings().Priority); err == nil {
		t.Fatal("iTunes priority accepted an unrepresentable saved conversion")
	}
	if !reflect.DeepEqual(&choice, j.ITunesAlbumReview()) || j.FirstChineseAlbumTitle == nil {
		t.Fatal("conflict changed independent evidence")
	}
}

func TestITunesAlbumReselectionPreservesEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	before := recoveryBody(t, s, j.ID)
	token := j.RecordingSearch.ResultToken() + ":" + j.RecordingObservation().Result.ID
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, token, form(j)); err == nil {
		t.Fatal("reselection silently removed the album review")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("reselection lost evidence")
	}
}

func TestITunesAlbumMembershipChangeRequiresReview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveITunesAlbum(t, s, itunesAlbumFixture(t, s))
	choice := *j.ITunesAlbumReview()
	if err := s.Join([]int64{j.ID}, revisions(j), true, "Independent release membership evidence"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if !reflect.DeepEqual(&choice, j.ITunesAlbumReview()) {
		t.Fatal("membership change lost album evidence")
	}
	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "separate identity review", false, false, false, true, j.Profile); err == nil {
		t.Fatal("changed edition membership approved")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("membership refusal changed evidence")
	}
}
