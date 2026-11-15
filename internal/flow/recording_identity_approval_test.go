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
)

// Seed saved observations with synthetic bytes and a hand-written wire fixture.
// Approval never calls a provider, including the fake transport installed here.
func identityApprovalReview(t *testing.T, s *Store, path, release string, pos int) Job {
	t.Helper()
	bytes := []byte("synthetic source: " + path)
	if err := os.MkdirAll(filepath.Dir(filepath.Join(s.InputPath, path)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.InputPath, path), bytes, 0600); err != nil {
		t.Fatal(err)
	}
	j := Job{Source: path, SourceHash: digestText(string(bytes)), State: "review", Duration: 1, Proposed: metadata()}
	j.Proposed.Tags["DISCNUMBER"] = []string{"1/1"}
	j.Proposed.Tags["TRACKNUMBER"] = []string{fmt.Sprintf("%d/3", pos)}
	var r mbRelease
	if err := json.Unmarshal([]byte(strings.ReplaceAll(recordingInspectionLayout(3, "Observed <position>"), mbReleaseID, release)), &r); err != nil {
		t.Fatal(err)
	}
	layout, err := r.fullLayout(release)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 123456789, time.UTC)
	resultMillis := int64(1000)
	result := RecordingSearchResult{ID: layout.Positions[pos-1].Recording, Title: "Exact <selected> recording", Artist: "Observed artist, not credit authority", Millis: &resultMillis}
	j.RecordingSearch = &RecordingSearch{Source: path, SourceHash: j.SourceHash, ResultAt: at, ResultRevision: 1, Results: []RecordingSearchResult{result}}
	millis := map[string]int64{}
	for _, p := range layout.Positions {
		millis[p.ReleaseTrack] = 1000
	}
	j.RecordingSearch.Selected = &RecordingObservation{Source: path, SourceHash: j.SourceHash, ListToken: j.RecordingSearch.ResultToken(), Result: result, Revision: 1, At: at,
		Inspection: RecordingInspection{Number: 1, Release: release, Status: "observed", AttemptedAt: at, Preview: &RecordingReleaseObservation{Number: 1, Title: "Exact observed edition", Layout: layout, At: at, Millis: millis}}}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		t.Error("approval called a provider")
		return nil, fmt.Errorf("provider forbidden")
	})
	return jobAt(t, s, path)
}

func saveApprovalIdentity(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	n, _, _ := position(j.Shown("TRACKNUMBER"))
	track := j.RecordingObservation().Inspection.Preview.Layout.Positions[n-1].ReleaseTrack
	if _, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, form(j), true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func identityApprove(t *testing.T, s *Store, j Job, initial bool) Job {
	t.Helper()
	if initial {
		j = prepareInitial(t, s, j, initialInput(j))
		number, err := s.PreviewInitial(revisions(j))
		if err != nil {
			t.Fatal(err)
		}
		if err = s.ApplyInitial(number, true); err != nil {
			t.Fatal(err)
		}
	} else if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate processing identity review", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestRecordingIdentityApprovalPromotion(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1))
			before := j
			files := recoveryFiles(t, s)
			if initial {
				j = prepareInitial(t, s, j, initialInput(j))
				number, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				p, err := s.initialPreview()
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(p.Members[0].After.AcceptedRecordingIdentity.RecordingIdentityDraft, *before.RecordingIdentityDraft()) || !strings.Contains(p.Members[0].Evidence(), "proposed accepted recording identity") {
					t.Fatal("frozen snapshot lost prior consent or identity")
				}
				if err = s.ApplyInitial(number, true); err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, true); err == nil {
					t.Fatal("replayed preview")
				}
				j = jobAt(t, s, j.Source)
			} else {
				j = identityApprove(t, s, j, false)
			}
			a := j.AcceptedRecordingIdentity
			if a == nil || !reflect.DeepEqual(a.RecordingIdentityDraft, *before.RecordingIdentityDraft()) || !reflect.DeepEqual(a.Result, before.RecordingObservation().Result) || !reflect.DeepEqual(a.Inspection, before.RecordingObservation().Inspection) || a.Revision != before.RecordingObservation().Revision {
				t.Fatal("promotion lost complete original evidence")
			}
			if j.RecordingSearch != nil || j.State != "queued" || j.Pending != nil || j.ApprovedSourceHash != before.SourceHash || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("approval changed files, lost retirement or queue")
			}
			for k := range j.Approved.Published() {
				if _, ok := identifierFamily(k); ok {
					t.Fatal("generated outgoing identifier", k)
				}
			}
			if len(j.Approved.Verified) != 0 || j.Title != nil || j.ITunesArtist != nil || j.Roles != nil || j.Work != nil || j.Classical != nil || j.Release != nil || j.FieldSources["TITLE"] != "imported" {
				t.Fatal("identity granted field authority")
			}
			s.Close()
			s = reopen()
			if !initialEqual(j, jobAt(t, s, j.Source)) {
				t.Fatal("restart lost approval evidence")
			}
		})
	}
}

