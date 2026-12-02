package flow

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSavePrimaryDraftPreservesCompletedReview(t *testing.T) {
	for _, tc := range []struct {
		name              string
		edit              func(Job, map[string]string) (int, string)
		wantErr, wantSave bool
	}{
		{"unchanged", func(j Job, d map[string]string) (int, string) { return j.Revision, j.SourceHash }, false, false},
		{"stale revision", func(j Job, d map[string]string) (int, string) { return j.Revision - 1, j.SourceHash }, true, false},
		{"stale source", func(j Job, d map[string]string) (int, string) { return j.Revision, "old" }, true, false},
		{"invalid note", func(j Job, d map[string]string) (int, string) {
			d[NoteField] = strings.Repeat("x", 2001)
			return j.Revision, j.SourceHash
		}, true, false},
		{"edited field", func(j Job, d map[string]string) (int, string) {
			d["TITLE"] = "Edited title"
			return j.Revision, j.SourceHash
		}, false, true},
		{"edited personal note equal to batch evidence", func(j Job, d map[string]string) (int, string) {
			d[NoteField] = j.InitialReview.Input.Note
			return j.Revision, j.SourceHash
		}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j, _ := initialPair(t, s)
			j = prepareInitial(t, s, j, initialInput(j))
			draft := form(j)
			draft[NoteField] = ""
			rev, source := tc.edit(j, draft)
			err := s.SavePrimaryDraft(j.ID, rev, source, draft)
			if (err != nil) != tc.wantErr {
				t.Fatalf("save: %v", err)
			}
			got, err := s.Get(j.ID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantSave {
				if got.Revision != j.Revision+1 || got.InitialReview != nil {
					t.Fatal("edit did not invalidate completed review")
				}
				if tc.name == "edited field" && got.Draft["TITLE"] != "Edited title" {
					t.Fatal("title edit lost")
				}
				if tc.name == "edited personal note equal to batch evidence" && got.DraftNote != j.InitialReview.Input.Note {
					t.Fatal("personal note lost")
				}
			} else if !reflect.DeepEqual(got, j) {
				t.Fatal("unchanged or rejected save changed review")
			}
			if tc.name == "unchanged" {
				if _, err := s.PreviewInitial(map[int64]int{j.ID: j.Revision}); err != nil {
					t.Fatal("completed review no longer selectable", err)
				}
			}
		})
	}
	t.Run("legacy batch note", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _ := initialPair(t, s)
		j = prepareInitial(t, s, j, initialInput(j))
		if _, err := s.db.Exec("UPDATE jobs SET body=json_set(body,'$.DraftNote',?,'$.InitialReview.SeparateDraftNote',json('false')) WHERE id=?", j.InitialReview.Input.Note, j.ID); err != nil {
			t.Fatal(err)
		}
		j, err := s.Get(j.ID)
		if err != nil || !j.LegacyBatchDraftNote() {
			t.Fatal("legacy review missing", err)
		}
		draft := form(j)
		draft[NoteField] = ""
		if err := s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, draft); err != nil {
			t.Fatal(err)
		}
		got, err := s.Get(j.ID)
		if err != nil || !reflect.DeepEqual(got, j) {
			t.Fatal("unchanged legacy review changed", err)
		}
		draft[NoteField] = j.InitialReview.Input.Note
		if err := s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, draft); err != nil {
			t.Fatal(err)
		}
		got, err = s.Get(j.ID)
		if err != nil || got.Revision != j.Revision+1 || got.InitialReview != nil || got.DraftNote != j.InitialReview.Input.Note {
			t.Fatal("explicit personal note was not saved", err)
		}
	})
	t.Run("changed source bytes", func(t *testing.T) {
		s, _ := testStore(t)
		defer s.Close()
		j, _ := initialPair(t, s)
		j = prepareInitial(t, s, j, initialInput(j))
		if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, form(j)); err == nil {
			t.Fatal("changed source accepted")
		}
		got, err := s.Get(j.ID)
		if err != nil || !reflect.DeepEqual(got, j) {
			t.Fatal("changed source changed review", err)
		}
	})
}
