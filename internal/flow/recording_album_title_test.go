package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func saveAlbumChoice(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if _, err := s.ReviewRecordingAlbumTitle(j.ID, j.Revision, j.RecordingAlbumTitleToken(), form(j), "Original booklet album title", "Full release language inventory reviewed", true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestRecordingAlbumTitleApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, manual := range []bool{false, true} {
			t.Run(fmt.Sprintf("initial=%t/manual=%t", initial, manual), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1))
				title := j.RecordingObservation().Inspection.Preview.Title
				if manual {
					j.Draft = map[string]string{"ALBUM": title}
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
				j = saveAlbumChoice(t, s, j)
				choice := j.RecordingAlbumTitleChoice()
				if j.Approved != nil || j.AcceptedAlbumTitle != nil || len(s.queued) != 0 || j.Shown("ALBUM") != title {
					t.Fatal("save granted authority or used wrong album")
				}
				if manual && j.Draft["ALBUM"] != title {
					t.Fatal("equal manual correction lost")
				}
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					p, err := s.initialPreview()
					if err != nil || !reflect.DeepEqual(p.Members[0].After.AcceptedAlbumTitle, choice) {
						t.Fatal("preview lost choice", err)
					}
					if err = s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				} else {
					j = identityApprove(t, s, j, false)
				}
				winner := "MusicBrainz"
				if manual {
					winner = "manual"
				}
				if j.Approved.Value("ALBUM") != title || j.FieldSources["ALBUM"] != winner || !reflect.DeepEqual(choice, j.AcceptedAlbumTitle) || j.AcceptedRecordingIdentity.Reference() != choice.Identity {
					t.Fatal("approval lost album value, source, or evidence")
				}
				if j.Title != nil || j.Work != nil || j.Roles != nil || j.Classical != nil {
					t.Fatal("unrelated metadata authority granted")
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				if !reflect.DeepEqual(choice, j.AcceptedAlbumTitle) {
					t.Fatal("choice not durable")
				}
			})
		}
	}
}

func TestRecordingAlbumTitleConsentAndStaleEvidence(t *testing.T) {
	for _, mode := range []string{"title-consent", "language-consent", "title-note", "language-note", "old-revision", "old-token", "source"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1))
			token, rev, note, language, tc, lc := j.RecordingAlbumTitleToken(), j.Revision, "Original booklet", "Full release language inventory", true, true
			switch mode {
			case "title-consent":
				tc = false
			case "language-consent":
				lc = false
			case "title-note":
				note = ""
			case "language-note":
				language = strings.Repeat("x", 2001)
			case "old-revision":
				rev--
			case "old-token":
				token = strings.Repeat("0", 64)
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := initialRawState(t, s)
			if _, err := s.ReviewRecordingAlbumTitle(j.ID, rev, token, form(j), note, language, tc, lc); err == nil {
				t.Fatal("invalid decision accepted")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("rejection changed state")
			}
		})
	}
	for _, mode := range []string{"choice", "identity", "title", "consent"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveAlbumChoice(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1)))
			j.Draft = map[string]string{"ALBUM": "Manual override"}
			switch mode {
			case "choice":
				j.RecordingAlbumTitleChoice().Note = "changed"
			case "identity":
				j.RecordingIdentityDraft().InventoryNote += " changed"
			case "title":
				j.RecordingSearch.Selected.Inspection.Preview.Title = "changed"
			case "consent":
				j.RecordingAlbumTitleChoice().NonMixedAt = time.Time{}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing", false, false, false, true, j.Profile); err == nil {
				t.Fatal("invalid nonwinning choice accepted")
			}
			if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err == nil {
				t.Fatal("initial accepted invalid choice")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("refusal changed state")
			}
		})
	}
}

