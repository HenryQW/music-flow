package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishedChineseGenreRawMarkersSave(t *testing.T) {
	for _, kind := range []string{"prior-null", "history-empty", "history-null"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j := genreConversionFixture(t)
			if kind == "prior-null" {
				if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Chinese evidence", true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
				if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
					t.Fatal(err)
				}
				j = jobAt(t, s, j.Source)
			}
			var raw string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var changed string
			switch kind {
			case "prior-null":
				changed = strings.Replace(raw, `"PriorFieldSource":"manual"`, `"PriorFieldSource":null`, 1)
			case "history-empty":
				changed = strings.TrimSuffix(raw, "}") + `,"PublishedChineseGenreHistory":[]}`
			case "history-null":
				changed = strings.TrimSuffix(raw, "}") + `,"PublishedChineseGenreHistory":null}`
			}
			if changed == raw {
				t.Fatal("fixture was not changed")
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
				t.Fatal(err)
			}
			var decoded Job
			if err := json.Unmarshal([]byte(changed), &decoded); err != nil {
				t.Fatal(err)
			}
			decoded.queue()
			err := s.save(&decoded)
			var after string
			if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); e != nil {
				t.Fatal(e)
			}
			if err == nil || after != changed {
				t.Fatalf("unsupported %s saved: error=%v, exact raw preserved=%t", kind, err, after == changed)
			}
		})
	}
}

func TestPublishedChineseGenreUnknownLinkedCorrectionPreserved(t *testing.T) {
	for _, preview := range []string{`{"Index":0}`, `{"Index":"unsupported"}`} {
		t.Run(preview, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := Job{Source: "synthetic.flac", State: "review"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			body["LinkPrior"] = json.RawMessage(`{"Review":{"TrackCorrections":{"GENRE":{"GenreConversion":` + preview + `}}}}`)
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
				t.Fatal(err)
			}
			var decoded Job
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			decoded.queue()
			err = s.save(&decoded)
			if after := recoveryBody(t, s, j.ID); err == nil || after != string(raw) {
				t.Fatalf("linked genre evidence rewritten: err=%v exact=%t", err, after == string(raw))
			}
			snapshot, err := json.Marshal(map[string]any{"Members": []any{map[string]any{"Before": json.RawMessage(raw)}}})
			if err != nil {
				t.Fatal(err)
			}
			if err := checkInitialInspectionWires(snapshot); err == nil {
				t.Fatal("initial snapshot accepted unsupported linked genre evidence")
			}
			root := filepath.Dir(s.InputPath)
			s.Close()
			reopened, openErr := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if openErr == nil {
				defer reopened.Close()
				assertCapacityHold(t, reopened, j.ID, true)
				if recoveryBody(t, reopened, j.ID) != string(raw) {
					t.Fatal("restart changed linked genre evidence")
				}
				return
			}
			if !strings.Contains(openErr.Error(), `unknown field "TrackCorrections"`) {
				t.Fatalf("restart failed for another reason: %v", openErr)
			}
			db, err := sql.Open("sqlite", filepath.Join(root, "data", "music-flow.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			var saved string
			if err := db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&saved); err != nil || saved != string(raw) {
				t.Fatalf("failed restart changed linked genre evidence: %v", err)
			}
		})
	}
}

