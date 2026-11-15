package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEditionReuseInitialSetStaleAndRollback(t *testing.T) {
	for _, failure := range []string{"supplier-evidence-without-revision", "supplier-bytes", "last-job-write", "last-history-write", "preview-overflow"} {
		t.Run(failure, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, a := editionFixture(t, s)
			b := identityApprovalReview(t, s, "second-recipient.flac", mbReleaseID, 3)
			b.RecordingSearch = nil
			if err := s.save(&b); err != nil {
				t.Fatal(err)
			}
			comparison, err := s.Associate([]int64{peer.ID, b.ID})
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Join([]int64{peer.ID, b.ID}, revisions(comparison.Tracks...), true, "Independent exact release membership"); err != nil {
				t.Fatal(err)
			}
			a = chooseEdition(t, s, jobAt(t, s, a.Source))
			b = jobAt(t, s, b.Source)
			p, err := s.EditionReuse(b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.SaveEditionReuse(b.ID, b.Revision, b.SourceHash, p.Token, p.Positions[2].ReleaseTrack, "Independent second source actual-edition applicability", true); err != nil {
				t.Fatal(err)
			}
			b = jobAt(t, s, b.Source)
			a = prepareInitial(t, s, a, initialInput(a))
			b = prepareInitial(t, s, b, initialInput(b))
			n, err := s.PreviewInitial(revisions(a, b))
			if err != nil {
				t.Fatal(err)
			}
			switch failure {
			case "supplier-evidence-without-revision":
				if _, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.AcceptedRecordingIdentity.InventoryNote','changed full accepted evidence, same revision') WHERE id=?", peer.ID); err != nil {
					t.Fatal(err)
				}
				page, err := s.Initial()
				if err != nil || page.Problem == "" {
					t.Fatal("frozen display hid changed supplier authority", err)
				}
			case "supplier-bytes":
				if err = os.WriteFile(filepath.Join(s.InputPath, peer.Source), []byte("changed bytes after frozen preview"), 0600); err != nil {
					t.Fatal(err)
				}
			case "last-job-write", "last-history-write":
				op, table, column := "UPDATE", "jobs", "id"
				if failure == "last-history-write" {
					op, table, column = "INSERT", "history", "job"
				}
				if _, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_last_edition BEFORE %s ON %s WHEN NEW.%s=%d BEGIN SELECT RAISE(ABORT,'last edition write'); END", op, table, column, a.ID)); err != nil {
					t.Fatal(err)
				}
			case "preview-overflow":
				// Admission precedes decoding even with complete frozen edition evidence.
				if _, err = s.db.Exec("UPDATE initial_previews SET body=body || ? WHERE id=?", strings.Repeat(" ", MaxInitialPreviewBytes), n); err != nil {
					t.Fatal(err)
				}
			}
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			if err = s.ApplyInitial(n, true); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || len(s.queued) != 0 {
				t.Fatal("stale/write-failed set partially promoted", err)
			}
			for _, j := range []Job{a, b} {
				got := jobAt(t, s, j.Source)
				if got.Approved != nil || got.AcceptedEditionReuse != nil || len(got.DraftEditionReuse) == 0 {
					t.Fatal("partial edition promotion")
				}
			}
		})
	}
}

func TestEditionReuseProjectedInitialAggregate(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, j := editionFixture(t, s)
	j = chooseEdition(t, s, j)
	var size int
	if err := s.db.QueryRow("SELECT sum(length(CAST(body AS BLOB))) FROM jobs").Scan(&size); err != nil {
		t.Fatal(err)
	}
	// Current jobs fit exactly. Saving the complete review must count its new
	// approval inputs as well as the complete already saved edition decision.
	initialFillRaw(t, s, MaxInitialJobBytes-size)
	before := initialRawState(t, s)
	err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
	if err == nil || !strings.Contains(err.Error(), "capacity") || !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("projected initial aggregate silently dropped evidence", err)
	}
}

