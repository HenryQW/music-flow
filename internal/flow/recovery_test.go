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

	"golang.org/x/sys/unix"
)

func TestCleanupStagePreservesFileAtJournalDirectory(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := Journal{Directory: ".staging/previous-job"}
	if err := s.output.MkdirAll(".staging", 0700); err != nil {
		t.Fatal(err)
	}
	const contents = "unrelated file at the former stage name"
	if err := s.output.WriteFile(j.Directory, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	s.cleanupStage(t.Context(), j, "track.m4a", "")
	got, err := s.output.ReadFile(j.Directory)
	if err != nil || string(got) != contents {
		t.Fatalf("cleanup changed an unrelated file: contents %q, error %v", got, err)
	}
}

func recoveryFixture(t *testing.T, replacement bool) (*Store, func() *Store, Job) {
	t.Helper()
	s, reopen := testStore(t)
	m := metadata()
	m.Tags["ACOUSTID_FINGERPRINT"] = []string{"synthetic fingerprint"}
	m.Tags["URL"] = []string{"https://example.invalid/recording"}
	m.Designated = map[string]string{"URL": "uncertain"}
	data := audio(t, m.Tags)
	if e := s.input.WriteFile("track.m4a", []byte(data), 0600); e != nil {
		t.Fatal(e)
	}
	h, e := rootHash(s.input, "track.m4a")
	if e != nil {
		t.Fatal(e)
	}
	write := func(p, value string) string {
		t.Helper()
		if e := s.output.MkdirAll(filepath.Dir(p), 0700); e != nil {
			t.Fatal(e)
		}
		if e := s.output.WriteFile(p, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
		h, e := rootHash(s.output, p)
		if e != nil {
			t.Fatal(e)
		}
		return h
	}
	journal := &Journal{Directory: ".staging/held"}
	if replacement {
		journal.Old = []OwnedFile{
			{Path: "library/track.m4a", Hash: write("library/track.m4a", "old external audio"), External: true},
			{Path: "library/track.lrc", Hash: write("library/track.lrc", "old timed lyrics")},
		}
	}
	journal.New = []NewFile{
		{Path: "library/track.m4a", Stage: ".staging/held/audio.m4a", Hash: write(".staging/held/audio.m4a", data)},
		{Path: "library/track.txt", Stage: ".staging/held/lyrics.txt", Hash: write(".staging/held/lyrics.txt", "new plain lyrics")},
	}
	write(".staging/held/source.m4a", data)
	write(".staging/held/unknown", "keep unknown evidence")
	write("library/unrelated", "keep unrelated bytes")
	j := Job{Source: "track.m4a", SourceHash: h, ApprovedSourceHash: h, State: "held", Message: "Identifier check: held", Approved: &m, Proposed: m,
		Owned: journal.Old, Pending: journal, PublishedStem: "library/track", ApprovalNote: "Synthetic accepted identity", FieldSources: map[string]string{"TITLE": "manual"}}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	if e := s.SetSettings(0, true); e != nil {
		t.Fatal(e)
	}
	return s, reopen, j
}

type recoveryFile struct {
	Bytes    string
	Mode     fs.FileMode
	Modified time.Time
}

func recoveryFiles(t *testing.T, s *Store) map[string]recoveryFile {
	t.Helper()
	files := map[string]recoveryFile{}
	for _, root := range []string{s.InputPath, s.OutputPath} {
		e := filepath.WalkDir(root, func(path string, entry fs.DirEntry, e error) error {
			if e != nil || entry.IsDir() {
				return e
			}
			info, e := entry.Info()
			if e != nil {
				return e
			}
			var data []byte
			if info.Mode()&os.ModeSymlink != 0 {
				value, err := os.Readlink(path)
				data, e = []byte(value), err
			} else {
				data, e = os.ReadFile(path)
			}
			files[path] = recoveryFile{string(data), info.Mode(), info.ModTime()}
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	return files
}

func recoveryBody(t *testing.T, s *Store, id int64) string {
	t.Helper()
	var raw string
	if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); e != nil {
		t.Fatal(e)
	}
	return raw
}

func TestArchiveJournalPreservesAndRetries(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		t.Run(fmt.Sprint(replacement), func(t *testing.T) {
			s, reopen, before := recoveryFixture(t, replacement)
			defer func() { s.Close() }()
			// Archive the raw record, not just fields understood by this version.
			if _, e := s.db.Exec("UPDATE jobs SET body=json_set(body, '$.FutureEvidence', 'keep exact evidence') WHERE id=?", before.ID); e != nil {
				t.Fatal(e)
			}
			raw := recoveryBody(t, s, before.ID)
			files := recoveryFiles(t, s)
			j, tags, blocked, e := s.JournalRecovery(before.ID)
			if e != nil || blocked != nil || len(tags) != 2 || j.Revision != before.Revision {
				t.Fatalf("preview: tags=%v blocked=%v error=%v", tags, blocked, e)
			}
			if recoveryBody(t, s, j.ID) != raw || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("preview changed evidence")
			}
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e != nil {
				t.Fatal(e)
			}
			check := func() {
				t.Helper()
				var archived, keys string
				var revision int
				if e := s.db.QueryRow("SELECT revision, prohibited, body FROM journal_archives WHERE job=?", j.ID).Scan(&revision, &keys, &archived); e != nil {
					t.Fatal(e)
				}
				if revision != before.Revision || archived != raw || !strings.Contains(keys, "URL") || !strings.Contains(keys, "FINGERPRINT") {
					t.Fatal("archive lost complete pre-action evidence")
				}
				if !strings.Contains(recoveryBody(t, s, j.ID), `"FutureEvidence":"keep exact evidence"`) {
					t.Fatal("archive removed unknown evidence from the active job")
				}
				got := mustJob(t, s)
				want := before
				want.Pending, want.Revision, want.Message = nil, got.Revision, got.Message
				if !reflect.DeepEqual(got, want) || got.Revision != before.Revision+1 || !strings.Contains(got.Message, "Nothing was queued") {
					t.Fatalf("unrelated job state changed: %+v", got)
				}
				if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("recovery changed files")
				}
			}
			check()
			// Even direct cleanup of the archived journal cannot delete its files.
			s.cleanupStage(t.Context(), *before.Pending, before.Source, before.SourceHash)
			s.Close()
			s = reopen()
			check()
			s.cleanupStage(t.Context(), *before.Pending, before.Source, before.SourceHash)
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e == nil {
				t.Fatal("repeated stale request accepted")
			}
			j = mustJob(t, s)
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e == nil {
				t.Fatal("repeat at current revision accepted")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("archive queued work", e)
			}
			if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			if e = s.SetSettings(0, false); e != nil {
				t.Fatal(e)
			}
			if j = runJob(t, s); j.State != "published" {
				t.Fatal(j.Message)
			}
			got := published(t, s, j)
			if got["URL"] != nil || got["ACOUSTID_FINGERPRINT"] != nil || !reflect.DeepEqual(j.Approved, before.Approved) {
				t.Fatal("retry bypassed identifier validation or changed approval")
			}
			for path, file := range files {
				if strings.Contains(path, "/library/track.") {
					continue // Only the separate validated retry changes owned output.
				}
				if recoveryFiles(t, s)[path] != file {
					t.Fatalf("retry changed archive/source/unrelated file: %s", path)
				}
			}
			var archived string
			if e = s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); e != nil || archived != raw {
				t.Fatal("retry lost archive", e)
			}
		})
	}
}

