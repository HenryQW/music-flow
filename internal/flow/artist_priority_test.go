package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

const artistApplicabilityEvidence = "Independent exact-edition booklet establishes this non-classical recording and identifies every displayed name as a performing artist, not merely a composer"

func artistForm(s *Store, j Job) map[string]string {
	d := form(j)
	d[ArtistOrderField] = strings.Join(s.Settings().Priority, "|")
	return d
}

func reviewedTrackArtists(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), "Exact edition booklet original performance credits, independently checked", artistApplicabilityEvidence, true, true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func artistPriorityReview(t *testing.T, s *Store, itunes bool) Job {
	t.Helper()
	j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
	if itunes {
		j = priorityCandidate(t, s, j, "Independent storefront title")
		j.Selected.Artist = "Independent store artist"
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Store original artist and same performance", true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
	}
	return reviewedTrackArtists(t, s, j)
}

func TestArtistPriorityExactOrdersBothApprovals(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, mbFirst := range []bool{false, true} {
			for _, manual := range []bool{false, true} {
				t.Run(fmt.Sprintf("initial=%t/mbFirst=%t/manual=%t", initial, mbFirst, manual), func(t *testing.T) {
					s, reopen := testStore(t)
					defer func() { s.Close() }()
					order := s.Settings().Priority
					if mbFirst {
						order[0], order[1] = order[1], order[0]
						if err := s.SetPriority(order); err != nil {
							t.Fatal(err)
						}
					}
					j := artistPriorityReview(t, s, true)
					c, p := j.TrackArtistChoice(), j.TrackCreditObservation()
					if c.ArtistAt.IsZero() || c.RepresentationAt.IsZero() || c.ApplicabilityAt.IsZero() || c.ApplicabilityNote != artistApplicabilityEvidence || c.Seal != c.reference() || !slices.Equal(c.Values, []string{"Composer <credited>", "Second exact"}) || p.Credit.Position.Track != 3 || p.Credit.Entries[0].Joinphrase != " feat. " {
						t.Fatal("lost exact repeated occurrence/representation")
					}
					if manual {
						d := artistForm(s, j)
						d["ARTIST"] = "Composer <credited>\nSecond exact"
						if mbFirst {
							j.Draft = map[string]string{"ARTIST": d["ARTIST"]}
							if err := s.save(&j); err != nil {
								t.Fatal(err)
							}
						} else if err := s.SaveDraft(j.ID, j.Revision, d); err != nil {
							t.Fatal(err)
						}
						j = jobAt(t, s, j.Source)
					}
					before, files := j, recoveryFiles(t, s)
					if j.Approved != nil || j.AcceptedRecordingIdentity != nil || j.Title != nil || j.Roles != nil || j.Work != nil || j.RelationshipDraftProblem() == "" || j.ClassificationDraftProblem() == "" {
						t.Fatal("field consent granted other authority")
					}
					s.Close()
					s = reopen()
					j = jobAt(t, s, j.Source)
					if !reflect.DeepEqual(before, j) {
						t.Fatal("restart changed evidence or original consent times")
					}
					j = identityApprove(t, s, j, initial)
					want := "iTunes"
					values := []string{"Independent store artist"}
					if mbFirst || manual {
						values = c.Values
					}
					if mbFirst {
						want = "MusicBrainz"
					}
					if manual {
						want = "manual"
					}
					if j.FieldSources["ARTIST"] != want || j.ArtistResolution.Provider != want || !slices.Equal(j.Approved.Tags["ARTIST"], values) || !slices.Equal(j.ArtistResolution.Values, values) || j.DraftArtistResolution != nil || j.TrackArtistChoice() != nil || j.RecordingSearch != nil {
						t.Fatal("wrong exact artist decision", j.FieldSources, j.ArtistResolution)
					}
					var retained *ArtistOutcome
					for i := range j.ArtistResolution.Outcomes {
						o := &j.ArtistResolution.Outcomes[i]
						if o.Source == "MusicBrainz" {
							retained = o
						}
					}
					if retained == nil || !reflect.DeepEqual(retained.MusicBrainz, c) || !reflect.DeepEqual(retained.Observation, p) || retained.Eligibility != "eligible" || !reflect.DeepEqual(j.AcceptedRecordingIdentity.RecordingIdentityDraft, *before.RecordingIdentityDraft()) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
						t.Fatal("lost full nonwinning evidence, times or independent identity")
					}
					if j.ITunesArtist == nil || j.Title != nil || j.Roles != nil || j.Work != nil || j.Classical != nil {
						t.Fatal("artist granted title, relationships or classical authority")
					}
				})
			}
		}
	}
}

