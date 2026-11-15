package flow

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func editionFixture(t *testing.T, s *Store) (Job, Job) {
	t.Helper()
	peer := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "supplier.flac", mbReleaseID, 1)), false)
	peer.State = "published"
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	recipient := identityApprovalReview(t, s, "recipient.flac", mbReleaseID, 2)
	recipient.RecordingSearch = nil
	if err := s.save(&recipient); err != nil {
		t.Fatal(err)
	}
	if err := s.Join([]int64{peer.ID, recipient.ID}, revisions(peer, recipient), true, "Independent exact release membership consent"); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, peer.Source), jobAt(t, s, recipient.Source)
}

func chooseEdition(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	p, err := s.EditionReuse(j.ID)
	if err != nil || p.Problem != "" || len(p.Positions) < 2 {
		t.Fatal("edition authority unavailable", p.Problem, err)
	}
	if err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Independent actual-edition source evidence <recipient>", true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestEditionReuseApproval(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			peer, j := editionFixture(t, s)
			original := peer.AcceptedRecordingIdentity
			j = chooseEdition(t, s, j)
			decision, err := decodeEditionReuse(j.DraftEditionReuse)
			if err != nil {
				t.Fatal(err)
			}
			before, files := j, recoveryFiles(t, s)
			j = identityApprove(t, s, j, initial)
			a := j.AcceptedEditionReuse
			if a == nil || a.ApprovedAt.IsZero() || !reflect.DeepEqual(a.EditionReuse, *decision) || !reflect.DeepEqual(a.Authority.Suppliers[0].Identity, *original) {
				t.Fatal("lost complete original supplier attribution or recipient consent")
			}
			if j.AcceptedRecordingIdentity != nil || j.RecordingSearch != nil || len(j.DraftEditionReuse) != 0 || j.Title != nil || j.ITunesArtist != nil || j.Roles != nil || j.Work != nil || j.Classical != nil || j.Approved.Value("MUSICBRAINZ_TRACKID") != "" || len(j.Approved.Verified) != 0 || j.Release == nil || *j.Release != *before.Release || j.ApprovalNote == decision.Applicability || j.State != "queued" {
				t.Fatal("edition-only promotion fabricated identity, field authority, membership or approval")
			}
			for _, key := range Core {
				if !reflect.DeepEqual(j.Approved.Tags[key], before.Proposed.Tags[key]) || j.FieldSources[key] != "imported" {
					t.Fatal("edition reuse changed metadata", key)
				}
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("source or output changed")
			}
			s.Close()
			s = reopen()
			got := jobAt(t, s, j.Source)
			if !initialEqual(got, j) {
				t.Fatal("restart lost historical evidence")
			}
			// Historical evidence never depends on mutable supplier state for rebuild.
			peer = jobAt(t, s, peer.Source)
			peer.AcceptedRecordingIdentity.InventoryNote = "later supplier decision"
			peer.State = "replaced"
			if err = s.save(&peer); err != nil {
				t.Fatal(err)
			}
			got.State = "published"
			if err = s.save(&got); err != nil {
				t.Fatal(err)
			}
			if err = s.Action(got.ID, got.Revision, "rebuild"); err != nil {
				t.Fatal("provider-free rebuild required mutable supplier", err)
			}
			if !reflect.DeepEqual(jobAt(t, s, j.Source).AcceptedEditionReuse, a) {
				t.Fatal("supplier mutation corrupted provenance")
			}
		})
	}
}

func TestEditionReuseIndependentGates(t *testing.T) {
	for _, reason := range []string{"identity-note", "import", "profile", "core", "membership", "processing"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			m := shownMetadata(j)
			note := "Independent manual recording/performance evidence"
			complete := true
			profile := j.Profile
			switch reason {
			case "identity-note":
				note = ""
			case "import":
				complete = false
			case "profile":
				profile = len(Profiles)
			case "core":
				m.Tags["ARTIST"] = nil
			case "membership":
				if err := s.Leave(j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
			case "processing":
			}
			before := initialRawState(t, s)
			if reason == "membership" {
				if len(jobAt(t, s, j.Source).DraftEditionReuse) != 0 {
					t.Fatal("leave retained actionable draft")
				}
				return
			}
			var err error
			if reason == "processing" {
				err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), false)
			} else {
				err = s.Approve(j.ID, j.Revision, m, note, false, false, false, complete, profile)
			}
			if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("edition reused another decision's authority", err)
			}
		})
	}
}

