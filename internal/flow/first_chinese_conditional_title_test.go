package flow

import (
	"context"
	"net/http"
	"reflect"
	"testing"
)

func TestFirstChineseConditionalTitleApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		name := "ordinary"
		if initial {
			name = "initial"
		}
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 3)
			j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[2].Title = "繁體標題"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = saveConditionalTitle(t, s, saveApprovalIdentity(t, s, j))
			original := *j.RecordingTitleChoice()
			if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "The exact title is Chinese.", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.FirstChinesePreview == nil || j.FirstChinesePreview.Preview.Original != "繁體標題" {
				t.Fatal("missing original title")
			}
			if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
				t.Fatal("conversion accepted without consent")
			}
			if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Approved != nil || !reflect.DeepEqual(&original, j.RecordingTitleChoice()) {
				t.Fatal("conversion changed title authority or approved processing")
			}
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				n, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(n, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			if j.Approved.Value("TITLE") != "繁体标题" || !reflect.DeepEqual(&original, j.Title) {
				t.Fatal("approval lost converted title or original decision")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.Approved.Value("TITLE") != "繁体标题" || !reflect.DeepEqual(&original, j.Title) {
				t.Fatal("restart lost converted title or original decision")
			}
		})
	}
}

func TestFirstChineseConditionalTitleIdentityDiscard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 3)
	j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[2].Title = "繁體標題"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = saveConditionalTitle(t, s, saveApprovalIdentity(t, s, j))
	if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "The exact title is Chinese.", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	_, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true)
	if err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseTitle != nil || j.RecordingTitleChoice() != nil || j.Approved != nil {
		t.Fatal("identity discard retained dependent title conversion or approved processing")
	}
}

func TestFirstChineseConditionalTitleFailedReinspection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 3)
	j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[2].Title = "繁體標題"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = saveConditionalTitle(t, s, saveApprovalIdentity(t, s, j))
	if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "The exact title is Chinese.", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return nil, &ProviderError{"synthetic inspection failure"}
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j)); err == nil {
		t.Fatal("expected inspection failure")
	}
	j = jobAt(t, s, j.Source)
	if j.FirstChineseTitle != nil || j.RecordingTitleChoice() != nil || j.Approved != nil {
		t.Fatal("failed inspection retained dependent title conversion or approved processing")
	}
}

func TestFirstChineseConditionalTitleChangedEvidenceRefused(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 3)
	j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[2].Title = "繁體標題"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = saveConditionalTitle(t, s, saveApprovalIdentity(t, s, j))
	if err := s.PreviewFirstChineseTitle(context.Background(), j.ID, j.Revision, "The exact title is Chinese.", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.RecordingSearch.Selected.TitleChoice.Note = "Different original title evidence"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Synthetic identity evidence", false, false, false, true, j.Profile); err == nil {
		t.Fatal("changed original evidence authorized processing")
	}
	got := jobAt(t, s, j.Source)
	if got.Approved != nil || got.Pending != nil || got.FirstChineseTitle == nil {
		t.Fatal("refusal changed saved evidence or authorized processing")
	}
}
