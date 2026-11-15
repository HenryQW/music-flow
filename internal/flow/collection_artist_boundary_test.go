package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// differentCollectionReview reaches changed-identity Review without running a
// worker or creating publication staging. Its prior approval is a real approval.
func differentCollectionReview(t *testing.T, s *Store, extra map[string][]string) Job {
	t.Helper()
	j := collectionJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Independent prior identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Action(j.ID, j.Revision, "cancel"); err != nil {
		t.Fatal(err)
	}
	tags := releaseTags("1/1", "1/1", "Changed synthetic source")
	for key, values := range extra {
		tags[key] = values
	}
	putSource(t, s, j.Source, tags)
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !j.SourceChanged() || j.Fresh() {
		t.Fatal("source change did not reach independent identity review")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Independent different recording and edition evidence"); err != nil {
		t.Fatal(err)
	}
	return jobAt(t, s, j.Source)
}

func TestCollectionArtistProjectedBoundBothIdentityStates(t *testing.T) {
	for _, tc := range []struct {
		name      string
		different bool
		size      int
		refuse    bool
	}{
		{"different oversized", true, 180000, true},
		{"different below bound", true, 165000, false},
		{"first oversized", false, 180000, true},
		{"first below bound", false, 120000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			if tc.different {
				j = differentCollectionReview(t, s, nil)
			} else {
				j = collectionJob(t, s)
			}
			if err := s.SaveDraft(j.ID, j.Revision, map[string]string{"TITLE": "Manual title", "ARTIST": "Manual artist"}); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			priorApproval := j.Approved
			link := "https://music.apple.com/" + strings.Repeat("x", tc.size-len("https://music.apple.com/"))
			body := strings.Replace(collectionBody, `"trackName":`, `"trackViewUrl":"`+link+`","trackName":`, 1)
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if j.Selected.TrackURL != link || len(j.Selected.TrackURL) != tc.size {
				t.Fatal("actual supported provider link was not retained intact")
			}
			if raw, err := json.Marshal(j); err != nil || len(raw) >= 524288 {
				t.Fatal("discovery and selection did not remain bounded", len(raw), err)
			}
			putSource(t, s, "Unrelated/two.m4a", releaseTags("1/1", "1/1", "Unrelated review"))
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			other := jobAt(t, s, "Unrelated/two.m4a")
			jobsBefore, _ := s.List()
			history, _ := s.History(j.ID)
			var recordBefore string
			if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&recordBefore); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.InputPath, j.Source)
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(s.OutputPath, "unrelated.bin")
			if err := os.WriteFile(output, []byte("unchanged synthetic output"), 0600); err != nil {
				t.Fatal(err)
			}
			draft := map[string]string{ArtistOrderField: strings.Join(s.Settings().Priority, "|")}
			err = s.ReviewITunesArtist(j.ID, j.Revision, draft, "Independent original artist evidence", true)
			got := jobAt(t, s, j.Source)
			if tc.refuse {
				if err == nil {
					raw, _ := json.Marshal(got)
					_, admissionErr := s.Initial()
					t.Fatalf("artist action saved %d bytes; initial-library admission: %v", len(raw), admissionErr)
				}
				if !strings.Contains(err.Error(), "524288") {
					t.Fatal("refused for a different reason", err)
				}
				jobsAfter, _ := s.List()
				afterHistory, _ := s.History(j.ID)
				var recordAfter string
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&recordAfter); err != nil {
					t.Fatal(err)
				}
				if recordBefore != recordAfter || !reflect.DeepEqual(jobsBefore, jobsAfter) || !reflect.DeepEqual(history, afterHistory) {
					t.Fatal("refusal changed exact jobs, queue, decisions, prior approval or History")
				}
			} else {
				if err != nil {
					t.Fatal("below-bound artist action refused", err)
				}
				raw, _ := json.Marshal(got)
				if len(raw) >= 524288 || got.DraftITunesArtist == nil || got.DraftITunesArtist.Selection.TrackURL != link || got.DraftITunesArtist.Note != "Independent original artist evidence" {
					t.Fatal("bounded decision lost or truncated evidence", len(raw))
				}
			}
			after, _ := os.ReadFile(path)
			bytes, _ := os.ReadFile(output)
			if string(src) != string(after) || string(bytes) != "unchanged synthetic output" || !reflect.DeepEqual(priorApproval, got.Approved) || got.State != "review" || got.Shown("ARTIST") != "Manual artist" {
				t.Fatal("artist action changed source/output, prior approval, queue or manual decision")
			}
			if err := s.PrepareInitial(other.ID, other.Revision, other.SourceHash, s.Settings().Priority, initialInput(other), true); err != nil {
				t.Fatal("numeric artist action poisoned another job's initial review", err)
			}
		})
	}
}

