package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
	"golang.org/x/sys/unix"
)

// mp3ReviewJournal creates a held replacement with a synthetic staged MP3.
func mp3ReviewJournal(t *testing.T, aliases, exchanged bool) (*Store, func() *Store, Job) {
	t.Helper()
	s, reopen := testStore(t)
	src := source(t, s, "flac")
	m := metadata()
	m.Tags["MUSICBRAINZ RELEASE TRACK ID"] = []string{idTrack}
	if aliases {
		m.Tags["MUSICBRAINZ_RELEASETRACKID"] = []string{idRecording}
		m.Verified = map[string]Verification{
			"MUSICBRAINZ RELEASE TRACK ID": {Values: []string{idTrack}, Evidence: "Synthetic conflict resolution"},
			"MUSICBRAINZ_RELEASETRACKID":   {Values: []string{idRecording}, Evidence: "Synthetic conflict resolution"},
		}
	}
	if err := taglib.WriteTags(src, m.Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	hash, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(s.InputPath, src)
	if err != nil {
		t.Fatal(err)
	}
	stagedSource := source(t, s, "mp3")
	data, err := os.ReadFile(stagedSource)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.output.MkdirAll("library", 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.output.MkdirAll(".staging/job", 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.output.WriteFile("library/track.mp3", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.output.WriteFile(".staging/job/audio.mp3", data, 0600); err != nil {
		t.Fatal(err)
	}
	oldHash, err := rootHash(s.output, "library/track.mp3")
	if err != nil {
		t.Fatal(err)
	}
	newHash, err := rootHash(s.output, ".staging/job/audio.mp3")
	if err != nil {
		t.Fatal(err)
	}
	old := []OwnedFile{{Path: "library/track.mp3", Hash: oldHash}}
	journal := &Journal{Old: old, New: []NewFile{{"library/track.mp3", newHash, ".staging/job/audio.mp3"}}, Directory: ".staging/job"}
	j := Job{Source: rel, SourceHash: hash, ApprovedSourceHash: hash, State: "held", Approved: &m, Proposed: m, Owned: old, Pending: journal}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if exchanged {
		if err := move(s.output, ".staging/job/audio.mp3", "library/track.mp3", unix.RENAME_EXCHANGE); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetSettings(0, true); err != nil {
		t.Fatal(err)
	}
	return s, reopen, j
}

func pendingJSON(t *testing.T, raw string) string {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	return string(body["Pending"])
}

func TestMP3AliasJournalReview(t *testing.T) {
	for _, action := range []string{"save decisions", "preview and archive", "exchanged preview", "unknown journal evidence", "journal formatting"} {
		t.Run(action, func(t *testing.T) {
			exchanged := action == "exchanged preview"
			s, _, j := mp3ReviewJournal(t, true, exchanged)
			defer s.Close()
			files := recoveryFiles(t, s)
			if action == "unknown journal evidence" {
				if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Pending.FutureEvidence', 'keep') WHERE id=?", j.ID); err != nil {
					t.Fatal(err)
				}
			}
			if action == "journal formatting" {
				body := recoveryBody(t, s, j.ID)
				pending := pendingJSON(t, body)
				body = strings.Replace(body, pending, strings.Replace(pending, "{", "{ ", 1), 1)
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", body, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			raw := recoveryBody(t, s, j.ID)
			if action == "unknown journal evidence" || action == "journal formatting" {
				err := s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"MUSICBRAINZ RELEASE TRACK ID": {Evidence: "Synthetic release evidence"}}, nil)
				after := recoveryBody(t, s, j.ID)
				if pendingJSON(t, after) != pendingJSON(t, raw) || (err != nil && after != raw) {
					t.Fatalf("journal evidence changed, error=%v", err)
				}
				if action == "journal formatting" {
					if err != nil {
						t.Fatalf("valid journal prevented decision save: %v", err)
					}
					updated, err := s.get(j.ID)
					if err != nil {
						t.Fatal(err)
					}
					if err := s.Action(j.ID, updated.Revision, "retry"); err != nil {
						t.Fatal(err)
					}
					if err := s.SetSettings(0, false); err != nil {
						t.Fatal(err)
					}
					recovered := runJob(t, s)
					if recovered.State != "held" || pendingJSON(t, recoveryBody(t, s, j.ID)) != pendingJSON(t, raw) {
						t.Fatalf("retry changed the journal: %s %s", recovered.State, recovered.Message)
					}
				}
			} else if action == "save decisions" {
				chosen := map[string]Verification{"MUSICBRAINZ RELEASE TRACK ID": {Evidence: "Synthetic release evidence"}}
				if err := s.VerifyIdentifiers(j.ID, j.Revision, chosen, nil); err != nil {
					t.Fatalf("save decisions: %v", err)
				}
				got := mustJob(t, s)
				if got.State != "held" || got.Pending == nil || got.Approved.Verified["MUSICBRAINZ RELEASE TRACK ID"].Evidence != "Synthetic release evidence" || !strings.Contains(got.Message, "stays held") {
					t.Fatalf("decision or hold lost: %+v", got)
				}
				if pendingJSON(t, recoveryBody(t, s, j.ID)) != pendingJSON(t, raw) {
					t.Fatal("journal bytes changed")
				}
				updatedRaw := recoveryBody(t, s, j.ID)
				preview, tags, blocked, err := s.JournalRecovery(j.ID)
				if err != nil || blocked != nil || len(tags) == 0 {
					t.Fatalf("preview after decisions: tags=%v blocked=%v error=%v", tags, blocked, err)
				}
				if err := s.ArchiveJournal(preview.ID, preview.Revision, true); err != nil {
					t.Fatal(err)
				}
				var archived string
				if err := s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); err != nil {
					t.Fatal(err)
				}
				if archived != updatedRaw || mustJob(t, s).Approved.Verified["MUSICBRAINZ RELEASE TRACK ID"].Evidence != "Synthetic release evidence" {
					t.Fatal("archive lost journal or decision")
				}
			} else {
				preview, tags, blocked, err := s.JournalRecovery(j.ID)
				if err != nil {
					t.Fatal(err)
				}
				if exchanged {
					if blocked == nil {
						t.Fatal("exchanged journal archive was allowed")
					}
				} else {
					if blocked != nil || len(tags) == 0 {
						t.Fatalf("preview: tags=%v blocked=%v", tags, blocked)
					}
					if err := s.ArchiveJournal(preview.ID, preview.Revision, true); err != nil {
						t.Fatal(err)
					}
					var archived string
					if err := s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); err != nil {
						t.Fatal(err)
					}
					if archived != raw || mustJob(t, s).Pending != nil {
						t.Fatal("archive lost journal bytes")
					}
				}
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("journal review changed source or output files")
			}
		})
	}
}

func TestMP3JournalMissingLaterVerifiedIdentifier(t *testing.T) {
	for _, exchanged := range []bool{false, true} {
		t.Run(map[bool]string{false: "staged", true: "exchanged"}[exchanged], func(t *testing.T) {
			s, reopen, j := mp3ReviewJournal(t, false, exchanged)
			defer func() { s.Close() }()
			files := recoveryFiles(t, s)
			raw := recoveryBody(t, s, j.ID)
			if err := s.VerifyIdentifiers(j.ID, j.Revision, map[string]Verification{"MUSICBRAINZ RELEASE TRACK ID": {Evidence: "Synthetic release evidence"}}, nil); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if pendingJSON(t, recoveryBody(t, s, j.ID)) != pendingJSON(t, raw) {
				t.Fatal("verification changed journal bytes")
			}
			if err := s.Action(j.ID, j.Revision, "retry"); err != nil {
				t.Fatal(err)
			}
			if err := s.SetSettings(0, false); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			j = runJob(t, s)
			if j.State != "held" || j.Pending == nil || !strings.Contains(j.Message, "approved value missing") {
				t.Fatalf("missing approved identifier published or not explained: %s %s", j.State, j.Message)
			}
			if pendingJSON(t, recoveryBody(t, s, j.ID)) != pendingJSON(t, raw) {
				t.Fatal("recovery changed journal bytes")
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("recovery changed source or output files")
			}
			if err := s.SetSettings(0, true); err != nil {
				t.Fatal(err)
			}
			beforeArchive := recoveryBody(t, s, j.ID)
			preview, tags, blocked, err := s.JournalRecovery(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if exchanged {
				if blocked == nil {
					t.Fatal("exchanged journal archive was allowed")
				}
			} else {
				if blocked != nil || len(tags) == 0 {
					t.Fatalf("missing value preview: %v %v", tags, blocked)
				}
				if err := s.ArchiveJournal(preview.ID, preview.Revision, true); err != nil {
					t.Fatal(err)
				}
				var archived string
				if err := s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); err != nil {
					t.Fatal(err)
				}
				if archived != beforeArchive {
					t.Fatal("archive lost journal bytes")
				}
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("archive check changed source or output files")
			}
		})
	}
}
