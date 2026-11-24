package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func firstAlbumArtistReview(t *testing.T, s *Store) Job {
	t.Helper()
	credit := strings.Replace(releaseCreditFixture, `"name":"First"`, `"name":"繁體藝人"`, 1)
	return chooseAlbumArtists(t, s, albumArtistReview(t, s, "album-cn.flac", 1, credit))
}

func savedFirstAlbumArtist(t *testing.T, s *Store) Job {
	t.Helper()
	j := firstAlbumArtistReview(t, s)
	if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic booklet identifies this name as Traditional Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, false); err == nil {
		t.Fatal("conversion consent bypassed")
	}
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestFirstChineseAlbumArtistIdentityRetirementClearsDecision(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		for _, action := range []string{"inspection", "discard", "reselect", "search"} {
			t.Run(fmt.Sprintf("%t/%s", accepted, action), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				var j Job
				if accepted {
					j = savedFirstAlbumArtist(t, s)
				} else {
					j = firstAlbumArtistReview(t, s)
					if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese booklet", true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				}
				if action == "inspection" {
					recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
						return nil, &ProviderError{"synthetic inspection failure"}
					})
					if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j)); err == nil {
						t.Fatal("expected inspection failure")
					}
				} else if action == "discard" {
					if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
						t.Fatal(err)
					}
				} else if action == "reselect" {
					if _, err := s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+j.RecordingObservation().Result.ID, form(j)); err != nil {
						t.Fatal(err)
					}
				} else {
					recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
						return recordingSearchResponse(recordingInspectionSearchBody()), nil
					})
					if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err != nil {
						t.Fatal(err)
					}
				}
				j = jobAt(t, s, j.Source)
				if j.RecordingIdentityDraft() != nil || j.RecordingAlbumArtistChoice() != nil || j.FirstChineseAlbumArtist != nil || j.FirstChineseAlbumArtistPreview != nil || j.Shown("ALBUMARTIST") == "繁体艺人\nSecond" {
					t.Fatal("identity retirement retained a conversion after retiring its original credit")
				}
			})
		}
	}
}

func TestFirstChineseAlbumArtistApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := savedFirstAlbumArtist(t, s)
			choice := *j.RecordingAlbumArtistChoice()
			if j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.Shown("ALBUMARTIST") != "繁体艺人\nSecond" {
				t.Fatal("conversion granted authority or changed order")
			}
			changed := shownMetadata(j)
			changed.Tags["ALBUMARTIST"] = []string{"Other", "Second"}
			if err := s.Approve(j.ID, j.Revision, changed, "identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("changed conversion approved")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, false, j.Profile); err == nil {
				t.Fatal("processing consent bypassed")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				number, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				preview, err := s.initialPreview()
				if err != nil || !strings.Contains(preview.Members[0].Evidence(), "unapproved Chinese album artist conversion") {
					t.Fatal("initial preview lost evidence", err)
				}
				if err = s.ApplyInitial(number, false); err == nil {
					t.Fatal("initial processing consent bypassed")
				}
				if err = s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"繁体艺人", "Second"}) || j.FieldSources["ALBUMARTIST"] != "manual" || !reflect.DeepEqual(j.AcceptedAlbumArtist, &choice) || j.AcceptedChineseAlbumArtist == nil || !reflect.DeepEqual(j.AcceptedChineseAlbumArtist.Choice, choice) {
				t.Fatal("approval lost output or original evidence")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.AcceptedChineseAlbumArtist == nil || !reflect.DeepEqual(j.AcceptedAlbumArtist, &choice) {
				t.Fatal("conversion evidence not durable")
			}
		})
	}
}

func TestFirstChineseAlbumArtistSafety(t *testing.T) {
	for _, mutation := range []string{"choice", "identity", "manual", "alias", "classical", "source", "hash"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedFirstAlbumArtist(t, s)
			switch mutation {
			case "choice":
				j.RecordingAlbumArtistChoice().NonMixedAt = time.Time{}
			case "identity":
				j.RecordingIdentityDraft().RecordingAt = time.Time{}
			case "manual":
				j.Draft = map[string]string{"ALBUMARTIST": "繁体艺人\nSecond"}
			case "alias":
				j.Proposed.Tags["albumartist"] = []string{"alias"}
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
			case "source":
				j.SourceHash = "changed"
			case "hash":
				j.FirstChineseAlbumArtist.Preview.ExecutableSHA256 = ""
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("invalid conversion approved")
			}
		})
	}
}

