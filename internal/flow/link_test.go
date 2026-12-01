package flow

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The cancellation path reads bytes, not media. These synthetic records keep
// source versions, retained output and rich review evidence without a provider.
func linkPair(t *testing.T, s *Store) (Job, Job) {
	t.Helper()
	at := time.Now().UTC()
	old := Job{Source: "earlier.flac", State: "published", Proposed: metadata(), ApprovedSourceHash: digestText("earlier"),
		SourceHash: digestText("earlier"), PublishedStem: "library/earlier", ApprovalNote: "Saved approval", Message: "Published",
		FieldSources: map[string]string{"TITLE": "MusicBrainz", "ALBUM": "manual"}, Release: &Membership{ID: 1, Note: "Original release evidence", At: at},
		Correction: &Correction{Release: 1, Fields: []string{"ALBUM"}, Note: "Original credits", At: at}}
	old.ITunesArtist = &ITunesArtistChoice{Selection: Selection{Candidate: Candidate{Artist: "Saved artist"}}, Note: "Saved artist evidence", At: at, Revision: 1}
	old.Title = &TitleChoice{Evidence: Evidence{TrackTitle: "Saved title"}, Note: "Saved title evidence", At: at}
	old.TitleResolution = &TitleResolution{Order: []string{"MusicBrainz", "iTunes"}, Provider: "MusicBrainz", Value: "Saved title", Outcomes: []TitleOutcome{{Source: "MusicBrainz", Attempt: "succeeded", Eligibility: "eligible", MusicBrainz: old.Title}}}
	m := metadata()
	m.Tags["TITLE"] = []string{old.Title.Evidence.TrackTitle}
	m.Tags["MUSICBRAINZ_ALBUMID"] = []string{idRelease}
	m.Verified = map[string]Verification{"MUSICBRAINZ_ALBUMID": {Values: []string{idRelease}, Evidence: "Verified release"}}
	old.Approved = &m
	old.Owned = []OwnedFile{{Path: "library/earlier.m4a", Hash: digestText("retained output"), External: true}}
	j := Job{Source: "new.flac", SourceHash: digestText("new"), State: "review", Proposed: metadata(), Profile: 1, Duration: 210,
		Message: "Prior review reason", Warning: "Prior optional warning", Draft: map[string]string{"TITLE": "Draft title", "ARTIST": "A\nB", "ALBUM": "Candidate album"}, DraftNote: "Prior identity evidence",
		Query: &Query{Store: "JP", By: "album"}, Lookup: &Lookup{Number: 2, SourceHash: digestText("new"), At: at, Failure: "Prior lookup failure"},
		Selected:     &Selection{Candidate: Candidate{TrackID: 12, CollectionID: 34, Title: "Chosen title", Album: "Candidate album", Disc: 1, Discs: 1, Track: 1, Tracks: 1}, AlbumArtist: "Candidate album artist", SourceHash: digestText("new"), At: at},
		MusicBrainz:  &Evidence{Number: 3, SourceHash: digestText("new"), At: at, ReleaseTitle: "Evidence title", Failure: "Earlier failure", FailedAt: at},
		AcoustID:     &Fingerprint{Number: 4, SourceHash: digestText("new"), At: at, Results: []Match{{ID: idTrack, Score: 0.9, Recordings: []string{idRecording}}}},
		ChosenLyrics: &LyricChoice{LyricFile: LyricFile{Path: "new.txt", Ext: ".txt", Hash: digestText("Chosen lyrics"), Text: "Chosen lyrics"}, SourceHash: digestText("new"), At: at}}
	j.DraftTitle = &TitleChoice{Evidence: Evidence{TrackTitle: "Reviewed draft title", SourceHash: j.SourceHash}, Note: "Draft title evidence", At: at}
	j.DraftITunesArtist = &ITunesArtistChoice{Selection: *j.Selected, Note: "Prior artist evidence", At: at, Revision: 1}
	j.DraftITunesTitle = &ITunesTitleChoice{Selection: *j.Selected, Note: "Prior iTunes title evidence", At: at}
	j.DraftResolution = &TitleResolution{Order: []string{"iTunes", "MusicBrainz"}, Provider: "iTunes", Value: j.Selected.Title, Outcomes: []TitleOutcome{{Source: "iTunes", Attempt: "failed", Eligibility: "eligible", ITunes: j.DraftITunesTitle}}}
	for path, text := range map[string]string{"earlier.flac": "earlier", "new.flac": "new", "new.txt": "Chosen lyrics"} {
		if e := os.WriteFile(filepath.Join(s.InputPath, path), []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for path, text := range map[string]string{"library/earlier.m4a": "retained output", "library/unrelated.txt": "unrelated", ".staging/keep": "private unrelated"} {
		if e := s.output.WriteFile(path, []byte(text), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.save(&old, &j); e != nil {
		t.Fatal(e)
	}
	return jobAt(t, s, j.Source), jobAt(t, s, old.Source)
}

func TestLinkRefusesOversizedSavedFirstChineseTitle(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, old := linkPair(t, s)
	j.FirstChineseTitle = &FirstChineseTitle{
		Preview:    ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Synthetic Chinese booklet", At: time.Now().UTC()},
		AcceptedAt: time.Now().UTC(),
	}
	encoded, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	// Fingerprint responses can contain many recording identifiers. Keep the
	// saved incoming job under the limit, but leave no room for a link snapshot.
	count := (MaxInitialRecordBytes - len(encoded) - 250) / (len(idRecording) + 3)
	if count <= 0 {
		t.Fatal("unexpected fixture size")
	}
	j.AcoustID.Results[0].Recordings = make([]string, count)
	for i := range j.AcoustID.Results[0].Recordings {
		j.AcoustID.Results[0].Recordings[i] = idRecording
	}
	if err := checkRecordingObservationSize(j); err != nil {
		t.Fatal("incoming job exceeds its bound", err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	before := j
	err = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same recording and edition")
	if err == nil || !strings.Contains(err.Error(), "524288") {
		t.Fatalf("link did not reject an oversized saved conversion snapshot: %v", err)
	}
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, before) {
		t.Fatal("refused link changed the incoming review")
	}
}

func TestCancelLinkKeepsIndividualNoteSeparateFromBatch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		separate bool
		want     string
	}{
		{"legacy batch", false, ""},
		{"individual with equal text", true, "Batch evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, old := linkPair(t, s)
			j.DraftNote = "Batch evidence"
			j.InitialReview = &InitialReview{Revision: j.Revision + 1, SeparateDraftNote: tc.separate, Input: ApprovalInput{Note: j.DraftNote}}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Synthetic same recording and edition"); err != nil {
				t.Fatal(err)
			}
			linked, replaced := jobAt(t, s, j.Source), jobAt(t, s, old.Source)
			if linked.LinkPrior.Review.DraftNote != tc.want {
				t.Fatalf("link snapshot note = %q, want %q", linked.LinkPrior.Review.DraftNote, tc.want)
			}
			if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
				t.Fatal(err)
			}
			if got := jobAt(t, s, j.Source); got.DraftNote != tc.want || got.InitialReview != nil {
				t.Fatalf("cancel restored note %q and batch review %v", got.DraftNote, got.InitialReview)
			}
		})
	}
}