func TestArchiveJournalRefusals(t *testing.T) {
	for _, policy := range []bool{false, true} {
		t.Run(fmt.Sprintf("lyric-policy=%v", policy), func(t *testing.T) {
			for _, name := range []string{"consent", "stale", "unpaused", "active-worker", "queued", "no-journal", "no-approval", "unknown-approval", "changed-source", "changed-source-scanned", "missing-source", "ownership", "external-marker", "audio-exchanged", "sidecar-exchanged", "sidecar-published", "new-set-published", "retired", "old-edit", "old-delete", "stage-edit", "stage-delete", "collision", "backup-collision", "backup-link", "stage-link", "equal-audio", "equal-sidecar", "duplicate", "sidecar-stem", "outside-stage", "clean-tags", "inspect-edit"} {
				t.Run(name, func(t *testing.T) {
					if policy && (name == "clean-tags" || name == "inspect-edit") {
						t.Skip("policy reason does not inspect staged tags")
					}
					s, _, j := recoveryFixture(t, true)
					defer s.Close()
					if policy {
						setLyricJournal(t, s, &j)
					}
					consent, rev := true, j.Revision
					must := func(e error) {
						t.Helper()
						if e != nil {
							t.Fatal(e)
						}
					}
					next := j.Pending.New
					switch name {
					case "consent":
						consent = false
					case "stale":
						rev--
					case "unpaused":
						must(s.SetSettings(0, false))
					case "active-worker":
						other := Job{Source: "other.m4a", State: "active"}
						must(s.save(&other))
					case "queued":
						j.State = "queued"
					case "no-journal":
						j.Pending = nil
					case "no-approval":
						j.Approved = nil
					case "unknown-approval":
						j.ApprovedSourceHash = ""
					case "changed-source", "changed-source-scanned":
						must(s.input.WriteFile(j.Source, []byte("changed"), 0600))
						if name == "changed-source-scanned" {
							j.SourceHash = digestText("changed")
						}
					case "missing-source":
						must(s.input.Remove(j.Source))
					case "ownership":
						j.Owned = j.Owned[:1]
					case "external-marker":
						j.Owned = append([]OwnedFile(nil), j.Owned...)
						j.Owned[0].External = false
					case "audio-exchanged", "new-set-published", "retired":
						must(move(s.output, next[0].Stage, next[0].Path, unix.RENAME_EXCHANGE))
						if name != "audio-exchanged" {
							must(move(s.output, next[1].Stage, next[1].Path, unix.RENAME_NOREPLACE))
						}
						if name == "retired" {
							must(move(s.output, j.Owned[1].Path, ".staging/held/obsolete-1", unix.RENAME_NOREPLACE))
						}
					case "sidecar-exchanged":
						must(move(s.output, j.Owned[1].Path, next[1].Path, unix.RENAME_NOREPLACE))
						j.Owned[1].Path = next[1].Path
						must(move(s.output, next[1].Stage, next[1].Path, unix.RENAME_EXCHANGE))
					case "sidecar-published":
						must(move(s.output, next[1].Stage, next[1].Path, unix.RENAME_NOREPLACE))
					case "old-edit":
						must(s.output.WriteFile(j.Owned[0].Path, []byte("edit"), 0600))
					case "old-delete":
						must(s.output.Remove(j.Owned[1].Path))
					case "stage-edit":
						must(s.output.WriteFile(next[0].Stage, []byte("edit"), 0600))
					case "stage-delete":
						must(s.output.Remove(next[1].Stage))
					case "collision":
						must(s.output.WriteFile(next[1].Path, []byte("unrelated"), 0600))
					case "backup-collision":
						must(s.output.WriteFile(".staging/held/obsolete-1", []byte("backup"), 0600))
					case "backup-link":
						must(s.output.Symlink("missing", ".staging/held/obsolete-1"))
					case "stage-link":
						must(s.output.Remove(next[0].Stage))
						must(s.output.Symlink("source.m4a", next[0].Stage))
					case "equal-audio":
						data, e := s.output.ReadFile(next[0].Stage)
						must(e)
						must(s.output.WriteFile(next[0].Path, data, 0600))
						j.Owned[0].Hash = next[0].Hash
					case "equal-sidecar":
						data, e := s.output.ReadFile(next[1].Stage)
						must(e)
						must(s.output.WriteFile(next[1].Path, data, 0600))
						j.Owned[1] = OwnedFile{Path: next[1].Path, Hash: next[1].Hash}
					case "duplicate":
						j.Pending.New[1] = next[0]
					case "sidecar-stem":
						j.Pending.New[1].Path = "library/other.txt"
					case "outside-stage":
						j.Pending.New[0].Stage = ".staging/other/audio.m4a"
					case "clean-tags":
						data := audio(t, metadata().Tags)
						must(s.output.WriteFile(next[0].Stage, []byte(data), 0600))
						h, e := rootHash(s.output, next[0].Stage)
						must(e)
						j.Pending.New[0].Hash = h
					}
					if name != "stale" {
						must(s.save(&j))
						rev = j.Revision
					}
					if name == "inspect-edit" {
						previous := inspectStaged
						defer func() { inspectStaged = previous }()
						inspectStaged = func(path string) (Metadata, error) {
							must(s.output.WriteFile(next[1].Stage, []byte("edit during inspection"), 0600))
							return readMetadata(path)
						}
					}
					before := recoveryBody(t, s, j.ID)
					files := recoveryFiles(t, s)
					if e := s.ArchiveJournal(j.ID, rev, consent); e == nil {
						t.Fatal("unsafe archive accepted")
					}
					if recoveryBody(t, s, j.ID) != before {
						t.Fatal("refusal changed job")
					}
					var count int
					must(s.db.QueryRow("SELECT count(*) FROM journal_archives").Scan(&count))
					if count != 0 {
						t.Fatal("refusal left archive")
					}
					if name != "inspect-edit" && !reflect.DeepEqual(files, recoveryFiles(t, s)) {
						t.Fatal("refusal changed files")
					}
				})
			}
		})
	}
}

