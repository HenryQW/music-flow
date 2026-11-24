package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Reuse the rich source/link fixture. The source bytes are synthetic: these
// tests check saved decisions and integrity, not audio processing.
func lyricPolicyReviewFixture(t *testing.T, kind string) (*Store, func() *Store, Job, Job) {
	t.Helper()
	s, reopen := testStore(t)
	j, old := linkPair(t, s)
	review := j
	old.Approved.Tags["USLT:ENG"] = []string{"", "Earlier <lyrics>", ""}
	old.Approved.Tags["LOCAL"] = []string{"Keep local values"}
	old.Approved.Designated = map[string]string{"USLT:ENG": "identifier", "LOCAL": "uncertain"}
	old.Approved.Verified["USLT:ENG"] = Verification{Values: []string{"Old lyric evidence"}, Evidence: "Private <evidence>", Check: "Earlier <check>"}
	if e := s.save(&old); e != nil {
		t.Fatal(e)
	}
	if strings.HasPrefix(kind, "linked") {
		if e := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Separate source-link evidence"); e != nil {
			t.Fatal(e)
		}
		j, old = jobAt(t, s, j.Source), jobAt(t, s, old.Source)
	} else {
		// A changed scan keeps the earlier approval, not its source version.
		j.ID, j.Revision, j.Source = old.ID, old.Revision, old.Source
		j.Approved, j.ApprovedSourceHash, j.ApprovalNote = old.Approved, old.ApprovedSourceHash, old.ApprovalNote
		j.Owned, j.PublishedStem, j.Release, j.Correction, j.FieldSources = old.Owned, old.PublishedStem, old.Release, old.Correction, old.FieldSources
		j.SkippedSourceHash = "earlier skipped version"
		if e := s.input.WriteFile(j.Source, []byte("new"), 0600); e != nil {
			t.Fatal(e)
		}
		if e := s.save(&j); e != nil {
			t.Fatal(e)
		}
		old = Job{}
	}
	if strings.Contains(kind, "different") {
		if e := s.DecideIdentity(j.ID, j.Revision, true, []string{"ALBUM"}, "Different <recording> evidence"); e != nil {
			t.Fatal(e)
		}
		j = jobAt(t, s, j.Source)
		j.Draft, j.DraftTitle, j.DraftITunesTitle, j.DraftITunesArtist, j.DraftResolution = review.Draft, review.DraftTitle, review.DraftITunesTitle, review.DraftITunesArtist, review.DraftResolution
		j.Lookup, j.Selected, j.Query, j.MusicBrainz, j.AcoustID, j.ChosenLyrics = review.Lookup, review.Selected, review.Query, review.MusicBrainz, review.AcoustID, review.ChosenLyrics
		j.Proposed.Tags["USLT:ENG"] = []string{"Different identity content; never merge"}
		if e := s.save(&j); e != nil {
			t.Fatal(e)
		}
	}
	return s, reopen, j, old
}

func assertLyricPolicyOnly(t *testing.T, before, after string) {
	t.Helper()
	var want, got map[string]any
	if e := json.Unmarshal([]byte(before), &want); e != nil {
		t.Fatal(e)
	}
	if e := json.Unmarshal([]byte(after), &got); e != nil {
		t.Fatal(e)
	}
	approved := want["Approved"].(map[string]any)
	approved["LyricContentProtected"] = true
	for _, name := range []string{"Designated", "Verified"} {
		decisions, _ := approved[name].(map[string]any)
		for key, value := range decisions {
			if lyricContentKey(key) && (name == "Verified" || value != "") {
				delete(decisions, key)
			}
		}
	}
	want["Revision"] = want["Revision"].(float64) + 1
	if !reflect.DeepEqual(want, got) {
		t.Fatal("policy changed fields outside the earlier approval's lyric decisions and revision")
	}
}

