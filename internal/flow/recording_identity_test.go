package flow

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

const recordingIdentityNote = "  Compared the source performance and timing with synthetic session sheet A, take 7, and booklet position 1.\nNot a title-credit decision.  "
const recordingEditionReference = "Synthetic physical edition X, pressing code X-1, booklet pages 2-4 and rear tray."
const recordingInventoryNote = "Read the actual booklet and tray: one medium, exactly three tracks, no extra programme or hidden track; every observed position agrees."

func recordingIdentityReview(t *testing.T, s *Store) Job {
	t.Helper()
	j := recordingSearchJob(t, s)
	j.Proposed.Tags["TRACKNUMBER"] = []string{"1/3"}
	j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording))
}

func saveRecordingIdentity(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true,
		recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestRecordingIdentityIndependentDraftAndStaleApprovalBlocks(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := recordingIdentityReview(t, s)
	j = prepareInitial(t, s, j, initialInput(j))
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	before, files := j, recoveryFiles(t, s)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return nil, fmt.Errorf("must not request") })
	values := form(j)
	values["TITLE"], values[NoteField] = "Manual unapproved edit", "Independent ordinary note"
	track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, values, true,
		recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	d := j.RecordingIdentityDraft()
	if d == nil || d.RecordingNote != recordingIdentityNote || d.EditionReference != recordingEditionReference || d.InventoryNote != recordingInventoryNote ||
		d.RecordingAt.IsZero() || d.EditionAt.IsZero() || d.Binding.Source != j.Source || d.Binding.SourceHash != j.SourceHash ||
		d.Binding.Release != mbReleaseID || d.Binding.Recording != mbRecording || d.Binding.ReleaseTrack != track || d.Binding.TrackMillis != 1000 ||
		d.Binding.SourceSeconds != j.Duration || d.Binding.Observation != before.RecordingIdentityToken() || d.Binding.ListToken != before.RecordingSearch.ResultToken() {
		t.Fatal("draft lost exact independent evidence, source, durations or observation provenance", d)
	}
	if j.InitialReview != nil || j.Draft["TITLE"] != values["TITLE"] || j.DraftNote != values[NoteField] {
		t.Fatal("core edits not saved or complete review not invalidated")
	}
	if !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(j.Approved, before.Approved) || j.Title != nil || j.DraftTitle != nil || j.DraftITunesArtist != nil || j.Release != nil || j.Pending != nil || len(s.queued) != 0 || calls != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("draft granted authority, changed tags/files or queued work")
	}
	history, _ := s.History(j.ID)
	if strings.Contains(history[len(history)-1].Message, recordingEditionReference) {
		t.Fatal("History contains written evidence instead of a generic action")
	}
	s.Close()
	s = reopen()
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
		t.Fatal("restart changed draft")
	}
	// Only a stale draft blocks promotion. It must not silently disappear.
	j.RecordingSearch.Selected.IdentityDraft.Binding.Observation = strings.Repeat("0", 64)
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, approve := range []func() error{
		func() error {
			return s.Approve(j.ID, j.Revision, shownMetadata(j), "Ordinary identity", false, false, false, true, j.Profile)
		},
		func() error {
			return s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
		},
		func() error { return s.ApplyInitial(number, true) },
	} {
		if err := approve(); err == nil {
			t.Fatal("draft did not block processing approval", err)
		}
	}
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true,
		recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err == nil {
		t.Fatal("draft replaced without explicit discard")
	}
	if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
		t.Fatal("refused processing or replacement changed draft")
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("draft queued work", err)
	}
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, false); err == nil {
		t.Fatal("discard used another consent")
	}
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingIdentityDraft() != nil || !reflect.DeepEqual(j.Proposed, before.Proposed) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("discard changed metadata or files")
	}
	j = prepareInitial(t, s, j, initialInput(j))
	number, err = s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(number, true); err != nil {
		t.Fatal("discard did not restore prior manual initial-library flow", err)
	}
	j = jobAt(t, s, j.Source)
	if j.Approved.Value("MUSICBRAINZ_TRACKID") != "" || j.Approved.Value("MUSICBRAINZ_ALBUMID") != "" || j.Title != nil || j.ITunesArtist != nil || j.Release != nil {
		t.Fatal("draft fabricated outgoing identifiers or credit/membership authority")
	}
}

