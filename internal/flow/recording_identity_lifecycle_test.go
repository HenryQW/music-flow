package flow

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

// Attach a hand-written saved observation to a separately generated media job.
func identityMedia(t *testing.T, s *Store) (Job, string) {
	t.Helper()
	src := source(t, s, "flac")
	tags := metadata().Tags
	tags["DISCNUMBER"], tags["TRACKNUMBER"] = []string{"1/1"}, []string{"1/3"}
	if err := taglib.WriteTags(src, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	fixture := identityApprovalReview(t, s, "fixture/observation.flac", mbReleaseID, 1)
	j.RecordingSearch = fixture.RecordingSearch
	p := j.RecordingSearch
	p.Source, p.SourceHash = j.Source, j.SourceHash
	p.Selected.Source, p.Selected.SourceHash = j.Source, j.SourceHash
	p.Selected.ListToken = p.ResultToken()
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return saveApprovalIdentity(t, s, j), src
}

func TestRecordingIdentityApprovedLifecycle(t *testing.T) {
	for _, different := range []string{"same", "different-manual", "different-draft"} {
		t.Run(different, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, src := identityMedia(t, s)
			original := j.SourceHash
			j = identityApprove(t, s, j, false)
			accepted := j.AcceptedRecordingIdentity
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
			out, err := readMetadata(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil {
				t.Fatal(err)
			}
			for k := range out.Tags {
				if _, ok := identifierFamily(k); ok {
					t.Fatal("identity generated ID tag", k)
				}
			}
			if h, err := fileHash(src); err != nil || h != original {
				t.Fatal("publication changed source")
			}
			if err = s.Action(j.ID, j.Revision, "rebuild"); err != nil {
				t.Fatal(err)
			}
			if !initialEqual(accepted, jobAt(t, s, j.Source).AcceptedRecordingIdentity) {
				t.Fatal("rebuild changed evidence")
			}
			if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
				t.Fatal(ran, err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
			priorOutput := j.Owned
			tags := metadata().Tags
			tags["DISCNUMBER"], tags["TRACKNUMBER"] = []string{"1/1"}, []string{"1/3"}
			tags["COMMENT"] = []string{"Changed synthetic source version"}
			if err = taglib.WriteTags(src, tags, taglib.Clear); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.State != "review" || j.RecordingSearch != nil || !initialEqual(accepted, j.AcceptedRecordingIdentity) || j.SourceHash == original {
				t.Fatal("scan transferred identity evidence source or lost approval")
			}
			if different != "same" {
				if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent changed recording/edition decision"); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if !initialEqual(accepted, j.AcceptedRecordingIdentity) {
					t.Fatal("earlier output identity disappeared before approval")
				}
				if different == "different-draft" {
					fixture := identityApprovalReview(t, s, "new-fixture/observation.flac", mbOther, 1)
					j.RecordingSearch = fixture.RecordingSearch
					p := j.RecordingSearch
					p.Source, p.SourceHash = j.Source, j.SourceHash
					p.Selected.Source, p.Selected.SourceHash = j.Source, j.SourceHash
					p.Selected.ListToken = p.ResultToken()
					if err = s.save(&j); err != nil {
						t.Fatal(err)
					}
					j = saveApprovalIdentity(t, s, j)
				}
			}
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate current-source approval", true, false, false, false, j.Profile); err == nil {
				t.Fatal("old accepted evidence supplied completed-import consent")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("missing completed-import consent changed state")
			}
			if err = s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate current-source approval", true, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err = checkOwned(s.output, priorOutput); err != nil {
				t.Fatal("old output changed before validated replacement", err)
			}
			switch different {
			case "same":
				if !initialEqual(accepted, j.AcceptedRecordingIdentity) || j.AcceptedRecordingIdentity.Binding.SourceHash != original {
					t.Fatal("upgrade rewrote original evidence source")
				}
			case "different-manual":
				if j.AcceptedRecordingIdentity != nil {
					t.Fatal("different manual identity inherited old authority")
				}
			case "different-draft":
				if j.AcceptedRecordingIdentity == nil || j.AcceptedRecordingIdentity.Binding.Release != mbOther || j.AcceptedRecordingIdentity.Binding.SourceHash != j.SourceHash {
					t.Fatal("different identity did not promote only its new evidence")
				}
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("approval changed source or old output")
			}
		})
	}
}

func TestRecordingIdentityLinkAndCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	old := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "old.flac", mbReleaseID, 1)), false)
	old.State = "published"
	old.PublishedStem = "library/old"
	if err := s.output.WriteFile("library/old.m4a", []byte("old validated synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	old.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("old validated synthetic output")}}
	old.Release = &Membership{ID: 1, Note: "Separate association"}
	if err := s.save(&old); err != nil {
		t.Fatal(err)
	}
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "new.flac", mbOther, 3))
	prior := j.RecordingSearch
	files := recoveryFiles(t, s)
	for _, cancel := range []bool{true, false} {
		if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Independent same recording and exact edition link decision"); err != nil {
			t.Fatal(err)
		}
		linked, replaced, blocked, err := s.LinkCancellation(j.ID)
		if err != nil || blocked != nil || !initialEqual(linked.AcceptedRecordingIdentity, old.AcceptedRecordingIdentity) || linked.ApprovedSourceHash == linked.SourceHash || !initialEqual(linked.LinkPrior.Review.RecordingSearch, prior) {
			t.Fatal("link lost old identity or granted source approval", err, blocked)
		}
		if cancel {
			// Another approved member now contradicts the original edition. Cancelling
			// must not restore an inconsistent release, even with outgoing IDs omitted.
			peer := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "peer.flac", mbOther, 3)), false)
			peer.Release = linked.Release
			peer.State = "published"
			if err = s.save(&peer); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err == nil {
				t.Fatal("cancellation restored conflicting accepted edition")
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("cancel conflict changed jobs")
			}
			peer.Release = nil
			if err = s.save(&peer); err != nil {
				t.Fatal(err)
			}
			if err = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
				t.Fatal(err)
			}
			j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
			if j.AcceptedRecordingIdentity != nil || !initialEqual(prior, j.RecordingSearch) {
				t.Fatal("cancellation failed exact draft restoration")
			}
			files = recoveryFiles(t, s) // Include the separately created peer fixture.
		} else {
			if err = s.Approve(linked.ID, linked.Revision, shownMetadata(linked), "Separate source approval", true, false, false, false, linked.Profile); err == nil {
				t.Fatal("link inherited completed-import consent")
			}
			if err = s.Approve(linked.ID, linked.Revision, shownMetadata(linked), "Separate source approval", true, false, false, true, linked.Profile); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if !initialEqual(got.AcceptedRecordingIdentity, old.AcceptedRecordingIdentity) || got.AcceptedRecordingIdentity.Binding.Source != "old.flac" || got.ApprovedSourceHash != got.SourceHash {
				t.Fatal("link approval rebound historical evidence")
			}
		}
		if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
			t.Fatal("link/cancellation/approval changed bytes")
		}
	}
}

func TestRecordingIdentityIdentifierAndCorrectionChecks(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1)), false)
	b := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbReleaseID, 3)), false)
	for _, j := range []*Job{&a, &b} {
		j.State = "published"
		for _, key := range []string{"MUSICBRAINZ_ALBUMID", "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ_TRACKID"} {
			j.Approved.Tags[key] = []string{mbOther}
		}
		if err := s.save(j); err != nil {
			t.Fatal(err)
		}
	}
	before := initialRawState(t, s)
	for _, key := range []string{"MUSICBRAINZ_ALBUMID", "MUSICBRAINZ_RELEASETRACKID", "MUSICBRAINZ_TRACKID"} {
		if err := s.VerifyIdentifiers(a.ID, a.Revision, map[string]Verification{key: {Evidence: "Separate wrong identifier verification"}}, nil); err == nil {
			t.Fatal("identifier decision overrode accepted identity without membership", key)
		}
		if !reflect.DeepEqual(before, initialRawState(t, s)) {
			t.Fatal("bad identifier decision changed state")
		}
	}
	if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Same edition membership"); err != nil {
		t.Fatal(err)
	}
	a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
	// Corrupt a separate approved member as if earlier data were inconsistent.
	// The correction must retain identity checks instead of repairing it silently.
	b.AcceptedRecordingIdentity = nil
	b.Approved.Verified = map[string]Verification{"MUSICBRAINZ_ALBUMID": {Values: []string{mbOther}, Evidence: "Earlier conflicting verified edition"}}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	tags := map[string][]string{"ALBUM": {"Corrected album"}, "ALBUMARTIST": a.Approved.Tags["ALBUMARTIST"]}
	if err := s.PreviewCorrection(a.Release.ID, tags); err != nil {
		t.Fatal(err)
	}
	c, err := s.Correction(a.Release.ID)
	if err != nil {
		t.Fatal(err)
	}
	before = initialRawState(t, s)
	if err = s.ApplyCorrection(a.Release.ID, c.Preview.Number, tags, "Separate original-credit correction"); err == nil {
		t.Fatal("release correction lost identity consistency")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("conflicting correction partially saved")
	}
}

