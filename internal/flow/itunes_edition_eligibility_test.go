package flow

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func eligibleEditionReview(t *testing.T, s *Store) Job {
	return eligibleEditionReviewVariant(t, s, "")
}

func eligibleEditionReviewVariant(t *testing.T, s *Store, variant string) Job {
	return eligibleEditionReviewWithSetup(t, s, variant, nil)
}

func eligibleEditionReviewWithSetup(t *testing.T, s *Store, variant string, setup func(Job) Job) Job {
	t.Helper()
	body := twoSongCollection
	if variant == "classification" {
		body = strings.Replace(body, `"wrapperType":"collection",`, `"wrapperType":"collection","primaryGenreName":"Classical",`, 1)
		body = strings.Replace(body, `"trackId":30,`, `"primaryGenreName":"Classical","trackId":30,`, 1)
		body = strings.Replace(body, `"trackId":31,`, `"primaryGenreName":"Classical","trackId":31,`, 1)
	}
	if variant == "date" {
		body = strings.Replace(body, `"wrapperType":"collection",`, `"wrapperType":"collection","releaseDate":"2020-02-07T08:00:00Z",`, 1)
	}
	if variant == "genre" || variant == "genre-chinese" {
		genre := "Rock"
		if variant == "genre-chinese" {
			genre = "搖滾"
		}
		body = strings.Replace(body, `"trackId":30,`, fmt.Sprintf(`"primaryGenreName":%q,"trackId":30,`, genre), 1)
		body = strings.Replace(body, `"trackId":31,`, `"primaryGenreName":"Jazz","trackId":31,`, 1)
	}
	if variant == "album-chinese" {
		body = strings.ReplaceAll(body, "Album <observed>", "繁體標題")
	}
	if variant == "artist-credit" || variant == "artist-chinese" {
		body = strings.Replace(body, `"artistName":"Album artist"`, `"artistName":"Alpha, Beta & Co"`, 1)
	}
	if variant == "album-artist-itunes-chinese" {
		body = strings.Replace(body, `"artistName":"Album artist"`, `"artistName":"繁體藝人"`, 1)
	}
	if variant == "version" {
		body = strings.Replace(body, `"trackName":"Second"`, `"trackName":"Second (Live)"`, 1)
	}
	var calls atomic.Int32
	j := selectedCollectionFixtureWithSetup(t, s, &body, &calls, setup)
	if err := observeCollection(t, s, j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j.Duration = 1
	j.Proposed.Tags["TRACKNUMBER"] = []string{"1/2"}
	j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	j = pickObservation(t, s, searchObservation(t, s, j), mbRecording)
	title := "Second"
	if variant == "version" {
		title = "Second (Studio Version)"
	}
	wire := recordingInspectionLayout(2, "Candidate <title>")
	if variant == "date" {
		wire = strings.Replace(wire, `"media":`, `"date":"2019-12-31","media":`, 1)
	}
	if variant == "artist-credit" || variant == "artist-chinese" || variant == "album-artist-itunes-chinese" {
		credit := releaseCreditFixture
		if variant == "artist-chinese" {
			credit = strings.Replace(credit, `"name":"First"`, `"name":"繁體藝人"`, 1)
		}
		wire = strings.Replace(wire, `,"media":`, `,"artist-credit":`+credit+`,"media":`, 1)
	}
	wire = strings.Replace(wire, `"position":2,"title":"Candidate <title>"`, fmt.Sprintf(`"position":2,"title":%q`, title), 1)
	format := `"position":1,"format":"Digital Media","format-id":"907a28d9-b3b2-3ef6-89a8-7b18d91d4794","track-count"`
	if variant == "physical" {
		format = `"position":1,"format":"CD","track-count"`
	}
	wire = strings.Replace(wire, `"position":1,"track-count"`, format, 1)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(wire), nil })
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, nil); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	identity := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), identity, form(j), true,
		"The source performance matches the documented digital recording and position.",
		"Independent digital-edition catalogue entry for the selected release.",
		"The independent digital inventory documents one medium with exactly two tracks.", true, true, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	links := fmt.Sprintf(`{"id":%q,"relations":[{"target-type":"url","type":"purchase for download","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","ended":false,"begin":null,"end":null,"attributes":[],"url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, mbReleaseID)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(links), nil })
	if err := s.ObserveRecordingReleaseLinks(t.Context(), j.ID, j.Revision, j.RecordingObservation().ReleaseLinksToken(), true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestITunesEditionPurchaseRelationship(t *testing.T) {
	purchase := fmt.Sprintf(`{"id":%q,"relations":[{"target-type":"url","type":"purchase for download","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","ended":false,"begin":null,"end":null,"attributes":[],"url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, mbReleaseID)
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"purchase", purchase, true},
		{"purchase and streaming", strings.Replace(purchase, `]}`, `,{"target-type":"url","type":"streaming","type-id":"320adf26-96fa-4183-9045-1f5f32f833cb","direction":"forward","url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, 1), true},
		{"unsupported conflicting Apple link", strings.Replace(purchase, `]}`, `,{"target-type":"url","type":"purchase for download","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","url":{"resource":"https://music.apple.com/hk/album/21?foo=bar"}}]}`, 1), false},
		{"contradictory streaming type", strings.Replace(purchase, `]}`, `,{"target-type":"url","type":"streaming","type-id":"98e08c20-8402-4163-8970-53504bb6a1e4","direction":"forward","url":{"resource":"https://music.apple.com/hk/album/20"}}]}`, 1), false},
		{"free download type", strings.Replace(purchase, "98e08c20-8402-4163-8970-53504bb6a1e4", "9896ecd0-6d29-482d-a21e-bd5d1b5e3425", 1), false},
		{"reverse direction", strings.Replace(purchase, `"forward"`, `"backward"`, 1), false},
		{"different collection", strings.Replace(purchase, "/album/20", "/album/21", 1), false},
		{"track link", strings.Replace(purchase, "/album/20", "/album/20?i=42", 1), false},
		{"ended", strings.Replace(purchase, `"ended":false`, `"ended":true`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := eligibilityLink([]byte(tc.body), mbReleaseID, "HK", 20)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
}

func TestITunesEditionRejectsConflictingVersions(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := eligibleEditionReviewVariant(t, s, "version")
	before := recoveryBody(t, s, j.ID)
	if _, _, err := s.ITunesEditionReview(j.ID); err == nil {
		t.Fatal("live and studio versions were accepted as the same edition")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("conflicting versions rewrote saved evidence")
	}
}

func TestITunesEditionRejectsPhysicalMedium(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := eligibleEditionReviewVariant(t, s, "physical")
	before := recoveryBody(t, s, j.ID)
	if _, _, err := s.ITunesEditionReview(j.ID); err == nil {
		t.Fatal("a physical medium was accepted as a digital edition")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("physical medium refusal rewrote saved evidence")
	}
}

func TestITunesEditionRejectsChangedSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := eligibleEditionReview(t, s)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := recoveryBody(t, s, j.ID)
	if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetITunesEditionDraft(j.ID, j.Revision, token, "Label inventory", "The independent inventory matches every position.", true); err == nil {
		t.Fatal("changed source accepted for edition review")
	}
	if _, _, err := s.ITunesEditionReview(j.ID); err == nil {
		t.Fatal("changed source accepted for edition preview")
	}
	if recoveryBody(t, s, j.ID) != before {
		t.Fatal("changed source rewrote saved evidence")
	}
}

func TestITunesEditionEvidenceSurvivesInvalidSavedRecord(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := eligibleEditionReview(t, s)
	_, token, err := s.ITunesEditionReview(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Label inventory", "Independent evidence covers each track.", true); err != nil {
		t.Fatal(err)
	}
	j = identityApprove(t, s, mustJob(t, s), false)
	if _, err = s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.AcceptedITunesEdition.Reference',NULL) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err = s.Get(j.ID); err == nil {
		t.Fatal("null approved edition evidence was accepted")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("restart rewrote approved edition evidence")
	}
}

func TestITunesEditionEligibilityApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := eligibleEditionReview(t, s)
			before := j
			_, token, err := s.ITunesEditionReview(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			note := "Independent label inventory documents every track and exact positions for this digital edition."
			if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Label inventory booklet", note, false); err == nil {
				t.Fatal("consent was not required")
			}
			if err = s.SetITunesEditionDraft(j.ID, j.Revision, token, "Label inventory booklet", note, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if j.Approved != nil || j.AcceptedITunesEdition != nil || !reflect.DeepEqual(j.Proposed, before.Proposed) || len(s.queued) != 0 {
				t.Fatal("draft granted authority")
			}
			j = identityApprove(t, s, j, initial)
			if j.AcceptedITunesEdition == nil || j.AcceptedITunesEdition.Note != note || j.AcceptedITunesEdition.Binding != token {
				t.Fatal("eligibility not retained")
			}
			if !reflect.DeepEqual(j.AcceptedITunesEdition.Collection, *before.CollectionObservation) {
				t.Fatal("collection wire changed")
			}
			if j.FieldSources["TITLE"] == "iTunes" && before.DraftITunesTitle == nil {
				t.Fatal("eligibility granted iTunes field authority")
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.AcceptedITunesEdition == nil || j.AcceptedITunesEdition.Binding != token {
				t.Fatal("restart lost eligibility")
			}
		})
	}
}