func TestRecordingIdentityRefusalBoundaries(t *testing.T) {
	for _, reason := range []string{"recording-consent", "edition-consent", "recording-note", "edition-material", "inventory", "long-evidence", "invalid-evidence", "unselected", "nonmatching", "repeated-occurrence", "missing-duration", "zero-duration", "source-duration", "source-duration-over", "duration-over", "imported-position", "reviewed-position", "imported-total", "duplicate-track", "missing-position", "old-preview", "failed-latest", "incomplete-latest", "revision", "source-binding", "source-bytes", "raw-recording", "alias-release", "raw-track", "reviewed-identity", "current-check", "fingerprint", "pending"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingIdentityReview(t, s)
			p := j.RecordingObservation().Inspection.Preview
			track := p.Layout.Positions[0].ReleaseTrack
			recordingNote, edition, inventory := recordingIdentityNote, recordingEditionReference, recordingInventoryNote
			recordingConsent, editionConsent := true, true
			values := form(j)
			// These cases exercise incomplete legacy previews, which had no wire.
			switch reason {
			case "missing-duration", "zero-duration", "duration-over", "duplicate-track", "missing-position":
				p.Native = nil
			}
			mutate := true
			switch reason {
			case "recording-consent":
				recordingConsent = false
				mutate = false
			case "edition-consent":
				editionConsent = false
				mutate = false
			case "recording-note":
				recordingNote = " "
				mutate = false
			case "edition-material":
				edition = ""
				mutate = false
			case "inventory":
				inventory = "\n"
				mutate = false
			case "long-evidence":
				inventory = strings.Repeat("界", 667)
				mutate = false
			case "invalid-evidence":
				edition = "bad\x00evidence"
				mutate = false
			case "unselected":
				track = ""
				mutate = false
			case "nonmatching":
				track = p.Layout.Positions[1].ReleaseTrack
				mutate = false
			case "repeated-occurrence":
				track = p.Layout.Positions[2].ReleaseTrack
				mutate = false
			case "missing-duration":
				p.Millis = nil
			case "zero-duration":
				p.Millis[track] = 0
			case "source-duration":
				j.Duration = 0
			case "source-duration-over":
				j.Duration = 4.001
			case "duration-over":
				p.Millis[track] = 4001
			case "imported-position":
				j.Proposed.Tags["TRACKNUMBER"] = []string{"2/3"}
			case "reviewed-position":
				values["TRACKNUMBER"] = "2/3"
				mutate = false
			case "imported-total":
				j.Proposed.Tags["DISCNUMBER"] = []string{"1/2"}
			case "duplicate-track":
				p.Layout.Positions[2].ReleaseTrack = track
			case "missing-position":
				p.Layout.Positions = p.Layout.Positions[:2]
			case "old-preview":
				j.RecordingObservation().Inspection.Number++
			case "failed-latest":
				j.RecordingObservation().Inspection.Status = "failed"
			case "incomplete-latest":
				j.RecordingObservation().Inspection.Status = "incomplete"
			case "raw-recording":
				j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbOther}
			case "alias-release":
				j.Proposed.Tags["MusicBrainz Album Id"] = []string{mbOther}
			case "raw-track":
				j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{mbOther}
			case "reviewed-identity":
				j.DraftTitle = &TitleChoice{Evidence: Evidence{Identifiers: Identifiers{Recording: mbOther}, SourceHash: j.SourceHash, At: time.Now().UTC()}}
			case "current-check":
				j.MusicBrainz = &Evidence{Identifiers: Identifiers{Release: mbOther}, SourceHash: j.SourceHash, At: time.Now().UTC()}
			case "fingerprint":
				j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Results: []Match{{Recordings: []string{mbOther}}}}
			case "pending":
				j.Pending = &Journal{}
			default:
				mutate = false
			}
			if mutate {
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			j = jobAt(t, s, j.Source)
			token, rev := j.RecordingIdentityToken(), j.Revision
			switch reason {
			case "revision":
				rev--
			case "source-binding":
				token = strings.Repeat("0", 64)
			case "source-bytes":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned source"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			history, _ := s.History(j.ID)
			calls := 0
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { calls++; return nil, fmt.Errorf("must not request") })
			if _, err := s.SetRecordingIdentityDraft(j.ID, rev, token, track, values, true, recordingNote, edition, inventory, recordingConsent, editionConsent, false); err == nil {
				t.Fatal("unsafe identity draft accepted", reason)
			}
			after, _ := s.History(j.ID)
			if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) || calls != 0 || len(s.queued) != 0 {
				t.Fatal("refusal changed state or called provider")
			}
		})
	}
}

