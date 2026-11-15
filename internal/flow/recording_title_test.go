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

	"go.senan.xyz/taglib"
)

const conditionalTitleNote = "Independent original booklet credit <title>, including the imported-edition title for instrumentals."

func saveConditionalTitle(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	d := form(j)
	d[TitleOrderField] = strings.Join(s.Settings().Priority, "|")
	if _, err := s.ReviewRecordingTitle(j.ID, j.Revision, j.RecordingTitleToken(), d, conditionalTitleNote, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func conditionalReview(t *testing.T, s *Store, pos int) Job {
	return saveConditionalTitle(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "conditional.flac", mbReleaseID, pos)))
}

func TestRecordingTitlePromotion(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, winner := range []string{"MusicBrainz", "iTunes", "manual"} {
			t.Run(fmt.Sprintf("%t/%s", initial, winner), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 3)
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[0].Title = "First occurrence title"
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[2].Title = "Third occurrence exact <title>"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = saveApprovalIdentity(t, s, j)
				j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, Failure: "optional identifier check failed", FailedAt: time.Now().UTC()}
				j.RecordingSearch.Status, j.RecordingSearch.Failure = "failed", "separate recording search failed"
				if winner == "manual" {
					j.Draft = map[string]string{"TITLE": j.RecordingObservation().Inspection.Preview.Layout.Positions[2].Title}
				}
				if winner == "iTunes" {
					c := Selection{SourceHash: j.SourceHash, At: time.Now().UTC(), UniqueTrack: true, Candidate: Candidate{Store: "JP", TrackID: 1, CollectionID: 2, Disc: 1, Discs: 1, Track: 3, Tracks: 3, Millis: 1000, Title: "Independent iTunes title"}}
					j.Selected = &c
					j.DraftITunesTitle = &ITunesTitleChoice{Selection: c, Note: "Independent iTunes original-title decision", At: time.Now().UTC()}
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = saveConditionalTitle(t, s, j)
				c := j.RecordingTitleChoice()
				if c == nil || c.Note != conditionalTitleNote || c.At.IsZero() || c.Evidence.TrackTitle == j.RecordingObservation().Result.Title || j.DraftTitle != nil || j.Approved != nil || len(s.queued) != 0 {
					t.Fatal("choice granted authority or used recording title")
				}
				if winner == "manual" && j.Draft["TITLE"] != c.Evidence.TrackTitle {
					t.Fatal("equal manual correction lost")
				}
				if _, err := j.relationshipDraftIdentity(j.Shown); err == nil {
					t.Fatal("conditional title authorized shared relationships/layout/mapping")
				}
				if j.ClassificationDraftProblem() == "" {
					t.Fatal("conditional title authorized classification")
				}
				if j.DraftResolution.Outcomes[1].Attempt != "failed" || j.DraftResolution.Outcomes[1].InspectionStatus != "observed" || j.DraftResolution.Outcomes[1].RecordingSearchStatus != "failed" {
					t.Fatal("inspection laundered optional attempt or search")
				}
				files := recoveryFiles(t, s)
				if initial {
					j = prepareInitial(t, s, j, initialInput(j))
					n, err := s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
					p, err := s.initialPreview()
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(c, p.Members[0].After.Title) || !reflect.DeepEqual(c, p.Members[0].Before.RecordingTitleChoice()) {
						t.Fatal("frozen construction changed original title evidence/time")
					}
					if err = s.ApplyInitial(n, false); err == nil {
						t.Fatal("missing processing consent accepted")
					}
					if err = s.ApplyInitial(n, true); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
				} else {
					j = identityApprove(t, s, j, false)
				}
				if !reflect.DeepEqual(c, j.Title) || j.FieldSources["TITLE"] != winner || j.Title.Authority != j.AcceptedRecordingIdentity.Reference() || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("promotion lost winner, exact consent, reference or files")
				}
				if winner == "MusicBrainz" && j.Approved.Value("TITLE") != c.Evidence.TrackTitle {
					t.Fatal("wrong occurrence selected")
				}
				for k := range j.Approved.Published() {
					if _, ok := identifierFamily(k); ok {
						t.Fatal("generated identifier", k)
					}
				}
				if j.Roles != nil || j.Classical != nil || j.Work != nil || j.ITunesArtist != nil {
					t.Fatal("unrelated authority granted")
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				j.State = "published"
				a, err := j.PublishedRelationshipIdentity()
				if err != nil || a.Accepted == nil || a.Legacy != nil {
					t.Fatal("published conditional origin not independently recognized", err)
				}
				for _, change := range []string{"missing-choice", "changed-note", "missing-resolution"} {
					broken := j
					if change == "missing-choice" {
						broken.Title = nil
					}
					if change == "changed-note" {
						copy := *j.Title
						copy.Note += " changed"
						broken.Title = &copy
					}
					if change == "missing-resolution" {
						broken.TitleResolution = nil
					}
					if _, err := broken.PublishedRelationshipIdentity(); err == nil {
						t.Fatal("broken conditional choice gained fallback", change)
					}
				}
				if _, err := j.RelationshipIdentity(); err == nil {
					t.Fatal("shared layout consumer gained conditional authority")
				}
				if j.CanTitleRefresh() == nil {
					t.Fatal("named imported-identifier refresh gained authority")
				}
				j.SourceHash, j.ApprovedSourceHash = "unrelated upgrade", "unrelated upgrade"
				if _, err := j.PublishedRelationshipIdentity(); err == nil {
					t.Fatal("conditional title authorized another source")
				}
			})
		}
	}
}