func TestPublishedChineseGenreRawNestedEvidence(t *testing.T) {
	s, _, j := genreConversionFixture(t)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Chinese evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	var original string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&original); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		change func(map[string]any)
	}{
		{"preview-null", func(m map[string]any) { m["PublishedChineseGenrePreview"] = nil }},
		{"request-null", func(m map[string]any) { m["PublishedChineseGenreRequest"] = nil }},
		{"request-scalar-null", func(m map[string]any) { m["PublishedChineseGenreRequest"] = map[string]any{"Revision": nil} }},
		{"preview-array-null", func(m map[string]any) {
			p := m["PublishedChineseGenreHistory"].([]any)[0].(map[string]any)["Preview"].(map[string]any)
			p["Originals"] = nil
		}},
		{"preview-array-element-null", func(m map[string]any) {
			p := m["PublishedChineseGenreHistory"].([]any)[0].(map[string]any)["Preview"].(map[string]any)
			p["Originals"] = []any{"first", nil}
		}},
		{"decision-scalar-null", func(m map[string]any) {
			m["PublishedChineseGenreHistory"].([]any)[0].(map[string]any)["AcceptedAt"] = nil
		}},
		{"correction-preview-null-array", func(m map[string]any) {
			delete(m, "PublishedChineseGenreHistory")
			c := m["TrackCorrections"].(map[string]any)["GENRE"].(map[string]any)
			c["GenreConversion"].(map[string]any)["Originals"] = nil
		}},
		{"prior-correction-preview-null", func(m map[string]any) {
			d := m["PublishedChineseGenreHistory"].([]any)[0].(map[string]any)
			d["PriorCorrection"].(map[string]any)["GenreConversion"] = nil
		}},
		{"link-correction-preview-null-array", func(m map[string]any) {
			delete(m, "PublishedChineseGenreHistory")
			c := m["TrackCorrections"].(map[string]any)["GENRE"].(map[string]any)
			c["GenreConversion"].(map[string]any)["Originals"] = nil
			m["LinkPrior"] = map[string]any{"Review": map[string]any{"DateCorrection": c}}
			delete(m, "TrackCorrections")
		}},
		{"link-history-empty", func(m map[string]any) {
			m["LinkPrior"] = map[string]any{"Review": map[string]any{"PublishedChineseGenreHistory": []any{}}}
		}},
		{"link-history-null", func(m map[string]any) {
			m["LinkPrior"] = map[string]any{"Review": map[string]any{"PublishedChineseGenreHistory": nil}}
		}},
		{"link-history-invalid", func(m map[string]any) {
			m["LinkPrior"] = map[string]any{"Review": map[string]any{"PublishedChineseGenreHistory": m["PublishedChineseGenreHistory"]}}
			m["PublishedChineseGenreHistory"].([]any)[0].(map[string]any)["PriorFieldSource"] = nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]any
			if err := json.Unmarshal([]byte(original), &body); err != nil {
				t.Fatal(err)
			}
			tc.change(body)
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
				t.Fatal(err)
			}
			candidate := j
			candidate.queue()
			err = s.save(&candidate)
			var after string
			if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); e != nil {
				t.Fatal(e)
			}
			if err == nil || after != string(raw) {
				t.Fatalf("save error=%v; raw preserved=%t", err, after == string(raw))
			}
			snapshot, err := json.Marshal(map[string]any{"Members": []any{map[string]any{"Before": json.RawMessage(raw), "After": json.RawMessage(raw)}}})
			if err != nil {
				t.Fatal(err)
			}
			if err = checkInitialInspectionWires(snapshot); err == nil {
				t.Fatal("initial snapshot accepted unsupported evidence")
			}
		})
	}
	t.Run("duplicate-corrections", func(t *testing.T) {
		var body map[string]any
		if err := json.Unmarshal([]byte(original), &body); err != nil {
			t.Fatal(err)
		}
		delete(body, "PublishedChineseGenreHistory")
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw[:len(raw)-1], []byte(`,"TrackCorrections":{}}`)...)
		if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
			t.Fatal(err)
		}
		candidate := j
		candidate.queue()
		err = s.save(&candidate)
		var after string
		if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); e != nil {
			t.Fatal(e)
		}
		if err == nil || after != string(raw) {
			t.Fatalf("duplicate correction saved: err=%v, raw preserved=%t", err, after == string(raw))
		}
	})
	t.Run("absent-optional-history", func(t *testing.T) {
		var body map[string]any
		if err := json.Unmarshal([]byte(original), &body); err != nil {
			t.Fatal(err)
		}
		d := body["PublishedChineseGenreHistory"].([]any)[0].(map[string]any)
		delete(d, "PriorCorrection")
		delete(d, "PriorFieldSource")
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
			t.Fatal(err)
		}
		var candidate Job
		if err = json.Unmarshal(raw, &candidate); err != nil {
			t.Fatal(err)
		}
		candidate.queue()
		if err = s.save(&candidate); err != nil {
			t.Fatalf("absent optional historical fields refused: %v", err)
		}
	})
}

func TestPublishedChineseGenreOversizedHiddenCorrection(t *testing.T) {
	s, _, j := genreConversionFixture(t)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Chinese evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	var body map[string]any
	raw, _ := json.Marshal(j)
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	body = map[string]any{"ID": j.ID, "Message": strings.Repeat("x", MaxInitialRecordBytes), "TrackCorrections": body["TrackCorrections"]}
	raw, _ = json.Marshal(body)
	raw = append(raw[:len(raw)-1], []byte(`,"TrackCorrections":{}}`)...)
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(raw), j.ID); err != nil {
		t.Fatal(err)
	}
	j = Job{ID: j.ID, Source: j.Source}
	j.queue()
	err := s.save(&j)
	var after string
	if e := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&after); e != nil {
		t.Fatal(e)
	}
	t.Logf("save refused oversized evidence: %v", err)
	if err == nil || after != string(raw) {
		t.Fatalf("oversized hidden conversion saved: err=%v, raw preserved=%t", err, after == string(raw))
	}
}