func TestLyricPolicySourceReviewPreserves(t *testing.T) {
	for _, kind := range []string{"changed", "linked", "different", "linked-different"} {
		t.Run(kind, func(t *testing.T) {
			s, reopen, j, old := lyricPolicyReviewFixture(t, kind)
			defer func() { s.Close() }()
			if _, e := s.db.Exec(`UPDATE jobs SET body=json_set(body, '$.UnknownReview', json('{"exact":[1,"<text>"]}'), '$.Approved.Unknown', 'old snapshot unknown', '$.Approved.Verified."USLT:ENG".Unknown', 'raw decision evidence') WHERE id=?`, j.ID); e != nil {
				t.Fatal(e)
			}
			raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
			// Exact evidence must retain whitespace, not just equivalent JSON.
			raw = "\n\t" + raw + "\n"
			if _, e := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); e != nil {
				t.Fatal(e)
			}
			oldRaw := ""
			if old.ID != 0 {
				oldRaw = recoveryBody(t, s, old.ID)
			}
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || p.Blocked != "" {
				t.Fatal("earlier approval unavailable", p.Blocked, e)
			}
			if raw != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("preview changed review or files")
			}
			if kind == "linked" {
				if _, _, blocked, e := s.LinkCancellation(j.ID); e != nil || !errors.Is(blocked, ErrEditionUnsupported) {
					t.Fatal("preview did not refuse unknown evidence", blocked, e)
				}
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			assertLyricPolicyOnly(t, raw, recoveryBody(t, s, j.ID))
			if old.ID != 0 && oldRaw != recoveryBody(t, s, old.ID) {
				t.Fatal("confirmation changed the replaced job")
			}
			got := jobAt(t, s, j.Source)
			if got.ApprovedSourceHash == got.SourceHash || got.State != "review" || !got.Owned[0].External || !reflect.DeepEqual(got.Proposed, j.Proposed) || !reflect.DeepEqual(got.LinkPrior, j.LinkPrior) {
				t.Fatal("policy approved a source, merged review or changed ancestry/ownership")
			}
			if ran, e := s.ProcessOne(t.Context()); ran || e != nil {
				t.Fatal("policy queued publication", e)
			}
			for _, action := range []string{"retry", "rebuild"} {
				if e = s.Action(got.ID, got.Revision, action); e == nil {
					t.Fatal("unapproved review could publish", action)
				}
			}
			var saved string
			if e = s.db.QueryRow("SELECT body FROM lyric_policy_confirmations WHERE job=?", j.ID).Scan(&saved); e != nil {
				t.Fatal(e)
			}
			var record struct {
				PreActionJob, Scope, SourceHash, ApprovedSourceHash, LinkCancellationConsequence string
				Consent                                                                          bool
			}
			if e = json.Unmarshal([]byte(saved), &record); e != nil {
				t.Fatal(e)
			}
			if record.PreActionJob != raw || record.Scope != "Saved Approved snapshot only; no current-source approval or identity decision" || record.SourceHash != j.SourceHash || record.ApprovedSourceHash != j.ApprovedSourceHash || !record.Consent || record.LinkCancellationConsequence != p.LinkCancellationConsequence {
				t.Fatal("confirmation record lost exact scope, versions, raw job or consent")
			}
			history, e := s.History(j.ID)
			if e != nil || strings.Contains(history[len(history)-1].Message, "Private") || !strings.Contains(history[len(history)-1].Message, "earlier saved approval only") {
				t.Fatal("history exposed evidence or lost scope", e)
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("confirmation or refused work changed files")
			}
			s.Close()
			s = reopen()
			assertLyricPolicyOnly(t, raw, recoveryBody(t, s, j.ID))
			// A typed save must refuse unknown evidence and retain the raw record.
			got = jobAt(t, s, j.Source)
			beforeSave := recoveryBody(t, s, got.ID)
			if e = s.save(&got); !errors.Is(e, ErrEditionUnsupported) || beforeSave != recoveryBody(t, s, got.ID) {
				t.Fatal("typed save must refuse unknown evidence without changes", e)
			}
			s.Close()
			s = reopen()
			var retained string
			if e = s.db.QueryRow("SELECT body FROM lyric_policy_confirmations WHERE job=?", j.ID).Scan(&retained); e != nil || saved != retained {
				t.Fatal("restart or later save lost raw pre-action evidence", e)
			}
			if old.ID != 0 && oldRaw != recoveryBody(t, s, old.ID) {
				t.Fatal("replaced job changed after restart")
			}
		})
	}
}