func TestCollectionDifferentIdentityApprovalProjection(t *testing.T) {
	for _, padding := range []int{54000, 40000} {
		t.Run(fmt.Sprint(padding), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			values := []string{}
			for _, letter := range []string{"A", "B", "C", "D", "E"} {
				values = append(values, strings.Repeat(letter, padding))
			}
			j := differentCollectionReview(t, s, map[string][]string{"COMMENT": values})
			if !reflect.DeepEqual(j.Proposed.Tags["COMMENT"], values) {
				t.Fatal("synthetic native source did not preserve the bounded multi-value evidence")
			}
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
			if err := discover(t, s, j, false); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			if err := s.ReviewITunesArtist(j.ID, j.Revision, nil, "Independent original artist evidence", true); err != nil {
				t.Fatal(err)
			}
			j = jobAt(t, s, j.Source)
			raw, _ := json.Marshal(j)
			if len(raw) >= 524288 {
				t.Fatal("pre-approval numeric review did not fit", len(raw))
			}
			before := j
			history, _ := s.History(j.ID)
			path := filepath.Join(s.InputPath, j.Source)
			src, _ := os.ReadFile(path)
			output := filepath.Join(s.OutputPath, "approval-sentinel.bin")
			if err := os.WriteFile(output, []byte("unchanged output"), 0600); err != nil {
				t.Fatal(err)
			}
			err := s.Approve(j.ID, j.Revision, shownMetadata(j), "Independent different-identity processing approval", false, false, false, true, j.Profile)
			got := jobAt(t, s, j.Source)
			if padding == 54000 {
				if err == nil || !strings.Contains(err.Error(), "524288") {
					t.Fatal("changed-identity approval bypassed final numeric projection", err)
				}
				afterHistory, _ := s.History(j.ID)
				if !reflect.DeepEqual(before, got) || !reflect.DeepEqual(history, afterHistory) {
					t.Fatal("approval capacity refusal changed earlier approval, decisions, queue or History")
				}
				if _, err := s.Initial(); err != nil {
					t.Fatal("refused approval poisoned initial admission", err)
				}
			} else {
				if err != nil {
					t.Fatal("below-bound changed-identity approval refused", err)
				}
				if got.State != "queued" || got.ITunesArtist == nil || got.ITunesArtist.Note != "Independent original artist evidence" || !reflect.DeepEqual(got.Approved.Tags["COMMENT"], values) || got.TitleResolution.Collection == nil {
					t.Fatal("accepted projection lost artist or numeric provenance")
				}
				raw, _ := json.Marshal(got)
				if len(raw) >= 524288 {
					t.Fatal("accepted changed-identity approval exceeded bound", len(raw))
				}
			}
			after, _ := os.ReadFile(path)
			out, _ := os.ReadFile(output)
			if string(src) != string(after) || string(out) != "unchanged output" {
				t.Fatal("approval construction changed source/output bytes")
			}
		})
	}
}

func TestCollectionArtistGuardLeavesLegacyDifferentReviewUnchanged(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := differentCollectionReview(t, s, nil)
	link := "https://music.apple.com/" + strings.Repeat("x", 180000-len("https://music.apple.com/"))
	body := strings.Replace(collectionBody, `"trackName":`, `"trackViewUrl":"`+link+`","trackName":`, 1)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	if err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: "HK", By: "artist"}); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.Select(t.Context(), j.ID, j.Revision, nil, 30); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if j.Selected.Origin != "" || j.Lookup.Collection != nil {
		t.Fatal("fixture was not an ordinary nonnumeric lookup")
	}
	if err := s.ReviewITunesArtist(j.ID, j.Revision, nil, "Independent ordinary artist evidence", true); err != nil {
		t.Fatal("numeric-only guard changed legacy behavior", err)
	}
	got := jobAt(t, s, j.Source)
	if got.DraftITunesArtist == nil || got.DraftITunesArtist.Selection.TrackURL != link || !reflect.DeepEqual(j.Approved, got.Approved) || got.State != "review" {
		t.Fatal("ordinary artist behavior changed")
	}
}
