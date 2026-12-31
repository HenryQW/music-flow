package flow

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// Change a synthetic file after saving a primary draft.
func changedManualFile(t *testing.T, s *Store) (Job, func() Job) {
	t.Helper()
	path := source(t, s, "flac")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	scan := func(content []byte) Job {
		t.Helper()
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal(err)
		}
		return mustJob(t, s)
	}
	j := scan(original)
	if err = s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, map[string]string{"TITLE": "Private edit"}); err != nil {
		t.Fatal(err)
	}
	return scan(append(slices.Clone(original), 0)), func() Job { return scan(original) }
}

func TestDamagedReviewDoesNotBlockScan(t *testing.T) {
	for name, damage := range map[string]string{
		"bad JSON":        "'broken'",
		"missing track":   "json_set(CAST(body AS TEXT),'$.Selected',json_object('SourceHash',source_hash))",
		"wrong candidate": "json_set(CAST(body AS TEXT),'$.Selected',json_object('SourceHash','other','TrackID',1,'CollectionID',2,'Store','US'))",
		"too large":       fmt.Sprintf("zeroblob(%d)", MaxInitialRecordBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			before, restore := changedManualFile(t, s)
			if _, err := s.db.Exec("UPDATE saved_manual_reviews SET body=" + damage); err != nil {
				t.Fatal(err)
			}
			var damaged []byte
			if err := s.db.QueryRow("SELECT body FROM saved_manual_reviews").Scan(&damaged); err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			output := log.Writer()
			log.SetOutput(&logs)
			defer log.SetOutput(output)
			j := restore()
			if j.SourceHash == before.SourceHash || j.Draft != nil || j.Selected != nil || j.State != "review" || !strings.Contains(j.Message, "could not restore") || !strings.Contains(logs.String(), "saved manual review") || strings.Contains(logs.String(), "Private edit") {
				t.Fatalf("invalid review was applied or not reported: %s", j.Message)
			}
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM saved_manual_reviews WHERE source_hash=?", j.SourceHash).Scan(&count); err != nil || count != 0 {
				t.Fatal("damaged review remains available", err)
			}
			var retained []byte
			if err := s.db.QueryRow("SELECT body FROM damaged_manual_reviews WHERE source_hash=?", j.SourceHash).Scan(&retained); err != nil || !bytes.Equal(retained, damaged) {
				t.Fatal("lost damaged record", err)
			}
		})
	}
}

func TestManualReviewReturnNamesOnlyRestoredFields(t *testing.T) {
	for _, kind := range []string{"numeric", "guided"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			path := source(t, s, "flac")
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if kind == "numeric" {
				collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
				if err := discover(t, s, j, false); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
				if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
					t.Fatal(err)
				}
				j = mustJob(t, s)
			} else {
				f := newFakeITunes(t)
				provenanceProvider(t, f)
				s.Catalogue.Base = f.URL
				j, _ = guidedSelection(t, s, j)
			}
			for _, content := range [][]byte{append(slices.Clone(original), 0), original} {
				if err = os.WriteFile(path, content, 0600); err != nil {
					t.Fatal(err)
				}
				if _, err = s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			got := mustJob(t, s)
			if got.Selected != nil || got.Draft["TITLE"] != j.Draft["TITLE"] || strings.Contains(got.Message, "Restored the primary draft") != (len(j.Draft) > 0) || !strings.Contains(got.Message, "Choose the iTunes candidate again") || strings.Contains(got.Message, "Restored the iTunes choice") {
				t.Fatal(got.Message)
			}
		})
	}
}

func TestFirstApprovalRemovesInactiveReviews(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j, _ := changedManualFile(t, s)
	check := func(want int) {
		t.Helper()
		var n int
		if err := s.db.QueryRow("SELECT count(*) FROM saved_manual_reviews").Scan(&n); err != nil || n != want {
			t.Fatalf("got %d inactive reviews, want %d: %v", n, want, err)
		}
	}
	approve := func() error {
		return s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic edition check", false, false, false, true, j.Profile)
	}
	if _, err := s.db.Exec("CREATE TRIGGER refuse_approval BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'stop'); END"); err != nil {
		t.Fatal(err)
	}
	if err := approve(); err == nil {
		t.Fatal("approval succeeded without History")
	}
	check(1)
	if _, err := s.db.Exec("DROP TRIGGER refuse_approval"); err != nil {
		t.Fatal(err)
	}
	if err := approve(); err != nil {
		t.Fatal(err)
	}
	check(0)
}
