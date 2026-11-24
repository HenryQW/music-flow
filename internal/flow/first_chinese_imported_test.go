package flow

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.senan.xyz/taglib"
)

func importedTitleReview(t *testing.T, s *Store, titles ...string) Job {
	t.Helper()
	p := source(t, s, "flac")
	tags := metadata().Tags
	tags["TITLE"] = titles
	if err := taglib.WriteTags(p, tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.ResolveTitles(j.ID, j.Revision, form(j), strings.Join(s.Settings().Priority, "|")); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func importedTitlePreview(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	j.FirstChinesePreview = &FirstChineseTitle{
		Preview:    ChineseTitlePreview{Revision: j.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Original: "繁體中文", Converted: "繁体中文", LanguageEvidence: "Synthetic language evidence", At: time.Now().UTC()},
		Resolution: *j.DraftResolution, Imported: &ImportedTitleCredit{Evidence: "Synthetic original title and credit evidence", At: time.Now().UTC()},
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func saveImportedTitle(t *testing.T, s *Store, j Job) Job {
	t.Helper()
	j = importedTitlePreview(t, s, j)
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	return mustJob(t, s)
}

func TestImportedFirstTitleConsentAndNativeConversion(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedTitleReview(t, s, "繁體中文")
	for _, c := range []struct {
		language string
		chinese  bool
		credit   string
		consent  bool
	}{
		{"language", true, "", true}, {"language", true, "credit", false}, {"", true, "credit", true}, {"language", false, "credit", true}, {"language", true, strings.Repeat("x", 2001), true},
	} {
		if err := s.PreviewFirstImportedChineseTitle(context.Background(), j.ID, j.Revision, c.language, c.chinese, c.credit, c.consent); err == nil {
			t.Fatal("missing independent evidence or consent accepted")
		}
		j = mustJob(t, s)
		if j.FirstChinesePreview != nil || j.FirstChineseRequest != nil {
			t.Fatal("failed preview persisted")
		}
	}
	if err := s.PreviewFirstImportedChineseTitle(context.Background(), j.ID, j.Revision, "Synthetic Chinese language source", true, "Synthetic booklet title and credit", true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.FirstChinesePreview == nil || j.FirstChinesePreview.Preview.Converted != "繁体中文" || j.FirstChinesePreview.Imported.Evidence != "Synthetic booklet title and credit" {
		t.Fatal("native conversion or credit evidence missing")
	}
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, false); err == nil {
		t.Fatal("conversion accepted without consent")
	}
	if err := s.SaveFirstChineseTitle(j.ID, j.Revision, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved != nil {
		t.Fatal("conversion consent approved processing")
	}
	if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Synthetic identity evidence", false, false, false, true, 1); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.Approved.Value("TITLE") != "繁体中文" || j.TitleResolution.Value != "繁體中文" || j.FieldSources["TITLE"] != "manual" || len(j.ChineseTitleHistory) != 1 || j.ChineseTitleHistory[0].FirstApproval == nil || j.ChineseTitleHistory[0].FirstApproval.Imported.Evidence != "Synthetic booklet title and credit" {
		t.Fatal("approval lost original or provenance")
	}
}

func TestImportedFirstTitleInitialRestart(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
	original := *j.FirstChineseTitle
	j = prepareInitial(t, s, j, initialInput(j))
	p, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Initial()
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	after, err := s.Initial()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("frozen initial decision changed after restart", err)
	}
	if err := s.ApplyInitial(p, true); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if len(j.ChineseTitleHistory) != 1 || !reflect.DeepEqual(j.ChineseTitleHistory[0].FirstApproval, &original) {
		t.Fatal("initial approval lost imported decision")
	}
}

func TestImportedFirstTitleBoundaries(t *testing.T) {
	for _, mode := range []string{"multiple", "source", "resolution", "order", "manual", "history"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			titles := []string{"繁體中文"}
			if mode == "multiple" {
				titles = append(titles, "Second title")
			}
			j := importedTitleReview(t, s, titles...)
			if mode == "multiple" {
				before := append([]string(nil), j.Proposed.Tags["TITLE"]...)
				if err := s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, "language", true, "credit", true); err == nil {
					t.Fatal("multiple titles accepted")
				}
				if !reflect.DeepEqual(mustJob(t, s).Proposed.Tags["TITLE"], before) {
					t.Fatal("multiple titles changed")
				}
				return
			}
			j = saveImportedTitle(t, s, j)
			switch mode {
			case "source":
				p := filepath.Join(s.InputPath, j.Source)
				f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = f.WriteString("synthetic change"); err != nil {
					t.Fatal(err)
				}
				f.Close()
			case "resolution":
				j.DraftResolution.Outcomes[0].Reason += " changed"
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			case "order":
				order := s.Settings().Priority
				order[0], order[1] = order[1], order[0]
				if err := s.SetPriority(order); err != nil {
					t.Fatal(err)
				}
			case "manual":
				j.Draft = map[string]string{"TITLE": "Manual title"}
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			case "history":
				j.ChineseTitleHistory = make([]ChineseTitleDecision, maxChineseTitleHistory)
				if err := s.save(&j); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			}
			if err := s.Approve(j.ID, j.Revision, shownMetadata(j), "identity", false, false, false, true, 1); err == nil {
				t.Fatal("stale or invalid decision approved")
			}
		})
	}
}

func TestImportedFirstTitleConcurrentPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedTitleReview(t, s, "繁體中文")
	ctx := &blockedFirstChineseContext{Context: context.Background(), started: make(chan struct{}), release: make(chan struct{})}
	result := make(chan error, 1)
	go func() {
		result <- s.PreviewFirstImportedChineseTitle(ctx, j.ID, j.Revision, "language", true, "credit", true)
	}()
	select {
	case <-ctx.started:
	case <-time.After(10 * time.Second):
		t.Fatal("preview did not reserve")
	}
	reserved := mustJob(t, s)
	if err := s.PreviewFirstImportedChineseTitle(t.Context(), j.ID, j.Revision, "", false, "credit", true); err == nil {
		t.Fatal("invalid newer preview succeeded")
	}
	late := ChineseTitlePreview{Original: "繁體中文", Converted: "繁体中文", Source: j.Source, SourceHash: j.SourceHash}
	if err := s.saveFirstChinesePreview(reserved, reserved.Revision, late, &ImportedTitleCredit{Evidence: "credit", At: time.Now().UTC()}); err == nil {
		t.Fatal("late preview accepted")
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	close(ctx.release)
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("superseded preview succeeded")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("superseded preview did not finish")
	}
	got := mustJob(t, s)
	if got.FirstChinesePreview != nil || got.FirstChineseRequest != nil || !reflect.DeepEqual(got.DraftResolution, j.DraftResolution) {
		t.Fatal("failed preview changed resolution")
	}
}

func TestImportedFirstTitleLinkCancellation(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	incoming, target := linkPair(t, s)
	incoming.FirstChineseTitle = &FirstChineseTitle{Preview: ChineseTitlePreview{Original: "繁體中文", Converted: "繁体中文", Source: incoming.Source, SourceHash: incoming.SourceHash, LanguageEvidence: "language", At: time.Now().UTC()}, Resolution: TitleResolution{Provider: "imported", Value: "繁體中文"}, Imported: &ImportedTitleCredit{Evidence: "original credit", At: time.Now().UTC()}, AcceptedAt: time.Now().UTC()}
	if err := s.save(&incoming); err != nil {
		t.Fatal(err)
	}
	incoming = jobAt(t, s, incoming.Source)
	before := incoming.FirstChineseTitle
	if err := s.Link(incoming.ID, incoming.Revision, target.ID, target.Revision, "Synthetic same recording and edition"); err != nil {
		t.Fatal(err)
	}
	linked, old := jobAt(t, s, incoming.Source), jobAt(t, s, target.Source)
	if linked.LinkPrior == nil || !reflect.DeepEqual(linked.LinkPrior.Review.FirstChineseTitle, before) {
		t.Fatal("link lost original conversion decision")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, old.ID, old.Revision, true); err != nil {
		t.Fatal(err)
	}
	if got := jobAt(t, s, incoming.Source); !reflect.DeepEqual(got.FirstChineseTitle, before) {
		t.Fatal("cancellation lost original conversion decision")
	}
}

func TestImportedFirstTitleProtectedRawEvidence(t *testing.T) {
	for _, mode := range []string{"unknown", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
			var raw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if mode == "unknown" {
				raw = strings.Replace(raw, `"Imported":{"Evidence":`, `"Imported":{"Unknown":"keep","Evidence":`, 1)
			} else {
				raw = strings.Replace(raw, `"Imported":{"Evidence":`, `"Imported":{"Evidence":"duplicate","Evidence":`, 1)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.get(j.ID); err == nil {
				t.Fatal("unsafe raw evidence accepted")
			}
			var after string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if after != raw {
				t.Fatal("unsafe raw evidence changed")
			}
		})
	}
}

func TestImportedFirstTitleInitialRejectsChangedSource(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
	j = prepareInitial(t, s, j, initialInput(j))
	p, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(s.InputPath, j.Source), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("synthetic change"); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(p, true); err == nil {
		t.Fatal("initial approval accepted changed source")
	}
	if got := mustJob(t, s); got.Approved != nil {
		t.Fatal("changed source was approved")
	}
}
