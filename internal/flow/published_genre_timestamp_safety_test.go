package flow

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func publishedTimeProbeFixture(t *testing.T) (*Store, func() *Store, Job, Job) {
	t.Helper()
	s, reopen := testStore(t)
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
	other := Job{Source: "unrelated-synthetic.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	return s, reopen, j, other
}

func TestPublishedGenreInvalidTimestampDoesNotBlockQueue(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   json.RawMessage
	}{
		{"number", json.RawMessage(`42`)},
		{"invalid-date", json.RawMessage(`"not-a-time"`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, reopen, j, other := publishedTimeProbeFixture(t)
			defer func() { s.Close() }()
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			var preview map[string]json.RawMessage
			if err := json.Unmarshal(body["PublishedChineseGenrePreview"], &preview); err != nil {
				t.Fatal(err)
			}
			preview["At"] = tc.at
			body["PublishedChineseGenrePreview"], _ = json.Marshal(preview)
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
				t.Fatal("restart changed unsupported evidence")
			}
			if _, ok := s.queued[other.ID]; !ok {
				t.Fatal("unrelated work was removed from queue")
			}
			if err := s.checkOtherPublications(other.ID); err != nil {
				t.Fatalf("journal-free hold blocked unrelated publication: %v", err)
			}
		})
	}
}

func TestPublishedGenreErrorDoesNotHideLaterUnrelatedTypeError(t *testing.T) {
	s, _, j, _ := publishedTimeProbeFixture(t)
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
		t.Fatal(err)
	}
	var preview map[string]json.RawMessage
	if err := json.Unmarshal(body["PublishedChineseGenrePreview"], &preview); err != nil {
		t.Fatal(err)
	}
	preview["Index"] = json.RawMessage(`"unsupported"`)
	encodedPreview, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	delete(body, "PublishedChineseGenrePreview")
	delete(body, "Message")
	rest, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	changed := `{"PublishedChineseGenrePreview":` + string(encodedPreview) + `,"Message":42,` + string(rest)[1:]
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(s.InputPath)
	s.Close()
	reopened, err := Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
	if err == nil {
		reopened.Close()
		t.Fatal("unsupported genre evidence concealed an unrelated bad field")
	}
	if !strings.Contains(err.Error(), "Message") {
		t.Fatalf("error did not identify unrelated field: %v", err)
	}
}