func TestRecordingIdentityDurationAndOccurrences(t *testing.T) {
	for _, duration := range []struct {
		seconds float64
		millis  int64
	}{{1, 1000}, {1, 4000}, {4, 1000}} {
		for _, occurrence := range []int{0, 2} {
			t.Run(fmt.Sprintf("%g/%d/%d", duration.seconds, duration.millis, occurrence), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingIdentityReview(t, s)
				p := j.RecordingObservation().Inspection.Preview
				p.Native = nil // Synthetic duration changes represent legacy observations.
				track := p.Layout.Positions[occurrence].ReleaseTrack
				p.Millis[track] = duration.millis
				j.Duration = duration.seconds
				j.Proposed.Tags["TRACKNUMBER"] = []string{fmt.Sprintf("%d/3", occurrence+1)}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err != nil {
					t.Fatal("exact duration boundary or separate occurrence refused", err)
				}
				got := jobAt(t, s, j.Source).RecordingIdentityDraft()
				if got.Binding.Track != occurrence+1 || got.Binding.TrackMillis != duration.millis || got.Binding.SourceSeconds != duration.seconds || got.Binding.ReleaseTrack != track {
					t.Fatal("repeated recording occurrences merged")
				}
			})
		}
	}
}

func TestRecordingIdentityAtomicWritesAndCapacity(t *testing.T) {
	for _, save := range []bool{true, false} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(fmt.Sprintf("save=%t/%s", save, table), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingIdentityReview(t, s)
				if !save {
					j = saveRecordingIdentity(t, s, j)
				}
				token := j.RecordingIdentityToken()
				if !save {
					token = j.RecordingIdentityDiscardToken()
				}
				track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
				op := "UPDATE"
				if table == "history" {
					op = "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_identity BEFORE %s ON %s BEGIN SELECT RAISE(ABORT,'synthetic identity write failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
				values := form(j)
				values["TITLE"] = "Must roll back"
				history, _ := s.History(j.ID)
				_, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, token, track, values, save, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, true)
				after, _ := s.History(j.ID)
				if err == nil || !strings.Contains(err.Error(), "synthetic identity write failure") || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
					t.Fatal("draft/core edits/History did not roll back exactly", err)
				}
			})
		}
	}
	for _, bound := range []string{"observation", "job"} {
		t.Run(bound, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingIdentityReview(t, s)
			if bound == "job" {
				j.Proposed.Tags["COMMENT"] = []string{""}
				raw, _ := json.Marshal(jobForSave(j))
				j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("x", MaxInitialRecordBytes-len(raw)-500)}
			} else {
				p := j.RecordingObservation().Inspection.Preview
				p.Native = nil // This capacity fixture builds a synthetic legacy layout.
				p.Layout.Positions = nil
				p.Millis = map[string]int64{}
				for n := 1; n <= 120; n++ {
					id := fmt.Sprintf("%08x-0000-4000-8000-000000000000", n)
					p.Layout.Positions = append(p.Layout.Positions, LayoutPosition{Disc: 1, Track: n, Tracks: 120, ReleaseTrack: id, Recording: mbRecording, Title: "x"})
					p.Millis[id] = 1000
				}
				j.Proposed.Tags["TRACKNUMBER"] = []string{"1/120"}
				raw, _ := json.Marshal(j.RecordingSearch.Selected)
				remaining := maxRecordingObservationBytes - len(raw) - 500
				for index := range p.Layout.Positions {
					added := min(1023, remaining)
					p.Layout.Positions[index].Title += strings.Repeat("x", added)
					remaining -= added
				}
				if remaining != 0 {
					t.Fatal("supported layout did not fit the capacity fixture")
				}
			}
			if err := checkRecordingObservationSize(j); err != nil {
				t.Fatal("capacity fixture was already oversized before the draft", err)
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := jobAt(t, s, j.Source)
			history, _ := s.History(j.ID)
			track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
			_, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, strings.Repeat("x", 2000), recordingEditionReference, recordingInventoryNote, true, true, false)
			after, _ := s.History(j.ID)
			if err == nil || !strings.Contains(err.Error(), "bytes") || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
				t.Fatal("overflow truncated evidence or changed state", err)
			}
		})
	}
}

