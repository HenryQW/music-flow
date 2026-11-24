package flow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func lyricPolicyFixture(t *testing.T) (*Store, func() *Store, Job) {
	t.Helper()
	s, reopen, j := recoveryFixture(t, true)
	j.Pending = nil
	j.SkippedSourceHash = j.SourceHash
	j.Approved.Tags["USLT:ENG"] = []string{"", "Saved <lyric>", "", "last"}
	j.Approved.Tags["SYLT:ENG"] = []string{"Saved timed text"}
	j.Approved.Tags["LYRICS:ID"] = []string{"Earlier omitted text"}
	j.Approved.Tags["USLT:FINGERPRINT"] = []string{"Earlier omitted fingerprint suffix"}
	j.Approved.Designated["USLT:ENG"] = "identifier"
	j.Approved.Designated["SYLT:ENG"] = "uncertain"
	j.Approved.Designated["USLT:absent"] = "identifier"
	j.Approved.Designated["LYRICS"] = "" // No decision to remove.
	j.Approved.Verified = map[string]Verification{
		"USLT:ENG":    {Values: slices.Clone(j.Approved.Tags["USLT:ENG"]), Evidence: "Old <evidence>", Check: "Old <check>"},
		"SYLT:ENG":    {Values: []string{"stale"}, Evidence: "Old stale evidence"},
		"USLT:absent": {Values: []string{"", "Decision-only text"}, Evidence: "Old absent evidence"},
		"OTHER_ID":    {Values: []string{"keep"}, Evidence: "Keep identifier evidence"},
	}
	if e := s.save(&j); e != nil {
		t.Fatal(e)
	}
	return s, reopen, j
}

func TestLyricPolicyRejectsUnsupportedInspectionEvidence(t *testing.T) {
	s, _, j := lyricPolicyFixture(t)
	defer s.Close()
	observed := inspectObservation(t, s, pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording))
	search, err := json.Marshal(observed.RecordingSearch)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.RecordingSearch', json(?), '$.FutureInspectionEvidence', 1) WHERE id=?`, string(search), j.ID); err != nil {
		t.Fatal(err)
	}
	var before string
	if err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Get(j.ID); err == nil {
		t.Fatal("unsupported inspection evidence was not protected")
	}
	p, previewErr := s.PreviewLyricPolicy(j.ID)
	if previewErr == nil && p.Blocked == "" {
		if err = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); err == nil {
			t.Error("lyric policy confirmation accepted unsupported inspection evidence")
		}
	}
	var after string
	if err = s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != before {
		t.Fatal("lyric policy changed protected evidence", err)
	}
	if previewErr == nil && p.Blocked == "" {
		t.Fatal("lyric policy preview accepted unsupported inspection evidence")
	}
}

