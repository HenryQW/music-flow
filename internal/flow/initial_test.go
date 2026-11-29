package flow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func initialInput(j Job) ApprovalInput {
	return ApprovalInput{Metadata: shownMetadata(j), Note: "Synthetic release material and listening", ImportComplete: true, Profile: 1}
}
func prepareInitial(t *testing.T, s *Store, j Job, input ApprovalInput) Job {
	t.Helper()
	if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, input, true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}
func initialPair(t *testing.T, s *Store) (Job, Job) {
	t.Helper()
	for i, path := range []string{"Album/one.m4a", "Album/two.m4a"} {
		putSource(t, s, path, releaseTags("1/1", fmt.Sprintf("%d/2", i+1), path))
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, "Album/one.m4a"), jobAt(t, s, "Album/two.m4a")
}

func TestInitialPrepareRestartExactSelectionAndPublication(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	a, b := initialPair(t, s)
	for _, path := range []string{"unresolved.m4a", "skipped.m4a"} {
		putSource(t, s, path, releaseTags("1", "1", path))
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	skipped := jobAt(t, s, "skipped.m4a")
	if err := s.Action(skipped.ID, skipped.Revision, "skip"); err != nil {
		t.Fatal(err)
	}
	skipped = jobAt(t, s, skipped.Source)
	unresolved := jobAt(t, s, "unresolved.m4a")
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	if a.Approved != nil || b.Approved != nil || a.State != "review" || a.Profile != 0 || len(a.Owned) != 0 {
		t.Fatal("prepare approved or changed processing state")
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("prepare queued work", err)
	}
	p, err := s.PreviewInitial(revisions(a, b))
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Initial()
	if err != nil || before.Problem != "" || len(before.Preview.Members) != 2 {
		t.Fatal(before.Problem, err)
	}
	s.Close()
	s = reopen()
	after, err := s.Initial()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("restart lost exact preview or decisions", after.Problem, err)
	}
	putSource(t, s, "new-arrival.m4a", releaseTags("1", "1", "New arrival"))
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	arrival := jobAt(t, s, "new-arrival.m4a")
	arrival = prepareInitial(t, s, arrival, initialInput(arrival))
	if err = s.SetSettings(7, true); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(p, false); err == nil {
		t.Fatal("missing consent accepted")
	}
	if err = s.ApplyInitial(p, true); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(p, true); err == nil {
		t.Fatal("preview replay accepted")
	}
	for _, j := range []Job{unresolved, skipped, arrival} {
		if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
			t.Fatal("unselected track changed")
		}
	}
	for _, j := range []Job{a, b} {
		got := jobAt(t, s, j.Source)
		if got.State != "queued" || got.Approved == nil || got.Profile != 1 || got.InitialReview != nil {
			t.Fatal("wrong approval", got.State)
		}
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("pause ignored")
	}
	s.Close()
	s = reopen()
	if err = s.SetSettings(7, false); err != nil {
		t.Fatal(err)
	}
	// A collision holds one track, not the other, and never overwrites a file.
	collision := "library/Album/two.m4a"
	if err = s.output.MkdirAll("library/Album", 0700); err != nil {
		t.Fatal(err)
	}
	if err = s.output.WriteFile(collision, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
			t.Fatal(ran, err)
		}
	}
	if got := jobAt(t, s, a.Source); got.State != "published" || len(got.Owned) != 1 {
		t.Fatal(got.State, got.Message)
	}
	if got := jobAt(t, s, b.Source); got.State != "held" {
		t.Fatal(got.State, got.Message)
	}
	if data, err := s.output.ReadFile(collision); err != nil || string(data) != "unrelated" {
		t.Fatal("collision overwritten")
	}
	for _, j := range []Job{a, b} {
		if h, err := rootHash(s.input, j.Source); err != nil || h != j.SourceHash {
			t.Fatal("source changed")
		}
	}
}

