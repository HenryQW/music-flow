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

func TestInstrumentalDraftRefusalsAndRollback(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprintf("different=%t", different), func(t *testing.T) {
			for _, discard := range []bool{false, true} {
				for _, reason := range []string{"consent", "evidence", "long-evidence", "stale", "version", "source", "missing-source", "review-edits", "approved", "identity-version", "queued", "active", "skipped", "journal", "lyrics", "embedded", "raw-lyrics", "qualified-lyrics", "unsynced", "synced", "selected", "repeat", "job-save", "history-save"} {
					if discard && (reason == "evidence" || reason == "long-evidence" || reason == "lyrics" || reason == "embedded" || reason == "raw-lyrics" || reason == "qualified-lyrics" || reason == "unsynced" || reason == "synced" || reason == "selected") {
						continue
					}
					t.Run(fmt.Sprintf("discard=%t/%s", discard, reason), func(t *testing.T) {
						s, _ := testStore(t)
						defer s.Close()
						j := instrumentalDraftReview(t, s, different)
						if discard || reason == "repeat" {
							if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "Original draft evidence", true); e != nil {
								t.Fatal(e)
							}
							j = jobAt(t, s, j.Source)
						}
						note, consent := "Private replacement evidence", true
						draft := map[string]string{"TITLE": "Current edited title", NoteField: "Current identity note"}
						var e error
						switch reason {
						case "consent":
							consent = false
						case "evidence":
							note = " \n "
						case "long-evidence":
							note = strings.Repeat("界", 667)
						case "source":
							e = os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("unscanned"), 0600)
						case "missing-source":
							e = os.Remove(filepath.Join(s.InputPath, j.Source))
						case "review-edits":
							draft["TITLE"] = "Invalid\x00title"
						case "approved", "identity-version":
							m := metadata()
							j.Approved, j.NewIdentity = &m, ""
							if reason == "identity-version" {
								j.NewIdentity = "earlier source"
							}
						case "queued", "active", "skipped":
							j.State = reason
						case "journal":
							j.Pending = &Journal{Directory: ".staging/keep"}
						case "lyrics":
							j.Proposed.Lyrics = "Imported text"
						case "embedded":
							j.Proposed.Tags["LYRICS"] = []string{"", "Later imported text"}
						case "raw-lyrics", "qualified-lyrics", "unsynced", "synced":
							key := map[string]string{"raw-lyrics": "Synced Lyrics", "qualified-lyrics": "LYRICS:eng", "unsynced": "USLT", "synced": "SYLT"}[reason]
							j.Proposed.Tags[key] = []string{"", "Later raw lyric text"}
						case "selected":
							j.ChosenLyrics = &LyricChoice{LyricFile: LyricFile{Text: "Selected text"}, SourceHash: j.SourceHash}
						case "repeat":
							if discard {
								j.DraftInstrumental = nil
							}
						}
						if e != nil {
							t.Fatal(e)
						}
						if e = s.save(&j); e != nil {
							t.Fatal(e)
						}
						rev, hash := j.Revision, j.SourceHash
						if reason == "stale" {
							rev--
						}
						if reason == "version" {
							hash = "wrong source version"
						}
						if reason == "job-save" || reason == "history-save" {
							op, table := "UPDATE", "jobs"
							if reason == "history-save" {
								op, table = "INSERT", "history"
							}
							if _, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_draft BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); e != nil {
								t.Fatal(e)
							}
						}
						before := jobAt(t, s, j.Source)
						history, e := s.History(j.ID)
						if e != nil {
							t.Fatal(e)
						}
						if e = s.SetInstrumentalDraft(j.ID, rev, hash, draft, !discard, note, consent); e == nil {
							t.Fatal("unsafe draft change accepted")
						}
						if (reason == "job-save" || reason == "history-save") && !strings.Contains(e.Error(), "synthetic failure") {
							t.Fatal("did not reach the failed draft transaction", e)
						}
						after, e := s.History(j.ID)
						if e != nil || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
							t.Fatal("failed draft action changed job, edits or History", e)
						}
					})
				}
			}
		})
	}
}

