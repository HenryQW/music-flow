package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func instrumentalWithdrawalFixture(t *testing.T, kind string) (*Store, func() *Store, Job, Job) {
	t.Helper()
	s, reopen, j, old := lyricPolicyReviewFixture(t, kind)
	if kind == "current" {
		j.State, j.ApprovedSourceHash = "published", j.SourceHash
	}
	if kind == "no-output" {
		j.Owned = nil
	}
	// Insert legacy evidence without a later decision that would close a link.
	j.Instrumental = &InstrumentalDecision{Source: "earlier <source>.flac", SourceHash: "earlier evidence version", Note: "Private <script>instrumental evidence</script>", At: time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)}
	j.LyricRefresh = &LyricChoice{SourceHash: j.SourceHash, LyricFile: LyricFile{Text: "Stale lyric preview"}}
	body, e := json.Marshal(j)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(body), j.ID); e != nil {
		t.Fatal(e)
	}
	var pretty bytes.Buffer
	if e = json.Indent(&pretty, []byte(recoveryBody(t, s, j.ID)), "", "  "); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", "\n"+pretty.String()+"\n", j.ID); e != nil {
		t.Fatal(e)
	}
	return s, reopen, jobAt(t, s, j.Source), old
}

func assertInstrumentalWithdrawalOnly(t *testing.T, before, after string, rev int) {
	t.Helper()
	var want, got map[string]json.RawMessage
	if e := json.Unmarshal([]byte(before), &want); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal([]byte(after), &got); e != nil {
		t.Fatal(e)
	}
	delete(want, "Instrumental")
	delete(want, "LyricRefresh")
	want["Revision"] = json.RawMessage(strconv.Itoa(rev + 1))
	// Compact whitespace only; do not decode unknown numbers through floats.
	for _, fields := range []map[string]json.RawMessage{want, got} {
		for key, value := range fields {
			var compact bytes.Buffer
			if e := json.Compact(&compact, value); e != nil {
				t.Fatal(e)
			}
			fields[key] = compact.Bytes()
		}
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatal("withdrawal changed fields outside Instrumental, LyricRefresh and Revision")
	}
}

func TestLinkCancellationLegacySaveRefusal(t *testing.T) {
	for _, target := range []string{"linked", "replaced", "oversized"} {
		t.Run(target, func(t *testing.T) {
			s, _, j, old := lyricPolicyReviewFixture(t, "linked")
			defer s.Close()
			id := j.ID
			if target == "replaced" {
				id = old.ID
			}
			want := ErrEditionUnsupported
			if target == "oversized" {
				want = ErrEditionRecipientCapacity
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.DraftNote', ?) WHERE id=?`, strings.Repeat("x", MaxInitialRecordBytes), id); err != nil {
					t.Fatal(err)
				}
			} else if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.FutureEvidence', json('{"exact":[1,"<keep>"]}')) WHERE id=?`, id); err != nil {
				t.Fatal(err)
			}
			before, files := initialRawState(t, s), recoveryFiles(t, s)
			_, _, blocked, err := s.LinkCancellation(j.ID)
			if err != nil || !errors.Is(blocked, want) {
				t.Fatalf("preview must report save refusal: blocked=%v err=%v", blocked, err)
			}
			if err = s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); !errors.Is(err, want) {
				t.Fatalf("cancellation must report save refusal: %v", err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("preview or cancellation changed saved data or files")
			}
		})
	}
}

