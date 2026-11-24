package flow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func firstAlbumTitleReview(t *testing.T, s *Store) Job {
	t.Helper()
	j := identityApprovalReview(t, s, "album-cn-title.flac", mbReleaseID, 1)
	j.RecordingSearch.Selected.Inspection.Preview.Title = "繁體標題"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return saveAlbumChoice(t, s, saveApprovalIdentity(t, s, jobAt(t, s, j.Source)))
}
func savedFirstAlbumTitle(t *testing.T, s *Store) Job {
	t.Helper()
	j := firstAlbumTitleReview(t, s)
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "Synthetic booklet identifies this exact album title as Traditional Chinese", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, false); err == nil {
		t.Fatal("conversion consent bypassed")
	}
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestFirstChineseAlbumTitleIdentityRetirementClearsDecision(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		for _, action := range []string{"inspection", "discard", "reselect", "search"} {
			t.Run(fmt.Sprintf("%t/%s", accepted, action), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				var j Job
				if accepted {
					j = savedFirstAlbumTitle(t, s)
				} else {
					j = firstAlbumTitleReview(t, s)
					if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese booklet", true); err != nil {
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
				if j.RecordingIdentityDraft() != nil || j.RecordingAlbumTitleChoice() != nil || j.FirstChineseAlbumTitle != nil || j.FirstChineseAlbumTitlePreview != nil || j.Shown("ALBUM") == "繁体标题" {
					t.Fatal("identity retirement retained a conversion after retiring its original title")
				}
			})
		}
	}
}

func TestFirstChineseAlbumTitleApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := savedFirstAlbumTitle(t, s)
			choice := *j.RecordingAlbumTitleChoice()
			if j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.Shown("ALBUM") != "繁体标题" {
				t.Fatal("conversion granted authority or changed order")
			}
			changed := shownMetadata(j)
			changed.Tags["ALBUM"] = []string{"Other"}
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
				if err != nil || !strings.Contains(preview.Members[0].Evidence(), "unapproved Chinese album title conversion") {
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
			if !reflect.DeepEqual(j.Approved.Tags["ALBUM"], []string{"繁体标题"}) || j.FieldSources["ALBUM"] != "manual" || !reflect.DeepEqual(j.AcceptedAlbumTitle, &choice) || j.AcceptedChineseAlbumTitle == nil || !reflect.DeepEqual(j.AcceptedChineseAlbumTitle.Choice, choice) {
				t.Fatal("approval lost output or original evidence")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.AcceptedChineseAlbumTitle == nil || !reflect.DeepEqual(j.AcceptedAlbumTitle, &choice) {
				t.Fatal("conversion evidence not durable")
			}
		})
	}
}