func TestCancelLinkExactReviewAndOwnership(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	delete(j.Proposed.Tags, "LYRICS")
	j.ChosenLyrics = nil
	j.DraftInstrumental = &InstrumentalDecision{Source: j.Source, SourceHash: j.SourceHash, Note: "Prior unapproved instrumental evidence"}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	delete(old.Approved.Tags, "LYRICS")
	if e := s.save(&old); e != nil {
		t.Fatal(e)
	}
	if e := s.SetInstrumental(old.ID, old.Revision, true, "Checked synthetic instrumental recording", true); e != nil {
		t.Fatal(e)
	}
	old = jobAt(t, s, old.Source)
	j.FirstChinesePreview = &FirstChineseTitle{
		Preview:    ChineseTitlePreview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Exact synthetic language evidence", At: time.Now().UTC()},
		Resolution: *j.DraftResolution, Choice: *j.DraftITunesTitle,
	}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	// An earlier link remains ancestry, and an unrelated skip stays a skip.
	ancestor := Job{Source: "ancestor.flac", State: "replaced", ReplacedBy: old.ID}
	peer := metadata()
	peer.Tags["TRACKNUMBER"] = []string{"4/12"}
	skipped := Job{Source: "skipped.flac", State: "skipped", Approved: &peer, Release: old.Release}
	if e := s.save(&ancestor, &skipped); e != nil {
		t.Fatal(e)
	}
	old.Replaces = ancestor.ID
	old.LinkPrior = &LinkPrior{Target: ancestor.ID, Revision: 1, TargetRevision: ancestor.Revision}
	if e := s.save(&old); e != nil {
		t.Fatal(e)
	}
	old = jobAt(t, s, old.Source)
	beforeJobs, e := s.List()
	if e != nil {
		t.Fatal(e)
	}
	// Include paths, bytes and modification times in both roots: cancellation
	// must not rewrite identical bytes, create staging or remove anything.
	files := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, root := range []string{s.InputPath, s.OutputPath} {
			e := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				h := "directory"
				if !d.IsDir() {
					h, err = fileHash(path)
				}
				out[path] = h + info.ModTime().String()
				return err
			})
			if e != nil {
				t.Fatal(e)
			}
		}
		return out
	}
	beforeFiles := files()
	if e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Mistaken identity"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	s = reopen()
	if n, e := s.Scan(t.Context()); e != nil || n != 0 {
		t.Fatalf("unchanged scan: %d %v", n, e)
	}
	linked, replaced, blocked, e := s.LinkCancellation(j.ID)
	if e != nil || blocked != nil {
		t.Fatalf("cancellation blocked after restart: %v %v", e, blocked)
	}
	if !reflect.DeepEqual(linked.DraftInstrumental, j.DraftInstrumental) || !reflect.DeepEqual(linked.Instrumental, old.Instrumental) || !reflect.DeepEqual(replaced.Instrumental, old.Instrumental) {
		t.Fatal("link changed the instrumental evidence or original approval")
	}
	if !reflect.DeepEqual(linked.ITunesArtist, old.ITunesArtist) || linked.DraftITunesArtist != nil {
		t.Fatal("link lost approved artist or kept draft")
	}
	if !reflect.DeepEqual(linked.TitleResolution, old.TitleResolution) || linked.DraftITunesTitle != nil || linked.DraftResolution != nil || !reflect.DeepEqual(linked.Title, old.Title) || linked.DraftTitle != nil {
		t.Fatal("link did not carry approved title provenance separately from the prior draft")
	}
	if e = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); e != nil {
		t.Fatal(e)
	}
	for _, before := range beforeJobs {
		got := jobAt(t, s, before.Source)
		if got.ID == old.ID || got.ID == j.ID {
			if got.Revision != before.Revision+2 {
				t.Fatal("revision did not advance")
			}
			got.Revision = before.Revision
			if got.ID == j.ID && got.FirstChinesePreview != nil {
				if got.FirstChinesePreview.Preview.Revision != before.Revision+2 {
					t.Fatal("restored conversion preview has the wrong revision")
				}
				got.FirstChinesePreview.Preview.Revision = before.Revision
			}
		}
		if got.ID == old.ID {
			got.Message = before.Message
		}
		if !reflect.DeepEqual(got, before) {
			t.Fatalf("job %d did not restore exactly:\ngot %+v\nwant %+v", got.ID, got, before)
		}
	}
	if !reflect.DeepEqual(files(), beforeFiles) {
		t.Fatal("link or cancellation changed source, output or staging files")
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("cancellation queued work:", e)
	}
	if _, e := s.current(j.ID, j); e == nil {
		t.Fatal("a late pre-link lookup result could overwrite the restored review")
	}
	s.Close()
	s = reopen()
	if got := jobAt(t, s, j.Source); got.LinkPrior != nil || !reflect.DeepEqual(got.Draft, j.Draft) || got.Approved != nil || got.FirstChinesePreview == nil || got.FirstChinesePreview.Preview.Revision != j.Revision+2 || got.FirstChinesePreview.Preview.LanguageEvidence != j.FirstChinesePreview.Preview.LanguageEvidence {
		t.Fatal("restoration lost after restart")
	}
	for _, id := range []int64{j.ID, old.ID} {
		events, e := s.History(id)
		if e != nil || !strings.Contains(events[len(events)-1].Message, "cancelled before approval") {
			t.Fatal("missing cancellation event:", e)
		}
	}
	if e = s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); e == nil {
		t.Fatal("repeated cancellation accepted")
	}
}