func TestInstrumentalWithdrawalPreserves(t *testing.T) {
	for _, kind := range []string{"current", "changed", "linked", "different", "linked-different", "no-output"} {
		t.Run(kind, func(t *testing.T) {
			s, reopen, j, old := instrumentalWithdrawalFixture(t, kind)
			defer func() { s.Close() }()
			if _, e := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Unknown', json('{"number":1234567890123456789}'), '$.Instrumental.Unknown', json('{"exact":["<old>",1]}'), '$.Approved.Unknown', 'keep') WHERE id=?`, j.ID); e != nil {
				t.Fatal(e)
			}
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			oldRaw := ""
			if old.ID != 0 {
				oldRaw = recoveryBody(t, s, old.ID)
			}
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || p.Blocked == "" || p.WithdrawalBlocked != "" {
				t.Fatal("separate withdrawal unavailable", p, e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e == nil {
				t.Fatal("policy withdrew instrumental evidence")
			}
			if e = s.SetInstrumental(j.ID, j.Revision, false, "", true); e == nil || !strings.Contains(e.Error(), "audited withdrawal") {
				t.Fatal("ordinary status discarded conflict evidence", e)
			}
			if raw != recoveryBody(t, s, j.ID) {
				t.Fatal("preview or rejected actions changed job")
			}
			if kind == "linked" {
				if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || !errors.Is(blocked, ErrEditionUnsupported) {
					t.Fatal("preview did not refuse unknown evidence", blocked, e)
				}
			}
			if e = s.WithdrawConflictingInstrumental(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			assertInstrumentalWithdrawalOnly(t, raw, recoveryBody(t, s, j.ID), j.Revision)
			got := jobAt(t, s, j.Source)
			if got.LyricPolicyConflict() == "" || got.LyricPreview() != nil {
				t.Fatal("withdrawal confirmed policy or revived stale lyrics")
			}
			if e = s.ApplyLyrics(got.ID, got.Revision); e == nil {
				t.Fatal("stale lyric refresh applied")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("withdrawal queued work", e)
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("withdrawal changed files")
			}
			if old.ID != 0 && oldRaw != recoveryBody(t, s, old.ID) {
				t.Fatal("withdrawal changed replaced job")
			}
			if kind == "linked" {
				if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || blocked == nil {
					t.Fatal("withdrawal kept cancellation open", e)
				}
				if e = s.CancelLink(got.ID, got.Revision, old.ID, old.Revision, true); e == nil {
					t.Fatal("cancellation discarded withdrawal")
				}
			}
			var saved string
			if e = s.db.QueryRow("SELECT body FROM instrumental_withdrawals WHERE job=?", j.ID).Scan(&saved); e != nil {
				t.Fatal(e)
			}
			var record struct {
				PreActionJob, PreviousInstrumental, Scope, Source, SourceHash, ApprovedSourceHash, Preview, LinkCancellationConsequence string
				Consent                                                                                                                 bool
				At                                                                                                                      time.Time
			}
			if e = json.Unmarshal([]byte(saved), &record); e != nil {
				t.Fatal(e)
			}
			var previous map[string]json.RawMessage
			if e = json.Unmarshal([]byte(raw), &previous); e != nil {
				t.Fatal(e)
			}
			if record.PreActionJob != raw || record.PreviousInstrumental != string(previous["Instrumental"]) || record.Scope != "Earlier saved instrumental decision only; no lyric policy, current-source approval or identity decision" || record.Source != j.Source || record.SourceHash != j.SourceHash || record.ApprovedSourceHash != j.ApprovedSourceHash || record.Preview != p.Token || record.LinkCancellationConsequence != p.LinkCancellationConsequence || !record.Consent || record.At.IsZero() {
				t.Fatal("lost raw evidence, scope, versions, preview or consent")
			}
			history, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			message := history[len(history)-1].Message
			if strings.Contains(message, "Private") || !strings.Contains(message, "instrumental decision withdrawn") {
				t.Fatal("History lost action or exposed evidence", message)
			}
			s.Close()
			s = reopen()
			assertInstrumentalWithdrawalOnly(t, raw, recoveryBody(t, s, j.ID), j.Revision)
			got = jobAt(t, s, j.Source)
			if e = s.ConfirmLyricPolicy(j.ID, got.Revision, p.Token, true); e == nil {
				t.Fatal("old preview accepted after withdrawal")
			}
			fresh, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || fresh.Blocked != "" {
				t.Fatal("fresh policy preview unavailable", fresh.Blocked, e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, got.Revision, fresh.Token, true); e != nil {
				t.Fatal(e)
			}
			got = jobAt(t, s, j.Source)
			beforeSave := recoveryBody(t, s, got.ID)
			if e = s.save(&got); !errors.Is(e, ErrEditionUnsupported) || beforeSave != recoveryBody(t, s, got.ID) {
				t.Fatal("typed save must refuse unknown evidence without changes", e)
			}
			s.Close()
			s = reopen()
			var retained string
			if e = s.db.QueryRow("SELECT body FROM instrumental_withdrawals WHERE job=?", j.ID).Scan(&retained); e != nil || saved != retained {
				t.Fatal("later policy/save/restart lost old evidence", e)
			}
		})
	}
}

func TestInstrumentalWithdrawalRefusals(t *testing.T) {
	for _, reason := range []string{"consent", "revision", "token", "missing-token", "raw-change", "external-marker", "source", "missing-source", "output", "missing-output", "pending", "queued", "active", "replaced", "replaced-by", "no-approval", "no-source-hash", "no-instrumental", "no-policy-conflict", "decision-only", "empty-values", "record-save", "job-save", "history-save", "preview-cancel"} {
		t.Run(reason, func(t *testing.T) {
			s, _, j, old := instrumentalWithdrawalFixture(t, "linked")
			defer s.Close()
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			rev, token, consent := j.Revision, p.Token, true
			refresh := false
			switch reason {
			case "consent":
				consent = false
			case "revision":
				rev--
			case "token":
				token = "wrong"
			case "missing-token":
				token = ""
			case "raw-change":
				_, e = s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Unknown', 'changed') WHERE id=?", j.ID)
			case "external-marker":
				_, e = s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Owned[0].External', json('false')) WHERE id=?", j.ID)
			case "source":
				e = s.input.WriteFile(j.Source, []byte("changed"), 0600)
			case "missing-source":
				e = s.input.Remove(j.Source)
			case "output":
				e = s.output.WriteFile(j.Owned[0].Path, []byte("edited"), 0600)
			case "missing-output":
				e = s.output.Remove(j.Owned[0].Path)
			case "pending":
				j.Pending = &Journal{Directory: ".staging/keep"}
				refresh = true
			case "queued", "active", "replaced":
				j.State = reason
				refresh = true
			case "replaced-by":
				j.ReplacedBy = 42
				refresh = true
			case "no-approval":
				j.Approved = nil
				refresh = true
			case "no-source-hash":
				j.SourceHash = ""
				refresh = true
			case "no-instrumental":
				j.Instrumental = nil
				refresh = true
			case "no-policy-conflict":
				j.Approved.Designated, j.Approved.Verified = nil, nil
				j.Approved.LyricContentProtected = true
				refresh = true
			case "decision-only", "empty-values":
				j.Approved.Tags = nil
				if reason == "empty-values" {
					j.Approved.Tags = map[string][]string{"USLT:ENG": {"", ""}}
				}
				j.Approved.Lyrics = ""
				refresh = true
			case "record-save", "job-save", "history-save":
				table, op := "instrumental_withdrawals", "INSERT"
				if reason == "job-save" {
					table, op = "jobs", "UPDATE"
				}
				if reason == "history-save" {
					table = "history"
				}
				_, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_withdrawal BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table))
			}
			if e != nil {
				t.Fatal(e)
			}
			if refresh {
				if e = s.save(&j); e != nil {
					t.Fatal(e)
				}
				p, e = s.PreviewLyricPolicy(j.ID)
				if e != nil || p.WithdrawalBlocked == "" {
					t.Fatal("unsafe withdrawal offered", e)
				}
				rev, token = j.Revision, p.Token
			}
			raw, oldRaw, files := recoveryBody(t, s, j.ID), recoveryBody(t, s, old.ID), recoveryFiles(t, s)
			history, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			if reason != "preview-cancel" {
				if e = s.WithdrawConflictingInstrumental(j.ID, rev, token, consent); e == nil {
					t.Fatal("unsafe withdrawal accepted")
				}
			}
			after, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			var count int
			if e = s.db.QueryRow("SELECT count(*) FROM instrumental_withdrawals").Scan(&count); e != nil {
				t.Fatal(e)
			}
			if raw != recoveryBody(t, s, j.ID) || oldRaw != recoveryBody(t, s, old.ID) || count != 0 || !reflect.DeepEqual(history, after) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("refusal/rollback changed saved evidence, files or History")
			}
			if strings.HasSuffix(reason, "-save") || reason == "preview-cancel" || reason == "consent" || reason == "token" || reason == "revision" || reason == "missing-token" {
				if strings.HasSuffix(reason, "-save") {
					if _, e = s.db.Exec("DROP TRIGGER refuse_withdrawal"); e != nil {
						t.Fatal(e)
					}
				}
				if e = s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); e != nil {
					t.Fatal("preview/refusal/rollback closed cancellation", e)
				}
				if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("cancellation changed files")
				}
			}
			if reason == "decision-only" || reason == "empty-values" {
				if p.Blocked != "" {
					t.Fatal("decision-only evidence required withdrawal", p.Blocked)
				}
				if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
					t.Fatal(e)
				}
				if !reflect.DeepEqual(jobAt(t, s, j.Source).Instrumental, j.Instrumental) {
					t.Fatal("decision-only policy discarded instrumental status")
				}
			}
		})
	}
}

