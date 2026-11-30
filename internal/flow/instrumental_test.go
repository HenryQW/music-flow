package flow

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestInstrumentalRefusalsAndRollback(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		for _, reason := range []string{"consent", "evidence", "long-evidence", "stale", "source", "missing-source", "output", "missing-output", "no-output", "no-approval", "approval", "review", "queued", "active", "held", "failed", "journal", "lyrics", "embedded", "raw-lyrics", "qualified-lyrics", "sidecar", "job-save", "history-save"} {
			if withdraw && (reason == "evidence" || reason == "long-evidence" || reason == "lyrics" || reason == "embedded" || reason == "raw-lyrics" || reason == "qualified-lyrics" || reason == "sidecar") {
				continue // Withdrawal needs consent, not new verification evidence.
			}
			t.Run(fmt.Sprintf("withdraw=%t/%s", withdraw, reason), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				_, j := linkPair(t, s)
				delete(j.Approved.Tags, "LYRICS")
				if e := s.save(&j); e != nil {
					t.Fatal(e)
				}
				if withdraw {
					if e := s.SetInstrumental(j.ID, j.Revision, true, "Checked synthetic recording", true); e != nil {
						t.Fatal(e)
					}
					j = jobAt(t, s, j.Source)
				}
				note, consent := "Checked synthetic recording", true
				var e error
				switch reason {
				case "consent":
					consent = false
				case "evidence":
					note = " \n "
				case "long-evidence":
					note = strings.Repeat("界", 667) // The limit is bytes, not characters.
				case "source":
					e = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned"), 0600)
				case "missing-source":
					e = os.Remove(filepath.Join(s.InputPath, j.Source))
				case "output":
					e = s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600)
				case "missing-output":
					e = s.output.Remove(j.Owned[0].Path)
				case "no-output":
					j.Owned = nil
				case "no-approval":
					j.Approved = nil
				case "approval":
					j.ApprovedSourceHash = "older source"
				case "review", "queued", "active", "held", "failed":
					j.State = reason
				case "journal":
					j.Pending = &Journal{Directory: ".staging/keep"}
				case "lyrics":
					j.Approved.Lyrics = "[00:00.00]Saved text"
					j.Approved.TimedLyrics = true
				case "embedded":
					j.Approved.Tags["LYRICS"] = []string{"", "Saved text"}
				case "raw-lyrics", "qualified-lyrics":
					key := "SYNCEDLYRICS"
					if reason == "qualified-lyrics" {
						key = "LYRICS:eng"
					}
					j.Approved.Tags[key] = []string{"", "Saved later lyric text"}
				case "sidecar":
					j.Owned = append(j.Owned, OwnedFile{Path: "library/earlier.txt", Hash: digestText("Saved text")})
					e = s.output.WriteFile("library/earlier.txt", []byte("Saved text"), 0600)
				}
				if e != nil {
					t.Fatal(e)
				}
				// A status action must also keep a preview intact when its save fails.
				j.LyricRefresh = &LyricChoice{SourceHash: j.SourceHash}
				if e = s.save(&j); e != nil {
					t.Fatal(e)
				}
				rev := j.Revision
				if reason == "stale" {
					rev--
				}
				if reason == "job-save" || reason == "history-save" {
					op, table := "UPDATE", "jobs"
					if reason == "history-save" {
						op, table = "INSERT", "history"
					}
					if _, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_status BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); e != nil {
						t.Fatal(e)
					}
				}
				before := jobAt(t, s, j.Source)
				history, e := s.History(j.ID)
				if e != nil {
					t.Fatal(e)
				}
				if e = s.SetInstrumental(j.ID, rev, !withdraw, note, consent); e == nil {
					t.Fatal("unsafe status change accepted")
				}
				after, e := s.History(j.ID)
				if e != nil || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
					t.Fatal("refused or failed status change changed job or History", e)
				}
			})
		}
	}
}