func TestInstrumentalDraftPromotionAndSourceChanges(t *testing.T) {
	for _, earlier := range []string{"none", "lyrics", "instrumental"} {
		t.Run(earlier, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			tags := metadata().Tags
			delete(tags, "LYRICS")
			tags["INSTRUMENTAL"] = []string{"1"}
			tags["LYRICIST"], tags["ORIGINALLYRICIST"] = []string{"Credited writer"}, []string{"Original writer"}
			if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
				t.Fatal(e)
			}
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if j.DraftInstrumental != nil || j.Instrumental != nil {
				t.Fatal("imported tag or missing lyrics inferred a decision")
			}
			if earlier != "none" {
				if earlier == "lyrics" {
					if e := taglib.WriteTags(src, map[string][]string{"LYRICS": {"Earlier approved lyrics"}}, 0); e != nil {
						t.Fatal(e)
					}
					if _, e := s.Scan(t.Context()); e != nil {
						t.Fatal(e)
					}
					j = mustJob(t, s)
				} else {
					if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "Earlier instrumental evidence", true); e != nil {
						t.Fatal(e)
					}
					j = mustJob(t, s)
				}
				if e := s.Approve(j.ID, j.Revision, j.Proposed, "Earlier identity", false, false, false, true, j.Profile); e != nil {
					t.Fatal(e)
				}
				j = runJob(t, s)
				if j.State != "published" {
					t.Fatal(j.Message)
				}
				tags["TITLE"] = []string{"Different recording"}
				if e := taglib.WriteTags(src, tags, taglib.Clear); e != nil {
					t.Fatal(e)
				}
				if _, e := s.Scan(t.Context()); e != nil {
					t.Fatal(e)
				}
				j = mustJob(t, s)
				if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "No identity consent yet", true); e == nil {
					t.Fatal("changed source without a different-identity decision accepted a draft")
				}
				if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording and edition evidence"); e != nil {
					t.Fatal(e)
				}
				j = mustJob(t, s)
				if j.DraftInstrumental != nil {
					t.Fatal("earlier evidence became a new draft")
				}
			}
			before := j
			// Draft save and discard must leave source, output and unrelated files exact.
			if e := s.output.WriteFile("unrelated.txt", []byte("Keep this output"), 0600); e != nil {
				t.Fatal(e)
			}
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
			beforeFiles := files()
			draft := map[string]string{"TITLE": "Reviewed instrumental", NoteField: "Separate identity evidence"}
			note := strings.Repeat("界", 666) + "ab" // Exactly 2000 bytes after trimming.
			if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, draft, true, " \n"+note+"\n ", true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			decision := j.DraftInstrumental
			if decision == nil || decision.Note != note || decision.Source != j.Source || decision.SourceHash != j.SourceHash || decision.At.IsZero() {
				t.Fatal("draft did not bind exact evidence and consent")
			}
			want := before
			want.Revision, want.DraftInstrumental, want.Draft, want.DraftNote = j.Revision, decision, draft, draft[NoteField]
			want.Draft = map[string]string{"TITLE": draft["TITLE"]}
			if !reflect.DeepEqual(j, want) || !reflect.DeepEqual(beforeFiles, files()) {
				t.Fatal("draft changed unrelated job state or files")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("draft queued work", e)
			}
			if e := os.WriteFile(strings.TrimSuffix(src, ".flac")+".txt", []byte("Synthetic lyric text"), 0600); e != nil {
				t.Fatal(e)
			}
			_, candidates, e := s.LyricFiles(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			seen := []string{candidates[0].Seen(), candidates[1].Seen()}
			if e = s.ChooseLyrics(j.ID, j.Revision, ".txt", seen, true, true); e == nil {
				t.Fatal("draft allowed a conflicting lyric choice")
			}
			beforeFiles = files()
			draft["TITLE"] = "Edits saved on discard"
			if e = s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, draft, false, "", true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if j.DraftInstrumental != nil || j.Shown("TITLE") != draft["TITLE"] || j.DraftNote != draft[NoteField] || !reflect.DeepEqual(beforeFiles, files()) {
				t.Fatal("discard lost review edits")
			}
			if e = s.ChooseLyrics(j.ID, j.Revision, ".txt", seen, true, true); e != nil {
				t.Fatal("discard did not restore lyric choice", e)
			}
			j = mustJob(t, s)
			if e = s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, draft, true, note, true); e == nil {
				t.Fatal("selected lyrics allowed a conflicting draft")
			}
			if e = s.ChooseLyrics(j.ID, j.Revision, "", nil, false, false); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if e = s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, draft, true, "New exact source evidence", true); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if j.DraftInstrumental == nil || !reflect.DeepEqual(j.Approved, before.Approved) {
				t.Fatal("restart lost the unapproved draft")
			}
			if e = taglib.WriteTags(src, map[string][]string{"COMMENT": {"Changed before approval"}}, 0); e != nil {
				t.Fatal(e)
			}
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Identity", false, false, false, true, j.Profile); e == nil {
				t.Fatal("unscanned source change approved")
			}
			if _, e = s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if j.DraftInstrumental != nil || !reflect.DeepEqual(j.Instrumental, before.Instrumental) {
				t.Fatal("new source inherited a draft or changed earlier authority")
			}
			if earlier != "none" {
				if e = s.DecideIdentity(j.ID, j.Revision, true, nil, "Reviewed changed source as different again"); e != nil {
					t.Fatal(e)
				}
				j = mustJob(t, s)
			}
			if e = s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "Final private evidence", true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			decision = j.DraftInstrumental
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Final identity evidence", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if j.Approved.Value("LYRICIST") != "Credited writer" || j.Approved.Value("ORIGINALLYRICIST") != "Original writer" {
				t.Fatal("draft or approval lost lyricist credits")
			}
			if j.DraftInstrumental != nil || !reflect.DeepEqual(j.Instrumental, decision) || j.State != "queued" {
				t.Fatal("first approval did not promote the exact draft")
			}
			if e = checkOwned(s.output, before.Owned); e != nil {
				t.Fatal("approval changed earlier output", e)
			}
			if earlier != "none" {
				path := os.Getenv("PATH")
				t.Setenv("PATH", t.TempDir())
				j = runJob(t, s)
				if j.State != "failed" {
					t.Fatal("missing tool did not stop publication", j.State, j.Message)
				}
				if e = checkOwned(s.output, before.Owned); e != nil {
					t.Fatal("failed replacement changed earlier output", e)
				}
				t.Setenv("PATH", path)
				if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
					t.Fatal(e)
				}
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(j.Instrumental, decision) {
				t.Fatal("publication lost the promoted decision", j.Message)
			}
			if j.ApprovedSourceHash != decision.SourceHash || j.Instrumental.SourceHash != j.SourceHash {
				t.Fatal("publication used the wrong source")
			}
			if h, err := fileHash(src); err != nil || h != decision.SourceHash {
				t.Fatal("publication changed source bytes", err)
			}
			if len(j.Owned) != 1 {
				t.Fatal("instrumental replacement retained an old lyric sidecar", j.Owned)
			}
			outputTags, err := taglib.ReadTags(filepath.Join(s.OutputPath, j.Owned[0].Path))
			if err != nil || hasInstrumentalLyrics(Metadata{Tags: outputTags}) || !reflect.DeepEqual(outputTags["TITLE"], j.Approved.Tags["TITLE"]) {
				t.Fatal("published tags differ from the new lyric-free approval", err)
			}
			s.Close()
			s = reopen()
			j = mustJob(t, s)
			if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(j.Instrumental, decision) {
				t.Fatal("restart or rebuild lost the promoted decision", j.Message)
			}
			events, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			saves, discards := 0, 0
			for _, event := range events {
				if strings.Contains(event.Message, note) || strings.Contains(event.Message, "private evidence") {
					t.Fatal("History exposed draft evidence")
				}
				if strings.HasPrefix(event.Message, "Instrumental draft saved") {
					saves++
				}
				if strings.HasPrefix(event.Message, "Instrumental draft discarded") {
					discards++
				}
			}
			wantSaves := 3
			if earlier == "instrumental" {
				wantSaves++
			}
			if saves != wantSaves || discards != 1 {
				t.Fatal("draft changes lost generic History events", saves, discards)
			}
		})
	}
}