func TestEmptyLyricValuesPreserveLinkCancellation(t *testing.T) {
	s, _, j, old := instrumentalWithdrawalFixture(t, "linked")
	defer s.Close()
	if _, e := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.Approved.Tags', json('{"USLT:ENG":["",""]}'), '$.Approved.Lyrics', '') WHERE id=?`, j.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || blocked != nil {
		t.Fatal("fixture cannot cancel link", blocked, e)
	}
	p, e := s.PreviewLyricPolicy(j.ID)
	if e != nil || p.Blocked != "" || p.WithdrawalBlocked == "" {
		t.Fatal("empty lyrics offered instrumental withdrawal or blocked policy", p, e)
	}
	if e = s.WithdrawConflictingInstrumental(j.ID, j.Revision, p.Token, true); e == nil {
		t.Fatal("empty lyrics allowed instrumental withdrawal")
	}
	if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || blocked != nil {
		t.Fatal("refused withdrawal closed cancellation", blocked, e)
	}
	if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
		t.Fatal(e)
	}
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got.Instrumental, j.Instrumental) {
		t.Fatal("policy confirmation changed instrumental decision")
	}
	if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || blocked == nil {
		t.Fatal("confirmed policy did not close cancellation", blocked, e)
	}
	if e = s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); e == nil {
		t.Fatal("cancellation discarded a later policy decision")
	}
}