func TestRecordingTitleConsentAndBoundaries(t *testing.T) {
	for _, reason := range []string{"no-identity", "consent", "empty-note", "long-note", "invalid-note", "whitespace-note", "whitespace-title", "invalid-title", "different", "reference", "source", "owned"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 1)
			if reason == "whitespace-title" {
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[0].Title = " bad "
			}
			if reason == "invalid-title" {
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[0].Title = "bad\x00title"
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if reason != "no-identity" && reason != "invalid-title" {
				j = saveApprovalIdentity(t, s, j)
			}
			note, consent := conditionalTitleNote, true
			switch reason {
			case "consent":
				consent = false
			case "empty-note":
				note = ""
			case "long-note":
				note = strings.Repeat("x", 2001)
			case "invalid-note":
				note = "bad\x00note"
			case "whitespace-note":
				note = " spaced "
			case "different":
				m := j.Proposed
				j.Approved = &m
				j.NewIdentity = j.SourceHash
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned change"), 0600); err != nil {
					t.Fatal(err)
				}
			case "owned":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			token := j.RecordingTitleToken()
			if reason == "reference" {
				token = strings.Repeat("0", 64)
			}
			before := initialRawState(t, s)
			d := form(j)
			d[TitleOrderField] = strings.Join(s.Settings().Priority, "|")
			if _, err := s.ReviewRecordingTitle(j.ID, j.Revision, token, d, note, consent); err == nil {
				t.Fatal("unsafe choice accepted")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("refusal changed durable state")
			}
		})
	}
	// Exact upper note boundary remains verbatim, including internal newlines.
	s, _ := testStore(t)
	defer s.Close()
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "valid.flac", mbReleaseID, 1))
	note := strings.Repeat("x", 999) + "\n" + strings.Repeat("y", 1000)
	d := form(j)
	d[TitleOrderField] = strings.Join(s.Settings().Priority, "|")
	if _, err := s.ReviewRecordingTitle(j.ID, j.Revision, j.RecordingTitleToken(), d, note, true); err != nil {
		t.Fatal(err)
	}
	if jobAt(t, s, j.Source).RecordingTitleChoice().Note != note {
		t.Fatal("note trimmed or truncated")
	}
}

