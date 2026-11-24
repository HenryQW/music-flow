package flow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestPublishedGenreMalformedHistoryPreservesPendingJournal(t *testing.T) {
	for _, tc := range []struct {
		field     string
		duplicate bool
	}{
		{"Index", false}, {"Index", true},
		{"At", false}, {"At", true},
		{"AcceptedAt", false}, {"AcceptedAt", true},
	} {
		field, duplicate := tc.field, tc.duplicate
		t.Run(fmt.Sprintf("%s/duplicate=%t", field, duplicate), func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			if err := taglib.WriteTags(src, map[string][]string{"GENRE": {"Other", "搖滾"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
			if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Written Chinese language evidence", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if len(j.Owned) == 0 {
				t.Fatal("expected published output")
			}
			stageDir := ".staging/job-1-synthetic"
			if err := os.MkdirAll(filepath.Join(s.OutputPath, stageDir), 0700); err != nil {
				t.Fatal(err)
			}
			staged := make(map[string][]byte)
			var replacements []NewFile
			for i, owned := range j.Owned {
				data, err := os.ReadFile(filepath.Join(s.OutputPath, owned.Path))
				if err != nil {
					t.Fatal(err)
				}
				stage := filepath.Join(stageDir, fmt.Sprintf("file-%d%s", i, filepath.Ext(owned.Path)))
				if err := os.WriteFile(filepath.Join(s.OutputPath, stage), data, 0600); err != nil {
					t.Fatal(err)
				}
				staged[stage] = data
				replacements = append(replacements, NewFile{Path: owned.Path, Hash: owned.Hash, Stage: stage})
			}
			j.State = "active"
			j.Pending = &Journal{Directory: stageDir, Old: j.Owned, New: replacements}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			other := Job{Source: "unrelated-synthetic.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			history := body["PublishedChineseGenreHistory"].([]any)
			entry := history[0].(map[string]any)
			if field == "AcceptedAt" {
				entry[field] = "unsupported"
			} else {
				entry["Preview"].(map[string]any)[field] = "unsupported"
			}
			changed, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if duplicate {
				changed = []byte(strings.TrimSuffix(string(changed), "}") + `,"pending":null}`)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(changed), j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if got := recoveryBody(t, s, j.ID); got != string(changed) {
				t.Fatal("restart changed unsupported evidence or journal")
			}
			if _, ok := s.queued[other.ID]; !ok {
				t.Fatal("unrelated work was removed from the queue")
			}
			err = s.checkOtherPublications(other.ID)
			if err == nil || (!duplicate && !strings.Contains(err.Error(), "interrupted publication journal")) {
				t.Fatalf("pending journal did not block publication: %v", err)
			}
			if got := recoveryBody(t, s, j.ID); got != string(changed) {
				t.Fatal("journal check changed saved evidence")
			}
			for stage, data := range staged {
				if got, err := os.ReadFile(filepath.Join(s.OutputPath, stage)); err != nil || string(got) != string(data) {
					t.Fatal("staged output was changed or removed", err)
				}
			}
		})
	}
}

func TestPublishedGenreLinkedMalformedHistoryDoesNotBlockQueue(t *testing.T) {
	for _, field := range []string{"Index", "AcceptedAt"} {
		t.Run(field, func(t *testing.T) {
			s, reopen := testStore(t)
			defer func() { s.Close() }()
			src := source(t, s, "flac")
			if err := taglib.WriteTags(src, map[string][]string{"GENRE": {"Other", "搖滾"}}, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity evidence", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" {
				t.Fatal(j.State, j.Message)
			}
			if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Written Chinese language evidence", true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			other := Job{Source: "unrelated-synthetic.flac", State: "queued"}
			if err := s.save(&other); err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			history := body["PublishedChineseGenreHistory"].([]any)
			entry := history[0].(map[string]any)
			if field == "AcceptedAt" {
				entry[field] = "unsupported"
			} else {
				entry["Preview"].(map[string]any)[field] = "unsupported"
			}
			delete(body, "PublishedChineseGenreHistory")
			body["LinkPrior"] = map[string]any{"Review": map[string]any{"PublishedChineseGenreHistory": history}}
			changed, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(changed), j.ID); err != nil {
				t.Fatal(err)
			}
			s.Close()
			s = reopen()
			assertCapacityHold(t, s, j.ID, true)
			if got := recoveryBody(t, s, j.ID); got != string(changed) {
				t.Fatal("restart changed linked evidence")
			}
			if _, ok := s.queued[other.ID]; !ok {
				t.Fatal("unrelated work was removed from the queue")
			}
			if err := s.checkOtherPublications(other.ID); err != nil {
				t.Fatalf("journal-free hold blocked unrelated publication: %v", err)
			}
		})
	}
}
