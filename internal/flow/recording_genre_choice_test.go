package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func observeChoiceGenres(t *testing.T, s *Store, j Job) (Job, string) {
	t.Helper()
	body := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"ambient"},{"id":%q,"name":"rock"}]`, genreTestID, "23456789-1234-4234-8234-123456789abc"))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(body), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source), body
}

func chooseRecordingGenre(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.ReviewRecordingGenre(j.ID, j.Revision, j.RecordingGenreToken(), 0, "Independent listening supports ambient.", true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func resolveRecordingGenres(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.ResolveRecordingGenres(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestRecordingGenreChoicePriorityAndApprovals(t *testing.T) {
	cases := []struct{ initial, manual, itunesFirst, mbFirst bool }{
		{false, false, true, true}, {true, false, false, false},
		{false, false, false, false}, {true, true, true, true},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("initial=%t/manual=%t/itunesFirst=%t/mbFirst=%t", tc.initial, tc.manual, tc.itunesFirst, tc.mbFirst), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := genreFixture(t, s)
			order := slices.Clone(s.Settings().Priority)
			mb, it := slices.Index(order, "MusicBrainz"), slices.Index(order, "iTunes")
			if mb < 0 || it < 0 {
				t.Fatalf("provider order missing sources: %v", order)
			}
			if (mb < it) != tc.mbFirst {
				order[mb], order[it] = order[it], order[mb]
			}
			if err := s.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			if tc.manual {
				if err := s.SetFirstGenre(j.ID, j.Revision, j.SourceHash, "Manual", "Independent manual listening judgement", true, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if tc.itunesFirst {
				j = saveGenre(t, s, j)
			}
			j, body := observeChoiceGenres(t, s, j)
			j = chooseRecordingGenre(t, s, j)
			choice := *j.DraftRecordingGenre
			if !tc.itunesFirst {
				j = saveGenre(t, s, j)
			}
			itunes := *j.ITunesGenreReview()
			manual := j.DraftGenre
			if j.Approved != nil || len(s.queued) != 0 {
				t.Fatal("review granted processing authority")
			}
			j = resolveRecordingGenres(t, s, j)
			resolution := *j.DraftGenreResolution
			j = identityApprove(t, s, j, tc.initial)
			want, source := "Rock", "iTunes"
			if tc.mbFirst {
				want, source = "ambient", "MusicBrainz"
			}
			if tc.manual {
				want, source = "Manual", "manual"
			}
			if !reflect.DeepEqual(j.Approved.Tags["GENRE"], []string{want}) || j.FieldSources["GENRE"] != source {
				t.Fatalf("genre %v source %s", j.Approved.Tags["GENRE"], j.FieldSources["GENRE"])
			}
			if j.AcceptedRecordingGenre == nil || !reflect.DeepEqual(j.AcceptedRecordingGenre.Decision, choice) || !reflect.DeepEqual(j.AcceptedRecordingGenre.Resolution, resolution) || string(j.AcceptedRecordingGenre.Decision.Observation.Preview.Response) != body {
				t.Fatal("lost exact recording genre evidence")
			}
			if j.AcceptedITunesEdition == nil || !reflect.DeepEqual(j.AcceptedITunesEdition.GenreReview, &itunes) || !reflect.DeepEqual(j.AcceptedRecordingGenre.ITunesReview, &itunes) || !reflect.DeepEqual(j.AcceptedRecordingGenre.ManualReview, manual) {
				t.Fatal("lost independently reviewed genre evidence")
			}
			if j.AcceptedRecordingIdentity.Reference() != choice.Identity.Reference() {
				t.Fatal("genre changed accepted identity reference")
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.AcceptedRecordingGenre == nil || !reflect.DeepEqual(j.AcceptedRecordingGenre.Decision, choice) {
				t.Fatal("restart lost genre evidence")
			}
		})
	}
}

func TestRecordingGenreChoiceConsentAndStaleness(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := observeChoiceGenres(t, s, genreReview(t, s))
	before := recoveryBody(t, s, j.ID)
	for _, tc := range []struct {
		token, note string
		index       int
		consent     bool
	}{
		{j.RecordingGenreToken(), "evidence", 0, false}, {"stale", "evidence", 0, true},
		{j.RecordingGenreToken(), "evidence", 2, true}, {j.RecordingGenreToken(), "", 0, true},
		{j.RecordingGenreToken(), recordingIdentityNote, 0, true},
	} {
		if err := s.ReviewRecordingGenre(j.ID, j.Revision, tc.token, tc.index, tc.note, tc.consent); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("invalid choice changed review", err)
		}
	}
	j = chooseRecordingGenre(t, s, j)
	if err := s.ResolveRecordingGenres(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), false); err == nil {
		t.Fatal("priority consent bypassed")
	}
	before = recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent approval", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("choice approved without priority review", err)
	}
	j = resolveRecordingGenres(t, s, j)
	before = recoveryBody(t, s, j.ID)
	lost := j
	lost.DraftGenreResolution = nil
	if err := s.save(&lost); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("priority consent silently discarded", err)
	}
	oldOrder := slices.Clone(s.Settings().Priority)
	changedOrder := slices.Clone(oldOrder)
	mb, it := slices.Index(changedOrder, "MusicBrainz"), slices.Index(changedOrder, "iTunes")
	changedOrder[mb], changedOrder[it] = changedOrder[it], changedOrder[mb]
	if err := s.SetPriority(changedOrder); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent approval", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("changed priority approved", err)
	}
	if err := s.ResolveRecordingGenres(j.ID, j.Revision, strings.Join(oldOrder, "|"), true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("old priority accepted", err)
	}
	j = resolveRecordingGenres(t, s, j)
	j.Message = "An unrelated later revision"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before = recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent approval", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("stale priority approved", err)
	}
	oldChoice := *j.DraftRecordingGenre
	newBody := genreBody(j.RecordingObservation().Result.ID, fmt.Sprintf(`[{"id":%q,"name":"new genre"}]`, genreTestID))
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(newBody), nil })
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before = recoveryBody(t, s, j.ID)
	if !reflect.DeepEqual(*j.DraftRecordingGenre, oldChoice) {
		t.Fatal("new observation discarded prior choice")
	}
	if err := s.ResolveRecordingGenres(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), true); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("replaced observation authorized old choice", err)
	}
}

func TestRecordingGenreChoiceFailureAndLinkCancellation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _ := observeChoiceGenres(t, s, genreReview(t, s))
	j = chooseRecordingGenre(t, s, j)
	decision := *j.DraftRecordingGenre
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return recordingSearchResponse(`{"id":"wrong","genres":[]}`), nil
	})
	if err := s.ObserveRecordingGenres(t.Context(), j.ID, j.Revision, j.RecordingGenreToken(), true); err == nil {
		t.Fatal("invalid retry accepted")
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(*j.DraftRecordingGenre, decision) || j.RecordingObservation().GenreObservation.Status != "failed" {
		t.Fatal("failed observation changed chosen evidence")
	}
	j = resolveRecordingGenres(t, s, j)
	resolution := *j.DraftGenreResolution
	old := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1))
	old, _ = observeChoiceGenres(t, s, old)
	old = chooseRecordingGenre(t, s, old)
	old = resolveRecordingGenres(t, s, old)
	old = identityApprove(t, s, old, false)
	approved := *old.AcceptedRecordingGenre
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
	if linked.AcceptedRecordingGenre == nil || !reflect.DeepEqual(*linked.AcceptedRecordingGenre, approved) {
		t.Fatal("link lost target approved genre evidence")
	}
	s.Close()
	s = reopen()
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.DraftRecordingGenre, &decision) || !reflect.DeepEqual(j.DraftGenreResolution, &resolution) {
		t.Fatal("link cancellation lost independent genre evidence")
	}
	if target := jobAt(t, s, old.Source); target.AcceptedRecordingGenre == nil || !reflect.DeepEqual(*target.AcceptedRecordingGenre, approved) {
		t.Fatal("link cancellation lost target approved genre evidence")
	}

	before := recoveryBody(t, s, j.ID)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent approval", false, false, false, true, j.Profile); err == nil || recoveryBody(t, s, j.ID) != before {
		t.Fatal("link cancellation left a current priority consent", err)
	}
}

func TestRecordingGenreChoiceMalformedHoldAndJournal(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _ := observeChoiceGenres(t, s, genreReview(t, s))
	j = chooseRecordingGenre(t, s, j)
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"DraftRecordingGenre":{`, `"DraftRecordingGenre":{"Note":"duplicate",`, 1)
	raw = strings.Replace(raw, `"State":"review"`, `"State":"queued"`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	_, cause := s.Get(j.ID)
	if cause == nil || checkHeldObservationJournal(j.ID, raw, cause) != nil {
		t.Fatal("cannot safely inspect held genre journal", cause)
	}
	ambiguous := raw[:len(raw)-1] + `,"Pending":null}`
	if checkHeldObservationJournal(j.ID, ambiguous, cause) == nil {
		t.Fatal("ambiguous pending journal accepted")
	}
	initial := []byte(fmt.Sprintf(`{"Members":[{"Before":%s,"After":%s}]}`, raw, raw))
	if err := checkInitialInspectionWires(initial); err == nil {
		t.Fatal("initial snapshot accepted malformed genre evidence")
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("queue hold rewrote malformed evidence")
	}
}

