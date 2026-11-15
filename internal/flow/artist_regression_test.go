package flow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArtistClassicalFinalResolutionProvenance(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := composerFixture(t, s)
			acceptMappingAuthority(t, s, j)
			j = saveMapping(t, s, j)
			mapping, files := j.DraftClassical, recoveryFiles(t, s)
			j = identityApprove(t, s, j, initial)
			if j.FieldSources["ARTIST"] != "classical mapping" || j.ArtistResolution == nil || j.ArtistResolution.Provider != "classical mapping" {
				t.Fatal("accepted artist resolution disagrees with final classical provenance", j.FieldSources["ARTIST"], j.ArtistResolution)
			}
			if !slices.Equal(j.ArtistResolution.Values, mapping.Tags["ARTIST"]) || !slices.Equal(j.Approved.Tags["ARTIST"], mapping.Tags["ARTIST"]) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("lost exact ordered mapped artists or changed source/output")
			}
			accepted := j.ArtistResolution
			s.Close()
			s = reopen()
			if got := jobAt(t, s, j.Source); !reflect.DeepEqual(accepted, got.ArtistResolution) {
				t.Fatal("saved classical artist resolution changed after restart")
			}
		})
	}
}

func TestArtistLegacyApplicabilityBlocksBothApprovals(t *testing.T) {
	for _, nonwinning := range []bool{false, true} {
		for _, action := range []string{"resolve", "approve", "initial prepare", "initial preview", "initial apply"} {
			t.Run(fmt.Sprintf("nonwinning=%t/%s", nonwinning, action), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := artistPriorityReview(t, s, nonwinning)
				if nonwinning && j.DraftArtistResolution.Provider != "iTunes" {
					t.Fatal("fixture lacks winning iTunes choice")
				}
				if action == "initial preview" || action == "initial apply" {
					j = prepareInitial(t, s, j, initialInput(j))
				}
				var number int64
				if action == "initial apply" {
					var err error
					number, err = s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
				}
				// Simulate a legacy, unapproved sealed choice that has no applicability
				// marker. Re-seal it to test the marker, not just integrity failure.
				raw, _ := json.Marshal(j.TrackArtistChoice())
				var legacy map[string]json.RawMessage
				if err := json.Unmarshal(raw, &legacy); err != nil {
					t.Fatal(err)
				}
				delete(legacy, "ApplicabilityAt")
				delete(legacy, "ApplicabilityNote")
				raw, _ = json.Marshal(legacy)
				var c TrackArtistChoice
				if err := json.Unmarshal(raw, &c); err != nil {
					t.Fatal(err)
				}
				c.Seal = c.reference()
				j.RecordingSearch.Selected.TrackArtistChoice = &c
				j.DraftArtistResolution = j.resolveArtists(s.Settings().Priority, j.Shown)
				raw, _ = json.Marshal(j)
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
					t.Fatal(err)
				}
				before, files := initialRawState(t, s), recoveryFiles(t, s)
				var err error
				switch action {
				case "resolve":
					_, err = s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|"))
				case "approve":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate identity evidence", false, false, false, true, j.Profile)
				case "initial prepare":
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				case "initial preview":
					_, err = s.PreviewInitial(revisions(j))
				case "initial apply":
					err = s.ApplyInitial(number, true)
				}
				if err == nil {
					t.Fatal("legacy artist choice without independent applicability authorized", action)
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("refusal changed History, selection, job, source or output")
				}
			})
		}
	}
}