func TestEditionReuseDurationAndEffectiveConflicts(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, reason := range []string{"boundary", "outside", "unknown", "effective-track", "effective-total", "verified-release", "verified-track", "verified-recording", "not-listed", "oversized-saved", "earlier-decision"} {
			t.Run(fmt.Sprintf("%t/%s", initial, reason), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				peer, j := editionFixture(t, s)
				if reason == "boundary" || reason == "outside" || reason == "unknown" {
					pos := peer.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[1]
					switch reason {
					case "boundary":
						peer.AcceptedRecordingIdentity.Inspection.Preview.Millis[pos.ReleaseTrack] = 4000
					case "outside":
						peer.AcceptedRecordingIdentity.Inspection.Preview.Millis[pos.ReleaseTrack] = 4001
					case "unknown":
						delete(peer.AcceptedRecordingIdentity.Inspection.Preview.Millis, pos.ReleaseTrack)
					}
					bindArrivalPeer(t, &peer)
					if err := s.save(&peer); err != nil {
						t.Fatal(err)
					}
					if reason != "boundary" {
						p, err := s.EditionReuse(j.ID)
						if err != nil {
							t.Fatal(err)
						}
						before := initialRawState(t, s)
						err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, pos.ReleaseTrack, "Independent actual-edition source applicability", true)
						if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
							t.Fatal("unknown/outside duration accepted", err)
						}
						return
					}
				}
				j = chooseEdition(t, s, j)
				m := shownMetadata(j)
				switch reason {
				case "effective-track":
					m.Tags["TRACKNUMBER"] = []string{"3/3"}
				case "effective-total":
					m.Tags["DISCNUMBER"] = []string{"1/2"}
				case "verified-release", "verified-track", "verified-recording":
					key := map[string]string{"verified-release": "MUSICBRAINZ_ALBUMID", "verified-track": "MUSICBRAINZ_RELEASETRACKID", "verified-recording": "MUSICBRAINZ_TRACKID"}[reason]
					value := mbOther
					if reason == "verified-recording" {
						value = mbRecording
					}
					j.Proposed.Tags[key] = []string{value}
					m.Tags[key] = []string{value}
					m.Verified = map[string]Verification{key: {Values: []string{value}, Evidence: "Independent outgoing tag evidence cannot overrule occurrence"}}
				case "not-listed":
					d, err := decodeEditionReuse(j.DraftEditionReuse)
					if err != nil {
						t.Fatal(err)
					}
					p, _ := d.position()
					j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: d.ConsentAt, Identifiers: Identifiers{Release: d.Authority.Suppliers[0].Identity.Binding.Release, ReleaseTrack: p.ReleaseTrack, Recording: p.Recording}, ReleaseID: d.Authority.Suppliers[0].Identity.Binding.Release}
				case "oversized-saved":
					j.DraftEditionReuse = json.RawMessage(`{"padding":"` + strings.Repeat("x", maxRecordingObservationBytes) + `"}`)
				}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				before := initialRawState(t, s)
				if reason == "earlier-decision" {
					p, err := s.EditionReuse(j.ID)
					if err != nil {
						t.Fatal(err)
					}
					if err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Replacement must not overwrite saved consent", true); err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
						t.Fatal("failed replacement changed earlier consent", err)
					}
					return
				}
				var err error
				if initial {
					input := initialInput(j)
					input.Metadata = m
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true)
				} else {
					err = s.Approve(j.ID, j.Revision, m, "Independent recording/performance", false, false, false, true, j.Profile)
				}
				if reason == "boundary" {
					if err != nil {
						t.Fatal("inclusive 3000 millisecond boundary failed", err)
					}
					return
				}
				if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("effective or known contradiction bypassed approval", err)
				}
			})
		}
	}
}

func TestEditionReuseIdentityRetirement(t *testing.T) {
	for _, event := range []string{"identity-save", "identity-discard", "recording-reselection"} {
		t.Run(event, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "supplier.flac", mbReleaseID, 1)), false)
			peer.State = "published"
			if err := s.save(&peer); err != nil {
				t.Fatal(err)
			}
			// The recipient has its own independent observation for its own source.
			j := identityApprovalReview(t, s, "recipient.flac", mbReleaseID, 2)
			if err := s.Join([]int64{peer.ID, j.ID}, revisions(peer, j), true, "Independent exact release membership"); err != nil {
				t.Fatal(err)
			}
			peer = jobAt(t, s, peer.Source)
			j = jobAt(t, s, j.Source)
			if event == "identity-discard" {
				j = saveApprovalIdentity(t, s, j)
			}
			j = chooseEdition(t, s, j)
			var err error
			switch event {
			case "identity-save":
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), j.RecordingIdentityPositions()[0].ReleaseTrack, nil, true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false)
			case "identity-discard":
				_, err = s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityDiscardToken(), "", nil, false, "", "", "", false, false, true)
			case "recording-reselection":
				_, err = s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+j.RecordingSearch.Results[0].ID, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if len(got.DraftEditionReuse) > 0 || got.Approved != nil {
				t.Fatal("identity event rebound edition draft")
			}
			if !reflect.DeepEqual(jobAt(t, s, peer.Source).AcceptedRecordingIdentity, peer.AcceptedRecordingIdentity) {
				t.Fatal("recipient event rewrote supplier identity")
			}
		})
	}
}