func TestRecordingIdentityApprovalRefusals(t *testing.T) {
	for _, reason := range []string{"recording-consent", "edition-consent", "note", "binding", "selection", "inspection", "duration", "source-binding", "bytes", "revision", "position", "total", "verified-release", "verified-track", "verified-recording", "MusicBrainz", "fingerprint", "import", "profile", "core", "owned"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1))
			m := shownMetadata(j)
			complete, profile, rev := true, j.Profile, j.Revision
			switch reason {
			case "recording-consent":
				j.RecordingIdentityDraft().RecordingAt = time.Time{}
			case "edition-consent":
				j.RecordingIdentityDraft().EditionAt = time.Time{}
			case "note":
				j.RecordingIdentityDraft().InventoryNote = " "
			case "binding":
				j.RecordingIdentityDraft().Binding.Observation = strings.Repeat("0", 64)
			case "selection":
				j.RecordingSearch.Selected.Result.Title = "Changed selection"
			case "inspection":
				j.RecordingSearch.Selected.Inspection.Preview.Layout.Positions[2].Title = "Changed complete observation"
			case "duration":
				j.RecordingSearch.Selected.Inspection.Preview.Millis[j.RecordingIdentityDraft().Binding.ReleaseTrack] = 4001
			case "source-binding":
				j.RecordingSearch.Selected.SourceHash = "other"
			case "bytes":
				if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed unscanned bytes"), 0600); err != nil {
					t.Fatal(err)
				}
			case "position":
				m.Tags["TRACKNUMBER"] = []string{"2/3"}
			case "total":
				m.Tags["DISCNUMBER"] = []string{"1/2"}
			case "verified-release", "verified-track", "verified-recording":
				key := map[string]string{"verified-release": "MUSICBRAINZ_ALBUMID", "verified-track": "MUSICBRAINZ_RELEASETRACKID", "verified-recording": "MUSICBRAINZ_TRACKID"}[reason]
				j.Proposed.Tags[key] = []string{mbOther}
				m.Tags[key] = []string{mbOther}
				m.Verified = map[string]Verification{key: {Values: []string{mbOther}, Evidence: "Independent tag decision cannot overrule exact identity"}}
			case "MusicBrainz":
				j.MusicBrainz = &Evidence{Identifiers: Identifiers{Release: mbOther}, SourceHash: j.SourceHash, At: time.Now().UTC()}
			case "fingerprint":
				j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC(), Results: []Match{{Recordings: []string{mbOther}}}}
			case "import":
				complete = false
			case "profile":
				profile = len(Profiles)
			case "core":
				m.Tags["ALBUM"] = nil
			case "owned":
				if err := s.output.WriteFile("prior.m4a", []byte("external output"), 0600); err != nil {
					t.Fatal(err)
				}
				j.Owned = []OwnedFile{{Path: "prior.m4a", Hash: digestText("old output")}}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			rev = j.Revision
			if reason == "revision" {
				rev--
			}
			before := initialRawState(t, s)
			files := recoveryFiles(t, s)
			for _, initial := range []bool{false, true} {
				var err error
				if initial {
					err = s.PrepareInitial(j.ID, rev, j.SourceHash, s.Settings().Priority, ApprovalInput{Metadata: m, Note: "Separate approval note", ImportComplete: complete, Profile: profile}, true)
				} else {
					err = s.Approve(j.ID, rev, m, "Separate approval note", false, false, false, complete, profile)
				}
				if err == nil {
					t.Fatal("invalid saved draft disappeared or bypassed gate", initial)
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) || len(s.queued) != 0 || jobAt(t, s, j.Source).RecordingIdentityDraft() == nil {
					t.Fatal("refusal lost evidence or changed state")
				}
			}
		})
	}
}