func changeEditionPeer(t *testing.T, s *Store, peer *Job, reason string) {
	t.Helper()
	switch reason {
	case "bytes":
		if err := os.WriteFile(filepath.Join(s.InputPath, peer.Source), []byte("unscanned supplier change"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	case "revision":
		peer.Message = "another independent decision"
	case "source":
		peer.SourceHash = "different saved source"
	case "duration":
		peer.Duration = 2
	case "source-path":
		peer.Source = "another.flac"
	case "identity":
		peer.AcceptedRecordingIdentity.InventoryNote = "changed original full evidence"
	case "invalid":
		peer.AcceptedRecordingIdentity.RecordingAt = time.Time{}
	case "position":
		peer.Approved.Tags["TRACKNUMBER"] = []string{"1/3", "1/3"}
	case "membership":
		peer.Release = nil
	case "queued":
		peer.State = "queued"
	case "active":
		peer.State = "active"
	case "pending":
		peer.Pending = &Journal{}
	case "replaced":
		peer.State = "replaced"
		peer.ReplacedBy = 999
	}
	if err := s.save(peer); err != nil {
		t.Fatal(err)
	}
}

func TestEditionReuseStaleAuthority(t *testing.T) {
	for _, stage := range []string{"save", "prepare", "preview", "apply", "ordinary"} {
		for _, reason := range []string{"bytes", "revision", "source", "source-path", "duration", "identity", "invalid", "position", "membership", "queued", "active", "pending", "replaced"} {
			t.Run(stage+"/"+reason, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				peer, j := editionFixture(t, s)
				p, err := s.EditionReuse(j.ID)
				if err != nil || p.Problem != "" {
					t.Fatal(err, p.Problem)
				}
				var number int64
				if stage != "save" {
					j = chooseEdition(t, s, j)
				}
				if stage == "preview" || stage == "apply" {
					j = prepareInitial(t, s, j, initialInput(j))
				}
				if stage == "apply" {
					number, err = s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
				}
				changeEditionPeer(t, s, &peer, reason)
				before, files := initialRawState(t, s), recoveryFiles(t, s)
				switch stage {
				case "save":
					err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Independent exact source/edition evidence", true)
				case "ordinary":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile)
				case "prepare":
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				case "preview":
					_, err = s.PreviewInitial(revisions(j))
				case "apply":
					err = s.ApplyInitial(number, true)
				}
				if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("stale authority changed draft, approval, History or files", err)
				}
			})
		}
	}
}

// A second peer is independently approved from its own real draft promotion.
func extraEditionPeer(t *testing.T, s *Store, first, recipient Job) Job {
	t.Helper()
	peer := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "independent.flac", mbReleaseID, 3)), false)
	peer.State = "published"
	if err := s.save(&peer); err != nil {
		t.Fatal(err)
	}
	a, err := s.Associate([]int64{first.ID, peer.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Join([]int64{first.ID, peer.ID}, revisions(a.Tracks...), false, "Independent same-edition membership"); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, peer.Source)
}

func TestEditionReuseCompletePeers(t *testing.T) {
	for _, reason := range []string{"agree", "title", "identifier", "duration", "missing-zero", "new-eligible", "removed", "new-member"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			if reason == "new-member" {
				j = chooseEdition(t, s, j)
				extraEditionPeer(t, s, peer, j)
			} else {
				second := extraEditionPeer(t, s, peer, j)
				originalIdentity := second.AcceptedRecordingIdentity
				if reason == "new-eligible" {
					second.AcceptedRecordingIdentity = nil
					if err := s.save(&second); err != nil {
						t.Fatal(err)
					}
				}
				j = jobAt(t, s, j.Source)
				if reason == "new-eligible" || reason == "removed" {
					j = chooseEdition(t, s, j)
				}
				if reason == "new-eligible" {
					second.AcceptedRecordingIdentity = originalIdentity
				} else if reason == "removed" {
					second.Release = nil
				} else {
					a := second.AcceptedRecordingIdentity
					inv := a.Inspection.Preview
					pos := &inv.Layout.Positions[1]
					switch reason {
					case "title":
						pos.Title = "Contradictory exact title"
					case "identifier":
						pos.Recording = mbRecording
					case "duration":
						inv.Millis[pos.ReleaseTrack] = 1001
					case "missing-zero":
						delete(inv.Millis, pos.ReleaseTrack)
					}
					if reason != "agree" {
						bindArrivalPeer(t, &second)
					}
				}
				if err := s.save(&second); err != nil {
					t.Fatal(err)
				}
				if reason == "missing-zero" {
					a := peer.AcceptedRecordingIdentity
					pos := a.Inspection.Preview.Layout.Positions[1]
					a.Inspection.Preview.Millis[pos.ReleaseTrack] = 0
					bindArrivalPeer(t, &peer)
					if err := s.save(&peer); err != nil {
						t.Fatal(err)
					}
				}
			}
			j = jobAt(t, s, j.Source)
			before := initialRawState(t, s)
			if reason == "agree" {
				p, err := s.EditionReuse(j.ID)
				if err != nil || p.Problem != "" || len(p.Authority.Suppliers) != 2 {
					t.Fatal("agreeing complete authorities failed", err, p.Problem)
				}
				j = chooseEdition(t, s, j)
				identityApprove(t, s, j, false)
				return
			}
			if len(j.DraftEditionReuse) == 0 {
				p, err := s.EditionReuse(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if p.Problem == "" {
					t.Fatal("contradictory inventory offered a winner")
				}
			} else {
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile); err == nil {
					t.Fatal("changed exact authority set accepted")
				}
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("peer refusal changed state")
			}
		})
	}
}

