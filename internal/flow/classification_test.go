package flow

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func saveClassification(t *testing.T, s *Store, j Job, result string) Job {
	t.Helper()
	if err := s.SetClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true, result, "Catalogue <edition> page 3", "Release-wide <reasoning>, not composer presence", true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestClassificationDraftOnlyAndApprovalBlock(t *testing.T) {
	for _, identity := range []string{"manual", "iTunes", "different"} {
		t.Run(identity, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			var j Job
			var src string
			var f *fakeMusicBrainz
			if identity == "different" {
				j, src, f = differentRelationshipReview(t, s, true)
			} else {
				j, src, f = reviewedRelationships(t, s, identity)
			}
			calls := f.count()
			for _, result := range []string{"Classical", "Non-classical", "Uncertain"} {
				before := j
				draft := form(j)
				draft["TITLE"], draft[NoteField] = "Unsaved edited title", "Unsaved identity note"
				if err := s.SetClassificationDraft(j.ID, j.Revision, j.SourceHash, draft, true, result, "Catalogue <edition>", "Independent <reasoning>\nSecond line", true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				d := j.DraftClassification
				if d == nil || d.Source != j.Source || d.SourceHash != j.SourceHash || d.Result != result || d.At.IsZero() || !reflect.DeepEqual(d.Identity, *before.DraftTitle) {
					t.Fatal("draft lacks exact source, identity, result or consent")
				}
				want := before
				want.Revision, want.DraftClassification = j.Revision, d
				if !reflect.DeepEqual(want, j) {
					t.Fatal("classification changed other review, metadata, approval or output")
				}
				s.Close()
				s = reopen()
				if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) {
					t.Fatal("restart changed draft")
				}
				approvals := []func() error{func() error {
					return s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile)
				}}
				if identity != "different" {
					approvals = append(approvals, func() error {
						return s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true)
					})
				}
				for _, approve := range approvals {
					if err := approve(); err == nil || !strings.Contains(err.Error(), "explicitly discard") {
						t.Fatal("draft did not block final approval with a useful action", err)
					}
				}
				if !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
					t.Fatal("refused approval changed review")
				}
				if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
					t.Fatal("draft queued work", err)
				}
				if err := checkOwned(s.output, j.Owned); err != nil {
					t.Fatal("output changed", err)
				}
				if h, err := fileHash(src); err != nil || h != j.SourceHash {
					t.Fatal("source changed", err)
				}
				if err := s.SetClassificationDraft(j.ID, j.Revision, j.SourceHash, draft, false, "", "", "", true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				before.Revision = j.Revision
				if !reflect.DeepEqual(before, j) {
					t.Fatal("discard changed other review data")
				}
			}
			if f.count() != calls {
				t.Fatal("classification asked a provider")
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Separate final identity approval", false, false, false, true, j.Profile); err != nil {
				t.Fatal("explicit discard did not restore separate approval", err)
			}
			approved := jobAt(t, s, j.Source)
			if approved.DraftClassification != nil || approved.Approved.Value("ARTIST") != j.Shown("ARTIST") || approved.Approved.Value("ALBUMARTIST") != j.Shown("ALBUMARTIST") {
				t.Fatal("discarded classification supplied artist mapping")
			}
		})
	}
}