func TestArchiveJournalRollbackAndSkip(t *testing.T) {
	for _, table := range []string{"journal_archives", "jobs", "history"} {
		t.Run(table, func(t *testing.T) {
			s, _, j := recoveryFixture(t, false)
			defer s.Close()
			j.SkippedSourceHash = j.SourceHash
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			before, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			history, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			op := "INSERT"
			if table == "jobs" {
				op = "UPDATE"
			}
			if _, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_archive BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); e != nil {
				t.Fatal(e)
			}
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e == nil {
				t.Fatal("database failure accepted")
			}
			var count int
			if e = s.db.QueryRow("SELECT count(*) FROM journal_archives").Scan(&count); e != nil {
				t.Fatal(e)
			}
			afterHistory, e := s.History(j.ID)
			if e != nil || count != 0 || before != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(history, afterHistory) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("rollback lost evidence", e)
			}
			if _, e = s.db.Exec("DROP TRIGGER refuse_archive"); e != nil {
				t.Fatal(e)
			}
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			if j = mustJob(t, s); j.State != "skipped" || j.SkippedSourceHash != j.SourceHash {
				t.Fatal("archive lost saved skip")
			}
			var raw string
			if e = s.db.QueryRow("SELECT body FROM journal_archives").Scan(&raw); e != nil {
				t.Fatal(e)
			}
			var archived Job
			if e = json.Unmarshal([]byte(raw), &archived); e != nil || archived.Pending == nil || archived.SkippedSourceHash != j.SourceHash {
				t.Fatal("archive lost skip or journal", e)
			}
		})
	}
}