func TestArtistPriorityIndependentConsentsRepresentationAndAmbiguity(t *testing.T) {
	mutations := []struct {
		name   string
		mutate func(*Job)
	}{
		{"padded", func(j *Job) { j.TrackCreditObservation().Credit.Entries[0].Name = " Padded" }},
		{"control", func(j *Job) { j.TrackCreditObservation().Credit.Entries[0].Name = "A\nB" }},
		{"invalid UTF-8", func(j *Job) { j.TrackCreditObservation().Credit.Entries[0].Name = string([]byte{0xff}) }},
		{"repeat ID", func(j *Job) {
			p := j.TrackCreditObservation()
			p.Credit.Entries[1].Artist.ID = p.Credit.Entries[0].Artist.ID
		}},
		{"repeat name", func(j *Job) { p := j.TrackCreditObservation(); p.Credit.Entries[1].Name = p.Credit.Entries[0].Name }},
		{"final join", func(j *Job) { j.TrackCreditObservation().Credit.Entries[1].Joinphrase = " and " }},
		{"wrong occurrence", func(j *Job) { j.TrackCreditObservation().Credit.Position.Track = 1 }},
		{"other inventory recording", func(j *Job) { j.TrackCreditObservation().Inventory.Layout.Positions[0].Recording = mbOther }},
		{"other duration", func(j *Job) {
			j.TrackCreditObservation().Inventory.Millis["00000001-0000-4000-8000-000000000000"] = 4001
		}},
		{"missing duration", func(j *Job) {
			delete(j.TrackCreditObservation().Inventory.Millis, "00000003-0000-4000-8000-000000000000")
		}},
		{"mapping", func(j *Job) { j.DraftClassical = &ClassicalMapping{} }},
		{"alias", func(j *Job) { j.Proposed.Tags["artist"] = []string{"Alias"} }},
	}
	for _, tt := range mutations {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
			tt.mutate(&j)
			a, _ := j.recordingRelationshipIdentity()
			_, _, err := j.trackArtistEvidence(artistMetadata(j, j.Shown))
			if err == nil {
				t.Fatal("ambiguous/unrepresentable evidence selectable", a)
			}
		})
	}
	s, _ := testStore(t)
	defer s.Close()
	j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
	before := initialRawState(t, s)
	for _, c := range [][3]bool{{false, false, false}, {true, false, false}, {false, true, false}, {false, false, true}, {true, true, false}, {true, false, true}, {false, true, true}} {
		if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), "Independent exact edition evidence", artistApplicabilityEvidence, c[0], c[1], c[2]); err == nil {
			t.Fatal("missing independent consent accepted")
		}
	}
	for _, note := range []string{"", " padded", "bad\x00note", strings.Repeat("x", 2001)} {
		if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), note, artistApplicabilityEvidence, true, true, true); err == nil {
			t.Fatal("invalid evidence accepted")
		}
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("rejected consent changed job/History")
	}
	j = reviewedTrackArtists(t, s, j)
	if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), "Replacement", artistApplicabilityEvidence, true, true, true); err == nil {
		t.Fatal("replacement without discard")
	}
}