func TestLyricPolicyLinkCancellationBoundary(t *testing.T) {
	for _, action := range []string{"preview-cancel", "confirm", "record-save", "job-save", "history-save"} {
		t.Run(action, func(t *testing.T) {
			s, _, j, old := lyricPolicyReviewFixture(t, "linked")
			defer s.Close()
			raw, oldRaw, files := recoveryBody(t, s, j.ID), recoveryBody(t, s, old.ID), recoveryFiles(t, s)
			history, e := s.History(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil || p.Blocked != "" || p.LinkCancellationConsequence == "" {
				t.Fatal("linked preview", p.Blocked, e)
			}
			if _, _, blocked, e := s.LinkCancellation(j.ID); blocked != nil || e != nil {
				t.Fatal("preview closed cancellation", blocked, e)
			}
			if action != "preview-cancel" {
				if action != "confirm" {
					table, op := "lyric_policy_confirmations", "INSERT"
					if action == "job-save" {
						table, op = "jobs", "UPDATE"
					}
					if action == "history-save" {
						table = "history"
					}
					if _, e = s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_review_policy BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); e != nil {
						t.Fatal(e)
					}
				}
				e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true)
				if action == "confirm" {
					if e != nil {
						t.Fatal(e)
					}
					got := jobAt(t, s, j.Source)
					if _, _, blocked, e := s.LinkCancellation(j.ID); blocked == nil || e != nil {
						t.Fatal("later decision left cancellation open", e)
					}
					if e = s.CancelLink(j.ID, got.Revision, old.ID, old.Revision, true); e == nil {
						t.Fatal("cancellation discarded policy decision")
					}
					assertLyricPolicyOnly(t, raw, recoveryBody(t, s, j.ID))
					if oldRaw != recoveryBody(t, s, old.ID) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
						t.Fatal("closed cancellation changed old job/files")
					}
					return
				}
				if e == nil {
					t.Fatal("failed transaction accepted")
				}
				afterHistory, e := s.History(j.ID)
				var count int
				if e != nil {
					t.Fatal(e)
				}
				if e = s.db.QueryRow("SELECT count(*) FROM lyric_policy_confirmations").Scan(&count); e != nil {
					t.Fatal(e)
				}
				if raw != recoveryBody(t, s, j.ID) || oldRaw != recoveryBody(t, s, old.ID) || count != 0 || !reflect.DeepEqual(history, afterHistory) {
					t.Fatal("transaction failure changed evidence or cancellation revision")
				}
				if _, e = s.db.Exec("DROP TRIGGER refuse_review_policy"); e != nil {
					t.Fatal(e)
				}
			}
			if _, _, blocked, e := s.LinkCancellation(j.ID); blocked != nil || e != nil {
				t.Fatal("preview or rollback closed cancellation", blocked, e)
			}
			if e = s.CancelLink(j.ID, j.Revision, old.ID, old.Revision, true); e != nil {
				t.Fatal(e)
			}
			if got := jobAt(t, s, j.Source); got.Approved != nil || !reflect.DeepEqual(got.Draft, j.LinkPrior.Review.Draft) {
				t.Fatal("prior review not restored")
			}
			if got := jobAt(t, s, old.Source); !reflect.DeepEqual(got.Approved, old.Approved) || got.State != "published" {
				t.Fatal("cancellation changed original approval")
			}
			if !reflect.DeepEqual(files, recoveryFiles(t, s)) {
				t.Fatal("cancellation changed files")
			}
		})
	}
}