func TestArchiveJournalFirstPublicationBoundary(t *testing.T) {
	for _, keepStage := range []bool{false, true} {
		t.Run(fmt.Sprint(keepStage), func(t *testing.T) {
			s, _, j := recoveryFixture(t, false)
			defer s.Close()
			f := j.Pending.New[0]
			if keepStage {
				data, e := s.output.ReadFile(f.Stage)
				if e != nil {
					t.Fatal(e)
				}
				if e = s.output.WriteFile(f.Path, data, 0600); e != nil {
					t.Fatal(e)
				}
			} else if e := move(s.output, f.Stage, f.Path, unix.RENAME_NOREPLACE); e != nil {
				t.Fatal(e)
			}
			files, before := recoveryFiles(t, s), recoveryBody(t, s, j.ID)
			if e := s.ArchiveJournal(j.ID, j.Revision, true); e == nil {
				t.Fatal("published first output or identical collision accepted")
			}
			if before != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("refusal changed evidence")
			}
		})
	}
}

func TestArchiveJournalIdentifierOnlyAndCheckedRetry(t *testing.T) {
	for _, changed := range []string{"source", "output"} {
		t.Run(changed, func(t *testing.T) {
			s, _, j := recoveryFixture(t, true)
			defer s.Close()
			m := metadata()
			m.Tags["MUSICBRAINZ_TRACKID"] = []string{idRecording}
			stage := j.Pending.New[0].Stage
			if e := s.output.WriteFile(stage, []byte(audio(t, m.Tags)), 0600); e != nil {
				t.Fatal(e)
			}
			h, e := rootHash(s.output, stage)
			if e != nil {
				t.Fatal(e)
			}
			j.Pending.New[0].Hash = h
			if e = s.save(&j); e != nil {
				t.Fatal(e)
			}
			_, tags, blocked, e := s.JournalRecovery(j.ID)
			if e != nil || blocked != nil || !reflect.DeepEqual(tags, []string{"MUSICBRAINZ_TRACKID"}) {
				t.Fatal(tags, blocked, e)
			}
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if changed == "source" {
				e = s.input.WriteFile(j.Source, []byte("changed"), 0600)
			} else {
				e = s.output.Remove(j.Owned[0].Path)
			}
			if e != nil {
				t.Fatal(e)
			}
			files := recoveryFiles(t, s)
			if e = s.Action(j.ID, j.Revision, "retry"); e == nil {
				t.Fatal("retry bypassed current checks")
			}
			if j = mustJob(t, s); j.State != "held" || j.Pending != nil || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("retry changed files or queued work")
			}
		})
	}
}