func TestEditionReuseRecipientConflicts(t *testing.T) {
	for _, reason := range []string{"occurrence", "duration", "disc", "disc-total", "track", "track-total", "ambiguous", "release-id", "track-id", "recording-id", "alias", "selected", "bytes", "revision", "owned", "consent", "note", "nonwinning-identity"} {
		for _, stage := range []string{"save", "ordinary", "initial"} {
			t.Run(reason+"/"+stage, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := editionFixture(t, s)
				p, err := s.EditionReuse(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if stage != "save" {
					j = chooseEdition(t, s, j)
				}
				track := p.Positions[1].ReleaseTrack
				note := "Independent exact edition applicability"
				consent := true
				rev := j.Revision
				switch reason {
				case "occurrence":
					track = mbOther
				case "duration":
					j.Duration = 4.001
				case "disc":
					j.Proposed.Tags["DISCNUMBER"] = []string{"2/2"}
				case "disc-total":
					j.Proposed.Tags["DISCNUMBER"] = []string{"1/2"}
				case "track":
					j.Proposed.Tags["TRACKNUMBER"] = []string{"1/3"}
				case "track-total":
					j.Proposed.Tags["TRACKNUMBER"] = []string{"2/4"}
				case "ambiguous":
					j.Proposed.Tags["tracknumber"] = []string{"2/3"}
				case "release-id":
					j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbOther}
				case "track-id":
					j.Proposed.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{mbOther}
				case "recording-id":
					j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
				case "alias":
					j.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbReleaseID}
					j.Proposed.Tags["musicbrainz_albumid"] = []string{mbReleaseID}
				case "selected":
					j.MusicBrainz = &Evidence{SourceHash: j.SourceHash, At: time.Now().UTC(), Identifiers: Identifiers{Release: mbOther}}
				case "bytes":
					if err = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned recipient change"), 0600); err != nil {
						t.Fatal(err)
					}
				case "owned":
					if err = s.output.WriteFile("owned.m4a", []byte("external bytes"), 0600); err != nil {
						t.Fatal(err)
					}
					j.Owned = []OwnedFile{{Path: "owned.m4a", Hash: digestText("original bytes")}}
				case "consent":
					consent = false
				case "note":
					note = " "
				case "nonwinning-identity":
					j.RecordingSearch = &RecordingSearch{Selected: &RecordingObservation{IdentityDraft: &RecordingIdentityDraft{}}}
				}
				if stage != "save" && (reason == "occurrence" || reason == "consent" || reason == "note") {
					d, err := decodeEditionReuse(j.DraftEditionReuse)
					if err != nil {
						t.Fatal(err)
					}
					if reason == "occurrence" {
						d.Occurrence = track
					}
					if reason == "consent" {
						d.ConsentAt = time.Time{}
					}
					if reason == "note" {
						d.Applicability = note
					}
					j.DraftEditionReuse, _ = json.Marshal(d)
				}
				// For saved-draft conflicts, update the actual durable job without normalizing it.
				if err = s.save(&j); err != nil {
					t.Fatal(err)
				}
				rev = j.Revision
				if reason == "revision" {
					rev--
				}
				if stage == "save" {
					p, err = s.EditionReuse(j.ID)
					if err != nil {
						t.Fatal(err)
					}
				}
				before, files := initialRawState(t, s), recoveryFiles(t, s)
				if stage == "save" {
					err = s.SaveEditionReuse(j.ID, rev, j.SourceHash, p.Token, track, note, consent)
				} else if stage == "ordinary" {
					err = s.Approve(j.ID, rev, shownMetadata(j), "Separate recording/performance", false, false, false, true, j.Profile)
				} else {
					err = s.PrepareInitial(j.ID, rev, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				}
				if reason == "nonwinning-identity" && stage == "save" { // Independent invalid identity must not gain authority from this save either.
					if err == nil {
						t.Fatal("invalid selected occurrence was ignored")
					}
				} else if err == nil {
					t.Fatal("recipient conflict accepted")
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("recipient refusal changed state")
				}
			})
		}
	}
}