func TestArtistPriorityNonwinningStaleChoicesAndSettings(t *testing.T) {
	for _, mbFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(mbFirst), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			if mbFirst {
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			}
			j := artistPriorityReview(t, s, true)
			shown, resolution := j.Shown("ARTIST"), j.DraftArtistResolution
			order := s.Settings().Priority
			order[0], order[1] = order[1], order[0]
			if err := s.SetPriority(order); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Shown("ARTIST") != shown || !reflect.DeepEqual(resolution, j.DraftArtistResolution) {
				t.Fatal("Settings silently reranked")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("stale order approved")
			}
			if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(resolution.Order, "|")); err == nil {
				t.Fatal("stale displayed order resolved")
			}
			if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(order, "|")); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if _, manual := j.Draft["ARTIST"]; manual {
				t.Fatal("unchanged old proposal became manual")
			}
			// Damage a nonwinning choice without changing its text or the winner.
			if mbFirst {
				j.TrackArtistChoice().RepresentationAt = time.Time{}
			} else {
				j.DraftITunesArtist.Selection.SourceHash = "stale"
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("invalid nonwinning choice approved")
			}
			if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(order, "|")); err == nil {
				t.Fatal("invalid nonwinning choice resolved")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("refusal changed durable state")
			}
		})
	}
}

func TestArtistPriorityPresenceFailuresAndNoDependency(t *testing.T) {
	for _, state := range []string{"unqueried", "missing", "null", "empty", "failed", "supplied"} {
		t.Run(state, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingRelationshipReview(t, s)
			if state != "unqueried" {
				j = observeTrackCredit(t, s, j)
				p := j.TrackCreditObservation()
				if state == "failed" {
					p.Status, p.Failure, p.Credit, p.Inventory = "failed", "Synthetic refusal", nil, nil
				} else {
					p.Credit.Status = state
					if state != "supplied" {
						p.Credit.Entries = nil
					}
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			j = priorityCandidate(t, s, j, "Store title")
			j.Selected.Artist = "Store artist"
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Independent store original artist", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			r := j.DraftArtistResolution
			if r.Provider != "iTunes" {
				t.Fatal("iTunes depends on MB/title")
			}
			var o ArtistOutcome
			for _, v := range r.Outcomes {
				if v.Source == "MusicBrainz" {
					o = v
				}
			}
			if o.Eligibility != "ineligible" || (state == "failed" && (o.Attempt != "failed" || o.Failure == "" || o.Presence != "unknown")) || (state == "unqueried" && o.Attempt != "unqueried") || (state != "failed" && state != "unqueried" && (o.Presence != state || o.Attempt != "succeeded")) {
				t.Fatal("absence/failure/eligibility collapsed", o)
			}
		})
	}
}

func TestArtistPriorityDiscardAndLifecycle(t *testing.T) {
	for _, action := range []string{"discard", "observe replacement", "identity discard", "skip", "source change"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := artistPriorityReview(t, s, false)
			if action == "source change" {
				j = reviewedTrackArtists(t, s, observeTrackCredit(t, s, artistToneIdentity(t, s, j)))
			}
			old := j.DraftArtistResolution
			shown := j.Shown("ARTIST")
			d := form(j)
			switch action {
			case "discard":
				if _, err := s.DiscardTrackArtists(j.ID, j.Revision, j.TrackArtistDiscardToken(), d, true); err != nil {
					t.Fatal(err)
				}
			case "observe replacement":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(`{}`), nil })
				if _, err := s.ObserveTrackCredit(t.Context(), j.ID, j.Revision, j.TrackCreditToken(), d); err == nil {
					t.Fatal("invalid observation succeeded")
				}
			case "identity discard":
				if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", d, false, "", "", "", false, false, true); err != nil {
					t.Fatal(err)
				}
			case "skip":
				if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
			case "source change":
				if err := taglib.WriteTags(filepath.Join(s.InputPath, j.Source), map[string][]string{"COMMENT": {"synthetic changed source"}}, 0); err != nil {
					t.Fatal(err)
				}
				if _, err := s.scanFile(t.Context(), j.Source, ".flac"); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			if j.TrackArtistChoice() != nil {
				t.Fatal("lifecycle revived artist choice")
			}
			if action == "source change" {
				if j.DraftArtistResolution != nil {
					t.Fatal("new source retained unapproved proposal authority")
				}
				return
			}
			if action == "skip" {
				if err := s.Action(j.ID, j.Revision, "review"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			if j.Shown("ARTIST") != shown || !reflect.DeepEqual(old, j.DraftArtistResolution) {
				t.Fatal("retirement silently reranked old proposal")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil {
				t.Fatal("retired evidence approved before resolve")
			}
			if _, manual := j.Draft["ARTIST"]; manual {
				t.Fatal("unchanged text became manual")
			}
			if _, err := s.ResolveArtists(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if !slices.Equal(j.DraftArtistResolution.Values, j.Proposed.Tags["ARTIST"]) {
				t.Fatal("imported ordered fallback lost")
			}
		})
	}
}

func TestArtistPriorityAtomicHistoryAndCapacity(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := artistPriorityReview(t, s, false)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
			}
			var number int64
			var err error
			if initial {
				number, err = s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
			}
			before := initialRawState(t, s)
			if _, err = s.db.Exec("CREATE TRIGGER reject_artist_history BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic artist History refusal'); END"); err != nil {
				t.Fatal(err)
			}
			if initial {
				err = s.ApplyInitial(number, true)
			} else {
				err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile)
			}
			if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("approval/History did not roll back atomically", err)
			}
		})
	}
	s, _ := testStore(t)
	defer s.Close()
	j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
	// The full old and projected job must fit without retiring evidence to fit.
	j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", 65536), strings.Repeat("y", 65536), strings.Repeat("z", 65536), strings.Repeat("w", 65536), strings.Repeat("q", 65536), strings.Repeat("r", 65536), strings.Repeat("s", 65536), strings.Repeat("t", 65536)}
	saveLegacyOversizedRecording(t, s, &j)
	before := initialRawState(t, s)
	if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), artistForm(s, j), "Independent original credit", artistApplicabilityEvidence, true, true, true); err == nil {
		t.Fatal("oversized full job accepted")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("capacity refusal truncated evidence")
	}
}