func TestPublishedGenreDecodeKeepsUnrelatedErrorsAndJournal(t *testing.T) {
	for _, tc := range []struct {
		name, prefix     string
		wantError        string
		journal, preheld bool
	}{
		{"genre-first", `"PublishedChineseGenrePreview":{"Index":"bad"},"Message":42,`, "Message", false, false},
		{"preheld-genre-first", `"PublishedChineseGenrePreview":{"Index":"bad"},"Message":42,`, "Message", false, true},
		{"preheld-message-first", `"Message":42,"PublishedChineseGenrePreview":{"Index":"bad"},`, "Message", false, true},
		{"preheld-valid-genre", `"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, "Message", false, true},
		{"preheld-protected-first", `"RecordingSearch":42,"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, "RecordingSearch", false, true},
		{"preheld-independent-time-message", `"Lookup":{"At":"bad","Variant":{"Revision":1}},"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, "Message", false, true},
		{"new-independent-time-message", `"Lookup":{"At":"bad","Variant":{"Revision":1}},"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, "Message", false, false},
		{"preheld-independent-time-lookup-number", `"Lookup":{"At":"bad","Variant":{"Revision":1},"Number":"wrong"},"PublishedChineseGenrePreview":{"Index":0},`, "Number", false, true},
		{"preheld-oversized", `"Message":42,"PublishedChineseGenrePreview":{"Index":"bad"},"DraftNote":"` + strings.Repeat("x", MaxInitialRecordBytes) + `",`, "too large", false, true},
		{"message-first", `"Message":42,"PublishedChineseGenrePreview":{"Index":"bad"},`, "Message", false, false},
		{"bad-date-first", `"PublishedChineseGenrePreview":{"At":"bad"},"Message":42,`, "Message", false, false},
		{"unknown-field", `"PublishedChineseGenrePreview":{"Index":"bad"},"UnknownFuture":42,`, "unknown field", false, false},
		{"unrelated-date", `"PublishedChineseGenrePreview":{"Index":0},"Lookup":{"At":"bad"},`, "parsing time", false, false},
		{"linked-review", `"LinkPrior":{"Review":{"PublishedChineseGenreHistory":[{"Preview":{"Index":"bad"}}],"Message":42}},`, "Message", false, false},
		{"linked-genre-only", `"LinkPrior":{"Review":{"PublishedChineseGenreHistory":[{"Preview":{"Index":"bad"}}]}},`, "", false, false},
		{"correction-unrelated", `"TrackCorrections":{"GENRE":{"Before":null,"Values":[],"Source":"s","SourceHash":"h","Note":42,"At":"2025-01-01T00:00:00Z","GenreConversion":{"Index":"bad"}}},`, "track correction", false, false},
		{"correction-genre-only", `"TrackCorrections":{"GENRE":{"Before":null,"Values":[],"Source":"s","SourceHash":"h","Note":"n","At":"2025-01-01T00:00:00Z","GenreConversion":{"Index":"bad"}}},`, "", false, false},
		{"journal", `"PublishedChineseGenrePreview":{"At":"bad"},"Pending":{"Directory":".staging/synthetic"},`, "", true, false},
		{"duplicate-journal", `"PublishedChineseGenrePreview":{"At":"bad"},"Pending":{"Directory":".staging/synthetic"},"pending":null,`, "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			j := Job{Source: "synthetic.flac", State: "queued"}
			if err := s.save(&j); err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
				t.Fatal(err)
			}
			delete(body, "Message")
			delete(body, "Pending")
			delete(body, "DraftNote")
			delete(body, "RecordingSearch")
			delete(body, "Lookup")
			rest, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw := "{" + tc.prefix + string(rest)[1:]
			if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
				t.Fatal(err)
			}
			if tc.preheld {
				if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, editionBodyDigest(raw)); err != nil {
					t.Fatal(err)
				}
			}
			root := filepath.Dir(s.InputPath)
			s.Close()
			s, err = Open(filepath.Join(root, "data"), filepath.Join(root, "input"), filepath.Join(root, "output"))
			if tc.wantError != "" {
				if err == nil {
					s.Close()
					t.Fatal("unrelated error was hidden")
				}
				if !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			assertCapacityHold(t, s, j.ID, true)
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("hold changed saved bytes")
			}
			if err := s.checkOtherPublications(0); tc.journal && err == nil {
				t.Fatal("journal did not block publication")
			} else if !tc.journal && err != nil {
				t.Fatalf("journal-free hold blocked publication: %v", err)
			}
		})
	}
}

func TestPublishedGenreExistingIndependentSearchHoldRestarts(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := Job{Source: "synthetic.flac", State: "queued"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	raw = strings.TrimSuffix(raw, "}") + `,"PublishedChineseGenrePreview":{"Index":0},"Lookup":{"At":"bad","Variant":{"Revision":1}}}`
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, j.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO edition_capacity_holds(job,body_hash) VALUES(?,?)", j.ID, editionBodyDigest(raw)); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if got := recoveryBody(t, s, j.ID); got != raw {
		t.Fatal("restart changed the existing held evidence")
	}
}

func TestPublishedGenreNewIndependentSearchHold(t *testing.T) {
	s, reopen, j, other := publishedTimeProbeFixture(t)
	defer func() { s.Close() }()
	var body map[string]json.RawMessage
	if err := json.Unmarshal([]byte(recoveryBody(t, s, j.ID)), &body); err != nil {
		t.Fatal(err)
	}
	body["Lookup"] = json.RawMessage(`{"At":"not-a-time","Variant":{"Revision":1}}`)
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
	if recoveryBody(t, s, j.ID) != string(changed) {
		t.Fatal("restart changed the protected search evidence")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("unrelated queued job disappeared")
	}
}