func TestRecordingAlbumTitleDiscardAndMixedRelease(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1))
	imported := j.Shown("ALBUM")
	if _, err := s.ReviewRecordingAlbumTitle(j.ID, j.Revision, j.RecordingAlbumTitleToken(), form(j), "Original booklet", "Mixed language inventory", true, false); err == nil {
		t.Fatal("mixed release accepted")
	}
	j = jobAt(t, s, j.Source)
	if j.Shown("ALBUM") != imported {
		t.Fatal("mixed release changed imported title")
	}
	j = saveAlbumChoice(t, s, j)
	_, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingAlbumTitleChoice() != nil || j.Shown("ALBUM") != imported {
		t.Fatal("discard retained choice")
	}
}

func TestRecordingAlbumTitleInspectionRetiresChoice(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1))
	imported := j.Shown("ALBUM")
	j = saveAlbumChoice(t, s, j)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return nil, &ProviderError{"synthetic inspection failure"}
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j)); err == nil {
		t.Fatal("expected inspection failure")
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingIdentityDraft() != nil || j.RecordingAlbumTitleChoice() != nil || j.Shown("ALBUM") != imported {
		t.Fatal("inspection retained the album choice after retiring its identity")
	}
}

func TestRecordingAlbumTitleSizeLimit(t *testing.T) {
	for _, scope := range []string{"observation", "job"} {
		t.Run(scope, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1))
			if scope == "observation" {
				j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{}
				b, err := json.Marshal(j.RecordingSearch.Selected)
				if err != nil {
					t.Fatal(err)
				}
				j.RecordingSearch.Selected.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(b)-500)
			} else {
				b, err := json.Marshal(jobForSave(j))
				if err != nil {
					t.Fatal(err)
				}
				j.RecordingSearch.Failure = strings.Repeat("x", MaxInitialRecordBytes-len(b)-500)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if _, err := s.ReviewRecordingAlbumTitle(j.ID, j.Revision, j.RecordingAlbumTitleToken(), form(j), strings.Repeat("x", 1000), "Full release language inventory", true, true); err == nil {
				t.Fatal("oversized decision accepted")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("oversized decision changed prior state")
			}
		})
	}
}

func TestRecordingAlbumTitleGroupAndLink(t *testing.T) {
	for _, associated := range []bool{false, true} {
		for _, initial := range []bool{false, true} {
			t.Run(fmt.Sprintf("release=%t/initial=%t", associated, initial), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				a := saveAlbumChoice(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1)))
				b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbReleaseID, 3))
				b.Proposed.Tags["ALBUM"] = []string{"Different album"}
				if err := s.save(&b); err != nil {
					t.Fatal(err)
				}
				if associated {
					if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Separate exact release membership"); err != nil {
						t.Fatal(err)
					}
					a = jobAt(t, s, a.Source)
					b = jobAt(t, s, b.Source)
				}
				if initial {
					a = prepareInitial(t, s, a, initialInput(a))
					b = prepareInitial(t, s, b, initialInput(b))
					before := initialRawState(t, s)
					if _, err := s.PreviewInitial(revisions(a, b)); err == nil {
						t.Fatal("conflicting albums approved")
					}
					if !reflect.DeepEqual(before, initialRawState(t, s)) {
						t.Fatal("conflict changed state")
					}
				} else {
					b = identityApprove(t, s, b, false)
					before := initialRawState(t, s)
					if err := s.Approve(a.ID, a.Revision, shownMetadata(a), "Separate processing", false, false, false, true, a.Profile); err == nil {
						t.Fatal("conflicting album approved")
					}
					if !reflect.DeepEqual(before, initialRawState(t, s)) {
						t.Fatal("conflict changed state")
					}
				}
			})
		}
	}
	t.Run("link cancellation", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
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
		j := saveAlbumChoice(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "album.flac", mbReleaseID, 1)))
		choice := j.RecordingAlbumTitleChoice()
		if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
			t.Fatal(err)
		}
		linked, replaced, blocked, err := s.LinkCancellation(j.ID)
		if err != nil || blocked != nil || linked.RecordingAlbumTitleChoice() != nil {
			t.Fatal("link retained unapproved choice", err, blocked)
		}
		if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if !reflect.DeepEqual(choice, j.RecordingAlbumTitleChoice()) {
			t.Fatal("cancellation lost choice")
		}
	})
}