func TestRecordingTitleInvalidNonwinnerAndGates(t *testing.T) {
	for _, reason := range []string{"note", "consent", "identity-note", "identity-consent", "selection-revision", "unversioned-occurrence", "tuple", "duration", "reference", "order", "complete", "profile", "source", "output", "different"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := conditionalReview(t, s, 1)
			j.Draft = map[string]string{"TITLE": "Manual nonwinner"}
			c := j.RecordingTitleChoice()
			complete, profile := true, j.Profile
			switch reason {
			case "note":
				c.Note = ""
			case "consent":
				c.At = time.Time{}
			case "identity-note":
				j.RecordingIdentityDraft().RecordingNote += " changed"
			case "identity-consent":
				j.RecordingIdentityDraft().EditionAt = time.Now().UTC()
			case "selection-revision":
				j.RecordingSearch.Selected.Revision++
			case "unversioned-occurrence":
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[0].Title = "Changed without revision"
			case "tuple":
				c.Evidence.ReleaseTrack = mbOther
			case "duration":
				c.Evidence.Millis++
			case "reference":
				c.Authority = strings.Repeat("0", 64)
			case "order":
				j.DraftResolution.Order[0], j.DraftResolution.Order[1] = j.DraftResolution.Order[1], j.DraftResolution.Order[0]
			case "complete":
				complete = false
			case "profile":
				profile = len(Profiles)
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned"), 0600); err != nil {
					t.Fatal(err)
				}
			case "output":
				j.Owned = []OwnedFile{{Path: "missing.m4a", Hash: "missing"}}
			case "different":
				m := j.Proposed
				j.Approved = &m
				j.NewIdentity = j.SourceHash
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing", false, false, false, complete, profile); err == nil {
				t.Fatal("invalid nonwinner or gate bypassed")
			}
			input := initialInput(j)
			input.ImportComplete, input.Profile = complete, profile
			if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true); err == nil {
				t.Fatal("invalid initial choice or gate bypassed")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("failed approval changed durable state")
			}
			switch reason {
			case "note", "consent", "identity-note", "identity-consent", "selection-revision", "unversioned-occurrence", "tuple", "duration", "reference", "different":
				d := form(j)
				if err := s.ResolveTitles(j.ID, j.Revision, d, strings.Join(s.Settings().Priority, "|")); err == nil {
					t.Fatal("explicit resolution accepted an invalid nonwinning conditional choice")
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("invalid resolution changed saved evidence")
				}
			}
		})
	}
}

func TestRecordingTitleInitialAtomicAndChangedMember(t *testing.T) {
	for _, mode := range []string{"jobs", "history", "changed-note", "changed-consent", "unversioned-title"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := conditionalReview(t, s, 1)
			b := saveConditionalTitle(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "other.flac", mbReleaseID, 3)))
			a = prepareInitial(t, s, a, initialInput(a))
			b = prepareInitial(t, s, b, initialInput(b))
			selected := revisions(a)
			if mode == "jobs" || mode == "history" {
				selected = revisions(a, b)
			}
			n, err := s.PreviewInitial(selected)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "jobs" || mode == "history" {
				op := "UPDATE"
				if mode == "history" {
					op = "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_conditional BEFORE %s ON %s WHEN NEW.%s=%d BEGIN SELECT RAISE(ABORT,'conditional failure'); END", op, mode, map[string]string{"jobs": "id", "history": "job"}[mode], a.ID)); err != nil {
					t.Fatal(err)
				}
			} else {
				path, value := "$.RecordingSearch.Selected.TitleChoice.Note", "changed evidence"
				if mode == "changed-consent" {
					path, value = "$.RecordingSearch.Selected.TitleChoice.At", time.Now().UTC().Format(time.RFC3339Nano)
				}
				if mode == "unversioned-title" {
					path = "$.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[0].Title"
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,?,?) WHERE id=?", path, value, a.ID); err != nil {
					t.Fatal(err)
				}
			}
			before := initialRawState(t, s)
			if err := s.ApplyInitial(n, true); err == nil {
				t.Fatal("changed member or atomic failure accepted")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || jobAt(t, s, b.Source).Approved != nil {
				t.Fatal("failure changed jobs/history/preview or approved unselected track")
			}
		})
	}
}

