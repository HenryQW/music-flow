package flow

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func titleWireSet(t *testing.T, db *sql.DB, raw, path, value string) string {
	t.Helper()
	var out string
	if err := db.QueryRow("SELECT json_set(?, ?, json(?))", raw, path, value).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestImportedTitleWirePreservesUnsupportedEvidence(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedTitlePreview(t, s, importedTitleReview(t, s, "繁體中文"))
	var base string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&base); err != nil {
		t.Fatal(err)
	}
	decision, err := json.Marshal(ChineseTitleDecision{Preview: j.FirstChinesePreview.Preview, FirstApproval: j.FirstChinesePreview})
	if err != nil {
		t.Fatal(err)
	}
	history := titleWireSet(t, s.db, base, "$.ChineseTitleHistory", "["+string(decision)+"]")
	linked := titleWireSet(t, s.db, base, "$.LinkPrior", `{"Review":{"FirstChinesePreview":`+mustTitleJSON(t, j.FirstChinesePreview)+`}}`)
	linkedHistory := titleWireSet(t, s.db, base, "$.LinkPrior", `{"Review":{"ChineseTitleHistory":[`+string(decision)+`]}}`)
	cases := []struct{ name, base, path, value string }{
		{"root-preview-null", base, "$.FirstChinesePreview", "null"},
		{"root-request-null", base, "$.FirstChineseRequest", "null"},
		{"root-history-null", base, "$.ChineseTitleHistory", "null"},
		{"root-history-empty", base, "$.ChineseTitleHistory", "[]"},
		{"imported-null", base, "$.FirstChinesePreview.Imported", "null"},
		{"imported-evidence-null", base, "$.FirstChinesePreview.Imported.Evidence", "null"},
		{"language-null", base, "$.FirstChinesePreview.Preview.LanguageEvidence", "null"},
		{"nested-optional-null", base, "$.FirstChinesePreview.Resolution.Outcomes[0].ITunes", "null"},
		{"nested-optional-empty-array", base, "$.FirstChinesePreview.Resolution.Collection", `{"Plan":[]}`},
		{"unknown-field", base, "$.FirstChinesePreview.Imported.Future", "1"},
		{"linked-preview-null", linked, "$.LinkPrior.Review.FirstChinesePreview", "null"},
		{"linked-imported-null", linked, "$.LinkPrior.Review.FirstChinesePreview.Imported", "null"},
		{"linked-history-empty", linked, "$.LinkPrior.Review.ChineseTitleHistory", "[]"},
		{"linked-history-imported-null", linkedHistory, "$.LinkPrior.Review.ChineseTitleHistory[0].FirstApproval.Imported", "null"},
		{"history-first-null", history, "$.ChineseTitleHistory[0].FirstApproval", "null"},
		{"history-imported-null", history, "$.ChineseTitleHistory[0].FirstApproval.Imported", "null"},
		{"history-item-null", history, "$.ChineseTitleHistory[0]", "null"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := titleWireSet(t, s.db, tc.base, tc.path, tc.value)
			if raw == tc.base {
				t.Fatal("mutation did not change evidence")
			}
			assertTitleWireRefused(t, s, j, raw)
		})
	}
	for _, replacement := range []string{`"FirstChinesePreview":null,"FirstChinesePreview":`, `"firstchinesepreview":null,"FirstChinesePreview":`, `"FirstChinesePreview":{"Imported":null},"FirstChinesePreview":`} {
		raw := strings.Replace(base, `"FirstChinesePreview":`, replacement, 1)
		if raw == base {
			t.Fatal("duplicate fixture missing")
		}
		assertTitleWireRefused(t, s, j, raw)
	}
	// An earlier history entry without the new optional FirstApproval is valid.
	legacy := titleWireSet(t, s.db, base, "$.ChineseTitleHistory", fmt.Sprintf(`[{"Preview":%s,"AcceptedAt":"2025-01-01T00:00:00Z"}]`, mustTitleJSON(t, j.FirstChinesePreview.Preview)))
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", legacy, j.ID); err != nil {
		t.Fatal(err)
	}
	old, err := s.Get(j.ID)
	if err != nil {
		t.Fatal("legacy title history rejected", err)
	}
	old.Message = "Synthetic unrelated update"
	if err := s.save(&old); err != nil {
		t.Fatal("legacy title history could not be saved", err)
	}
	if len(old.ChineseTitleHistory) != 1 || old.ChineseTitleHistory[0].FirstApproval != nil {
		t.Fatal("legacy history changed")
	}
}

func mustTitleJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func assertTitleWireRefused(t *testing.T, s *Store, j Job, raw string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(j.ID); err == nil {
		t.Fatal("unsafe title evidence read")
	}
	stale := j
	stale.queue()
	if err := s.save(&stale); err == nil {
		t.Fatal("unsafe title evidence queued")
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != raw {
		t.Fatalf("unsafe job changed: %v", err)
	}
	snapshot := `{"Members":[{"Before":` + raw + `,"After":` + raw + `}]}`
	if err := checkInitialInspectionWires([]byte(snapshot)); err == nil {
		t.Fatal("unsafe frozen title evidence read")
	}
}

func TestImportedTitleFrozenEvidenceCannotBeOverwritten(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := saveImportedTitle(t, s, importedTitleReview(t, s, "繁體中文"))
	j = prepareInitial(t, s, j, initialInput(j))
	if _, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"$.Members[0].Before.FirstChineseTitle.Imported", "$.Members[0].After.ChineseTitleHistory[0].FirstApproval.Imported", "$.Members[0].After.ChineseTitleHistory"} {
		value := "null"
		if strings.HasSuffix(path, "ChineseTitleHistory") {
			value = "[]"
		}
		bad := titleWireSet(t, s.db, raw, path, value)
		assertFrozenTitleRefused(t, s, j, raw, bad)
	}
	for _, pair := range [][2]string{
		{`"Members":`, `"members":[],"Members":`},
		{`"Before":`, `"before":{},"Before":`},
		{`"Imported":`, `"imported":null,"Imported":`},
	} {
		assertFrozenTitleRefused(t, s, j, raw, strings.Replace(raw, pair[0], pair[1], 1))
	}
}

func assertFrozenTitleRefused(t *testing.T, s *Store, j Job, raw, bad string) {
	t.Helper()
	if bad == raw {
		t.Fatal("frozen fixture did not change")
	}
	if _, err := s.db.Exec("UPDATE initial_previews SET body=?", bad); err != nil {
		t.Fatal(err)
	}
	if _, err := s.initialPreview(); err == nil {
		t.Fatal("unsafe frozen evidence accepted")
	}
	if _, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision}); err == nil {
		t.Fatal("unsafe frozen evidence replaced")
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM initial_previews").Scan(&after); err != nil || after != bad {
		t.Fatalf("frozen evidence changed: %v", err)
	}
}

func TestImportedTitleOversizedNullMarker(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := importedTitleReview(t, s, "繁體中文")
	raw := fmt.Sprintf(`{"ID":%d,"FirstChinesePreview":null,"Padding":"%s"}`, j.ID, strings.Repeat("x", MaxInitialRecordBytes))
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	j.queue()
	if err := s.save(&j); err == nil {
		t.Fatal("oversized null title evidence was queued")
	}
	var after string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); err != nil || after != raw {
		t.Fatalf("oversized evidence changed: %v", err)
	}
}
