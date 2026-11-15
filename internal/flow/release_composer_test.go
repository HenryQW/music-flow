package flow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func composerPage(t *testing.T, s *Store, j Job) ReleaseComposerPage {
	t.Helper()
	p, err := s.ReleaseComposerPreview(j.Release.ID, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func composerEdit(t *testing.T, s *Store, j Job, edit ComposerEdit) ReleaseComposerPage {
	t.Helper()
	p := composerPage(t, s, j)
	if err := s.EditReleaseComposers(p.Release, p.Anchor, p.Record.Revision, p.Token, edit); err != nil {
		t.Fatal(err)
	}
	return composerPage(t, s, j)
}
func composerFixture(t *testing.T, s *Store) Job {
	t.Helper()
	j, _, _ := layoutReview(t, s)
	if err := captureLayout(s, layoutPage(t, s, j)); err != nil {
		t.Fatal(err)
	}
	composerEdit(t, s, j, ComposerEdit{Action: "start"})
	return j
}
func composerAssessment() ComposerAssessment {
	return ComposerAssessment{"Edition booklet <edition>\r\nCatalogue number and date", "Booklet pages 1–3: one disc, three positions, no other media", "All three position credits checked against the booklet, including the unimported position", "Classical", "Classical composition and performance, not inferred from composers"}
}
func completeComposerDraft(t *testing.T, s *Store, j Job) ReleaseComposerPage {
	t.Helper()
	for i := 0; i < 3; i++ {
		id := "person:a"
		if i == 1 {
			id = "person:b"
		}
		composerEdit(t, s, j, ComposerEdit{Action: "position", Position: i, Composers: []ComposerCredit{{id, "同名 <credit>", "Booklet biography identifies this person"}}, Material: "Booklet credit\r\nExact edition", Assessment: "All credits on this page reviewed\r\nNo omitted composers"})
	}
	for rank, id := range []string{"person:b", "person:a"} {
		composerEdit(t, s, j, ComposerEdit{Action: "shared", Rank: rank + 1, Credit: ComposerCredit{id, "同名 <credit>", "Exact shared name matches all position credits for this identity"}})
	}
	return composerEdit(t, s, j, ComposerEdit{Action: "assessment", ReleaseAssessment: composerAssessment()})
}
func acceptComposer(s *Store, p ReleaseComposerPage) error {
	return s.AcceptReleaseComposers(p.Release, p.Anchor, p.Record.Revision, p.Token, "Classical", true, true)
}
func composerSaved(t *testing.T, s *Store, j Job) (string, []Event) {
	t.Helper()
	var raw string
	if err := s.db.QueryRow("SELECT body FROM release_composers WHERE release=?", j.Release.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	history, err := s.History(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	return raw, history
}
func unchangedComposer(t *testing.T, s *Store, j Job, raw string, history []Event) {
	t.Helper()
	after, events := composerSaved(t, s, j)
	if after != raw || !reflect.DeepEqual(history, events) {
		t.Fatal("failed action changed saved evidence or History")
	}
}

func TestReleaseComposerAcceptanceRestartAndNoEffects(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := composerFixture(t, s)
	jobs, _ := s.List()
	queue := len(s.queued)
	var changes int
	s.db.QueryRow("SELECT count(*) FROM job_changes").Scan(&changes)
	sourceBefore, err := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(s.OutputPath, "unrelated.txt")
	if err := os.WriteFile(output, []byte("unrelated synthetic output"), 0600); err != nil {
		t.Fatal(err)
	}
	outputsBefore, err := os.ReadDir(s.OutputPath)
	if err != nil {
		t.Fatal(err)
	}
	p := completeComposerDraft(t, s, j)
	if p.Record.Layout.Preview.Layout.Positions[1].Local != 0 {
		t.Fatal("fixture must include an unimported position")
	}
	// Every position, exact identity and explicit order survive independently.
	if p.Record.Shared[0].Identity != "person:b" || p.Record.Shared[1].Identity != "person:a" || p.Record.Shared[0].Name != p.Record.Shared[1].Name {
		t.Fatal("equal names merged or order inferred")
	}
	if !reflect.DeepEqual(p.Record.Layout, p.Layout) {
		t.Fatal("edition, identity or position evidence changed")
	}
	raw, history := composerSaved(t, s, j)
	for _, consents := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		if err := s.AcceptReleaseComposers(p.Release, p.Anchor, p.Record.Revision, p.Token, "Classical", consents[0], consents[1]); err == nil {
			t.Fatal("accepted without both independent consents")
		}
		unchangedComposer(t, s, j, raw, history)
	}
	if err := s.AcceptReleaseComposers(p.Release, p.Anchor, p.Record.Revision, p.Token, "Non-classical", true, true); err == nil {
		t.Fatal("accepted changed final classification")
	}
	if err := acceptComposer(s, p); err != nil {
		t.Fatal(err)
	}
	accepted := composerPage(t, s, j).Record
	if accepted.AcceptedAt.IsZero() || accepted.ClassificationAcceptedAt.IsZero() {
		t.Fatal("consent times missing")
	}
	expected := p.Record
	expected.AcceptedAt, expected.ClassificationAcceptedAt, expected.Revision = accepted.AcceptedAt, accepted.ClassificationAcceptedAt, accepted.Revision
	if !reflect.DeepEqual(expected, accepted) {
		t.Fatal("acceptance changed evidence")
	}
	raw, history = composerSaved(t, s, j)
	if err := acceptComposer(s, p); err == nil {
		t.Fatal("replayed acceptance")
	}
	fresh := composerPage(t, s, j)
	if err := s.EditReleaseComposers(p.Release, p.Anchor, fresh.Record.Revision, composerToken(fresh.Layout, fresh.Record), ComposerEdit{Action: "start"}); err == nil {
		t.Fatal("replaced immutable acceptance")
	}
	unchangedComposer(t, s, j, raw, history)
	after, _ := s.List()
	sourceAfter, _ := os.ReadFile(filepath.Join(s.InputPath, j.Source))
	outputsAfter, _ := os.ReadDir(s.OutputPath)
	outputAfter, err := os.ReadFile(output)
	if err != nil || string(outputAfter) != "unrelated synthetic output" {
		t.Fatal("composer review changed unrelated output", err)
	}
	var changed int
	s.db.QueryRow("SELECT count(*) FROM job_changes").Scan(&changed)
	if !reflect.DeepEqual(jobs, after) || queue != len(s.queued) || changes != changed || string(sourceBefore) != string(sourceAfter) || !reflect.DeepEqual(outputsBefore, outputsAfter) {
		t.Fatal("composer review changed jobs, source, output or queue")
	}
	s.Close()
	s = reopen()
	if !reflect.DeepEqual(composerPage(t, s, j).Record, accepted) {
		t.Fatal("restart lost accepted evidence")
	}
	// Unreadable current data must not hide accepted historical evidence.
	for _, body := range []string{"{broken", strings.Repeat("x", maxLayoutBytes+1), `{"Preview":{"Layout":{"Positions":[` + strings.TrimSuffix(strings.Repeat(`{},`, 1001), ",") + `]}}}`} {
		if _, err := s.db.Exec("UPDATE release_layouts SET body=? WHERE release=?", body, j.Release.ID); err != nil {
			t.Fatal(err)
		}
		page := composerPage(t, s, j)
		if page.Problem == "" || page.Token != "" || !reflect.DeepEqual(page.Record, accepted) {
			t.Fatal("unreadable current layout hid historical acceptance or granted authority", page.Problem)
		}
	}
}

func TestReleaseComposerDependentReviewAndMissingMaterial(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	p := completeComposerDraft(t, s, j)
	raw, history := composerSaved(t, s, j)
	if err := s.EditReleaseComposers(p.Release, p.Anchor, p.Record.Revision, p.Token, ComposerEdit{Action: "position", Position: 1, Composers: p.Record.Positions[1].Composers, Material: "", Assessment: "complete"}); err == nil {
		t.Fatal("missing material accepted")
	}
	unchangedComposer(t, s, j, raw, history)
	pos := p.Record.Positions[1]
	p = composerEdit(t, s, j, ComposerEdit{Action: "position", Position: 1, Composers: pos.Composers, Material: pos.Material + " new material", Assessment: pos.Assessment})
	if len(p.Record.Shared) != 0 || p.Record.Assessment != (ComposerAssessment{}) {
		t.Fatal("position evidence reused dependent review")
	}
	if err := acceptComposer(s, p); err == nil {
		t.Fatal("accepted stale dependent review")
	}
	p = completeComposerDraft(t, s, j)
	p = composerEdit(t, s, j, ComposerEdit{Action: "shared", Rank: 1, Credit: p.Record.Shared[1]})
	if p.Record.Assessment != (ComposerAssessment{}) {
		t.Fatal("shared order change retained completeness review")
	}
	p = composerEdit(t, s, j, ComposerEdit{Action: "assessment", ReleaseAssessment: composerAssessment()})
	if err := acceptComposer(s, p); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseComposerIncompleteAndClassification(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	p := completeComposerDraft(t, s, j)
	for _, kind := range []string{"unimported", "shared missing", "shared duplicate", "shared extra", "material", "inventory", "Non-classical", "Uncertain"} {
		t.Run(kind, func(t *testing.T) {
			raw, _ := json.Marshal(p.Record)
			var candidate ReleaseComposerRecord
			json.Unmarshal(raw, &candidate)
			switch kind {
			case "unimported":
				delete(candidate.Positions, 1)
			case "shared missing":
				candidate.Shared = candidate.Shared[:1]
			case "shared duplicate":
				candidate.Shared[1] = candidate.Shared[0]
			case "shared extra":
				candidate.Shared[0].Identity = "person:unknown"
			case "material":
				pos := candidate.Positions[1]
				pos.Material = ""
				candidate.Positions[1] = pos
			case "inventory":
				candidate.Assessment.Inventory = ""
			default:
				candidate.Assessment.Classification = kind
			}
			if err := completeComposers(candidate); err == nil {
				t.Fatal("incomplete authority accepted")
			}
		})
	}
}

func TestReleaseComposerStaleAndConcurrent(t *testing.T) {
	for _, kind := range []string{"source", "membership", "revision", "identity", "layout", "observation", "approved"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := composerFixture(t, s)
			p := completeComposerDraft(t, s, j)
			raw, history := composerSaved(t, s, j)
			switch kind {
			case "source":
				f, err := os.OpenFile(filepath.Join(s.InputPath, j.Source), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				f.WriteString("changed")
				f.Close()
			case "membership":
				if err := s.Leave(j.ID, j.Revision); err != nil {
					t.Fatal(err)
				}
			case "revision":
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Revision',999) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
			case "identity":
				if err := s.ReviewTitle(j.ID, j.Revision, nil, "new identity review", true); err != nil {
					t.Fatal(err)
				}
			case "layout":
				if _, err := s.db.Exec(`UPDATE release_layouts SET body=json_set(body,'$.Number',999) WHERE release=?`, j.Release.ID); err != nil {
					t.Fatal(err)
				}
			case "observation":
				layout := p.Layout
				layout.Positions = map[int]PositionRelationshipRecord{1: {Number: 1, Failure: "interrupted observation"}}
				body, _ := json.Marshal(layout)
				if _, err := s.db.Exec("UPDATE release_layouts SET body=? WHERE release=?", string(body), j.Release.ID); err != nil {
					t.Fatal(err)
				}
			case "approved":
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Approved',json('{}')) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
			}
			// Some deliberate prerequisite mutations have their own History.
			_, history = composerSaved(t, s, j)
			if err := acceptComposer(s, p); err == nil {
				t.Fatal("stale acceptance succeeded")
			}
			unchangedComposer(t, s, j, raw, history)
			if err := acceptComposer(s, composerPage(t, s, j)); err == nil {
				t.Fatal("a fresh form bypassed stale evidence")
			}
			unchangedComposer(t, s, j, raw, history)
			if kind == "layout" || kind == "observation" {
				restarted := composerEdit(t, s, j, ComposerEdit{Action: "start"})
				if !reflect.DeepEqual(restarted.Record.Layout, restarted.Layout) || len(restarted.Record.Positions) != 0 {
					t.Fatal("explicit restart did not bind the new layout")
				}
			}
			if kind == "approved" {
				if page := composerPage(t, s, j); !strings.Contains(page.Problem, "no current approved members") {
					t.Fatal(page.Problem)
				}
			}
		})
	}
	s, _ := testStore(t)
	defer s.Close()
	j := composerFixture(t, s)
	p := completeComposerDraft(t, s, j)
	_, before := composerSaved(t, s, j)
	gate := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { <-gate; results <- acceptComposer(s, p) })
	}
	close(gate)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	_, after := composerSaved(t, s, j)
	if successes != 1 || len(after) != len(before)+1 {
		t.Fatal("concurrent acceptance was not atomic", successes, len(after)-len(before))
	}
}

func TestReleaseComposerRollbackBoundsAndDraftRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := composerFixture(t, s)
	p := completeComposerDraft(t, s, j)
	s.Close()
	s = reopen()
	if !reflect.DeepEqual(p, composerPage(t, s, j)) {
		t.Fatal("restart changed unaccepted draft")
	}
	raw, history := composerSaved(t, s, j)
	for _, table := range []string{"history", "release_composers"} {
		event := "INSERT"
		if table == "release_composers" {
			event = "UPDATE"
		}
		if _, err := s.db.Exec("CREATE TRIGGER composer_fail BEFORE " + event + " ON " + table + " BEGIN SELECT RAISE(FAIL,'synthetic rollback'); END"); err != nil {
			t.Fatal(err)
		}
		if err := acceptComposer(s, p); err == nil || !strings.Contains(err.Error(), "synthetic rollback") {
			t.Fatal("missing rollback error", err)
		}
		unchangedComposer(t, s, j, raw, history)
		if _, err := s.db.Exec("DROP TRIGGER composer_fail"); err != nil {
			t.Fatal(err)
		}
	}
	oversized := p.Record
	oversized.Assessment.Reason = strings.Repeat("x", maxComposerBytes)
	if err := s.saveComposers(p.Release, p.Anchor, oversized, "overflow"); err == nil {
		t.Fatal("encoded overflow saved")
	}
	unchangedComposer(t, s, j, raw, history)
	p = composerEdit(t, s, j, ComposerEdit{Action: "start"})
	if len(p.Record.Positions) != 0 || len(p.Record.Shared) != 0 || p.Record.Assessment != (ComposerAssessment{}) {
		t.Fatal("explicit restart retained draft decisions")
	}
}