func TestRecordingTitleLifecycle(t *testing.T) {
	for _, mode := range []string{"discard", "reselect", "inspection-failure", "new-list", "empty", "failed", "skip"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := conditionalReview(t, s, 1)
			c, displayed := j.RecordingTitleChoice(), j.Shown("TITLE")
			d := form(j)
			var err error
			switch mode {
			case "discard":
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", d, false, "", "", "", false, false, true)
			case "reselect":
				_, err = s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+j.RecordingObservation().Result.ID, d)
			case "inspection-failure":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return nil, &ProviderError{"synthetic inspection failed"} })
				_, err = s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, d)
				if err == nil {
					t.Fatal("expected failed inspection")
				}
				err = nil
			case "new-list", "empty", "failed":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					if mode == "failed" {
						return nil, &ProviderError{"synthetic search failed"}
					}
					if mode == "empty" {
						return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
					}
					return recordingSearchResponse(fmt.Sprintf(`{"count":1,"offset":0,"recordings":[{"id":%q,"title":"New list"}]}`, mbRecording)), nil
				})
				_, err = s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, d)
			case "skip":
				err = s.Action(j.ID, j.Revision, "skip")
			}
			if err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			keep := mode == "empty" || mode == "failed"
			if keep != (j.RecordingTitleChoice() != nil) {
				t.Fatal("wrong dependent choice lifecycle")
			}
			if keep && !reflect.DeepEqual(c, j.RecordingTitleChoice()) {
				t.Fatal("search replaced original consent")
			}
			if mode != "skip" && (j.Shown("TITLE") != displayed || j.Draft["TITLE"] != "") {
				t.Fatal("old displayed title became manual or was silently replaced")
			}
			if !keep && mode != "skip" {
				before := initialRawState(t, s)
				if s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing", false, false, false, true, j.Profile) == nil {
					t.Fatal("stale resolution approved")
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("stale refusal changed state")
				}
				d = form(j)
				d[TitleOrderField] = strings.Join(s.Settings().Priority, "|")
				if err := s.ResolveTitles(j.ID, j.Revision, d, d[TitleOrderField]); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if j.Draft["TITLE"] != "" || j.Shown("TITLE") != j.Proposed.Value("TITLE") {
					t.Fatal("explicit resolution inferred manual title")
				}
			}
		})
	}
}

func TestRecordingTitlePublicationAndSourceLifecycle(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := identityMedia(t, s)
			j = saveConditionalTitle(t, s, j)
			choice, sourceHash := j.RecordingTitleChoice(), j.SourceHash
			j = identityApprove(t, s, j, initial)
			for pass := 0; pass < 2; pass++ {
				if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
					t.Fatal(ran, err)
				}
				j = jobAt(t, s, j.Source)
				if j.State != "published" || !reflect.DeepEqual(j.Title, choice) {
					t.Fatal("publication lost conditional evidence", j.State, j.Message)
				}
				m, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
				if err != nil {
					t.Fatal(err)
				}
				if m.Value("TITLE") != choice.Evidence.TrackTitle {
					t.Fatal("published wrong exact title")
				}
				for k := range m.Tags {
					if _, ok := identifierFamily(k); ok {
						t.Fatal("generated outgoing identifier", k)
					}
				}
				if h, err := fileHash(src); err != nil || h != sourceHash {
					t.Fatal("publication changed source")
				}
				if pass == 0 {
					if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Synthetic changed source"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.RecordingSearch != nil || j.SourceHash == sourceHash {
				t.Fatal("scan failed to retire source-bound choice")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate same-identity upgrade", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if !reflect.DeepEqual(choice, j.Title) {
				t.Fatal("upgrade rebound original title evidence")
			}
			if _, err := j.PublishedRelationshipIdentity(); err == nil {
				t.Fatal("old conditional title authorized new-source lookup")
			}
			if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Another synthetic recording"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent different recording/edition"); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.RecordingTitleToken() != "" {
				t.Fatal("different identity can offer first-only controls")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate different identity processing", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Title != nil || j.AcceptedRecordingIdentity != nil {
				t.Fatal("different identity inherited conditional authority")
			}
		})
	}
}

func TestRecordingTitleLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	bytes := "synthetic owned output"
	if err := s.output.WriteFile("library/old.m4a", []byte(bytes), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText(bytes)}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j := conditionalReview(t, s, 1)
	prior, choice, resolution := j.RecordingSearch, j.RecordingTitleChoice(), j.DraftResolution
	files := recoveryFiles(t, s)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil || linked.RecordingTitleChoice() != nil || !reflect.DeepEqual(prior, linked.LinkPrior.Review.RecordingSearch) {
		t.Fatal("link transferred conditional authority or lost prior consent", err, blocked)
	}
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(choice, j.RecordingTitleChoice()) || !reflect.DeepEqual(resolution, j.DraftResolution) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("cancellation changed exact prior conditional choice, consent or files")
	}
	j = identityApprove(t, s, j, false)
	if !reflect.DeepEqual(choice, j.Title) {
		t.Fatal("restored choice failed final approval")
	}
}