func TestFirstChineseAlbumTitleSafety(t *testing.T) {
	for _, mutation := range []string{"choice", "identity", "manual", "alias", "classical", "source", "hash"} {
		t.Run(mutation, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := savedFirstAlbumTitle(t, s)
			switch mutation {
			case "choice":
				j.RecordingAlbumTitleChoice().NonMixedAt = time.Time{}
			case "identity":
				j.RecordingIdentityDraft().RecordingAt = time.Time{}
			case "manual":
				j.Draft = map[string]string{"ALBUM": "繁体标题"}
			case "alias":
				j.Proposed.Tags["album"] = []string{"alias"}
			case "classical":
				j.DraftClassical = &ClassicalMapping{}
			case "source":
				j.SourceHash = "changed"
			case "hash":
				j.FirstChineseAlbumTitle.Preview.ExecutableSHA256 = ""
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

func TestFirstChineseAlbumTitleFailureAndLink(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstAlbumTitleReview(t, s)
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "booklet", false); err == nil {
		t.Fatal("language consent bypassed")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumTitlePreview != nil || j.FirstChineseAlbumTitleRequest != nil || j.Approved != nil {
		t.Fatal("failed preview retained authority")
	}
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumTitlePreview == nil {
		t.Fatal("valid preview was not saved")
	}
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "Chinese\x00 evidence", true); err == nil || !strings.Contains(err.Error(), "language evidence cannot contain a null character") {
		t.Fatalf("null replacement was not refused: %v", err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseAlbumTitlePreview != nil || j.FirstChineseAlbumTitleRequest != nil {
		t.Fatal("invalid replacement left an earlier preview active")
	}
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese booklet", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := j.FirstChineseAlbumTitle
	_, target := linkPair(t, s)
	if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
	if linked.FirstChineseAlbumTitle != nil {
		t.Fatal("link applied pending conversion")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.FirstChineseAlbumTitle, before) {
		t.Fatal("cancellation lost conversion")
	}
	if err := s.DiscardFirstChineseAlbumTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Shown("ALBUM") != "繁體標題" {
		t.Fatal("discard lost original title")
	}
}

func TestFirstChineseAlbumTitleGroupConflict(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := savedFirstAlbumTitle(t, s)
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other.flac", mbReleaseID, 3))
			b.Proposed.Tags["ALBUM"] = []string{"Different"}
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

func TestFirstChineseAlbumTitleProtectedEvidence(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := savedFirstAlbumTitle(t, s)
		raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
		altered := strings.Replace(raw, `"FirstChineseAlbumTitle":{`, `"FirstChineseAlbumTitle":{"FutureEvidence":1,`, 1)
		if altered == raw {
			t.Fatal("conversion missing")
		}
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", altered, j.ID); err != nil {
			t.Fatal(err)
		}
		j.Message = "unrelated"
		j.RecordingSearch = nil
		j.FirstChineseAlbumTitle = nil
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
		j := identityApprove(t, s, savedFirstAlbumTitle(t, s), false)
		raw := onlyAlbumConversionMarker(t, recoveryBody(t, s, j.ID))
		altered := strings.Replace(raw, `"AcceptedChineseAlbumTitle":{`, `"AcceptedChineseAlbumTitle":{"FutureEvidence":"`+strings.Repeat("x", MaxInitialRecordBytes)+`",`, 1)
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

func TestFirstChineseAlbumTitleAcceptedClassicalBlocks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	classical := composerFixture(t, s)
	acceptMappingAuthority(t, s, classical)
	j := savedFirstAlbumTitle(t, s)
	j.Release = classical.Release
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, j.Profile); err == nil {
		t.Fatal("accepted Classical mapping did not block conversion")
	}
}

func differentAlbumTitleReview(t *testing.T, s *Store, carry bool) (Job, HistoricalAlbumTitleDecision) {
	t.Helper()
	j := identityApprove(t, s, savedFirstAlbumTitle(t, s), false)
	prior := HistoricalAlbumTitleDecision{Title: j.AcceptedAlbumTitle, Conversion: j.AcceptedChineseAlbumTitle}
	if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	putSource(t, s, j.Source, releaseTags("1/1", "1/1", "New synthetic recording"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	var fields []string
	if carry {
		fields = []string{"ALBUM"}
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, fields, "Independent new recording and edition"); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source), prior
}

func TestAlbumTitleHistoryDifferentIdentity(t *testing.T) {
	for _, carry := range []bool{false, true} {
		t.Run(fmt.Sprint(carry), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, prior := differentAlbumTitleReview(t, s, carry)
			output := j.Shown("ALBUM")
			if carry && output != "繁体标题" {
				t.Fatalf("manual conversion not carried: %q", output)
			}
			if !carry && output == "繁体标题" {
				t.Fatal("conversion carried without choice")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "New identity evidence", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if len(j.HistoricalAlbumTitles) != 1 || !reflect.DeepEqual(j.HistoricalAlbumTitles[0], prior) {
				t.Fatal("lost original credit or conversion evidence")
			}
			if j.AcceptedAlbumTitle != nil || j.AcceptedChineseAlbumTitle != nil || j.AcceptedRecordingIdentity != nil || j.Approved.Value("ALBUM") != output {
				t.Fatal("old evidence granted authority or changed new output")
			}
			if carry && j.FieldSources["ALBUM"] != "manual" {
				t.Fatal("carried value gained provider provenance")
			}
		})
	}
}

func TestAlbumTitleHistoryLimitAndLink(t *testing.T) {
	t.Run("limit", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, prior := differentAlbumTitleReview(t, s, false)
		for i := 0; i < maxChineseTitleHistory; i++ {
			j.HistoricalAlbumTitles = append(j.HistoricalAlbumTitles, HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: fmt.Sprint(i)}})
		}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "new identity", false, false, false, true, j.Profile); err == nil {
			t.Fatal("full history silently discarded evidence")
		}
		after := jobAt(t, s, j.Source)
		if !reflect.DeepEqual(after.AcceptedAlbumTitle, prior.Title) || !reflect.DeepEqual(after.AcceptedChineseAlbumTitle, prior.Conversion) || len(after.HistoricalAlbumTitles) != maxChineseTitleHistory {
			t.Fatal("failed approval changed evidence")
		}
	})
	t.Run("link cancellation", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := firstAlbumTitleReview(t, s)
		_, target := linkPair(t, s)
		own := HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: "source prior"}}
		inherited := HistoricalAlbumTitleDecision{Title: &AlbumTitleChoice{Note: "target prior"}}
		j.HistoricalAlbumTitles = []HistoricalAlbumTitleDecision{own}
		target.HistoricalAlbumTitles = []HistoricalAlbumTitleDecision{inherited}
		if err := s.save(&j, &target); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		target = jobAt(t, s, target.Source)
		if err := s.Link(j.ID, j.Revision, target.ID, target.Revision, "synthetic same identity"); err != nil {
			t.Fatal(err)
		}
		linked, old := jobAt(t, s, j.Source), jobAt(t, s, target.Source)
		if !reflect.DeepEqual(linked.HistoricalAlbumTitles, []HistoricalAlbumTitleDecision{own, inherited}) {
			t.Fatal("link lost history")
		}
		if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(jobAt(t, s, j.Source).HistoricalAlbumTitles, []HistoricalAlbumTitleDecision{own}) || !reflect.DeepEqual(jobAt(t, s, target.Source).HistoricalAlbumTitles, []HistoricalAlbumTitleDecision{inherited}) {
			t.Fatal("cancellation changed history")
		}
	})
}

func TestFirstChineseAlbumTitleOverlappingRequests(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := firstAlbumTitleReview(t, s)
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-ctx.release:
		default:
			close(ctx.release)
		}
	}()
	result := make(chan error, 1)
	go func() { result <- s.PreviewFirstChineseAlbumTitle(ctx, j.ID, j.Revision, "First evidence", true) }()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("request did not reserve")
	}
	reserved := jobAt(t, s, j.Source)
	if err := s.PreviewFirstChineseAlbumTitle(context.Background(), j.ID, j.Revision, "", false); err == nil {
		t.Fatal("invalid newer request succeeded")
	}
	if err := s.saveFirstChineseAlbumTitlePreview(reserved, reserved.Revision, ChineseTitlePreview{}, nil); err == nil {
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
	if got.FirstChineseAlbumTitlePreview != nil || got.FirstChineseAlbumTitleRequest != nil || !reflect.DeepEqual(got.RecordingAlbumTitleChoice(), j.RecordingAlbumTitleChoice()) {
		t.Fatal("late request changed evidence")
	}
}