func TestInitialStaleAndAtomicRefusals(t *testing.T) {
	for _, reason := range []string{"revision", "source", "order", "decision", "missing", "skip", "membership", "individual-approval", "new-approved-folder", "late-job-write", "late-history-write"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			a, b := initialPair(t, s)
			if reason == "membership" {
				if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Exact synthetic edition"); err != nil {
					t.Fatal(err)
				}
				a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			}
			a, b = prepareInitial(t, s, a, initialInput(a)), prepareInitial(t, s, b, initialInput(b))
			p, err := s.PreviewInitial(revisions(a, b))
			if err != nil {
				t.Fatal(err)
			}
			preview, err := s.initialPreview()
			if err != nil || preview == nil {
				t.Fatal("missing frozen preview", err)
			}
			switch reason {
			case "revision":
				err = s.SaveDraft(a.ID, a.Revision, form(a))
			case "source":
				err = os.WriteFile(filepath.Join(s.InputPath, a.Source), []byte("changed"), 0600)
			case "order":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				err = s.SetPriority(order)
			case "decision":
				_, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.InitialReview.Input.Note','changed without revision') WHERE id=?", a.ID)
			case "missing":
				_, err = s.db.Exec("DELETE FROM jobs WHERE id=?", a.ID)
			case "skip":
				err = s.Action(a.ID, a.Revision, "skip")
			case "membership":
				putSource(t, s, "Album/three.m4a", releaseTags("1", "3", "Third"))
				_, err = s.Scan(t.Context())
				if err == nil {
					c := jobAt(t, s, "Album/three.m4a")
					err = s.Join([]int64{a.ID, c.ID}, revisions(a, b, c), true, "Same exact edition")
				}
			case "individual-approval":
				input := initialInput(a)
				err = s.Approve(a.ID, a.Revision, input.Metadata, "Individual approval after preview", false, false, false, true, input.Profile)
			case "new-approved-folder":
				tags := releaseTags("1", "1", "Later approved track")
				tags["ALBUM"] = []string{"Other album"}
				putSource(t, s, "Album/later.m4a", tags)
				_, err = s.Scan(t.Context())
				if err == nil {
					later := jobAt(t, s, "Album/later.m4a")
					err = s.Approve(later.ID, later.Revision, later.Proposed, "Separate later identity review", false, false, false, true, later.Profile)
				}
			case "late-job-write":
				_, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_initial BEFORE UPDATE ON jobs WHEN NEW.id=%d AND json_extract(NEW.body,'$.State')='queued' BEGIN SELECT RAISE(ABORT,'late job write'); END", a.ID))
			case "late-history-write":
				_, err = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_initial BEFORE INSERT ON history WHEN NEW.job=%d AND NEW.state='queued' BEGIN SELECT RAISE(ABORT,'late History write'); END", a.ID))
			}
			if err != nil {
				t.Fatal(err)
			}
			jobs, _ := s.List()
			histories := map[int64][]Event{}
			for _, j := range jobs {
				histories[j.ID], _ = s.History(j.ID)
			}
			if err = s.ApplyInitial(p, true); err == nil {
				t.Fatal("conflict accepted")
			}
			got, _ := s.List()
			if !reflect.DeepEqual(jobs, got) {
				t.Fatal("refusal changed jobs")
			}
			if reason == "individual-approval" {
				approved, waiting := jobAt(t, s, a.Source), jobAt(t, s, b.Source)
				if approved.Approved == nil || approved.State != "queued" || waiting.Approved != nil || waiting.State != "review" {
					t.Fatal("individual approval was lost or the other selected track was approved")
				}
				for _, dir := range []string{"library", ".staging"} {
					entries, err := os.ReadDir(filepath.Join(s.OutputPath, dir))
					if err != nil || len(entries) != 0 {
						t.Fatal("refused batch created output or staging work", dir, err)
					}
				}
			}
			current, err := s.initialPreview()
			if err != nil || !reflect.DeepEqual(preview, current) {
				t.Fatal("refusal consumed preview", err)
			}
			for _, j := range jobs {
				events, _ := s.History(j.ID)
				if !reflect.DeepEqual(histories[j.ID], events) {
					t.Fatal("refusal changed History")
				}
			}
		})
	}
}