func TestCancelLinkRefusals(t *testing.T) {
	for _, name := range []string{"consent", "stale-new", "stale-earlier", "wrong-pair", "legacy", "new-source", "earlier-source", "missing-earlier", "output-edit", "output-missing", "skip", "skip-review", "review-decision", "approval", "leave", "retain", "scanned-earlier", "scanned-new", "release-conflict", "journal-new", "journal-earlier"} {
		t.Run(name, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j, old := linkPair(t, s)
			if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording"); e != nil {
				t.Fatal(e)
			}
			j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
			rev, oldRev, target, consent := j.Revision, old.Revision, old.ID, true
			var e error
			switch name {
			case "consent":
				consent = false
			case "stale-new":
				rev--
			case "stale-earlier":
				oldRev--
			case "wrong-pair":
				target = j.ID
				oldRev = j.Revision
			case "legacy":
				_, e = s.db.Exec("UPDATE jobs SET body=json_remove(body, '$.LinkPrior') WHERE id=?", j.ID)
			case "new-source", "earlier-source", "scanned-earlier":
				path := j.Source
				if name != "new-source" {
					path = old.Source
				}
				e = os.WriteFile(filepath.Join(s.InputPath, path), []byte("changed"), 0600)
				if e == nil && name == "scanned-earlier" {
					_, e = s.Scan(t.Context())
					if e == nil {
						e = os.WriteFile(filepath.Join(s.InputPath, path), []byte("earlier"), 0600)
					}
				}
			case "missing-earlier":
				e = os.Remove(filepath.Join(s.InputPath, old.Source))
			case "output-edit", "retain":
				e = s.output.WriteFile(j.Owned[0].Path, []byte("later external edit"), 0600)
				if e == nil && name == "retain" {
					_, e = s.Scan(t.Context())
					if e == nil {
						j = jobAt(t, s, j.Source)
						e = s.Retain(j.ID, j.Revision, []string{digestText("later external edit")})
					}
				}
			case "output-missing":
				e = s.output.Remove(j.Owned[0].Path)
			case "skip", "skip-review":
				e = s.Action(j.ID, j.Revision, "skip")
				if e == nil && name == "skip-review" {
					j = jobAt(t, s, j.Source)
					e = s.Action(j.ID, j.Revision, "review")
				}
			case "review-decision":
				e = s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording")
			case "approval":
				e = s.Approve(j.ID, j.Revision, *j.Approved, "Same recording", true, false, false, true, j.Profile)
			case "leave":
				e = s.Leave(j.ID, j.Revision)
			case "scanned-new":
				putSource(t, s, "changed.m4a", releaseTags("1", "1", "Changed"))
				b, err := os.ReadFile(filepath.Join(s.InputPath, "changed.m4a"))
				if err != nil {
					t.Fatal(err)
				}
				e = os.WriteFile(filepath.Join(s.InputPath, j.Source), b, 0600)
				if e == nil {
					_, e = s.Scan(t.Context())
				}
			case "release-conflict":
				// A changed member must not make restoration contradict its release.
				peer := Job{Source: "peer.flac", State: "skipped", Approved: j.Approved, Release: j.Release}
				e = s.save(&peer)
			case "journal-new", "journal-earlier":
				// A recovery journal blocks even a record at the exact revisions.
				id := j.ID
				if name == "journal-earlier" {
					id = old.ID
				}
				_, e = s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Pending', json('{}')) WHERE id=?", id)
			}
			if e != nil {
				t.Fatal("setup:", e)
			}
			// Current revisions must not reopen the cancellation window after a
			// decision, even after restart or a return to the same visible state.
			if name != "stale-new" && name != "stale-earlier" && name != "wrong-pair" {
				s.Close()
				s = reopen()
				j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
				rev, oldRev = j.Revision, old.Revision
			}
			before, _ := s.List()
			e = s.CancelLink(j.ID, rev, target, oldRev, consent)
			if e == nil {
				t.Fatal("unsafe cancellation accepted")
			}
			if name == "legacy" && !strings.Contains(e.Error(), "no saved prior review") {
				t.Fatal(e)
			}
			if name == "release-conflict" && !strings.Contains(e.Error(), "restored release conflicts") {
				t.Fatal(e)
			}
			after, _ := s.List()
			if !reflect.DeepEqual(before, after) {
				t.Fatal("refusal changed saved decisions")
			}
		})
	}
}