func TestLyricPolicySourceReviewRefusals(t *testing.T) {
	for _, kind := range []string{"changed", "linked-different"} {
		for _, reason := range []string{"source", "missing-source", "output", "missing-output", "external-marker", "pending", "instrumental"} {
			t.Run(kind+"/"+reason, func(t *testing.T) {
				s, _, j, _ := lyricPolicyReviewFixture(t, kind)
				defer s.Close()
				p, e := s.PreviewLyricPolicy(j.ID)
				if e != nil || p.Blocked != "" {
					t.Fatal(p.Blocked, e)
				}
				switch reason {
				case "source":
					e = s.input.WriteFile(j.Source, []byte("later change"), 0600)
				case "missing-source":
					e = s.input.Remove(j.Source)
				case "output":
					e = s.output.WriteFile(j.Owned[0].Path, []byte("external edit"), 0600)
				case "missing-output":
					e = s.output.Remove(j.Owned[0].Path)
				case "external-marker":
					_, e = s.db.Exec("UPDATE jobs SET body=json_set(body, '$.Owned[0].External', json('false')) WHERE id=?", j.ID)
				case "pending", "instrumental":
					if reason == "pending" {
						j.Pending = &Journal{Directory: ".staging/keep"}
					} else {
						j.Instrumental = &InstrumentalDecision{Note: "Old saved instrumental evidence"}
					}
					e = s.save(&j)
					if e == nil {
						p, e = s.PreviewLyricPolicy(j.ID)
						if p.Blocked == "" {
							t.Fatal("blocked policy was offered")
						}
					}
				}
				if e != nil {
					t.Fatal(e)
				}
				raw, files := recoveryBody(t, s, j.ID), recoveryFiles(t, s)
				if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e == nil {
					t.Fatal("unsafe review confirmation accepted")
				}
				if raw != recoveryBody(t, s, j.ID) || !reflect.DeepEqual(files, recoveryFiles(t, s)) {
					t.Fatal("refusal changed state/files")
				}
			})
		}
	}
}

func TestLyricPolicyKeepsSourceApprovalGates(t *testing.T) {
	for _, kind := range []string{"changed", "linked"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, _ := lyricPolicyReviewFixture(t, kind)
			defer s.Close()
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			for _, gate := range []string{"identity", "completion", "note"} {
				note, same, complete := "Separate identity evidence", true, true
				if gate == "identity" {
					same = false
				}
				if gate == "completion" {
					complete = false
				}
				if gate == "note" {
					note = ""
				}
				if e = s.Approve(j.ID, j.Revision, *j.Approved, note, same, false, false, complete, j.Profile); e == nil {
					t.Fatal("policy replaced approval gate", gate)
				}
				if raw != recoveryBody(t, s, j.ID) {
					t.Fatal("refused approval changed review")
				}
			}
			if e = s.DecideIdentity(j.ID, j.Revision, true, nil, ""); e == nil {
				t.Fatal("policy established a different identity")
			}
			if e = s.Approve(j.ID, j.Revision, *j.Approved, "Separate same-identity and import approval", true, false, false, true, j.Profile); e != nil {
				t.Fatal("deadlock remains after separate approval", e)
			}
			if got := jobAt(t, s, j.Source); got.ApprovedSourceHash != j.SourceHash || got.State != "queued" {
				t.Fatal("explicit approval did not own the source transition")
			}
		})
	}
}

func TestLyricPolicyDifferentIdentityApproval(t *testing.T) {
	for _, kind := range []string{"changed", "linked"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, _ := lyricPolicyReviewFixture(t, kind)
			defer s.Close()
			if e := s.DecideIdentity(j.ID, j.Revision, true, nil, "Separate different-identity evidence"); e != nil {
				t.Fatal(e)
			}
			j = jobAt(t, s, j.Source)
			p, e := s.PreviewLyricPolicy(j.ID)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.ConfirmLyricPolicy(j.ID, j.Revision, p.Token, true); e != nil {
				t.Fatal(e)
			}
			j = jobAt(t, s, j.Source)
			raw := recoveryBody(t, s, j.ID)
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Different identity approval", false, false, false, false, j.Profile); e == nil {
				t.Fatal("different identity lost completed-import gate")
			}
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); e == nil {
				t.Fatal("different identity lost evidence gate")
			}
			if raw != recoveryBody(t, s, j.ID) {
				t.Fatal("refused different-identity approval changed review")
			}
			if e = s.Approve(j.ID, j.Revision, j.Proposed, "Separate different-identity and import approval", false, false, false, true, j.Profile); e != nil {
				t.Fatal(e)
			}
			got := jobAt(t, s, j.Source)
			if got.State != "queued" || got.ApprovedSourceHash != j.SourceHash || got.Approved.Tags["USLT:ENG"] != nil || got.NewIdentity != "" {
				t.Fatal("different identity approval used the earlier lyrics or did not own the source transition")
			}
		})
	}
}