func TestRecordingIdentityLifecycle(t *testing.T) {
	for _, action := range []string{"empty-search", "failed-search", "new-list", "reselect", "inspection-failure", "skip"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveRecordingIdentity(t, s, recordingIdentityReview(t, s))
			before := j.RecordingIdentityDraft()
			var err error
			switch action {
			case "empty-search", "failed-search", "new-list":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					if action == "failed-search" {
						r := recordingSearchResponse("")
						r.StatusCode = 403
						return r, nil
					}
					if action == "empty-search" {
						return recordingSearchResponse(`{"count":0,"offset":0,"recordings":[]}`), nil
					}
					return recordingSearchResponse(recordingInspectionSearchBody()), nil
				})
				_, err = s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, form(j))
			case "reselect":
				_, err = s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+mbRecording, form(j))
			case "inspection-failure":
				recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
					r := recordingSearchResponse("")
					r.StatusCode = 403
					return r, nil
				})
				_, err = s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j))
				if err == nil {
					t.Fatal("fixture did not fail inspection")
				}
				err = nil
			case "skip":
				err = s.Action(j.ID, j.Revision, "skip")
			}
			if err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if action == "empty-search" || action == "failed-search" {
				if !reflect.DeepEqual(got.RecordingIdentityDraft(), before) {
					t.Fatal("retained search transferred or replaced consent")
				}
			} else if got.RecordingIdentityDraft() != nil {
				t.Fatal("lifecycle retained old draft")
			}
			if action == "inspection-failure" && got.RecordingObservation().Inspection.Preview == nil {
				t.Fatal("failed inspection lost observation instead of just authority")
			}
		})
	}
	t.Run("source and identity decisions", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		src := source(t, s, "flac")
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		j := mustJob(t, s)
		j.Proposed.Tags["TRACKNUMBER"] = []string{"1/3"}
		j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording))
		j = saveRecordingIdentity(t, s, j)
		if err := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Changed synthetic source"}}, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		if jobAt(t, s, j.Source).RecordingIdentityDraft() != nil {
			t.Fatal("changed source retained draft")
		}
	})
	t.Run("link and exact cancellation", func(t *testing.T) {
		s, reopen := testStore(t)
		defer func() { s.Close() }()
		j, old := linkPair(t, s)
		j.Proposed.Tags["TRACKNUMBER"] = []string{"1/3"}
		j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
		j.Duration = 1
		j.AcoustID.Results[0].Recordings = []string{mbRecording}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = saveRecordingIdentity(t, s, inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, j), mbRecording)))
		prior := j.RecordingSearch
		files := recoveryFiles(t, s)
		if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent same recording and edition link"); err != nil {
			t.Fatal(err)
		}
		linked, replaced, blocked, err := s.LinkCancellation(j.ID)
		if err != nil || blocked != nil || linked.RecordingIdentityDraft() != nil || !reflect.DeepEqual(linked.LinkPrior.Review.RecordingSearch, prior) {
			t.Fatal("link lost prior evidence or inherited draft authority", err, blocked)
		}
		if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
			t.Fatal(err)
		}
		s.Close()
		s = reopen()
		got := jobAt(t, s, j.Source)
		if !reflect.DeepEqual(got.RecordingSearch, prior) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
			t.Fatal("cancellation/restart failed exact restoration")
		}
	})
}

// A saved older observation remains readable but cannot gain duration evidence
// by borrowing search duration or a submitted value.
func TestRecordingIdentityOlderObservationAndStaleToken(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingIdentityReview(t, s)
	oldToken := j.RecordingIdentityToken()
	p := j.RecordingObservation().Inspection.Preview
	p.Native = nil // Simulate a preview saved before native wire retention.
	raw, _ := json.Marshal(p)
	p.Millis = nil
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	track := p.Layout.Positions[0].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err == nil {
		t.Fatal("old observation borrowed recording/search duration")
	}
	if err := json.Unmarshal(raw, p); err != nil {
		t.Fatal(err)
	}
	p.Millis[track] = 2000
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, oldToken, track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err == nil {
		t.Fatal("old complete observation token authorized a changed duration")
	}
}