func TestClassificationDraftBoundaryAndAuthority(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, src, f := reviewedRelationships(t, s, "manual")
	original, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"consent", "result", "reference", "reasoning", "long", "invalid-text", "revision", "source", "bytes", "unreviewed", "old-approval", "consent-time", "identity-note", "identity-hash", "tuple", "structure", "duration", "positions", "conflict", "pending"} {
		t.Run(reason, func(t *testing.T) {
			current := jobAt(t, s, j.Source)
			// Each test starts from a separately decoded copy of the valid identity.
			valid := current
			result, reference, note, consent := "Uncertain", "Catalogue", "Evidence", true
			rev, hash, draft := current.Revision, current.SourceHash, form(current)
			switch reason {
			case "consent":
				consent = false
			case "result":
				result = ""
			case "reference":
				reference = "  "
			case "reasoning":
				note = "\n"
			case "long":
				reference = strings.Repeat("界", 667)
			case "invalid-text":
				note = "bad\x00text"
			case "revision":
				rev--
			case "source":
				hash = "wrong"
			case "bytes":
				if err := os.WriteFile(src, []byte("unscanned"), 0600); err != nil {
					t.Fatal(err)
				}
			case "unreviewed":
				current.Title, current.DraftTitle = current.DraftTitle, nil
				current.Proposed.Tags["GENRE"], current.Proposed.Tags["COMPOSER"] = []string{"Classical"}, []string{"Same name"}
			case "old-approval":
				current.Approved = &current.Proposed
			case "consent-time":
				current.DraftTitle = &TitleChoice{Evidence: current.DraftTitle.Evidence, Note: "No consent"}
			case "identity-note":
				current.DraftTitle.Note = ""
			case "identity-hash":
				current.DraftTitle.Evidence.SourceHash = "old source"
			case "tuple":
				current.DraftTitle.Evidence.Release = secondRecordingID
			case "structure":
				current.DraftTitle.Evidence.TitleStructure = false
			case "duration":
				current.Duration = 0
			case "positions":
				draft["TRACKNUMBER"] = "2/2"
			case "conflict":
				current.MusicBrainz.Recording = secondRecordingID
			case "pending":
				current.Pending = &Journal{}
			}
			// Store only the mutated fixture, not request failures.
			if reason == "unreviewed" || reason == "old-approval" || reason == "consent-time" || reason == "identity-note" || reason == "identity-hash" || reason == "tuple" || reason == "structure" || reason == "duration" || reason == "conflict" || reason == "pending" {
				if err := s.save(&current); err != nil {
					t.Fatal(err)
				}
				rev = current.Revision
			}
			before := jobAt(t, s, j.Source)
			history, _ := s.History(j.ID)
			calls := f.count()
			if err := s.SetClassificationDraft(j.ID, rev, hash, draft, true, result, reference, note, consent); err == nil {
				t.Fatal("unsafe draft accepted", reason)
			}
			after, _ := s.History(j.ID)
			if !reflect.DeepEqual(before, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) || f.count() != calls {
				t.Fatal("rejection changed state or called provider")
			}
			if err := os.WriteFile(src, original, 0600); err != nil {
				t.Fatal(err)
			}
			// Reload the immutable original fixture to avoid shared pointer mutations.
			valid.DraftTitle, valid.MusicBrainz, valid.Proposed = j.DraftTitle, j.MusicBrainz, j.Proposed
			valid.Title, valid.Approved, valid.Pending, valid.Duration = j.Title, j.Approved, j.Pending, j.Duration
			valid.Revision = before.Revision
			if err := s.save(&valid); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClassificationDraftLifecycleAndRollback(t *testing.T) {
	for _, action := range []string{"skip", "identity-consent", "scan", "identity-return"} {
		t.Run(action, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			var src string
			if action == "identity-return" {
				j, src, _ = differentRelationshipReview(t, s, true)
			} else {
				j, src, _ = reviewedRelationships(t, s, "manual")
			}
			j = saveClassification(t, s, j, "Classical")
			var err error
			switch action {
			case "skip":
				err = s.Action(j.ID, j.Revision, "skip")
			case "identity-consent":
				err = s.ReviewTitle(j.ID, j.Revision, form(j), "New independent identity consent", true)
			case "identity-return":
				err = s.DecideIdentity(j.ID, j.Revision, false, nil, "")
			case "scan":
				err = taglib.WriteTags(src, map[string][]string{"COMMENT": {"New synthetic bytes"}}, 0)
				if err == nil {
					_, err = s.Scan(t.Context())
				}
			}
			got := jobAt(t, s, j.Source)
			if err != nil || got.DraftClassification != nil || !reflect.DeepEqual(got.Approved, j.Approved) || !reflect.DeepEqual(got.Owned, j.Owned) {
				t.Fatal("unsafe draft lifecycle", err)
			}
			if action == "skip" {
				if err = s.Action(got.ID, got.Revision, "review"); err != nil {
					t.Fatal(err)
				}
				if jobAt(t, s, j.Source).DraftClassification != nil {
					t.Fatal("return revived draft")
				}
			}
		})
	}
	for _, action := range []string{"save", "discard", "accept"} {
		for _, table := range []string{"jobs", "history"} {
			t.Run(action+"/"+table, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j, _, _ := reviewedRelationships(t, s, "manual")
				if action == "discard" {
					j = saveClassification(t, s, j, "Uncertain")
				}
				if action == "accept" {
					j = saveClassification(t, s, j, "Non-classical")
				}
				history, _ := s.History(j.ID)
				op := "UPDATE"
				if table == "history" {
					op = "INSERT"
				}
				if _, err := s.db.Exec(fmt.Sprintf("CREATE TRIGGER refuse_classification BEFORE %s ON %s BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END", op, table)); err != nil {
					t.Fatal(err)
				}
				var err error
				if action == "accept" {
					err = s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true)
				} else {
					err = s.SetClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), action == "save", "Uncertain", "Catalogue", "Reasoning", true)
				}
				after, _ := s.History(j.ID)
				if err == nil || !strings.Contains(err.Error(), "synthetic failure") || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) || !reflect.DeepEqual(history, after) {
					t.Fatal("draft save was not atomic", err)
				}
			})
		}
	}
}