func TestInstrumentalDraftApprovalRechecksAndRollback(t *testing.T) {
	for _, different := range []bool{false, true} {
		t.Run(fmt.Sprintf("different=%t", different), func(t *testing.T) {
			for _, reason := range []string{"consent", "identity-note", "source", "stale", "identity-version", "imported", "embedded", "raw-lyrics", "synced-lyrics", "qualified-lyrics", "chosen", "draft-path", "draft-version", "job-save", "history-save"} {
				t.Run(reason, func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					j := instrumentalDraftReview(t, s, different)
					if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "Exact draft evidence", true); e != nil {
						t.Fatal(e)
					}
					j = jobAt(t, s, j.Source)
					switch reason {
					case "source":
						if e := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("Changed source"), 0600); e != nil {
							t.Fatal(e)
						}
					case "identity-version":
						if !different {
							m := metadata()
							j.Approved = &m
						}
						j.NewIdentity = "older source"

					case "imported":
						j.Proposed.Lyrics = "Conflicting lyrics"
					case "embedded":
						j.Proposed.Tags["LYRICS"] = []string{"", "Conflicting later lyrics"}
					case "raw-lyrics", "synced-lyrics", "qualified-lyrics":
						key := map[string]string{"raw-lyrics": "USLT", "synced-lyrics": "SYNCEDLYRICS", "qualified-lyrics": "LYRICS:eng"}[reason]
						j.Proposed.Tags[key] = []string{"", "Conflicting later raw lyrics"}
					case "chosen":
						j.ChosenLyrics = &LyricChoice{LyricFile: LyricFile{Ext: ".txt", Text: "Conflicting lyrics"}, SourceHash: j.SourceHash}
					case "draft-path":
						j.DraftInstrumental.Source = "other.flac"
					case "draft-version":
						j.DraftInstrumental.SourceHash = "older version"
					}
					if e := s.save(&j); e != nil {
						t.Fatal(e)
					}
					if reason == "job-save" || reason == "history-save" {
						op, table := "UPDATE", "jobs"
						if reason == "history-save" {
							op, table = "INSERT", "history"
						}
						if _, e := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_promotion BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); e != nil {
							t.Fatal(e)
						}
					}
					before := jobAt(t, s, j.Source)
					history, e := s.History(j.ID)
					if e != nil {
						t.Fatal(e)
					}
					rev, note := j.Revision, "Identity"
					if reason == "stale" {
						rev--
					}
					if reason == "identity-note" {
						note = ""
					}
					if e = s.Approve(j.ID, rev, j.Proposed, note, true, false, false, reason != "consent", j.Profile); e == nil {
						t.Fatal("unsafe instrumental promotion accepted")
					}
					if (reason == "job-save" || reason == "history-save") && !strings.Contains(e.Error(), "synthetic failure") {
						t.Fatal("did not reach the failed approval transaction", e)
					}
					after, e := s.History(j.ID)
					if e != nil || !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
						t.Fatal("rejected approval changed the draft, job or History", e)
					}
				})
			}
		})
	}
}