func TestRecordingIdentityDifferentIdentityAndOutputChecks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingIdentityReview(t, s)
	approved := metadata()
	approved.Tags["TITLE"] = []string{"Earlier approved title"}
	j.Approved, j.ApprovedSourceHash, j.NewIdentity = &approved, "earlier-source", j.SourceHash
	j.Title = &TitleChoice{Note: "Earlier approved credit, not authority for this source", At: time.Now().UTC()}
	if err := s.output.WriteFile("prior.m4a", []byte("earlier output"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "prior.m4a", Hash: digestText("earlier output")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := j
	j = saveRecordingIdentity(t, s, j)
	if !reflect.DeepEqual(j.Approved, before.Approved) || !reflect.DeepEqual(j.Title, before.Title) || !reflect.DeepEqual(j.Owned, before.Owned) {
		t.Fatal("different identity inherited or changed earlier approval/credits")
	}
	if err := s.output.WriteFile("prior.m4a", []byte("external output edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", form(j), false, "", "", "", false, false, true); err == nil {
		t.Fatal("discard skipped output integrity check")
	}
	if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
		t.Fatal("output refusal changed saved draft")
	}
	if err := s.output.WriteFile("prior.m4a", []byte("earlier output"), 0600); err != nil {
		t.Fatal(err)
	}
	prior := j.RecordingSearch
	if err := s.DecideIdentity(j.ID, j.Revision, false, nil, ""); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingIdentityDraft() != nil || !reflect.DeepEqual(j.Title, before.Title) || !reflect.DeepEqual(j.Approved, before.Approved) {
		t.Fatal("return to same identity retained draft or changed old evidence")
	}
	// A stale nested record cannot survive a new different-identity decision.
	j.RecordingSearch = prior
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent different source decision"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.RecordingIdentityDraft() != nil || j.RecordingSearch != nil || !reflect.DeepEqual(j.Title, before.Title) {
		t.Fatal("different identity inherited earlier draft authority")
	}
}

func TestRecordingIdentityReleaseContradiction(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingIdentityReview(t, s)
	j.Release = &Membership{ID: 1, Note: "Separate membership evidence", At: time.Now().UTC()}
	peer := Job{Source: "peer.flac", SourceHash: "peer-version", ApprovedSourceHash: "peer-version", State: "published", Release: j.Release}
	m := metadata()
	m.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbOther}
	m.Verified = map[string]Verification{"MUSICBRAINZ_ALBUMID": {Values: []string{mbOther}, Evidence: "Independent verified different edition"}}
	peer.Approved = &m
	if err := s.save(&j, &peer); err != nil {
		t.Fatal(err)
	}
	track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err == nil || !strings.Contains(err.Error(), "verified edition") {
		t.Fatal("explicit membership contradiction ignored", err)
	}
	if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
		t.Fatal("membership contradiction changed state")
	}
}

func TestRecordingIdentityExactEvidenceLimitAndOrdinaryManualApproval(t *testing.T) {
	t.Run("2000-byte evidence", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := recordingIdentityReview(t, s)
		track := j.RecordingObservation().Inspection.Preview.Layout.Positions[0].ReleaseTrack
		note := recordingIdentityNote + strings.Repeat("x", 2000-len(recordingIdentityNote))
		if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, note, recordingEditionReference, recordingInventoryNote, true, true, false); err != nil {
			t.Fatal("exact evidence byte limit refused", err)
		}
		if jobAt(t, s, j.Source).RecordingIdentityDraft().RecordingNote != note {
			t.Fatal("evidence truncated")
		}
	})
	t.Run("no draft manual flow", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j := recordingIdentityReview(t, s)
		if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent existing manual identity and original-credit decision", false, false, false, true, j.Profile); err != nil {
			t.Fatal("manual approval changed when no draft exists", err)
		}
		got := jobAt(t, s, j.Source)
		if got.Approved.Value("MUSICBRAINZ_ALBUMID") != "" || got.Approved.Value("MUSICBRAINZ_RELEASETRACKID") != "" || got.Approved.Value("MUSICBRAINZ_TRACKID") != "" || got.Title != nil {
			t.Fatal("manual approval fabricated discovery authority")
		}
	})
}