func TestInstrumentalWithdrawalSeparateApprovals(t *testing.T) {
	s, _, j, _ := instrumentalWithdrawalFixture(t, "changed")
	defer s.Close()
	p, e := s.PreviewLyricPolicy(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.WithdrawConflictingInstrumental(j.ID, j.Revision, p.Token, true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	if e = s.Approve(j.ID, j.Revision, *j.Approved, "Separate identity evidence", true, false, false, true, j.Profile); e == nil {
		t.Fatal("withdrawal bypassed policy approval")
	}
	p, e = s.PreviewLyricPolicy(j.ID)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
		t.Fatal(e)
	}
	j = jobAt(t, s, j.Source)
	for _, gate := range []string{"identity", "import", "note"} {
		note, same, complete := "Separate identity evidence", true, true
		if gate == "identity" {
			same = false
		}
		if gate == "import" {
			complete = false
		}
		if gate == "note" {
			note = ""
		}
		if e = s.Approve(j.ID, j.Revision, *j.Approved, note, same, false, false, complete, j.Profile); e == nil {
			t.Fatal("withdrawal replaced separate approval", gate)
		}
	}
	if e = s.Approve(j.ID, j.Revision, *j.Approved, "Separate identity and completed import approval", true, false, false, true, j.Profile); e != nil {
		t.Fatal(e)
	}
	if got := jobAt(t, s, j.Source); got.State != "queued" || got.ApprovedSourceHash != j.SourceHash {
		t.Fatal("separate approval did not own transition")
	}
}