func TestLyricPolicyConfirmationPreserves(t *testing.T) {
	s, reopen, j := lyricPolicyFixture(t)
	defer func() { s.Close() }()
	if _, e := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Future', json('{"keep":[1,"text"]}'), '$.Approved.Future', 'approved unknown', '$.Approved.Verified."USLT:ENG".Future', 'old unknown evidence', '$.Approved.Verified.OTHER_ID.Future', 'non-lyric unknown') WHERE id=?`, j.ID); e != nil {
		t.Fatal(e)
	}
	before, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
	p, e := s.PreviewLyricPolicy(j.ID)
	if e != nil || p.Blocked != "" || len(p.Tags) != 6 {
		t.Fatalf("preview: %+v %v", p, e)
	}
	states := map[string]string{}
	for _, tag := range p.Tags {
		states[tag.Key] = tag.VerificationStatus
	}
	if !strings.HasPrefix(states["USLT:ENG"], "Full:") || !strings.HasPrefix(states["SYLT:ENG"], "Stale:") || !strings.HasPrefix(states["USLT:absent"], "Decision only:") || p.Sidecar != j.Approved.Value("LYRICS") {
		t.Fatal("preview lost decision scope or canonical sidecar", states)
	}
	if before != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("preview changed saved state or files")
	}
	if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
		t.Fatal(e)
	}
	assertLyricPolicyOnly(t, before, recoveryBody(t, s, j.ID))
	var evidence string
	if e = s.db.QueryRow("SELECT body FROM lyric_policy_confirmations WHERE job=?", j.ID).Scan(&evidence); e != nil {
		t.Fatal(e)
	}
	for _, value := range []string{"old unknown evidence", "Old absent evidence", "Old stale evidence", `"Consent":true`, `"PreviousProtected":false`} {
		if !strings.Contains(evidence, value) {
			t.Fatal("lost prior evidence or consent", value, evidence)
		}
	}
	history, e := s.History(j.ID)
	if e != nil || !strings.Contains(history[len(history)-1].Message, "explicitly confirmed") || strings.Contains(history[len(history)-1].Message, "<evidence>") {
		t.Fatal("history", history, e)
	}
	if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("confirmation changed files")
	}
	if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
		t.Fatal("confirmation queued work", e)
	}
	s.Close()
	s = reopen()
	var retained string
	if e = s.db.QueryRow("SELECT body FROM lyric_policy_confirmations WHERE job=?", j.ID).Scan(&retained); e != nil || retained != evidence {
		t.Fatal("restart lost evidence", e)
	}
	j = mustJob(t, s)
	if j.State != "held" || j.Approved.checkLyricContent() != nil {
		t.Fatal("confirmation changed state or left policy conflict")
	}
	if e = s.Action(j.ID, j.Revision, "retry"); e != nil {
		t.Fatal(e)
	}
	if j = mustJob(t, s); j.State != "skipped" || j.SkippedSourceHash != j.SourceHash {
		t.Fatal("separate retry lost skip")
	}
	if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
		t.Fatal("skip retry changed files")
	}
}

func TestLyricPolicyConfirmationRefusals(t *testing.T) {
	for _, name := range []string{"consent", "stale", "missing-preview", "wrong-preview", "changed-preview", "source", "missing-source", "output", "missing-output", "instrumental", "queued", "active", "pending", "no-approval", "no-source-hash", "replaced", "no-conflict", "record-save", "job-save", "history-save"} {
		t.Run(name, func(t *testing.T) {
			s, _, j := lyricPolicyFixture(t)
			defer s.Close()
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			rev, token, consent := j.Revision, p.Token, true
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			switch name {
			case "consent":
				consent = false
			case "stale":
				rev--
			case "missing-preview":
				token = ""
			case "wrong-preview":
				token = "wrong"
			case "changed-preview":
				_, e = s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Future', 'changed without revision') WHERE id=?", j.ID)
				must(e)
			case "source":
				must(s.input.WriteFile(j.Source, []byte("changed"), 0600))
			case "missing-source":
				must(s.input.Remove(j.Source))
			case "output":
				must(s.output.WriteFile(j.Owned[0].Path, []byte("changed"), 0600))
			case "missing-output":
				must(s.output.Remove(j.Owned[0].Path))
			case "instrumental":
				j.Instrumental = &InstrumentalDecision{Note: "Keep conflicting evidence"}
			case "queued", "active":
				j.State = name
			case "pending":
				j.Pending = &Journal{Directory: ".staging/held"}
			case "no-approval":
				j.Approved = nil
			case "no-source-hash":
				j.SourceHash = ""
			case "replaced":
				j.State, j.ReplacedBy = "replaced", 42
			case "no-conflict":
				j.Approved = &Metadata{Tags: metadata().Tags, LyricContentProtected: true}
			case "record-save", "job-save", "history-save":
				table, op := "lyric_policy_confirmations", "INSERT"
				if name == "job-save" {
					table, op = "jobs", "UPDATE"
				}
				if name == "history-save" {
					table = "history"
				}
				_, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_policy BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table))
				must(e)
			}
			if slices.Contains([]string{"instrumental", "queued", "active", "pending", "no-approval", "no-source-hash", "replaced", "no-conflict"}, name) {
				must(s.save(&j))
				rev = j.Revision
				p, e = s.PreviewLyricPolicy(j.ID)
				must(e)
				token = p.Token
				if p.Blocked == "" {
					t.Fatal("unsafe preview offered")
				}
			}
			before, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			history, e := s.History(j.ID)
			must(e)
			if e = s.ConfirmLyricPolicy(j.ID, rev, token, consent); e == nil {
				t.Fatal("unsafe confirmation accepted")
			}
			after, e := s.History(j.ID)
			must(e)
			var count int
			must(s.db.QueryRow("SELECT count(*) FROM lyric_policy_confirmations").Scan(&count))
			if count != 0 || before != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(history, after) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("refusal or rollback changed evidence/files")
			}
		})
	}
}