func TestRecordingIdentityApprovalDuration(t *testing.T) {
	for _, millis := range []int64{4000, 4001} {
		t.Run(fmt.Sprint(millis), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1)
			track := j.RecordingIdentityPositions()[0].ReleaseTrack
			j.RecordingSearch.Selected.Inspection.Preview.Millis[track] = millis
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			_, err := s.SetRecordingIdentityDraft(j.ID, j.Revision, j.RecordingIdentityToken(), track, nil, true, recordingIdentityNote, recordingEditionReference, recordingInventoryNote, true, true, false)
			if millis == 4001 {
				if err == nil {
					t.Fatal("one millisecond outside accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j = identityApprove(t, s, jobAt(t, s, j.Source), false)
			if j.AcceptedRecordingIdentity.Binding.TrackMillis != 4000 {
				t.Fatal("duration lost")
			}
		})
	}
}

func TestRecordingIdentityApprovalAtomic(t *testing.T) {
	for _, initial := range []bool{false, true} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(fmt.Sprintf("%t/%s", initial, table), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				a := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1))
				b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbReleaseID, 3))
				var number int64
				if initial {
					a = prepareInitial(t, s, a, initialInput(a))
					b = prepareInitial(t, s, b, initialInput(b))
					var err error
					number, err = s.PreviewInitial(revisions(a, b))
					if err != nil {
						t.Fatal(err)
					}
				}
				op, condition := "UPDATE", fmt.Sprintf("NEW.id=%d", a.ID)
				if table == "history" {
					op = "INSERT"
					condition = fmt.Sprintf("NEW.job=%d", a.ID)
				} // a is written last in descending selection order.
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_promotion BEFORE %s ON %s WHEN %s BEGIN SELECT RAISE(ABORT,'last promotion write'); END", op, table, condition)); err != nil {
					t.Fatal(err)
				}
				before, files := initialRawState(t, s), recoveryFiles(t, s)
				var err error
				if initial {
					err = s.ApplyInitial(number, true)
				} else {
					err = s.Approve(a.ID, a.Revision, shownMetadata(a), "Separate processing identity", false, false, false, true, a.Profile)
				}
				if err == nil || !strings.Contains(err.Error(), "last promotion write") || !reflect.DeepEqual(before, initialRawState(t, s)) || len(s.queued) != 0 || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("partial promotion, queue, preview or History", err)
				}
			})
		}
	}
}

func TestRecordingIdentityInitialStaleAndFolder(t *testing.T) {
	for _, reason := range []string{"membership", "source", "identity", "preview", "folder"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1))
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbReleaseID, 3))
			if reason == "membership" {
				if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Separate exact membership"); err != nil {
					t.Fatal(err)
				}
				a = jobAt(t, s, a.Source)
				b = jobAt(t, s, b.Source)
			}
			a = prepareInitial(t, s, a, initialInput(a))
			b = prepareInitial(t, s, b, initialInput(b))
			n, err := s.PreviewInitial(revisions(a, b))
			if err != nil {
				t.Fatal(err)
			}
			switch reason {
			case "membership":
				if err = s.Leave(b.ID, b.Revision); err != nil {
					t.Fatal(err)
				}
			case "source":
				err = os.WriteFile(filepath.Join(s.InputPath, b.Source), []byte("changed source bytes"), 0600)
			case "identity":
				_, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.RecordingSearch.Selected.IdentityDraft.InventoryNote','changed independent decision') WHERE id=?", b.ID)
			case "preview":
				_, err = s.db.Exec("UPDATE initial_previews SET body=json_set(body,'$.Members[0].After.AcceptedRecordingIdentity.InventoryNote','changed frozen proposal') WHERE id=?", n)
			case "folder":
				c := identityApprovalReview(t, s, "later.flac", mbReleaseID, 2)
				c.Proposed.Tags["ALBUM"] = []string{"Other album"}
				if err = s.save(&c); err == nil {
					c = identityApprove(t, s, c, false)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if err = s.ApplyInitial(n, true); err == nil {
				t.Fatal("stale initial accepted", reason)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("stale initial changed state")
			}
		})
	}
	// A conflict within the selection must also block it. Before remains fresh:
	// After alone would falsely exempt each unchanged proposed album value.
	s, _ := testStore(t)
	defer s.Close()
	a := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1))
	b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbReleaseID, 3))
	b.Proposed.Tags["ALBUM"] = []string{"Other album"}
	if err := s.save(&b); err != nil {
		t.Fatal(err)
	}
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	before := initialRawState(t, s)
	if _, err := s.PreviewInitial(revisions(a, b)); err == nil || !strings.Contains(err.Error(), "ALBUM must agree") {
		t.Fatal("fresh folder guard lost", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("conflicting preview changed state")
	}
}