func TestArtistPrioritySyntheticPublicationReadback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := artistPriorityReview(t, s, false)
	j = artistToneIdentity(t, s, j)
	src := filepath.Join(s.InputPath, j.Source)
	hash, _ := fileHash(src)
	j = reviewedTrackArtists(t, s, observeTrackCredit(t, s, j))
	before := j.DraftArtistResolution
	j = identityApprove(t, s, j, false)
	if _, err := s.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" {
		t.Fatal(j.State, j.Message)
	}
	got, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got["ARTIST"], []string{"Composer <credited>", "Second exact"}) {
		t.Fatal("native readback changed exact ordered artists", got["ARTIST"])
	}
	if after, _ := fileHash(src); after != hash {
		t.Fatal("publication changed synthetic source")
	}
	b, _ := json.Marshal(before.Outcomes)
	a, _ := json.Marshal(j.ArtistResolution.Outcomes)
	if string(a) != string(b) {
		t.Fatal("publication changed retained evidence")
	}
	accepted := j.ArtistResolution
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || !reflect.DeepEqual(accepted, j.ArtistResolution) {
		t.Fatal("rebuild changed exact artist evidence")
	}
	got, err = taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
	if err != nil || !slices.Equal(got["ARTIST"], accepted.Values) {
		t.Fatal("rebuild changed native exact ordered values", err)
	}
	if after, _ := fileHash(src); after != hash {
		t.Fatal("rebuild changed synthetic source")
	}
}

func artistToneIdentity(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	src := source(t, s, "flac")
	rel, err := filepath.Rel(s.InputPath, src)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	j.Source, j.SourceHash = rel, hash
	j.Duration = 1
	search := j.RecordingSearch
	search.Source, search.SourceHash = rel, hash
	p := search.Selected
	p.Source, p.SourceHash = rel, hash
	p.ListToken = search.ResultToken()
	p.IdentityDraft, p.TrackArtistChoice, p.TrackCreditObservation = nil, nil, nil
	j.DraftArtistResolution = nil
	if err := s.update(func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE jobs SET source=? WHERE id=?", j.Source, j.ID)
		return err
	}, &j); err != nil {
		t.Fatal(err)
	}
	return saveApprovalIdentity(t, s, j)
}

func TestArtistPriorityExactLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := recordingRelationshipLinkTarget(t, s)
	j := artistPriorityReview(t, s, false)
	before, files := j, recoveryFiles(t, s)
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independently checked same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	linked := jobAt(t, s, j.Source)
	target := jobAt(t, s, old.Source)
	if linked.TrackArtistChoice() != nil || linked.DraftArtistResolution != nil || !reflect.DeepEqual(linked.ArtistResolution, old.ArtistResolution) {
		t.Fatal("link leaked new choice or lost approved snapshot")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, target.ID, target.Revision, true); err != nil {
		t.Fatal(err)
	}
	restored := jobAt(t, s, j.Source)
	if !reflect.DeepEqual(before.RecordingSearch, restored.RecordingSearch) || !reflect.DeepEqual(before.DraftArtistResolution, restored.DraftArtistResolution) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("cancellation changed exact original consent, generation, evidence or output")
	}
	if err := restored.checkArtistResolution(s.Settings().Priority, shownMetadata(restored)); err != nil {
		t.Fatal("exact restoration invalidated field choice", err)
	}
}

func TestArtistPriorityRecordingRetirementAndRetainedSearch(t *testing.T) {
	for _, event := range []string{"reselect", "inspection failure", "replacement results", "empty search", "failed search"} {
		t.Run(event, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := artistPriorityReview(t, s, false)
			before := j
			switch event {
			case "reselect":
				j = pickObservation(t, s, j, mbRecording)
			case "inspection failure":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					r := recordingSearchResponse(`{}`)
					r.StatusCode = 404
					return r, nil
				})
				if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j)); err == nil {
					t.Fatal("inspection unexpectedly succeeded")
				}
			default:
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					body := recordingInspectionSearchBody()
					if event == "empty search" {
						body = `{"count":0,"offset":0,"recordings":[]}`
					}
					r := recordingSearchResponse(body)
					if event == "failed search" {
						r.StatusCode = 404
					}
					return r, nil
				})
				if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, form(j)); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			kept := event == "empty search" || event == "failed search"
			if kept {
				if !reflect.DeepEqual(before.TrackArtistChoice(), j.TrackArtistChoice()) || !reflect.DeepEqual(before.TrackCreditObservation(), j.TrackCreditObservation()) {
					t.Fatal("failed/empty search removed field evidence")
				}
			} else if j.TrackArtistChoice() != nil {
				t.Fatal("retired recording path retained field authority")
			}
			if !reflect.DeepEqual(before.DraftArtistResolution, j.DraftArtistResolution) {
				t.Fatal("lifecycle silently reranked proposal")
			}
		})
	}
}

func TestArtistPrioritySourceClassicalAndSaveRollback(t *testing.T) {
	for _, mode := range []string{"source bytes", "history save", "accepted Classical", "different identity"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var classical Job
			if mode == "accepted Classical" {
				classical = composerFixture(t, s)
				acceptMappingAuthority(t, s, classical)
			}
			j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
			if mode == "accepted Classical" {
				j.Release = classical.Release
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "different identity" {
				m := j.Proposed
				j.Approved, j.NewIdentity = &m, j.SourceHash
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "source bytes" {
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed synthetic bytes"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "history save" {
				if _, err := s.db.Exec("CREATE TRIGGER reject_artist_choice BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic artist choice History refusal'); END"); err != nil {
					t.Fatal(err)
				}
			}
			before := initialRawState(t, s)
			d := artistForm(s, j)
			d["ALBUM"] = "Must roll back core edit"
			if _, err := s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), d, "Independent exact edition original credit", artistApplicabilityEvidence, true, true, true); err == nil {
				t.Fatal("unsafe artist choice accepted", mode)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("refusal or failed save changed core edits/evidence/History")
			}
		})
	}
}