func TestArtistApplicabilityEvidenceBindingAndRecovery(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
	before := initialRawState(t, s)
	for _, note := range []string{"", " padded", "bad\x00note", string([]byte{0xff}), strings.Repeat("x", 2001)} {
		if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), "Independent original credits", note, true, true, true); err == nil {
			t.Fatal("invalid applicability evidence accepted")
		}
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("invalid applicability evidence changed History/job")
	}
	j = reviewedTrackArtists(t, s, j)
	c, observation := *j.TrackArtistChoice(), j.TrackCreditObservation()
	if c.ApplicabilityAt.IsZero() || c.ApplicabilityNote != artistApplicabilityEvidence || c.Seal != c.reference() {
		t.Fatal("applicability evidence not timestamped and sealed")
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(c, *j.TrackArtistChoice()) {
		t.Fatal("restart rebound original applicability timestamp or evidence")
	}
	for _, field := range []string{"applicability time", "applicability evidence", "names", "identity", "observation", "source"} {
		t.Run(field, func(t *testing.T) {
			// Work only with a private decoded copy, keeping the valid store intact.
			raw, _ := json.Marshal(j)
			var bad Job
			if err := json.Unmarshal(raw, &bad); err != nil {
				t.Fatal(err)
			}
			choice := bad.TrackArtistChoice()
			switch field {
			case "applicability time":
				choice.ApplicabilityAt = choice.ApplicabilityAt.Add(time.Second)
			case "applicability evidence":
				choice.ApplicabilityNote = "Different non-classical evidence"
			case "names":
				choice.Values[0] = "Different artist"
			case "identity":
				choice.Identity = "different identity"
			case "observation":
				choice.Observation = "different observation"
			case "source":
				choice.Source = "different.flac"
			}
			if err := bad.checkArtistResolution(s.Settings().Priority, shownMetadata(bad)); err == nil {
				t.Fatal("saved applicability not bound to", field)
			}
		})
	}
	// A legacy choice remains explicitly discardable, with no renewed consent
	// implied by discard or fallback resolution.
	j.TrackArtistChoice().ApplicabilityAt = time.Time{}
	j.TrackArtistChoice().Seal = j.TrackArtistChoice().reference()
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DiscardTrackArtists(j.ID, j.Revision, j.TrackArtistDiscardToken(), form(j), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.TrackArtistChoice() != nil || !reflect.DeepEqual(observation, j.TrackCreditObservation()) {
		t.Fatal("legacy discard lost observation or revived choice")
	}
	j = reviewedTrackArtists(t, s, j)
	if j.TrackArtistChoice().ApplicabilityAt.IsZero() || !j.TrackArtistChoice().ApplicabilityAt.After(c.ApplicabilityAt) || j.Classical != nil || j.DraftClassification != nil || j.Roles != nil || j.AcceptedRecordingIdentity != nil {
		t.Fatal("fresh review did not require new consent or granted broader authority")
	}
}

func TestArtistApplicabilityCannotBypassClassificationDraft(t *testing.T) {
	for _, result := range []string{"Classical", "Uncertain", "Non-classical"} {
		t.Run(result, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
			j.DraftClassification = &ClassificationDraft{Result: result}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), "Independent original credits", artistApplicabilityEvidence, true, true, true); err == nil {
				t.Fatal("applicability bypassed unresolved classification")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("classification refusal changed job/History")
			}
		})
	}
}

func TestArtistApplicabilityPreservesEarlierApprovedSnapshot(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := artistPriorityReview(t, s, false)
	j = artistToneIdentity(t, s, j)
	j = reviewedTrackArtists(t, s, observeTrackCredit(t, s, j))
	j = identityApprove(t, s, j, false)
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	// Model a previously approved historical choice without the new marker.
	// Only unapproved choices need fresh applicability review.
	for i := range j.ArtistResolution.Outcomes {
		c := j.ArtistResolution.Outcomes[i].MusicBrainz
		if c != nil {
			c.ApplicabilityAt, c.ApplicabilityNote = time.Time{}, ""
			c.Seal = c.reference()
		}
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	approved, resolution, sources, files := j.Approved, j.ArtistResolution, j.FieldSources, recoveryFiles(t, s)
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || !reflect.DeepEqual(approved, j.Approved) || !reflect.DeepEqual(resolution, j.ArtistResolution) || !reflect.DeepEqual(sources, j.FieldSources) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("applicability requirement changed an earlier approval, source or deterministic output")
	}
}