func TestInitialCombinedConflicts(t *testing.T) {
	for _, reason := range []string{"album", "album-artists", "position", "disc-total", "track-total", "release-id", "release-track-id", "folder"} {
		t.Run(reason, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			tagsA, tagsB := releaseTags("1/1", "1/2", "One"), releaseTags("1/1", "2/2", "Two")
			switch reason {
			case "album", "folder":
				tagsB["ALBUM"] = []string{"Other"}
			case "album-artists":
				tagsB["ALBUMARTIST"] = []string{"Other", "Artist"}
			case "position":
				tagsB["TRACKNUMBER"] = []string{"1/2"}
			case "disc-total":
				tagsB["DISCNUMBER"] = []string{"1/2"}
			case "track-total":
				tagsB["TRACKNUMBER"] = []string{"2/3"}
			case "release-id":
				tagsA["MUSICBRAINZ_ALBUMID"], tagsB["MUSICBRAINZ_ALBUMID"] = []string{idRelease}, []string{idTrack2}
			case "release-track-id":
				tagsA["MUSICBRAINZ_RELEASETRACKID"], tagsB["MUSICBRAINZ_RELEASETRACKID"] = []string{idTrack2}, []string{idTrack2}
			}
			putSource(t, s, "Album/one.m4a", tagsA)
			putSource(t, s, "Album/two.m4a", tagsB)
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			a, b := jobAt(t, s, "Album/one.m4a"), jobAt(t, s, "Album/two.m4a")
			if reason != "folder" {
				if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Exact edition"); err != nil {
					t.Fatal(err)
				}
				a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			}
			for _, j := range []Job{a, b} {
				input := initialInput(j)
				input.Metadata.Verified = map[string]Verification{}
				for _, tag := range j.IdentifierTags() {
					input.Metadata.Verified[tag.Key] = Verification{Evidence: "Release material"}
				}
				prepareInitial(t, s, j, input)
			}
			a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
			if _, err := s.PreviewInitial(revisions(a, b)); err == nil {
				t.Fatal("combined conflict accepted")
			}
			if a.Approved != nil || b.Approved != nil {
				t.Fatal("partial approval")
			}
		})
	}
}

