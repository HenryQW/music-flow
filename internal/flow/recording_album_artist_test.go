package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const releaseCreditFixture = `[{"name":"First","joinphrase":" & ","artist":{"id":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"},"extra":"kept"},{"name":"Second","joinphrase":"","artist":{"id":"22222222-2222-4222-8222-222222222222"}}]`

func albumArtistReview(t *testing.T, s *Store, name string, pos int, credit string) Job {
	t.Helper()
	j := identityApprovalReview(t, s, name, mbReleaseID, pos)
	body := strings.Replace(recordingInspectionLayout(3, "Position"), `,"media":`, `,"artist-credit":`+credit+`,"media":`, 1)
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/ws/2/release/"+mbReleaseID || r.URL.Query().Get("inc") != "recordings artist-credits" {
			t.Error("unexpected request", r.URL)
		}
		return recordingSearchResponse(body), nil
	})
	if _, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j)); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, name)
	token := j.RecordingIdentityToken()
	saved := j.RecordingSearch.Selected.AlbumArtistObservation
	j.RecordingSearch.Selected.AlbumArtistObservation = nil
	if j.RecordingIdentityToken() != token {
		t.Fatal("release credit changed existing identity token")
	}
	j.RecordingSearch.Selected.AlbumArtistObservation = saved
	return saveApprovalIdentity(t, s, j)
}

func chooseAlbumArtists(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if _, err := s.ReviewRecordingAlbumArtist(j.ID, j.Revision, j.RecordingAlbumArtistToken(), form(j), "Booklet original credit", "Complete language inventory", "Independent non-classical evidence", true, true, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestReleaseAlbumArtistApprovals(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, manual := range []bool{false, true} {
			t.Run(fmt.Sprintf("initial=%t/manual=%t", initial, manual), func(t *testing.T) {
				s, reopen := testStore(t)
				defer func() { s.Close() }()
				j := albumArtistReview(t, s, "album.flac", 1, releaseCreditFixture)
				if got := j.RecordingAlbumArtistValues(); !reflect.DeepEqual(got, []string{"First", "Second"}) {
					t.Fatal(got)
				}
				if manual {
					j.Draft = map[string]string{"ALBUMARTIST": "First\nSecond"}
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
				j = chooseAlbumArtists(t, s, j)
				choice := j.RecordingAlbumArtistChoice()
				if j.Approved != nil || len(s.queued) != 0 || !strings.Contains(choice.Observation.Raw, `"extra":"kept"`) {
					t.Fatal("choice gave authority or lost raw credit")
				}
				j = identityApprove(t, s, j, initial)
				source := "MusicBrainz"
				if manual {
					source = "manual"
				}
				if !reflect.DeepEqual(j.Approved.Tags["ALBUMARTIST"], []string{"First", "Second"}) || j.FieldSources["ALBUMARTIST"] != source || !reflect.DeepEqual(j.AcceptedAlbumArtist, choice) {
					t.Fatal("approval lost values, precedence or evidence")
				}
				s.Close()
				s = reopen()
				j = jobAt(t, s, j.Source)
				if !reflect.DeepEqual(j.AcceptedAlbumArtist, choice) {
					t.Fatal("evidence not durable")
				}
			})
		}
	}
}

func TestReleaseAlbumArtistRefusals(t *testing.T) {
	for _, mode := range []string{"credit consent", "language consent", "applicability consent", "applicability note", "note", "revision", "token", "source", "classical", "tamper", "identity", "credit", "consent"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := albumArtistReview(t, s, "album.flac", 1, releaseCreditFixture)
			rev, token, note, appnote, cc, lc, ac := j.Revision, j.RecordingAlbumArtistToken(), "Booklet", "Independent non-classical evidence", true, true, true
			switch mode {
			case "credit consent":
				cc = false
			case "language consent":
				lc = false
			case "applicability consent":
				ac = false
			case "applicability note":
				appnote = ""
			case "note":
				note = ""
			case "revision":
				rev--
			case "token":
				token = "stale"
			case "source":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "classical":
				j.DraftClassification = &ClassificationDraft{}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "tamper" || mode == "identity" || mode == "credit" || mode == "consent" {
				j = chooseAlbumArtists(t, s, j)
				switch mode {
				case "tamper":
					j.RecordingAlbumArtistChoice().Note = "changed"
				case "identity":
					j.RecordingIdentityDraft().InventoryNote += " changed"
				case "credit":
					j.RecordingSearch.Selected.AlbumArtistObservation.Raw = "[]"
				case "consent":
					j.RecordingAlbumArtistChoice().NonMixedAt = time.Time{}
				}
				j.Draft = map[string]string{"ALBUMARTIST": "manual override"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				before := initialRawState(t, s)
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing", false, false, false, true, j.Profile); err == nil {
					t.Fatal("stale choice approved")
				}
				if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err == nil {
					t.Fatal("initial accepted stale choice")
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("refusal changed state")
				}
				return
			}
			if _, err := s.ReviewRecordingAlbumArtist(j.ID, rev, token, form(j), note, "Complete language inventory", appnote, cc, lc, ac); err == nil {
				t.Fatal("invalid choice accepted")
			}
		})
	}
	for _, credit := range []string{"null", "[]", `[{"name":"Incomplete"}]`, strings.ReplaceAll(releaseCreditFixture, "Second", "First")} {
		t.Run(credit, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := albumArtistReview(t, s, "album.flac", 1, credit)
			if j.RecordingAlbumArtistToken() != "" {
				t.Fatal("incomplete credit selectable")
			}
		})
	}
}