func TestInstrumentalLifecycleAndLyricConflict(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	src := source(t, s, "flac")
	tags := metadata().Tags
	delete(tags, "LYRICS")
	tags["INSTRUMENTAL"] = []string{"1"} // An imported tag cannot grant this status.
	tags["LYRICIST"], tags["ORIGINALLYRICIST"] = []string{"Credited writer"}, []string{"Original writer"}
	if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j := mustJob(t, s)
	if j.Instrumental != nil {
		t.Fatal("missing lyrics inferred instrumental status")
	}
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || j.Instrumental != nil {
		t.Fatal("lyric-free publication did not remain unknown", j.Message)
	}
	// File presence is not a decision either. Save a real preview before verification.
	if e := os.WriteFile(strings.TrimSuffix(src, ".flac")+".txt", []byte("Synthetic lyric text"), 0600); e != nil {
		t.Fatal(e)
	}
	preview := func() {
		t.Helper()
		_, files, e := s.LyricFiles(j.ID)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.ChooseLyrics(j.ID, j.Revision, ".txt", []string{files[0].Seen(), files[1].Seen()}, true, true); e != nil {
			t.Fatal(e)
		}
		j = mustJob(t, s)
	}
	preview()
	// Record paths, bytes and times, including unrelated files and staging.
	files := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, root := range []string{s.InputPath, s.OutputPath} {
			if e := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
			}); e != nil {
				t.Fatal(e)
			}
		}
		return out
	}
	beforeFiles, before := files(), j
	note := "Checked <synthetic> recording against release notes"
	if e := s.SetInstrumental(j.ID, j.Revision, true, note, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	decision := j.Instrumental
	if j.Approved.Value("LYRICIST") != "Credited writer" || j.Approved.Value("ORIGINALLYRICIST") != "Original writer" {
		t.Fatal("published verification lost lyricist credits")
	}
	if decision == nil || decision.Source != j.Source || decision.SourceHash != j.SourceHash || decision.Note != note || decision.At.IsZero() || j.LyricRefresh != nil {
		t.Fatal("status evidence or preview invalidation not saved")
	}
	want := before
	want.Revision, want.Instrumental, want.LyricRefresh = j.Revision, decision, nil
	if !reflect.DeepEqual(j, want) || !reflect.DeepEqual(beforeFiles, files()) {
		t.Fatal("status changed other state or files")
	}
	for _, apply := range []bool{false, true} {
		var e error
		if apply {
			e = s.ApplyLyrics(j.ID, j.Revision)
		} else {
			e = s.ChooseLyrics(j.ID, j.Revision, ".txt", nil, true, true)
		}
		if e == nil || !strings.Contains(e.Error(), "withdraw") {
			t.Fatal("verified status did not block lyrics", e)
		}
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("status queued work", e)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if !reflect.DeepEqual(j.Instrumental, decision) {
		t.Fatal("restart lost decision")
	}
	if e := s.SetInstrumental(j.ID, j.Revision, false, "", true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if j.Instrumental != nil || j.LyricRefresh != nil {
		t.Fatal("withdrawal kept status or revived preview")
	}
	if e := s.ApplyLyrics(j.ID, j.Revision); e == nil {
		t.Fatal("withdrawal revived stale lyrics")
	}
	if !reflect.DeepEqual(beforeFiles, files()) {
		t.Fatal("withdrawal changed files")
	}
	preview() // A new lyric decision is possible only after withdrawal.
	if e := s.SetInstrumental(j.ID, j.Revision, true, note, true); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	decision = j.Instrumental
	if e := s.Action(j.ID, j.Revision, "rebuild"); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || !reflect.DeepEqual(j.Instrumental, decision) {
		t.Fatal("rebuild lost decision", j.Message)
	}
	// A changed source needs explicit same-identity consent, not new status evidence.
	if e := taglib.WriteTags(src, map[string][]string{"COMMENT": {"Synthetic upgrade"}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j = mustJob(t, s)
	if e := s.Approve(j.ID, j.Revision, *j.Approved, "Same recording and edition", true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = runJob(t, s)
	if j.State != "published" || j.SourceHash == decision.SourceHash || !reflect.DeepEqual(j.Instrumental, decision) {
		t.Fatal("upgrade rewrote or lost exact evidence")
	}
	// A separately confirmed same-identity link carries the exact decision.
	newSource := filepath.Join(s.InputPath, "linked.flac")
	bytes, e := os.ReadFile(src)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(newSource, bytes, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	linked := jobAt(t, s, "linked.flac")
	if e = s.Link(linked.ID, linked.Revision, j.ID, j.Revision, "Same recording and edition"); e != nil {
		t.Fatal(e)
	}
	linked = jobAt(t, s, linked.Source)
	if e = s.Approve(linked.ID, linked.Revision, *linked.Approved, "Same linked identity", true, false, false, true, linked.Profile); e != nil {
		t.Fatal(e)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("linked publication", err)
	}
	linked = jobAt(t, s, linked.Source)
	if linked.State != "published" || !reflect.DeepEqual(linked.Instrumental, decision) {
		t.Fatal("linked approval or publication lost decision", linked.Message)
	}
	// Continue the different-identity check on the linked source, while the
	// earlier job keeps the original approval and status as an historical record.
	original := j
	j, src = linked, newSource
	if e := taglib.WriteTags(src, map[string][]string{"TITLE": {"Different recording"}}, 0); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Scan(t.Context()); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e := s.ChooseLyrics(j.ID, j.Revision, ".txt", nil, true, true); e == nil {
		t.Fatal("same-identity review allowed lyrics without withdrawal")
	}
	if e := os.WriteFile(strings.TrimSuffix(src, ".flac")+".txt", []byte("Different recording lyrics"), 0600); e != nil {
		t.Fatal(e)
	}
	oldOutput := filepath.Join(s.OutputPath, j.Owned[0].Path)
	oldHash, e := fileHash(oldOutput)
	if e != nil {
		t.Fatal(e)
	}
	chooseNewLyrics := func() {
		t.Helper()
		_, candidates, err := s.LyricFiles(j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.ChooseLyrics(j.ID, j.Revision, ".txt", []string{candidates[0].Seen(), candidates[1].Seen()}, true, true); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
	}
	if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.Instrumental, decision) {
		t.Fatal("identity review changed original approval status")
	}
	chooseNewLyrics()
	if e := s.DecideIdentity(j.ID, j.Revision, false, nil, ""); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if j.ChosenLyrics != nil || !reflect.DeepEqual(j.Instrumental, decision) || j.CanChooseLyrics() == nil {
		t.Fatal("reverting identity did not discard new lyrics and retain the original decision")
	}
	if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	chooseNewLyrics()
	if e := s.Approve(j.ID, j.Revision, j.Proposed, "Different recording", false, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if j.Instrumental != nil || j.Approved.Lyrics != "Different recording lyrics" {
		t.Fatal("different identity inherited status or lost selected lyrics")
	}
	if current, err := fileHash(oldOutput); err != nil || current != oldHash {
		t.Fatal("different-identity approval changed the published copy before replacement", err)
	}
	if ran, err := s.ProcessOne(t.Context()); !ran || err != nil {
		t.Fatal("different-identity publication", err)
	}
	j = jobAt(t, s, j.Source)
	if j.State != "published" || j.Instrumental != nil {
		t.Fatal("different-identity publication did not retain unknown status", j.Message)
	}
	if !reflect.DeepEqual(jobAt(t, s, original.Source).Instrumental, decision) {
		t.Fatal("new identity altered original approval status")
	}
	events, e := s.History(original.ID)
	if e != nil {
		t.Fatal(e)
	}
	verified, withdrawn := 0, 0
	for _, event := range events {
		if strings.Contains(event.Message, note) {
			t.Fatal("History exposed instrumental evidence")
		}
		if strings.Contains(event.Message, "Instrumental status explicitly verified") {
			verified++
		}
		if strings.Contains(event.Message, "Instrumental verification withdrawn") {
			withdrawn++
		}
	}
	if verified != 2 || withdrawn != 1 {
		t.Fatal("missing status History", verified, withdrawn)
	}
}

// Use the real identity action so earlier approved lyrics cannot become new-source evidence.
func instrumentalDraftReview(t *testing.T, s *Store, different bool) Job {
	t.Helper()
	j, old := linkPair(t, s)
	j.Draft, j.DraftTitle, j.DraftITunesTitle, j.DraftResolution, j.DraftITunesArtist = nil, nil, nil, nil, nil
	j.ChosenLyrics, j.Selected = nil, nil
	delete(j.Proposed.Tags, "LYRICS")
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	if different {
		if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Reviewed source link"); e != nil {
			t.Fatal(e)
		}
		j = jobAt(t, s, j.Source)
		if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "A different recording and edition"); e != nil {
			t.Fatal(e)
		}
	} else {
		old.State = "replaced" // No unrelated folder-approval constraint.
		if e := s.save(&old); e != nil {
			t.Fatal(e)
		}
	}
	return jobAt(t, s, j.Source)
}

func TestHistoricInstrumentalDraftDiscard(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprint(different), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := instrumentalDraftReview(t, s, different)
			j.DraftInstrumental = &InstrumentalDecision{Source: j.Source, SourceHash: "earlier source version", Note: "Private unresolved evidence"}
			j.Draft = map[string]string{"TITLE": "Separate unsaved title"}
			if different {
				j.Instrumental = &InstrumentalDecision{Source: j.Source, SourceHash: j.ApprovedSourceHash, Note: "Earlier approved evidence"}
			}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			if different {
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Instrumental.Archived', 'keep', '$.Approved.Archived', 'keep') WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "Reviewed identity", true, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "discard the existing instrumental draft") {
				t.Fatal("approval did not block on retained draft", err)
			}
			if err := s.DiscardInstrumentalDraft(j.ID, j.Revision-1, j.SourceHash); err == nil {
				t.Fatal("stale revision accepted")
			}
			if err := s.DiscardInstrumentalDraft(j.ID, j.Revision, j.DraftInstrumental.SourceHash); err == nil {
				t.Fatal("stale review source accepted")
			}
			if got := jobAt(t, s, j.Source); !reflect.DeepEqual(j, got) {
				t.Fatal("rejected action changed job")
			}
			raw := recoveryBody(t, s, j.ID)
			if _, err := s.db.Exec(`CREATE TRIGGER refuse_discard BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT, 'history unavailable'); END`); err != nil {
				t.Fatal(err)
			}
			if err := s.DiscardInstrumentalDraft(j.ID, j.Revision, j.SourceHash); err == nil || !strings.Contains(err.Error(), "history unavailable") || recoveryBody(t, s, j.ID) != raw {
				t.Fatal("failed history write did not roll back discard", err)
			}
			if _, err := s.db.Exec("DROP TRIGGER refuse_discard"); err != nil {
				t.Fatal(err)
			}
			if err := s.DiscardInstrumentalDraft(j.ID, j.Revision, j.SourceHash); err != nil {
				t.Fatal(err)
			}
			got := jobAt(t, s, j.Source)
			if different && strings.Count(recoveryBody(t, s, j.ID), `"Archived":"keep"`) != 2 {
				t.Fatal("discard lost historic approval fields")
			}
			j.DraftInstrumental = nil
			j.Revision++
			if !reflect.DeepEqual(j, got) {
				t.Fatal("discard changed other review inputs, approved metadata, or ownership")
			}
			if err := s.DiscardInstrumentalDraft(j.ID, j.Revision, j.SourceHash); err == nil {
				t.Fatal("repeated discard accepted")
			}
		})
	}
}

func TestHistoricInstrumentalDraftAfterSourceChange(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	path := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	draft := &InstrumentalDecision{Source: j.Source, SourceHash: j.SourceHash, Note: "Historic evidence"}
	j.DraftInstrumental = draft
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := taglib.WriteTags(path, map[string][]string{"TITLE": {"Changed recording"}}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardInstrumentalDraft(j.ID, j.Revision, j.SourceHash); err == nil {
		t.Fatal("discard accepted changed source bytes")
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"skip", "review"} {
		j = mustJob(t, s)
		if err := s.Action(j.ID, j.Revision, action); err != nil {
			t.Fatal(err)
		}
	}
	j = mustJob(t, s)
	if j.SourceHash == draft.SourceHash || !reflect.DeepEqual(j.DraftInstrumental, draft) {
		t.Fatal("rescan or skip lost the original draft and source version")
	}
	if err := s.DiscardInstrumentalDraft(j.ID, j.Revision, j.SourceHash); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Checked updated recording", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	if got := mustJob(t, s); got.State != "queued" || got.Instrumental != nil {
		t.Fatal("historic draft blocked approval or granted verification")
	}
}