func TestRecordingGenreChoiceSourceReplacement(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprintf("different=%t", different), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := identityMedia(t, s)
			j, _ = observeChoiceGenres(t, s, j)
			j = chooseRecordingGenre(t, s, j)
			j = resolveRecordingGenres(t, s, j)
			j = identityApprove(t, s, j, false)
			evidence := *j.AcceptedRecordingGenre
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			tags := metadata().Tags
			tags["DISCNUMBER"], tags["TRACKNUMBER"] = []string{"1/1"}, []string{"1/3"}
			tags["COMMENT"] = []string{"Changed synthetic source version"}
			if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.AcceptedRecordingGenre == nil || !reflect.DeepEqual(*j.AcceptedRecordingGenre, evidence) {
				t.Fatal("source scan lost approved evidence")
			}
			if different {
				if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent changed recording evidence"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate current-source approval", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if different {
				if j.AcceptedRecordingGenre != nil || !slices.ContainsFunc(j.HistoricalRecordingGenres, func(v RecordingGenreApproval) bool { return reflect.DeepEqual(v, evidence) }) {
					t.Fatal("different source lost earlier approved evidence")
				}
			} else if j.AcceptedRecordingGenre == nil || !reflect.DeepEqual(*j.AcceptedRecordingGenre, evidence) {
				t.Fatal("same identity rebuild lost earlier evidence")
			}
		})
	}
}