func TestInitialCompleteInputsAndSeparateDrafts(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _, _ := reviewedRelationships(t, s, "iTunes")
	j.Selected.Artist = "Original artist"
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = reviewPriorityITunes(t, s, j)
	j = previewDraftRelationships(t, s, j)
	j = selectDraftRelationships(t, s, j, "COMPOSER", "CONDUCTOR", "WORK")
	if err := s.ReviewITunesArtist(j.ID, j.Revision, artistForm(s, j), "Original artist credit", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	// Saved checks and optional fields are synthetic; no external service is used.
	j.AcoustID = &Fingerprint{SourceHash: j.SourceHash, At: time.Now().UTC()}
	j.Proposed.Tags["CUSTOM"] = []string{"<external-id>"}
	j.Proposed.Tags["COMMENT"] = []string{"unverified optional"}
	j.ChosenLyrics = &LyricChoice{LyricFile: LyricFile{Path: "chosen.txt", Ext: ".txt", Hash: strings.Repeat("a", 64), Text: "Saved <lyric>"}, SourceHash: j.SourceHash, At: time.Now().UTC()}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	input := initialInput(j)
	input.KeepEvidence, input.KeepFingerprint = true, true
	input.Metadata.Tags["ALBUMARTIST"] = []string{"Manual B", "Manual A"}
	input.IdentifierNote = "Exact <identifier> evidence"
	input.Metadata.Designated = map[string]string{"CUSTOM": "identifier", "COMMENT": "uncertain"}
	input.Metadata.Verified = map[string]Verification{"CUSTOM": {Evidence: input.IdentifierNote}}
	for _, tag := range j.IdentifierTags() {
		input.Metadata.Verified[tag.Key] = Verification{Evidence: input.IdentifierNote}
	}
	before := jobAt(t, s, j.Source)
	j = prepareInitial(t, s, j, input)
	if j.Approved != nil || j.MusicBrainz.Accepted || j.AcoustID.Accepted || !reflect.DeepEqual(before.DraftRelationships, j.DraftRelationships) || !reflect.DeepEqual(before.ChosenLyrics, j.ChosenLyrics) {
		t.Fatal("prepare promoted or changed evidence")
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	p, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(p, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.ApprovalNote != input.Note || j.Profile != 1 || j.MusicBrainz == nil || !j.MusicBrainz.Accepted || j.AcoustID == nil || !j.AcoustID.Accepted || j.ITunesArtist == nil || j.ITunesTitle == nil || j.TitleResolution == nil || j.Work == nil || len(j.Roles) != 2 {
		t.Fatal("lost approval inputs or separate drafts")
	}
	if j.FieldSources["ALBUMARTIST"] != "manual" || !slices.Equal(j.Approved.Tags["ALBUMARTIST"], []string{"Manual B", "Manual A"}) || j.Approved.Value("LYRICS") != "Saved <lyric>" || j.Approved.Verified["CUSTOM"].Evidence != input.IdentifierNote || j.Approved.Designated["COMMENT"] != "uncertain" {
		t.Fatal("lost manual, lyric, identifier or optional decisions")
	}
}

func TestInitialInstrumentalAndPreparationRefusals(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := initialPair(t, s)
	a.DraftInstrumental = &InstrumentalDecision{Source: a.Source, SourceHash: a.SourceHash, Note: "Historic evidence"}
	if err := s.save(&a); err != nil {
		t.Fatal(err)
	}
	good := initialInput(a)
	if err := s.PrepareInitial(a.ID, a.Revision, a.SourceHash, s.Settings().Priority, good, true); err == nil || !strings.Contains(err.Error(), "discard the existing instrumental draft") {
		t.Fatal("prepared initial approval with an unresolved draft", err)
	}
	if err := s.DiscardInstrumentalDraft(a.ID, a.Revision, a.SourceHash); err != nil {
		t.Fatal(err)
	}
	a = jobAt(t, s, a.Source)
	for _, reason := range []string{"consent", "completion", "profile", "identity", "hash", "revision", "evidence-retention", "fingerprint-retention"} {
		input := good
		consent := true
		hash := a.SourceHash
		rev := a.Revision
		switch reason {
		case "consent":
			consent = false
		case "completion":
			input.ImportComplete = false
		case "profile":
			input.Profile = -1
		case "identity":
			input.Note = ""
		case "hash":
			hash = "stale"
		case "revision":
			rev--
		case "evidence-retention":
			input.KeepEvidence = true
		case "fingerprint-retention":
			input.KeepFingerprint = true
		}
		if err := s.PrepareInitial(a.ID, rev, hash, s.Settings().Priority, input, consent); err == nil {
			t.Fatal(reason, "accepted")
		}
		if !reflect.DeepEqual(a, jobAt(t, s, a.Source)) {
			t.Fatal(reason, "changed job")
		}
	}
	a = prepareInitial(t, s, a, good)
	p, err := s.PreviewInitial(revisions(a))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(p, true); err != nil {
		t.Fatal(err)
	}
	a = jobAt(t, s, a.Source)
	if a.Instrumental != nil || a.DraftInstrumental != nil || a.State != "queued" {
		t.Fatal("initial approval did not queue with unknown instrumental status")
	}
}

func TestInitialReleaseValuesKeepApprovedAuthority(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(fmt.Sprint(stale), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			supplier, j, comparison := releaseReview(t, s)
			j = selectRelease(t, s, j, comparison)
			j = prepareInitial(t, s, j, initialInput(j))
			number, err := s.PreviewInitial(revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			if stale {
				supplier.decision = "Separate supplier decision"
				if err = s.save(&supplier); err != nil {
					t.Fatal(err)
				}
				if err = s.ApplyInitial(number, true); err == nil {
					t.Fatal("changed supplying approval accepted")
				}
				if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
					t.Fatal("stale supplier caused partial approval")
				}
				return
			}
			if err = s.ApplyInitial(number, true); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if got.AcceptedRelease == nil || got.FieldSources["ALBUM"] != "release member" || got.Approved.Value("ALBUM") != supplier.Approved.Value("ALBUM") {
				t.Fatal("release choice lost")
			}
		})
	}
	s, _ := testStore(t)
	defer s.Close()
	a, b := initialPair(t, s)
	if err := s.Join([]int64{a.ID, b.ID}, revisions(a, b), true, "Exact edition"); err != nil {
		t.Fatal(err)
	}
	a, b = jobAt(t, s, a.Source), jobAt(t, s, b.Source)
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	if _, err := s.PreviewInitial(revisions(a, b)); err != nil {
		t.Fatal(err)
	}
	page, err := s.ReleaseValues(b.ID)
	if err != nil || !strings.Contains(page.Problem, "no approved member") {
		t.Fatal("a prepared or previewed member supplied accepted values", page.Problem, err)
	}
}

func TestInitialPrepareRollbackAndSourceInvalidation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, _ := initialPair(t, s)
	history, _ := s.History(a.ID)
	if _, err := s.db.Exec("CREATE TRIGGER refuse_prepare BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'History write'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareInitial(a.ID, a.Revision, a.SourceHash, s.Settings().Priority, initialInput(a), true); err == nil {
		t.Fatal("prepare survived failed History write")
	}
	got := jobAt(t, s, a.Source)
	events, _ := s.History(a.ID)
	if !reflect.DeepEqual(a, got) || !reflect.DeepEqual(history, events) {
		t.Fatal("prepare rollback changed decisions")
	}
	if _, err := s.db.Exec("DROP TRIGGER refuse_prepare"); err != nil {
		t.Fatal(err)
	}
	a = prepareInitial(t, s, a, initialInput(a))
	number, err := s.PreviewInitial(revisions(a))
	if err != nil {
		t.Fatal(err)
	}
	putSource(t, s, a.Source, releaseTags("1", "1", "Changed source"))
	if _, err = s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	got = jobAt(t, s, a.Source)
	if got.InitialReview != nil || got.Approved != nil {
		t.Fatal("source scan retained complete review or approved it")
	}
	if err = s.ApplyInitial(number, true); err == nil {
		t.Fatal("changed scanned source approved")
	}
}