func TestReleaseAlbumArtistGroupAndUnknown(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := chooseAlbumArtists(t, s, albumArtistReview(t, s, "one.flac", 1, releaseCreditFixture))
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbReleaseID, 3))
			b.Proposed.Tags["ALBUMARTIST"] = []string{"Different"}
			if err := s.save(&b); err != nil {
				t.Fatal(err)
			}
			if initial {
				a = prepareInitial(t, s, a, initialInput(a))
				b = prepareInitial(t, s, b, initialInput(b))
				if _, err := s.PreviewInitial(revisions(a, b)); err == nil {
					t.Fatal("group conflict accepted")
				}
			} else {
				b = identityApprove(t, s, b, false)
				if err := s.Approve(a.ID, a.Revision, shownMetadata(a), "Separate processing", false, false, false, true, a.Profile); err == nil {
					t.Fatal("group conflict accepted")
				}
			}
		})
	}
	s, _ := testStore(t)
	defer s.Close()
	j := chooseAlbumArtists(t, s, albumArtistReview(t, s, "unknown.flac", 1, releaseCreditFixture))
	raw := recoveryBody(t, s, j.ID)
	raw = strings.Replace(raw, `"AlbumArtistChoice":{`, `"AlbumArtistChoice":{"UnknownFuture":1,`, 1)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	j.Message = "unrelated"
	if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
		t.Fatalf("unknown evidence save: %v", err)
	}
	if recoveryBody(t, s, j.ID) != raw {
		t.Fatal("unknown evidence overwritten")
	}
}

func TestReleaseAlbumArtistReinspectionLifecycle(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := chooseAlbumArtists(t, s, saveAlbumChoice(t, s, albumArtistReview(t, s, "album.flac", 1, releaseCreditFixture)))
			old := *j.RecordingObservation().AlbumArtistObservation
			oldPreview := j.RecordingObservation().Inspection.Preview
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				if fail {
					return nil, fmt.Errorf("synthetic provider failure")
				}
				return recordingSearchResponse(recordingInspectionLayout(3, "Fresh")), nil
			})
			_, err := s.InspectRecordingRelease(t.Context(), j.ID, j.Revision, j.RecordingObservation().RequestToken(), mbReleaseID, form(j))
			if (err != nil) != fail {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			p := j.RecordingObservation()
			if p.IdentityDraft != nil || p.AlbumTitleChoice != nil || p.AlbumArtistChoice != nil {
				t.Fatal("reinspection retained dependent choices")
			}
			if fail && (!reflect.DeepEqual(*p.AlbumArtistObservation, old) || !reflect.DeepEqual(p.Inspection.Preview, oldPreview) || p.Inspection.Status != "failed") {
				t.Fatal("failed inspection lost prior raw observation")
			}
			if !fail && (p.AlbumArtistObservation.Status != "missing" || p.Inspection.Number == old.Number) {
				t.Fatal("fresh observation did not replace prior credit")
			}
		})
	}
}

func TestReleaseAlbumArtistLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State, old.PublishedStem = "published", "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("synthetic")}}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j := chooseAlbumArtists(t, s, albumArtistReview(t, s, "album.flac", 1, releaseCreditFixture))
	choice := j.RecordingAlbumArtistChoice()
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent exact identity"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil || linked.RecordingAlbumArtistChoice() != nil {
		t.Fatal(err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(choice, j.RecordingAlbumArtistChoice()) {
		t.Fatal("cancel lost choice")
	}
	if j.RecordingAlbumArtistToken() == "" {
		t.Fatal("restored evidence cannot be verified")
	}
}

func TestReleaseAlbumArtistCapacity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := albumArtistReview(t, s, "album.flac", 1, releaseCreditFixture)
	j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{}
	b, err := json.Marshal(j.RecordingSearch.Selected)
	if err != nil {
		t.Fatal(err)
	}
	j.RecordingSearch.Selected.RelationshipObservation.Failure = strings.Repeat("x", maxRecordingObservationBytes-len(b)-400)
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := initialRawState(t, s)
	if _, err = s.ReviewRecordingAlbumArtist(j.ID, j.Revision, j.RecordingAlbumArtistToken(), form(j), strings.Repeat("x", 1000), "Language inventory", "Independent non-classical evidence", true, true, true); err == nil {
		t.Fatal("oversize accepted")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("oversize changed state")
	}
}

func TestReleaseAlbumArtistUnknownAcceptedEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := identityApprove(t, s, chooseAlbumArtists(t, s, albumArtistReview(t, s, "unknown-accepted.flac", 1, releaseCreditFixture)), false)
	raw := recoveryBody(t, s, j.ID)
	changed := strings.Replace(raw, `"AcceptedAlbumArtist":{`, `"AcceptedAlbumArtist":{"FutureEvidence":{"v":1},`, 1)
	if changed == raw {
		t.Fatal("accepted evidence missing")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
		t.Fatal(err)
	}
	j.Message = "unrelated save"
	if err := s.save(&j); !errors.Is(err, ErrEditionUnsupported) {
		t.Fatalf("unknown accepted evidence: %v", err)
	}
	if recoveryBody(t, s, j.ID) != changed {
		t.Fatal("unknown accepted evidence overwritten")
	}
}