func TestLyricPolicyFreshPublication(t *testing.T) {
	for _, ext := range []string{"mp3", "m4a"} {
		t.Run(ext, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			source(t, s, ext)
			if _, e := s.Scan(t.Context()); e != nil {
				t.Fatal(e)
			}
			j := mustJob(t, s)
			if e := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.Message)
			}
			j.Approved.Tags["USLT:ENG"] = []string{"Saved qualified lyric text"}
			j.Approved.Designated = map[string]string{"USLT:ENG": "uncertain"}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			files := recoveryFiles(t, s)
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || p.Blocked != "" {
				t.Fatal(p.Blocked, e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("policy changed files")
			}
			j = mustJob(t, s)
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("policy queued work", e)
			}
			if e = s.Action(j.ID, j.Revision, "rebuild"); e != nil {
				t.Fatal(e)
			}
			j = runJob(t, s)
			if ext == "mp3" {
				if j.State != "published" || !slices.Equal(published(t, s, j)["USLT:ENG"], j.Approved.Tags["USLT:ENG"]) {
					t.Fatal("supported content not published", j.Message)
				}
			} else {
				if j.State == "published" || !strings.Contains(j.Message, "USLT:ENG") {
					t.Fatal("unsupported read-back not refused", j.Message)
				}
				for path, file := range files {
					if recoveryFiles(t, s)[path] != file {
						t.Fatal("failed read-back changed old files", path)
					}
				}
			}
			if h, e := rootHash(s.input, j.Source); e != nil || h != j.SourceHash {
				t.Fatal("source changed", e)
			}
		})
	}
}

func TestLyricPolicyLegacyKinds(t *testing.T) {
	for _, kind := range []string{"identifier", "uncertain", "verified", "stale", "decision-only", "instrumental-decision-only", "suffix-id", "suffix-fingerprint"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j := recoveryFixture(t, false)
			defer s.Close()
			j.Pending = nil
			key := "USLT:ENG"
			if kind == "suffix-id" {
				key = "LYRICS:ID"
			}
			if kind == "suffix-fingerprint" {
				key = "USLT:FINGERPRINT"
			}
			j.Approved.Tags[key] = []string{"", "Saved text", ""}
			switch kind {
			case "identifier", "uncertain":
				j.Approved.Designated[key] = kind
			case "verified", "stale", "decision-only", "instrumental-decision-only":
				values := slices.Clone(j.Approved.Tags[key])
				if kind == "stale" {
					values = []string{"Older text"}
				}
				if kind == "decision-only" || kind == "instrumental-decision-only" {
					delete(j.Approved.Tags, key)
				}
				if kind == "instrumental-decision-only" {
					delete(j.Approved.Tags, "LYRICS")
					j.Instrumental = &InstrumentalDecision{Source: j.Source, SourceHash: j.SourceHash, Note: "Keep the lyric-free instrumental decision"}
				}
				j.Approved.Verified = map[string]Verification{key: {Values: values, Evidence: "Keep old evidence"}}
			}
			if e := s.save(&j); e != nil {
				t.Fatal(e)
			}
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || p.Blocked != "" {
				t.Fatal("legacy kind unavailable", p.Blocked, e)
			}
			files := recoveryFiles(t, s)
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			got := mustJob(t, s)
			if !got.Approved.LyricContentProtected || got.Approved.checkLyricContent() != nil || !reflect.DeepEqual(j.Approved.Tags, got.Approved.Tags) || got.State != j.State || !reflect.DeepEqual(got.Instrumental, j.Instrumental) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("policy kind changed content/files or left conflict")
			}
		})
	}
}