func TestCancelLinkTransactionRollback(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, old := linkPair(t, s)
	for _, operation := range []string{"link", "cancel"} {
		if operation == "cancel" {
			if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording"); e != nil {
				t.Fatal(e)
			}
			j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
		}
		before, _ := s.List()
		newHistory, _ := s.History(j.ID)
		oldHistory, _ := s.History(old.ID)
		if _, e := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_link BEFORE INSERT ON history WHEN NEW.job=%d BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", old.ID)); e != nil {
			t.Fatal(e)
		}
		var e error
		if operation == "link" {
			e = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording")
		} else {
			e = s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true)
		}
		if e == nil {
			t.Fatal("partial transaction accepted")
		}
		after, _ := s.List()
		newEvents, _ := s.History(j.ID)
		oldEvents, _ := s.History(old.ID)
		if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(newHistory, newEvents) || !reflect.DeepEqual(oldHistory, oldEvents) {
			t.Fatal("failed transaction changed jobs or history")
		}
		if _, e = s.db.Exec("DROP TRIGGER refuse_link"); e != nil {
			t.Fatal(e)
		}
	}
	if e := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); e != nil {
		t.Fatal("rollback prevented a later valid cancellation:", e)
	}
}

// A deletion retained before the link is an ownership decision, not a file
// that cancellation may recreate.
func TestCancelLinkKeepsRetainedDeletion(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, old := linkPair(t, s)
	path := old.Owned[0].Path
	if e := s.output.Remove(path); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	old = jobAt(t, s, old.Source)
	if e := s.Retain(old.ID, old.Revision, []string{""}); e != nil {
		t.Fatal(e)
	}
	old = jobAt(t, s, old.Source)
	if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording"); e != nil {
		t.Fatal(e)
	}
	j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	if e := s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); e != nil {
		t.Fatal(e)
	}
	old = jobAt(t, s, old.Source)
	if _, e := s.output.Stat(path); !os.IsNotExist(e) || old.State != "published" || len(old.Owned) != 0 || old.PublishedStem != "library/earlier" {
		t.Fatal("cancellation recreated or reclaimed a retained deletion:", e)
	}
}