func TestArtistPriorityCurrentAndProjectedCapacity(t *testing.T) {
	for _, boundary := range []string{"current shrink", "projected job", "projected observation"} {
		t.Run(boundary, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := observeTrackCredit(t, s, recordingRelationshipReview(t, s))
			d := artistForm(s, j)
			switch boundary {
			case "current shrink":
				j.Draft = map[string]string{}
				for _, key := range Core {
					j.Draft[key] = strings.Repeat("x", 65536)
					d[key] = j.Proposed.Value(key)
				}
				j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("y", 65536), strings.Repeat("z", 65536)}
			case "projected job":
				raw, _ := json.Marshal(j)
				remaining := MaxInitialRecordBytes - len(raw) - 200
				for remaining > 0 {
					n := min(remaining, 65536)
					j.Proposed.Tags["COMMENT"] = append(j.Proposed.Tags["COMMENT"], strings.Repeat("x", n))
					remaining -= n
				}
			case "projected observation":
				p := j.RecordingSearch.Selected
				p.RelationshipObservation = &RecordingRelationshipObservation{Number: 1, Status: "failed", Failure: "fixture"}
				raw, _ := json.Marshal(p)
				p.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(raw)-100)
			}
			if boundary == "current shrink" {
				saveLegacyOversizedRecording(t, s, &j)
			} else if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			var err error
			if boundary == "current shrink" {
				_, err = s.ResolveArtists(j.ID, j.Revision, d, strings.Join(s.Settings().Priority, "|"))
			} else {
				_, err = s.ReviewTrackArtists(j.ID, j.Revision, j.TrackArtistToken(), d, "Independent exact-edition original performance credits", artistApplicabilityEvidence, true, true, true)
			}
			if err == nil || !strings.Contains(err.Error(), "encoded") {
				t.Fatal("current/projected capacity not refused", boundary, err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("capacity refusal changed or truncated full evidence")
			}
		})
	}
}

func TestArtistPriorityApprovedLinkAndDifferentIdentityReset(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, artistPriorityReview(t, s, false), false)
	old.State, old.PublishedStem = "published", "library/artist-origin"
	output := []byte("synthetic owned listening-copy fixture")
	if err := s.output.WriteFile("library/artist-origin.m4a", output, 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/artist-origin.m4a", Hash: digestText(string(output))}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	accepted := old.ArtistResolution
	next := identityApprovalReview(t, s, "next-artist.flac", mbReleaseID, 3)
	if err := s.Link(next.ID, next.Revision, old.ID, old.Revision, "Independent evidence of the same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if !reflect.DeepEqual(accepted, next.ArtistResolution) || next.DraftArtistResolution != nil || next.TrackArtistChoice() != nil {
		t.Fatal("approved link changed complete original artist evidence")
	}
	next = identityApproveSame(t, s, next)
	if !reflect.DeepEqual(accepted, next.ArtistResolution) || next.FieldSources["ARTIST"] != "MusicBrainz" {
		t.Fatal("same-identity source approval changed original consent/provenance")
	}
	// Synthetic discovery fixture for another source version; no real media.
	changed := []byte("different synthetic source identity")
	if err := os.WriteFile(filepath.Join(s.InputPath, next.Source), changed, 0600); err != nil {
		t.Fatal(err)
	}
	next.SourceHash, next.State, next.Proposed = digestText(string(changed)), "review", metadata()
	if err := s.save(&next); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideIdentity(next.ID, next.Revision, true, nil, "Independent evidence: another recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if !reflect.DeepEqual(accepted, next.ArtistResolution) {
		t.Fatal("different-identity review erased earlier historical evidence before approval")
	}
	if _, err := s.ReviewTrackArtists(next.ID, next.Revision, "old artist authority", artistForm(s, next), "Old credits do not authorize the new source", artistApplicabilityEvidence, true, true, true); err == nil {
		t.Fatal("MusicBrainz first-only artist path entered different-identity review")
	}
	if err := s.Approve(next.ID, next.Revision, shownMetadata(next), "Independent new identity processing approval", false, false, false, true, next.Profile); err != nil {
		t.Fatal(err)
	}
	next = jobAt(t, s, next.Source)
	if next.ArtistResolution != nil || next.ITunesArtist != nil || next.AcceptedRecordingIdentity != nil || next.FieldSources["ARTIST"] != "imported" {
		t.Fatal("different identity inherited earlier artist authority")
	}
	if got, err := s.output.ReadFile("library/artist-origin.m4a"); err != nil || string(got) != string(output) {
		t.Fatal("identity decisions changed earlier owned output")
	}
}