func TestRecordingIdentityDurationPrecision(t *testing.T) {
	for _, path := range []string{"selected track", "saved check", "reviewed title"} {
		for _, trial := range []struct {
			name           string
			seconds        float64
			millis, nearby int64
			want           bool
		}{
			{"fractional upper boundary", 1.001, 4001, 1001, true},
			{"fractional lower boundary", 4.001, 1001, 4001, true},
			{"literal lower outside", 1.000, 4001, 1000, false},
			{"below whole lower endpoint", math.Nextafter(1, 0), 4000, 1000, false},
			{"below fractional lower endpoint", math.Nextafter(1.001, 0), 4001, 1001, false},
			{"above fractional upper endpoint", math.Nextafter(4.001, math.Inf(1)), 1001, 4001, false},
			{"inside fractional lower endpoint", math.Nextafter(1.001, math.Inf(1)), 4001, 1001, true},
			{"inside fractional upper endpoint", math.Nextafter(4.001, 0), 1001, 4001, true},
			{"upper millisecond over", 1.001, 4002, 1001, false},
			{"lower millisecond over", 4.002, 1001, 4002, false},
			{"upper submillisecond over", 1.0009, 4001, 1001, false},
			{"lower submillisecond over", 4.0011, 1001, 4001, false},
			{"upper submillisecond inside", 1.0011, 4001, 1001, true},
			{"lower submillisecond inside", 4.0009, 1001, 4001, true},
			{"long upper boundary", 7197.001, 7200001, 7197001, true},
			{"long lower boundary", 7200.001, 7197001, 7200001, true},
			{"upper endpoint overflow", float64(math.MaxInt64) / 1000, math.MaxInt64, math.MaxInt64 - 3000, false},
			{"unknown source", 0, 1000, 1000, false},
			{"negative source", -1, 1000, 1000, false},
			{"NaN source", math.NaN(), 1000, 1000, false},
			{"infinite source", math.Inf(1), 1000, 1000, false},
			{"negative infinite source", math.Inf(-1), 1000, 1000, false},
			{"unknown track", 1.001, 0, 1001, false},
			{"negative track", 1.001, -1, 1001, false},
		} {
			t.Run(path+"/"+trial.name, func(t *testing.T) {
				// Seed a supported saved observation without requesting a provider.
				var release mbRelease
				if err := json.Unmarshal([]byte(recordingInspectionLayout(3, "Observed position")), &release); err != nil {
					t.Fatal(err)
				}
				layout, err := release.fullLayout(mbReleaseID)
				if err != nil {
					t.Fatal(err)
				}
				at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
				j := Job{ID: 1, Revision: 5, Source: "synthetic.flac", SourceHash: "synthetic-source-version", State: "review", Duration: trial.seconds, Proposed: metadata()}
				j.Proposed.Tags["DISCNUMBER"], j.Proposed.Tags["TRACKNUMBER"] = []string{"1/1"}, []string{"1/3"}
				result := RecordingSearchResult{ID: mbRecording, Title: "Selected recording"}
				j.RecordingSearch = &RecordingSearch{Source: j.Source, SourceHash: j.SourceHash, ResultAt: at, Results: []RecordingSearchResult{result}}
				track := layout.Positions[0].ReleaseTrack
				millis := trial.millis
				if path != "selected track" {
					millis = trial.nearby
				}
				j.RecordingSearch.Selected = &RecordingObservation{Source: j.Source, SourceHash: j.SourceHash, ListToken: j.RecordingSearch.ResultToken(), Result: result, At: at,
					Inspection: RecordingInspection{Number: 1, Release: mbReleaseID, Status: "observed", AttemptedAt: at, Preview: &RecordingReleaseObservation{Number: 1, Layout: layout, At: at, Millis: map[string]int64{track: millis}}}}
				want := trial.want
				if path != "selected track" {
					e := Evidence{SourceHash: j.SourceHash, At: at, Identifiers: Identifiers{Release: mbReleaseID, ReleaseTrack: track, Recording: mbRecording}, ReleaseID: mbReleaseID, RecordingID: mbRecording, Listed: true, Millis: trial.millis}
					if path == "saved check" {
						j.MusicBrainz = &e
					} else {
						j.DraftTitle = &TitleChoice{Evidence: e, Note: "Separate saved identity evidence", At: at}
					}
					// An unknown separate check remains non-authoritative, not a conflict.
					if trial.millis <= 0 {
						want = true
					}
				}
				binding, err := j.recordingIdentityBinding(track)
				if (err == nil) != want {
					t.Fatalf("duration agreement=%t, want %t: %v", err == nil, want, err)
				}
				if err == nil && (binding.SourceSeconds != trial.seconds || binding.TrackMillis != millis) {
					t.Fatal("duration precision was lost in the binding")
				}
			})
		}
	}
}