func TestInstrumentalDraftIdentityReturnAndSkip(t *testing.T) {
	for _, action := range []string{"same identity", "skip"} {
		t.Run(action, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			j := instrumentalDraftReview(t, s, true)
			approved := j.Approved
			if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "Abandoned new evidence", true); e != nil {
				t.Fatal(e)
			}
			j = jobAt(t, s, j.Source)
			if action == "same identity" {
				if e := s.DecideIdentity(j.ID, j.Revision, false, nil, ""); e != nil {
					t.Fatal(e)
				}
			} else if e := s.Action(j.ID, j.Revision, "skip"); e != nil {
				t.Fatal(e)
			}
			s.Close()
			s = reopen()
			j = jobAt(t, s, j.Source)
			if j.DraftInstrumental != nil || !reflect.DeepEqual(j.Approved, approved) {
				t.Fatal("abandoned draft or changed earlier approval survived restart")
			}
			if e := s.SetInstrumentalDraft(j.ID, j.Revision, j.SourceHash, nil, true, "Not a current review", true); e == nil {
				t.Fatal("inactive identity or skipped state permitted a draft")
			}
			if action == "same identity" {
				if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "Review different identity again"); e != nil {
					t.Fatal(e)
				}
			} else if e := s.Action(j.ID, j.Revision, "review"); e != nil {
				t.Fatal(e)
			}
			j = jobAt(t, s, j.Source)
			if j.DraftInstrumental != nil {
				t.Fatal("returning to review revived abandoned evidence")
			}
			if e := s.CancelLink(j.ID, j.Revision, j.Replaces, j.LinkPrior.TargetRevision, true); e == nil {
				t.Fatal("later identity decisions revived link cancellation")
			}
			if e := checkOwned(s.output, j.Owned); e != nil {
				t.Fatal("identity or skip changed earlier output", e)
			}
		})
	}
}