func TestClassificationDraftLinkAndFrozenInitial(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _, _ := reviewedRelationships(t, s, "manual")
	putSource(t, s, "Other/peer.m4a", releaseTags("1/1", "1/1", "Independent peer"))
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	peer := jobAt(t, s, "Other/peer.m4a")
	peer = prepareInitial(t, s, peer, initialInput(peer))
	j = prepareInitial(t, s, j, initialInput(j))
	number, err := s.PreviewInitial(revisions(j, peer))
	if err != nil {
		t.Fatal(err)
	}
	j = saveClassification(t, s, j, "Non-classical")
	preview, _ := s.initialPreview()
	if err = s.ApplyInitial(number, true); err == nil || !strings.Contains(err.Error(), "explicitly discard") {
		t.Fatal("frozen initial approval did not block draft", err)
	}
	if got, _ := s.initialPreview(); !reflect.DeepEqual(preview, got) || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
		t.Fatal("refusal changed frozen selection or review")
	}
	if !reflect.DeepEqual(peer, jobAt(t, s, peer.Source)) {
		t.Fatal("blocked member changed or authorized another member")
	}
	_, old := linkPair(t, s)
	prior := j
	if err = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same recording and exact edition"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	linked, old, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil || linked.DraftClassification != nil || !reflect.DeepEqual(linked.LinkPrior.Review.DraftClassification, prior.DraftClassification) {
		t.Fatal("link did not preserve draft solely for cancellation", err, blocked)
	}
	if err = s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	prior.Revision = j.Revision
	if !reflect.DeepEqual(prior, j) {
		t.Fatal("link cancellation did not restore exact draft and review")
	}
	if err = checkOwned(s.output, old.Owned); err != nil {
		t.Fatal(err)
	}
	old = jobAt(t, s, old.Source)
	if err = s.Link(j.ID, j.Revision, old.ID, old.Revision, "Same edition"); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err = s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	_, _, blocked, err = s.LinkCancellation(j.ID)
	if err != nil || blocked == nil {
		t.Fatal("later identity decision left cancellation open", err)
	}
	if b, err := os.ReadFile(filepath.Join(s.OutputPath, "library/unrelated.txt")); err != nil || string(b) != "unrelated" {
		t.Fatal("unrelated output changed", err)
	}
}

