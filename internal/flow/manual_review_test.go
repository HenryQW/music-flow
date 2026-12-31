package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestManualReviewRetention(t *testing.T) {
	for _, kind := range []string{"draft", "numeric", "damaged", "untouched"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			path := source(t, s, "flac")
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			scan := func(version byte) Job {
				t.Helper()
				if err := os.WriteFile(path, append(original, version), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal(err)
				}
				return mustJob(t, s)
			}
			if kind == "numeric" {
				collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
			}
			for version := byte(1); version <= 5; version++ {
				j := scan(version)
				if kind == "untouched" {
					continue
				}
				if kind == "numeric" && version > 1 {
					if version == 5 {
						break
					}
					if err := discover(t, s, j, false); err != nil {
						t.Fatal(err)
					}
					j = mustJob(t, s)
					if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if err := s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, map[string]string{"TITLE": fmt.Sprint(version)}); err != nil {
					t.Fatal(err)
				}
				if kind == "damaged" {
					scan(0)
					if _, err := s.db.Exec("UPDATE saved_manual_reviews SET body=?", fmt.Sprint(version)); err != nil {
						t.Fatal(err)
					}
					scan(version)
				}
			}
			j := scan(1)
			switch kind {
			case "untouched":
				if strings.Contains(j.ReviewMessage(false), "No saved manual review") {
					t.Fatal(j.Message)
				}
			case "draft":
				if j.Draft != nil || !strings.Contains(j.Message, "No saved manual review") || !strings.Contains(j.Message, "three") {
					t.Fatal(j.Message)
				}
				if got := scan(4); got.Draft["TITLE"] != "4" {
					t.Fatal("newer draft lost")
				}
			case "numeric":
				if j.Draft["TITLE"] != "1" {
					t.Fatal("cleared choices displaced the draft")
				}
			case "damaged":
				var got string
				if err := s.db.QueryRow("SELECT group_concat(body ORDER BY rowid) FROM damaged_manual_reviews").Scan(&got); err != nil || got != "3,4,5" {
					t.Fatal(got, err)
				}
			}
		})
	}
}

func TestManualReviewMessagesFollowEdits(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	_, restore := changedManualFile(t, s)
	if _, err := s.db.Exec("UPDATE saved_manual_reviews SET body='broken'"); err != nil {
		t.Fatal(err)
	}
	j := restore()
	if err := s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, map[string]string{"TITLE": "New edit"}); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if strings.Contains(j.Message, "could not restore") {
		t.Error(j.Message)
	}
	j.Message = "iTunes failed."
	j.Lookup = &Lookup{SourceHash: j.SourceHash, Failure: j.Message, FailedAt: time.Now().UTC()}
	r := choiceRecording(1, "Synthetic", "", 1)
	j.openSavedRecordings(AutoMatchSearch{Title: r.Title, Artist: r.Artist, Recordings: []RecordingSearchResult{r}}, time.Now().UTC())
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SelectRecordingResult(j.ID, j.Revision, j.RecordingSearch.ResultToken()+":"+r.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := mustJob(t, s); !strings.Contains(got.ReviewMessage(true), "MusicBrainz") || got.Lookup.Failure != j.Lookup.Failure {
		t.Error(got.Message)
	}
}

func TestOpenTrimsDamagedReviewsPerTrack(t *testing.T) {
	s, reopen := testStore(t)
	for _, id := range []int{1, 2} {
		for i := 1; i <= 5; i++ {
			if _, err := s.db.Exec("INSERT INTO damaged_manual_reviews VALUES(?, 'other', ?, 'broken')", id, i); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Close()
	s = reopen()
	defer s.Close()
	for _, id := range []int{1, 2} {
		var got string
		if err := s.db.QueryRow("SELECT group_concat(revision ORDER BY revision) FROM damaged_manual_reviews WHERE lifetime=?", id).Scan(&got); err != nil || got != "3,4,5" {
			t.Fatal(id, got, err)
		}
	}
}

func TestReviewInstructionsFollowTheirOwnActions(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := pickObservation(t, s, searchObservation(t, s, recordingSearchJob(t, s)), mbRecording)
	j = inspectObservation(t, s, j)
	saved := manualReviewOf(j)
	saved.ClearedITunes = true
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	j.Message = importReviewMessage
	j, err = restoreManualReview(j, raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err = s.SavePrimaryDraft(j.ID, j.Revision, j.SourceHash, map[string]string{"TITLE": "New edit"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	check := func(itunes, inspection bool) {
		t.Helper()
		for _, compact := range []bool{false, true} {
			message := j.ReviewMessage(compact)
			if strings.Contains(message, "Choose the iTunes candidate again") != itunes || strings.Contains(message, "Inspect the release again") != inspection {
				t.Errorf("wrong open instructions: %q", message)
			}
		}
	}
	check(true, true)
	j = pickObservation(t, s, j, mbRecording)
	check(true, true)
	// Older releases reject unknown fields on writes to a recording choice.
	var body string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id = ?", j.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(body, `"ReviewSteps"`) || !strings.Contains(j.Message, inspectAgain) || !strings.Contains(j.Message, chooseAgain) {
		t.Error("open instructions must use the existing job message for older writers")
	}
	j = inspectObservation(t, s, j)
	check(true, false)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	if err := discover(t, s, j, false); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	check(true, false)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	check(false, false)
}

func TestReviewInstructionsSurviveSkipAndReturn(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	j.Message = importReviewMessage + " " + clearedChoice + " " + clearedInspection
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"skip", "review"} {
		if err := s.Action(j.ID, j.Revision, action); err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
	}
	for _, compact := range []bool{true, false} {
		got := j.ReviewMessage(compact)
		if strings.Count(got, chooseAgain) != 1 || strings.Count(got, inspectAgain) != 1 {
			t.Errorf("missing or repeated instruction after return to review: %q", got)
		}
	}
}

func TestInspectionDoesNotReviveClearedChoiceNotice(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := searchObservation(t, s, recordingSearchJob(t, s))
	j.Message = importReviewMessage + " The earlier file content is back. The iTunes choice was cleared. Choose the iTunes candidate again."
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	j = pickObservation(t, s, j, mbRecording)
	if !strings.Contains(j.ReviewMessage(false), "MusicBrainz recording chosen") {
		t.Fatal(j.ReviewMessage(false))
	}
	j = inspectObservation(t, s, j)
	if got := j.ReviewMessage(false); strings.Contains(got, "choice was cleared") || !strings.Contains(got, "Choose the iTunes candidate again") {
		t.Fatal(got)
	}
}