func TestEditionReuseInvalidAndDiscard(t *testing.T) {
	for _, raw := range []string{"null", "{}", "[]", `{"Unknown":true}`, `{"ConsentAt":null,"ConsentAt":null}`, `{"padding":"` + strings.Repeat("x", maxRecordingObservationBytes) + `"}`} {
		t.Run(fmt.Sprint(len(raw))+raw[:min(len(raw), 15)], func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			_, j := editionFixture(t, s)
			j.DraftEditionReuse = json.RawMessage(raw)
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			for _, initial := range []bool{false, true} {
				var err error
				if initial {
					err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
				} else {
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Manual recording/performance", false, false, false, true, j.Profile)
				}
				if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("malformed raw draft disappeared", err)
				}
			}
			if err := s.DiscardEditionReuse(j.ID, j.Revision, j.SourceHash, j.EditionReuseDiscardToken(), false); err == nil {
				t.Fatal("discard borrowed consent")
			}
			if err := s.DiscardEditionReuse(j.ID, j.Revision, j.SourceHash, j.EditionReuseDiscardToken(), true); err != nil {
				t.Fatal(err)
			}
			if len(jobAt(t, s, j.Source).DraftEditionReuse) != 0 {
				t.Fatal("explicit discard failed")
			}
		})
	}
}

func TestEditionReuseAtomicAndCapacity(t *testing.T) {
	for _, stage := range []string{"draft", "ordinary", "initial"} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(stage+"/"+table, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := editionFixture(t, s)
				p, err := s.EditionReuse(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				var number int64
				if stage != "draft" {
					j = chooseEdition(t, s, j)
				}
				if stage == "initial" {
					j = prepareInitial(t, s, j, initialInput(j))
					number, err = s.PreviewInitial(revisions(j))
					if err != nil {
						t.Fatal(err)
					}
				}
				op, condition := "UPDATE", fmt.Sprintf("NEW.id=%d", j.ID)
				if table == "history" {
					op = "INSERT"
					condition = fmt.Sprintf("NEW.job=%d", j.ID)
				}
				if _, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_edition BEFORE %s ON %s WHEN %s BEGIN SELECT RAISE(ABORT,'edition write failure'); END", op, table, condition)); err != nil {
					t.Fatal(err)
				}
				before, files := initialRawState(t, s), recoveryFiles(t, s)
				switch stage {
				case "draft":
					err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, p.Positions[1].ReleaseTrack, "Independent applicability", true)
				case "ordinary":
					err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent recording/performance", false, false, false, true, j.Profile)
				case "initial":
					err = s.ApplyInitial(number, true)
				}
				if err == nil || !strings.Contains(err.Error(), "edition write failure") || !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || len(s.queued) != 0 {
					t.Fatal("write failure partially promoted or queued", err)
				}
			})
		}
	}
	for _, kind := range []string{"authority", "job", "projected", "initial-total"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			peer, j := editionFixture(t, s)
			switch kind {
			case "authority":
				raw, _ := json.Marshal(peer.AcceptedRecordingIdentity)
				peer.AcceptedRecordingIdentity.Inspection.Preview.Title = strings.Repeat("x", maxRecordingObservationBytes-len(raw)-200)
				bindArrivalPeer(t, &peer)
				if err := s.save(&peer); err != nil {
					t.Fatal(err)
				}
			case "job":
				j.Proposed.Tags["LARGE"] = []string{strings.Repeat("x", MaxInitialRecordBytes)}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			case "projected":
				j.Proposed.Tags["LARGE"] = []string{strings.Repeat("x", MaxInitialRecordBytes-3000)}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
			case "initial-total":
				j = chooseEdition(t, s, j)
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.Proposed.Tags.LARGE',json_array(?)) WHERE id=?", strings.Repeat("x", MaxInitialJobBytes), peer.ID); err != nil {
					t.Fatal(err)
				}
			}
			before := initialRawState(t, s)
			p, err := s.EditionReuse(j.ID)
			if kind == "job" {
				if err != ErrEditionRecipientCapacity || !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("oversized current job must fail before preview decoding", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if kind == "initial-total" {
				err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
			} else {
				err = s.SaveEditionReuse(j.ID, j.Revision, j.SourceHash, p.Token, "00000002-0000-4000-8000-000000000000", "Independent source applicability", true)
			}
			if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("capacity failure lost previous state", err)
			}
		})
	}
}