func TestRecordingGenreChoiceChangedSourceAndCapacity(t *testing.T) {
	t.Run("source", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _ := observeChoiceGenres(t, s, genreReview(t, s))
		j = chooseRecordingGenre(t, s, j)
		before := recoveryBody(t, s, j.ID)
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic source"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.ResolveRecordingGenres(j.ID, j.Revision, strings.Join(s.Settings().Priority, "|"), true); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("changed source was resolved", err)
		}
	})
	t.Run("capacity", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _ := observeChoiceGenres(t, s, genreReview(t, s))
		j.Message = ""
		encoded, err := json.Marshal(jobForSave(j))
		if err != nil {
			t.Fatal(err)
		}
		j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(encoded)-1000)
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		before := recoveryBody(t, s, j.ID)
		if err := s.ReviewRecordingGenre(j.ID, j.Revision, j.RecordingGenreToken(), 0, "Independent genre evidence", true); err == nil || recoveryBody(t, s, j.ID) != before {
			t.Fatal("oversized choice changed the job", err)
		}
	})
}

func TestRecordingGenreChoiceNullGuard(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := observeChoiceGenres(t, s, genreReview(t, s))
	j = chooseRecordingGenre(t, s, j)
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.DraftRecordingGenre',NULL) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("explicit null evidence accepted")
	}
	if err := s.save(&j); err == nil || recoveryBody(t, s, j.ID) != raw {
		t.Fatal("null evidence was silently overwritten", err)
	}
}