func acceptClassification(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

// forceAcceptConsent bypasses the consent gate to prove the final recheck.
func forceAcceptConsent(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	d := *j.DraftClassification
	d.AcceptConsent = time.Now().UTC()
	j.DraftClassification = &d
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestClassificationAcceptanceRebuildAndRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, _, f := reviewedRelationships(t, s, "manual")
	calls := f.count()
	j = saveClassification(t, s, j, "Non-classical")
	for _, refused := range []struct {
		name    string
		rev     int
		hash    string
		consent bool
	}{{"consent", j.Revision, j.SourceHash, false}, {"revision", j.Revision - 1, j.SourceHash, true}, {"source", j.Revision, "wrong", true}} {
		if err := s.AcceptClassificationDraft(j.ID, refused.rev, refused.hash, form(j), refused.consent); err == nil || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
			t.Fatal("stale or unconsented acceptance saved", refused.name, err)
		}
	}
	draft := *j.DraftClassification
	j = acceptClassification(t, s, j)
	if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil {
		t.Fatal("repeated acceptance replaced consent")
	}
	if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err == nil || !strings.Contains(err.Error(), "explicitly discard") {
		t.Fatal("accepted draft entered the initial library", err)
	}
	s.Close()
	s = reopen()
	if got := jobAt(t, s, j.Source); !reflect.DeepEqual(got, j) || got.Approved != nil || got.Classification != nil {
		t.Fatal("acceptance consent changed approval or did not survive restart")
	}
	j = approveMapping(t, s, j)
	c := j.Classification
	if c == nil {
		t.Fatal("missing accepted classification")
	}
	draft.AcceptConsent, draft.AcceptedAt = c.AcceptConsent, c.AcceptedAt
	if j.DraftClassification != nil || c.AcceptConsent.IsZero() || c.AcceptedAt.IsZero() || !reflect.DeepEqual(*c, draft) || j.Classical != nil {
		t.Fatal("approval did not record the exact accepted classification", c)
	}
	for _, key := range []string{"GENRE", "COMPOSER", "WORK"} {
		if !reflect.DeepEqual(j.Approved.Tags[key], j.Proposed.Tags[key]) {
			t.Fatal("classification changed imported field", key, j.Approved.Tags[key])
		}
	}
	j = publishMapping(t, s, j)
	if err := s.Action(j.ID, j.Revision, "rebuild"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = publishMapping(t, s, jobAt(t, s, j.Source))
	if !reflect.DeepEqual(j.Classification, c) || f.count() != calls {
		t.Fatal("ordinary rebuild did not reuse accepted classification or asked a provider")
	}
}

func TestClassificationAcceptanceGates(t *testing.T) {
	t.Run("uncertain", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _, _ := reviewedRelationships(t, s, "manual")
		j = saveClassification(t, s, j, "Uncertain")
		if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "Uncertain") {
			t.Fatal("uncertain classification accepted", err)
		}
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
			t.Fatal("uncertain draft left review", err)
		}
	})
	t.Run("classical-without-mapping", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _, _ := reviewedRelationships(t, s, "manual")
		j = saveClassification(t, s, j, "Classical")
		if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "classical mapping") || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
			t.Fatal("Classical consent offered where no mapping is possible", err)
		}
		if p := s.ClassificationAcceptProblem(j); !strings.Contains(p, "classical mapping") {
			t.Fatal("review would offer an acceptance the server refuses", p)
		}
		j = forceAcceptConsent(t, s, j)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "classical mapping") || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
			t.Fatal("final approval did not recheck Classical mapping", err)
		}
	})
	t.Run("different-identity-audit", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _, _ := differentRelationshipReview(t, s, true)
		j.Classification = &ClassificationDraft{Source: j.Source, SourceHash: "earlier-version", Result: "Classical", Reference: "Earlier <catalogue>", Note: "Earlier reasoning", AcceptedAt: time.Now().UTC()}
		if err := s.save(&j); err != nil {
			t.Fatal(err)
		}
		j = saveClassification(t, s, jobAt(t, s, j.Source), "Classical")
		if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "different-identity") {
			t.Fatal("Classical consent offered in a different-identity review", err)
		}
		if err := s.SetClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), false, "", "", "", true); err != nil {
			t.Fatal(err)
		}
		j = acceptClassification(t, s, saveClassification(t, s, jobAt(t, s, j.Source), "Non-classical"))
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err != nil {
			t.Fatal(err)
		}
		history, err := s.History(j.ID)
		if err != nil || len(history) == 0 {
			t.Fatal(err)
		}
		message := history[len(history)-1].Message
		for _, want := range []string{"Earlier accepted classification Classical for source version earlier-version", `"Earlier <catalogue>"`, "Manual classification Non-classical accepted", `"Catalogue <edition> page 3"`} {
			if !strings.Contains(message, want) {
				t.Fatal("approval History lacks classification audit", want, message)
			}
		}
		if c := jobAt(t, s, j.Source).Classification; c == nil || c.Result != "Non-classical" {
			t.Fatal("different-identity approval did not replace the accepted classification", c)
		}
	})
	t.Run("identity-changed", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _, _ := reviewedRelationships(t, s, "manual")
		j = acceptClassification(t, s, saveClassification(t, s, j, "Non-classical"))
		// Simulate a stale stored draft that no longer matches the reviewed identity.
		if _, err := s.db.Exec(`UPDATE jobs SET body = json_set(body, '$.DraftClassification.Identity.Note', 'Older identity') WHERE id = ?`, j.ID); err != nil {
			t.Fatal(err)
		}
		j = jobAt(t, s, j.Source)
		if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "identity changed") {
			t.Fatal("stale accepted draft was promoted", err)
		}
	})
	for _, result := range []string{"Classical", "Non-classical"} {
		t.Run("mapping/"+result, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			acceptMappingAuthority(t, s, j)
			j = saveClassification(t, s, jobAt(t, s, j.Source), result)
			if result == "Non-classical" {
				// Accepted release authority requires a mapping, which contradicts Non-classical.
				if err := s.AcceptClassificationDraft(j.ID, j.Revision, j.SourceHash, form(j), true); err == nil || !strings.Contains(err.Error(), "composer authority") || !reflect.DeepEqual(j, jobAt(t, s, j.Source)) {
					t.Fatal("Non-classical dead end offered acceptance", err)
				}
				if p := s.ClassificationAcceptProblem(j); !strings.Contains(p, "composer authority") {
					t.Fatal("review would offer an acceptance the server refuses", p)
				}
				j = saveMapping(t, s, forceAcceptConsent(t, s, j))
				if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Identity", false, false, false, true, j.Profile); err == nil || !strings.Contains(err.Error(), "contradicts") {
					t.Fatal("Non-classical accepted beside a classical mapping", err)
				}
				return
			}
			if p := s.ClassificationAcceptProblem(j); p != "" {
				t.Fatal("possible mapping hid Classical acceptance", p)
			}
			j = saveMapping(t, s, acceptClassification(t, s, j))
			j = approveMapping(t, s, j)
			if j.Classification == nil || j.Classification.Result != "Classical" || j.Classical == nil {
				t.Fatal("Classical acceptance did not accompany its mapping")
			}
		})
	}
}