// Initial requests read sources before the store lock. The locked path reuses
// a digest only while the file is unchanged.
func TestInitialSourceHashesOutsideStoreLock(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	a, b := initialPair(t, s)
	a = prepareInitial(t, s, a, initialInput(a))
	b = prepareInitial(t, s, b, initialInput(b))
	number, err := s.PreviewInitial(revisions(a, b))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	done := make(chan [2]context.Context, 1)
	go func() {
		done <- [2]context.Context{
			s.initialSourceHashes(initialSourcesByID, MaxInitialRecordBytes, initialIDs(revisions(a, b)), MaxInitialTracks),
			s.initialSourceHashes(initialSourcesByPreview, MaxInitialRecordBytes, number, MaxInitialPreviewBytes, MaxInitialTracks),
		}
	}()
	var ctxs [2]context.Context
	select {
	case ctxs = <-done:
	case <-time.After(10 * time.Second):
	}
	s.mu.Unlock()
	if ctxs[0] == nil {
		t.Fatal("source hashing waited for the store lock")
	}
	for _, ctx := range ctxs {
		hashes, _ := ctx.Value(earlyHashesKey{}).(earlyHashes)
		for _, j := range []Job{a, b} {
			if got := hashes.files[j.Source].hash; got != j.SourceHash {
				t.Fatalf("early digest for %s = %q, want %q", j.Source, got, j.SourceHash)
			}
		}
	}
	// A same-size rewrite after the early read must be hashed again.
	data, err := s.input.ReadFile(b.Source)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = s.input.WriteFile(b.Source, data, 0600); err != nil {
		t.Fatal(err)
	}
	if h, err := rootHashContext(ctxs[1], s.input, b.Source); err != nil || h == b.SourceHash {
		t.Fatalf("changed source reused its early digest: %v", err)
	}
	if err = s.ApplyInitial(number, true); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("apply after source change = %v", err)
	}
	for _, j := range []Job{a, b} {
		if got := jobAt(t, s, j.Source); got.Approved != nil || got.State != "review" {
			t.Fatalf("%s approved after a source change", j.Source)
		}
	}
}