func TestRecordingIdentityPromotionCapacity(t *testing.T) {
	for _, bound := range []string{"record", "aggregate", "preview", "snapshot"} {
		t.Run(bound, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1))
			j = prepareInitial(t, s, j, initialInput(j))
			jobs, err := s.initialJobs()
			if err != nil {
				t.Fatal(err)
			}
			composers, err := s.initialComposers(jobs, revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			rows, err := s.initialCandidates(jobs, revisions(j), composers)
			if err != nil {
				t.Fatal(err)
			}
			// The final full identity, not only its hash, must count in every projection.
			a := rows[0].After.AcceptedRecordingIdentity
			if a == nil || !reflect.DeepEqual(a.Inspection, j.RecordingObservation().Inspection) {
				t.Fatal("capacity proposal dropped complete evidence")
			}
			switch bound {
			case "snapshot":
				// Keep the job below its bound while making the full accepted observation
				// exceed its independent retained-path limit. Never truncate the notes.
				a.Inspection.Preview.Title = strings.Repeat("x", maxRecordingObservationBytes)
				if err = checkRecordingObservationSize(rows[0].After); err == nil {
					t.Fatal("oversized complete accepted snapshot admitted")
				}
				return
			case "record":
				final := initialApprovals(rows, 1)[0]
				raw, _ := json.Marshal(jobForSave(*final))
				// Complete-review input duplicates tags while saved approval copies them.
				// Use a retained evidence field so both current and final sizes grow once.
				current, _ := json.Marshal(j)
				n := MaxInitialRecordBytes - min(len(raw), len(current)) + 1
				j.RefreshNote = strings.Repeat("x", n)
				initialRawSave(t, s, j)
			case "aggregate":
				var size int
				if err = s.db.QueryRow("SELECT sum(length(CAST(body AS BLOB))) FROM jobs").Scan(&size); err != nil {
					t.Fatal(err)
				}
				initialFillRaw(t, s, MaxInitialJobBytes-size+1)
			case "preview":
				// Retain a complete snapshot repeatedly within a bounded encoder probe.
				// Distinct records are covered by normal admission; this checks its bytes.
				rows[0].Before.RefreshNote = strings.Repeat("retained review evidence ", 1500)
				p := InitialPreview{Members: rows}
				bytes, _ := json.Marshal(rows[0])
				count := MaxInitialPreviewBytes/len(bytes) + 1
				if count > MaxInitialTracks {
					t.Fatal("fixture too small for bounded preview probe")
				}
				for len(p.Members) < count {
					p.Members = append(p.Members, rows[0])
				}
				if _, err = encodeInitial(p); err == nil {
					t.Fatal("complete snapshot bypassed preview bound")
				}
				return
			}
			before := initialRawState(t, s)
			if _, err = s.PreviewInitial(revisions(j)); err == nil || !strings.Contains(err.Error(), "capacity") {
				t.Fatal("identity bytes bypassed capacity", err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("capacity refusal changed durable state")
			}
		})
	}
}

func TestRecordingIdentityFailedOutputIntegrity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1))
	if err := s.output.WriteFile("library/old.m4a", []byte("old synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("old synthetic output")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	j = identityApprove(t, s, j, false)
	accepted := j.AcceptedRecordingIdentity
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State == "published" || !initialEqual(accepted, j.AcceptedRecordingIdentity) {
		t.Fatal("invalid audio published or failure lost identity")
	}
	for path, before := range files {
		after := recoveryFiles(t, s)[path]
		if !reflect.DeepEqual(before, after) {
			t.Fatal("failed audio replaced source or previous output", path)
		}
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		t.Fatal("failure changed owned output", err)
	}
	if !strings.Contains(j.Message, "Audio preparation") {
		t.Fatal(fmt.Sprint("wrong failure: ", j.Message))
	}
}

// A matching accepted recording cannot authorize an unverified staged tag.
func TestRecordingIdentityStagedIntegrity(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, src := identityMedia(t, s)
	if err := s.output.WriteFile("library/old.m4a", []byte("earlier output bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	j.Owned = []OwnedFile{{Path: "library/old.m4a", Hash: digestText("earlier output bytes")}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	files := recoveryFiles(t, s)
	j = identityApprove(t, s, j, false)
	accepted := j.AcceptedRecordingIdentity
	previous := inspectStaged
	inspectStaged = func(path string) (Metadata, error) {
		m, err := readMetadata(path)
		if err == nil {
			m.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording}
		}
		return m, err
	}
	defer func() { inspectStaged = previous }()
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal(ran, err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "held" || j.Pending == nil || !initialEqual(accepted, j.AcceptedRecordingIdentity) || len(j.Approved.Verified) != 0 {
		t.Fatal("accepted identity bypassed failed outgoing-tag integrity", j.State, j.Message)
	}
	after := recoveryFiles(t, s)
	for path, before := range files {
		if !reflect.DeepEqual(before, after[path]) {
			t.Fatal("integrity hold changed source or previous output", path)
		}
	}
	if h, err := fileHash(src); err != nil || h != j.SourceHash {
		t.Fatal("integrity hold changed source bytes")
	}
}