func TestRecordingTitleActionAndApprovalAtomic(t *testing.T) {
	for _, step := range []string{"save", "approval"} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(step+"/"+table, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 1))
				if step == "approval" {
					j = saveConditionalTitle(t, s, j)
				}
				op := "UPDATE"
				if table == "history" {
					op = "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_title BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'conditional write failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
				before := initialRawState(t, s)
				var err error
				if step == "save" {
					d := form(j)
					d[TitleOrderField] = strings.Join(s.Settings().Priority, "|")
					_, err = s.ReviewRecordingTitle(j.ID, j.Revision, j.RecordingTitleToken(), d, conditionalTitleNote, true)
				} else {
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing", false, false, false, true, j.Profile)
				}
				if err == nil || !strings.Contains(err.Error(), "conditional write failure") || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("title/core/identity/approval/history did not roll back", err)
				}
			})
		}
	}
}

func TestRecordingTitleCapacity(t *testing.T) {
	for _, bound := range []string{"observation", "job"} {
		t.Run(bound, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "conditional.flac", mbReleaseID, 1))
			if bound == "observation" {
				p := j.RecordingSearch.Selected.Inspection.Preview
				p.Layout.Positions, p.Millis = nil, map[string]int64{}
				for n := 1; n <= 120; n++ {
					id := fmt.Sprintf("%08x-0000-4000-8000-000000000000", n)
					p.Layout.Positions = append(p.Layout.Positions, LayoutPosition{Disc: 1, Track: n, Tracks: 120, ReleaseTrack: id, Recording: mbRecording, Title: "x"})
					p.Millis[id] = 1000
				}
				j.Proposed.Tags["TRACKNUMBER"] = []string{"1/120"}
				j.RecordingIdentityDraft().Binding.Tracks = 120
				raw, _ := json.Marshal(j.RecordingSearch.Selected)
				remaining := maxRecordingObservationBytes - len(raw) - 500
				for index := range p.Layout.Positions {
					n := min(1023, remaining)
					p.Layout.Positions[index].Title += strings.Repeat("x", n)
					remaining -= n
				}
				if remaining != 0 {
					t.Fatal("capacity fixture could not fit supported titles")
				}
				b, err := j.recordingIdentityBinding(j.RecordingIdentityDraft().Binding.ReleaseTrack)
				if err != nil {
					t.Fatal(err)
				}
				j.RecordingIdentityDraft().Binding = b
			} else {
				j.Proposed.Tags["COMMENT"] = []string{""}
				raw, _ := json.Marshal(jobForSave(j))
				j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(raw)-500)}
			}
			if err := checkRecordingObservationSize(j); err != nil {
				t.Fatal("fixture already too large", err)
			}
			if j.RecordingTitleToken() == "" {
				t.Fatal("fixture lost valid exact identity")
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			d := form(j)
			d[TitleOrderField] = strings.Join(s.Settings().Priority, "|")
			_, err := s.ReviewRecordingTitle(j.ID, j.Revision, j.RecordingTitleToken(), d, strings.Repeat("n", 2000), true)
			if err == nil || !strings.Contains(err.Error(), "bytes") || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("capacity overflow truncated evidence or changed state", err)
			}
		})
	}
}