func TestFirstChineseAlbumArtistFailureAndLink(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstAlbumArtistReview(t, s)
	if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "booklet", false); err == nil {
		t.Fatal("language consent bypassed")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumArtistPreview != nil || j.FirstChineseAlbumArtistRequest != nil || j.Approved != nil {
		t.Fatal("failed preview retained authority")
	}
	if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := j.FirstChineseAlbumArtist
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.FirstChineseAlbumArtist != nil {
		t.Fatal("link applied pending conversion")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseAlbumArtist, before) {
		t.Fatal("cancellation lost conversion")
	}
	if err := s.DiscardFirstChineseAlbumArtist(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Shown("ALBUMARTIST") != "繁體藝人\nSecond" {
		t.Fatal("discard lost original credit")
	}
}

func TestFirstChineseAlbumArtistOverlappingRequests(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstAlbumArtistReview(t, s)
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewFirstChineseAlbumArtist(ctx, j.ID, j.Revision, 0, "First evidence", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("request did not reserve")
	}
	reserved := jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "", false); err == nil {
		t.Fatal("invalid newer request succeeded")
	}
	if err := s.saveFirstChineseAlbumArtistPreview(reserved, reserved.Revision, ChineseArtistPreview{}); err == nil {
		t.Fatal("late preview saved")
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded request succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("request did not finish")
	}
	got := jobAt(t, s, j.Source)
	if got.FirstChineseAlbumArtistPreview != nil || got.FirstChineseAlbumArtistRequest != nil || !reflect.DeepEqual(got.RecordingAlbumArtistChoice(), j.RecordingAlbumArtistChoice()) {
		t.Fatal("late request changed evidence")
	}
}

func TestFirstChineseAlbumArtistGroupConflict(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := savedFirstAlbumArtist(t, s)
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other.flac", mbReleaseID, 3))
			b.Proposed.Tags["ALBUMARTIST"] = []string{"Different"}
			if err := s.save(&b); err != nil {
				t.Fatal(err)
			}
			if initial {
				a = prepareInitial(t, s, a, initialInput(a))
				b = prepareInitial(t, s, b, initialInput(b))
				if _, err := s.PreviewInitial(revisions(a, b)); err == nil {
					t.Fatal("conflicting group accepted")
				}
			} else {
				b = identityApprove(t, s, b, false)
				if err := s.Approve(a.ID, a.Revision, shownMetadata(a), "identity", false, false, false, true, a.Profile); err == nil {
					t.Fatal("conflicting group accepted")
				}
			}
		})
	}
}

func onlyAlbumConversionMarker(t *testing.T, raw string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"RecordingSearch", "AcceptedRecordingIdentity", "AcceptedRecordingRelationships", "AcceptedAlbumTitle", "AcceptedAlbumArtist"} {
		delete(fields, key)
	}
	body, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestFirstChineseAlbumArtistProtectedEvidence(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedFirstAlbumArtist(t, s)
		raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
		altered := strings.Replace(raw, `"FirstChineseAlbumArtist":{`, `"FirstChineseAlbumArtist":{"FutureEvidence":1,`, 1)
		if altered == raw {
			t.Fatal("conversion missing")
		}
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
			t.Fatal(err)
		}
		j.Message = "unrelated"
		j.RecordingSearch = nil
		j.FirstChineseAlbumArtist = nil
		if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
			t.Fatalf("unknown evidence save: %v", err)
		}
		if recoveryBody(t, s, j.ID) != altered {
			t.Fatal("unknown evidence overwritten")
		}
	})
	t.Run("oversized", func(t *testing.T) {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		j := identityApprove(t, s, savedFirstAlbumArtist(t, s), false)
		raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
		altered := strings.Replace(raw, `"AcceptedChineseAlbumArtist":{`, `"AcceptedChineseAlbumArtist":{"FutureEvidence":"`+strings.Repeat("x", MaxInitialRecordBytes)+`",`, 1)
		if altered == raw {
			t.Fatal("accepted conversion missing")
		}
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
			t.Fatal(err)
		}
		s.Close()
		s = reopen()
		if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
			t.Fatalf("held job ran=%v err=%v", ran, err)
		}
		assertCapacityHold(t, s, j.ID, true)
		if recoveryBody(t, s, j.ID) != altered {
			t.Fatal("hold rewrote evidence")
		}
	})
}

func TestFirstChineseAlbumArtistAcceptedClassicalBlocks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	classical := composerFixture(t, s)
	acceptMappingAuthority(t, s, classical)
	j := savedFirstAlbumArtist(t, s)
	j.Release = classical.Release
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("accepted Classical mapping did not block conversion")
	}
}

func TestFirstChineseAlbumArtistDuplicateConversion(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	credit := strings.Replace(releaseCreditFixture, `"name":"First"`, `"name":"繁體藝人"`, 1)
	credit = strings.Replace(credit, `"name":"Second"`, `"name":"繁体艺人"`, 1)
	j := chooseAlbumArtists(t, s, albumArtistReview(t, s, "duplicate.flac", 1, credit))
	if err := s.PreviewFirstChineseAlbumArtist(context.Background(), j.ID, j.Revision, 0, "Synthetic Chinese booklet", true); err == nil {
		t.Fatal("duplicate output accepted")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumArtistPreview != nil || j.FirstChineseAlbumArtistRequest != nil {
		t.Fatal("failed preview was retained")
	}
}