func TestRecordingIdentityReleaseAuthority(t *testing.T) {
	for _, reason := range []string{"different-release", "duplicate-track", "same-recording", "self-channels", "inventory", "missing-totals", "peer-recording", "unapproved"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1)), false)
			release, pos := mbReleaseID, 3
			if reason == "different-release" || reason == "unapproved" {
				release = mbOther
			}
			if reason == "duplicate-track" {
				pos = 1
			}
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", release, pos))
			a.State = "published"
			if reason != "unapproved" {
				b = identityApprove(t, s, b, false)
				b.State = "published"
			}
			switch reason {
			case "self-channels":
				for _, j := range []*Job{&a, &b} {
					j.Approved.Verified = map[string]Verification{}
					for k, v := range map[string]string{"MUSICBRAINZ_ALBUMID": j.AcceptedRecordingIdentity.Binding.Release, "MUSICBRAINZ_RELEASETRACKID": j.AcceptedRecordingIdentity.Binding.ReleaseTrack, "MUSICBRAINZ_TRACKID": j.AcceptedRecordingIdentity.Binding.Recording} {
						j.Approved.Tags[k] = []string{v}
						j.Approved.Verified[k] = Verification{Values: []string{v}, Evidence: "Separate identifier decision"}
					}
				}
			case "inventory":
				b.AcceptedRecordingIdentity.Inspection.Preview.Layout.Positions[1].Recording = mbRecording
				p := b.AcceptedRecordingIdentity
				obs := RecordingObservation{Source: p.Binding.Source, SourceHash: p.Binding.SourceHash, ListToken: p.Binding.ListToken, Result: p.Result, Revision: p.Revision, At: p.Binding.SelectedAt, Inspection: p.Inspection}
				p.Binding.Observation = recordingIdentityObservationToken(obs, p.Binding.SourceSeconds)
			case "missing-totals":
				b.AcceptedRecordingIdentity = nil
				b.Approved.Tags["DISCNUMBER"] = []string{"1"}
				b.Approved.Tags["TRACKNUMBER"] = []string{"4"}
			case "peer-recording":
				b.AcceptedRecordingIdentity = nil
				b.Approved.Tags["MUSICBRAINZ_TRACKID"] = []string{mbOther}
				b.Approved.Verified = map[string]Verification{"MUSICBRAINZ_TRACKID": {Values: []string{mbOther}, Evidence: "Separate mismatched recording"}}
			}
			if err := s.save(&a, &b); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Independent association evidence")
			want := reason == "same-recording" || reason == "self-channels" || reason == "unapproved"
			if (err == nil) != want {
				t.Fatal("wrong release identity consistency", err)
			}
			if !want && !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("conflict changed association")
			}
		})
	}
}

func TestRecordingIdentityInitialReleaseConflict(t *testing.T) {
	for _, reason := range []string{"edition", "duplicate", "same-recording"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1))
			release, pos := mbReleaseID, 3
			if reason == "edition" {
				release = mbOther
			}
			if reason == "duplicate" {
				pos = 1
			}
			b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", release, pos))
			if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Separate membership decision"); err != nil {
				t.Fatal(err)
			}
			a = jobAt(t, s, a.Source)
			b = jobAt(t, s, b.Source)
			a = prepareInitial(t, s, a, initialInput(a))
			b = prepareInitial(t, s, b, initialInput(b))
			before := initialRawState(t, s)
			n, err := s.PreviewInitial(revisions(a, b))
			if reason == "same-recording" {
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(n, true); err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("conflicting prospective release identities accepted", err)
			}
		})
	}
}

func TestRecordingIdentityAssociatedApprovalConflict(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a := identityApprove(t, s, saveApprovalIdentity(t, s, identityApprovalReview(t, s, "one.flac", mbReleaseID, 1)), false)
	a.State = "published"
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	b := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "two.flac", mbOther, 3))
	if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Independent association, unapproved member supplies no authority"); err != nil {
		t.Fatal(err)
	}
	b = jobAt(t, s, b.Source)
	before := initialRawState(t, s)
	if err := s.Approve(b.ID, b.Revision, shownMetadata(b), "Separate ordinary approval", false, false, false, true, b.Profile); err == nil {
		t.Fatal("ordinary approval ignored accepted peer edition without outgoing identifiers")
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) || jobAt(t, s, b.Source).RecordingIdentityDraft() == nil {
		t.Fatal("conflicting draft disappeared or approval partially saved")
	}
}

func TestRecordingIdentityEffectiveApprovalPositions(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveApprovalIdentity(t, s, identityApprovalReview(t, s, "synthetic.flac", mbReleaseID, 1))
			prior := j.RecordingIdentityDraft()
			values := form(j)
			values["TRACKNUMBER"], values["DISCNUMBER"] = "2/3", "1/2"
			if err := s.SaveDraft(j.ID, j.Revision, values); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			m := shownMetadata(j)
			m.Tags["TRACKNUMBER"], m.Tags["DISCNUMBER"] = []string{"1/3"}, []string{"1/1"}
			if initial {
				j = prepareInitial(t, s, j, ApprovalInput{Metadata: m, Note: "Separate effective-position review", ImportComplete: true, Profile: j.Profile})
				n, err := s.PreviewInitial(revisions(j))
				if err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(n, true); err != nil {
					t.Fatal(err)
				}
			} else if err := s.Approve(j.ID, j.Revision, m, "Separate effective-position review", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.AcceptedRecordingIdentity == nil || !reflect.DeepEqual(*prior, got.AcceptedRecordingIdentity.RecordingIdentityDraft) {
				t.Fatal("effective correction replaced prior identity consent")
			}
		})
	}
}