func TestRecordingTitlePublishedFailedOptionalAndSharedIsolation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := conditionalReview(t, s, 1)
	j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now().UTC(), Failure: "optional request failed", FailedAt: time.Now().UTC()}
	j.Draft = map[string]string{"TITLE": "Manual title wins"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	d := form(j)
	order := strings.Join(s.Settings().Priority, "|")
	if err := s.ResolveTitles(j.ID, j.Revision, d, order); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing", false, true, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	j.State = "published"
	a, err := j.PublishedRelationshipIdentity()
	if err != nil || a.Legacy != nil || a.Accepted == nil || j.MusicBrainz.Failure != "optional request failed" || j.TitleResolution.Outcomes[1].Attempt != "failed" {
		t.Fatal("failed optional check lost or laundered", err)
	}
	// Even a successful optional check cannot turn this origin into the broader
	// shared layout identity. Eligibility alone must not authorize that contract.
	j.TitleResolution.Outcomes[1].Attempt, j.TitleResolution.Outcomes[1].Failure = "succeeded", ""
	if _, err := j.RelationshipIdentity(); err == nil {
		t.Fatal("conditional nonwinner authorized shared layout identity")
	}
}

func TestRecordingTitleUnapprovedSourceInvalidation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, src := identityMedia(t, s)
	j = saveConditionalTitle(t, s, j)
	if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Changed unapproved synthetic source"}}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingTitleChoice() != nil || j.DraftResolution != nil || j.RecordingSearch != nil || j.Approved != nil {
		t.Fatal("changed source retained conditional authority")
	}
}

func TestRecordingTitlePublishedBrokenReference(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprove(t, s, conditionalReview(t, s, 1), false)
	j.State = "published"
	for _, mode := range []string{"empty-reference", "changed-reference", "unversioned-note", "unversioned-consent", "unversioned-occurrence"} {
		t.Run(mode, func(t *testing.T) {
			raw, _ := json.Marshal(j)
			var broken Job
			if err := json.Unmarshal(raw, &broken); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "empty-reference", "changed-reference":
				ref := ""
				if mode == "changed-reference" {
					ref = strings.Repeat("0", 64)
				}
				broken.Title.Authority = ref
				for i := range broken.TitleResolution.Outcomes {
					if c := broken.TitleResolution.Outcomes[i].MusicBrainz; c != nil {
						c.Authority = ref
					}
				}
			case "unversioned-note":
				broken.AcceptedRecordingIdentity.InventoryNote += " changed"
			case "unversioned-consent":
				broken.AcceptedRecordingIdentity.EditionAt = time.Now().UTC()
			case "unversioned-occurrence":
				a := broken.AcceptedRecordingIdentity
				a.Inspection.Preview.Layout.Positions[0].Title = "Changed exact occurrence"
				p := RecordingObservation{Source: a.Binding.Source, SourceHash: a.Binding.SourceHash, ListToken: a.Binding.ListToken, Result: a.Result, Revision: a.Revision, At: a.Binding.SelectedAt, Inspection: a.Inspection}
				a.Binding.Observation = recordingIdentityObservationToken(p, a.Binding.SourceSeconds)
			}
			if broken.Revision != j.Revision {
				t.Fatal("fixture changed revision")
			}
			if _, err := broken.PublishedRelationshipIdentity(); err == nil {
				t.Fatal("broken conditional title bypassed through accepted identity", mode)
			}
		})
	}
}

func TestRecordingTitlePublishedIndependentRefresh(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := identityMedia(t, s)
	j = identityApprove(t, s, saveConditionalTitle(t, s, j), false)
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	// Fresh lookup uses the accepted-source contract, never a fabricated successful
	// imported-identifier check. A fresh title still needs independent consent.
	calls := acceptedRelationshipTransport(t, s, recordingInspectionLayout(3, "Fresh independent title"), nil)
	if err := s.PreviewPriorityTitleRefresh(t.Context(), j.ID, j.Revision, strings.Join(s.Settings().Priority, "|")); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if len(*calls) != 1 || j.Refresh.Resolution.Provider != "MusicBrainz" || j.Refresh.Title.TrackTitle != "Fresh independent title" {
		t.Fatal("published title lookup failed exact accepted-source path")
	}
	if s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Independent fresh title", false) == nil {
		t.Fatal("new title bypassed consent")
	}
	if err := s.ApplyPriorityTitleRefresh(j.ID, j.Revision, j.Refresh.Number, []string{"TITLE"}, "Independent fresh title", true); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if _, err := j.PublishedRelationshipIdentity(); err != nil {
		t.Fatal("fresh independently consented title broke historical conditional outcome", err)
	}
}