func TestEditionReuseLifecycle(t *testing.T) {
	for _, event := range []string{"restart", "skip", "leave", "source", "different", "link-cancel", "upgrade", "transitive"} {
		t.Run(event, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			peer, j := editionFixture(t, s)
			j = chooseEdition(t, s, j)
			saved := append([]byte(nil), j.DraftEditionReuse...)
			switch event {
			case "restart":
				s.Close()
				s = reopen()
				if !reflect.DeepEqual(saved, []byte(jobAt(t, s, j.Source).DraftEditionReuse)) {
					t.Fatal("restart lost exact draft")
				}
			case "skip":
				if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
					t.Fatal(err)
				}
				if len(jobAt(t, s, j.Source).DraftEditionReuse) > 0 {
					t.Fatal("skip kept actionable draft")
				}
			case "leave":
				if err := s.Leave(j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
				if len(jobAt(t, s, j.Source).DraftEditionReuse) > 0 {
					t.Fatal("leave kept actionable draft")
				}
			case "source":
				// Use the actual shared discovery state transition, with synthetic bytes.
				media, err := os.ReadFile(source(t, s, "flac"))
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(s.InputPath, j.Source), media, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				got := jobAt(t, s, j.Source)
				if len(got.DraftEditionReuse) > 0 || got.Release != nil {
					t.Fatal("new source rebound draft or membership")
				}
			case "different", "upgrade", "transitive":
				j = identityApprove(t, s, j, false)
				accepted := j.AcceptedEditionReuse
				if event == "transitive" {
					peer.Release = nil
					if err := s.save(&peer); err != nil {
						t.Fatal(err)
					}
					j.State = "published"
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
					new := identityApprovalReview(t, s, "later.flac", mbReleaseID, 3)
					new.RecordingSearch = nil
					new.Release = j.Release
					if err := s.save(&new); err != nil {
						t.Fatal(err)
					}
					p, err := s.EditionReuse(new.ID)
					if err != nil || p.Token != "" || !strings.Contains(p.Problem, "no independently eligible") {
						t.Fatal("edition-only record lent recording supplier authority", err, p.Problem)
					}
					return
				}
				j.State = "review"
				j.SourceHash = "new-version"
				j.Duration = 2
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("new version"), 0600); err != nil {
					t.Fatal(err)
				}
				j.SourceHash = digestText("new version")
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				if event == "different" {
					if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording and edition evidence"); err != nil {
						t.Fatal(err)
					}
					j = jobAt(t, s, j.Source)
					if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Different recording/performance", false, false, false, true, j.Profile); err != nil {
						t.Fatal(err)
					}
					if got := jobAt(t, s, j.Source); got.AcceptedEditionReuse != nil || !reflect.DeepEqual(got.RetiredEditionReuse, accepted) {
						t.Fatal("different identity inherited authority or lost historical edition evidence")
					}
				} else {
					if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent same recording and edition", true, false, false, true, j.Profile); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(jobAt(t, s, j.Source).AcceptedEditionReuse, accepted) {
						t.Fatal("same identity resealed historical evidence")
					}
				}
			case "link-cancel":
				// A member cannot link. Exercise exact restoration of a retired/stale prior
				// draft through the existing cancellation snapshot, without granting authority.
				j.Release = nil
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				peer.Release = nil
				if err := s.save(&peer); err != nil {
					t.Fatal(err)
				}
				if err := s.Link(j.ID, j.Revision, peer.ID, peer.Revision, "Independent same recording and edition"); err != nil {
					t.Fatal(err)
				}
				linked := jobAt(t, s, j.Source)
				old := jobAt(t, s, peer.Source)
				if len(linked.DraftEditionReuse) > 0 || !reflect.DeepEqual(linked.LinkPrior.Review.DraftEditionReuse, json.RawMessage(saved)) {
					t.Fatal("link rebound or lost prior draft")
				}
				if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(jobAt(t, s, j.Source).DraftEditionReuse, json.RawMessage(saved)) {
					t.Fatal("cancellation failed exact restoration")
				}
			}
		})
	}
}