// A clean old stage is enough for the policy reason. Its content is never
// inspected as proof that the newly required saved lyrics are present.
func setLyricJournal(t *testing.T, s *Store, j *Job) {
	t.Helper()
	j.Approved.Tags["USLT:ENG"] = []string{"Saved qualified content"}
	j.Approved.Designated["USLT:ENG"] = "uncertain"
	stage := j.Pending.New[0].Stage
	if e := s.output.WriteFile(stage, []byte(audio(t, metadata().Tags)), 0600); e != nil {
		t.Fatal(e)
	}
	h, e := rootHash(s.output, stage)
	if e != nil {
		t.Fatal(e)
	}
	j.Pending.New[0].Hash = h
	if e = s.save(j); e != nil {
		t.Fatal(e)
	}
}

func TestArchiveLyricPolicyTwoSteps(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		t.Run(fmt.Sprint(replacement), func(t *testing.T) {
			s, reopen, j := recoveryFixture(t, replacement)
			defer func() { s.Close() }()
			setLyricJournal(t, s, &j)
			// Use a source format that can retain qualified content in the later
			// fresh copy. The old journal still describes its original stage.
			src := source(t, s, "mp3")
			var e error
			j.Source, e = filepath.Rel(s.InputPath, src)
			if e != nil {
				t.Fatal(e)
			}
			j.SourceHash, e = rootHash(s.input, j.Source)
			if e != nil {
				t.Fatal(e)
			}
			j.ApprovedSourceHash = j.SourceHash
			if _, e = s.db.Exec("UPDATE jobs SET source=? WHERE id=?", j.Source, j.ID); e != nil {
				t.Fatal(e)
			}
			if e = s.save(&j); e != nil {
				t.Fatal(e)
			}
			original := j
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || !strings.Contains(p.Blocked, "journal") {
				t.Fatal("pending policy offered", p.Blocked, e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e == nil {
				t.Fatal("pending policy confirmation accepted")
			}
			_, tags, blocked, e := s.JournalRecovery(j.ID)
			if e != nil || blocked != nil || len(tags) != 0 {
				t.Fatal("clean-stage policy archive unavailable", tags, blocked, e)
			}
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if j.State != "held" || j.Pending != nil || !reflect.DeepEqual(j.Approved, original.Approved) || !strings.Contains(j.Message, "not because of a prohibited staged tag") || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("archive changed policy/files or mislabelled reason")
			}
			s.Close()
			s = reopen()
			var archived string
			if e = s.db.QueryRow("SELECT body FROM journal_archives WHERE job=?", j.ID).Scan(&archived); e != nil || archived != raw {
				t.Fatal("archive evidence lost", e)
			}
			s.cleanupStage(t.Context(), *original.Pending, original.Source, original.SourceHash)
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("restart or cleanup lost archived stage")
			}
			// Archive alone must not publish, even after an explicit retry.
			if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			if e = s.SetSettings(0, false); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "held" || j.Pending != nil || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("archive bypassed the lyric guard", j.Message)
			}
			p, e = s.PreviewLyricPolicy(j.ID)
			if e != nil || p.Blocked != "" {
				t.Fatal(p.Blocked, e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			j = mustJob(t, s)
			if j.State != "held" || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("confirmation queued or changed files")
			}
			if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" || !reflect.DeepEqual(published(t, s, j)["USLT:ENG"], original.Approved.Tags["USLT:ENG"]) {
				t.Fatal("fresh retry lost content", j.Message)
			}
			for path, f := range files {
				if strings.Contains(path, "/library/track.") {
					continue
				}
				if recoveryFiles(t, s)[path] != f {
					t.Fatal("fresh retry changed archive/source/unrelated files", path)
				}
			}
		})
	}
}

func TestArchiveLyricPolicyRollback(t *testing.T) {
	for _, table := range []string{"journal_archives", "jobs", "history"} {
		t.Run(table, func(t *testing.T) {
			s, _, j := recoveryFixture(t, false)
			defer s.Close()
			setLyricJournal(t, s, &j)
			before, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			history, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			op := "INSERT"
			if table == "jobs" {
				op = "UPDATE"
			}
			if _, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_lyric_archive BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); e != nil {
				t.Fatal(e)
			}
			if e = s.ArchiveJournal(j.ID, j.Revision, true); e == nil {
				t.Fatal("archive accepted failed write")
			}
			var count int
			if e = s.db.QueryRow("SELECT count(*) FROM journal_archives").Scan(&count); e != nil {
				t.Fatal(e)
			}
			after, e := s.History(j.ID)
			if e != nil || count != 0 || before != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(history, after) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("archive rollback changed evidence", e)
			}
		})
	}
}
