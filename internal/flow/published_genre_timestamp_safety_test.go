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

func TestPublishedGenreErrorWithUnrelatedTypeErrorIsHeld(t *testing.T) {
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
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	requireRecordHeld(t, reopened, j.ID)
	if recoveryBody(t, reopened, j.ID) != changed {
		t.Fatal("startup changed the record")
	}
	var cause string
	if err := reopened.db.QueryRow("SELECT cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&cause); err != nil || !strings.Contains(cause, "decode") {
		t.Fatalf("the hold does not name the reason: %q %v", cause, err)
	}
}

func TestPublishedGenreDecodeKeepsUnrelatedErrorsAndJournal(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		preheld      bool
		publishes    bool // a journal-free hold that lets other work publish
	}{
		{"genre-first", `"PublishedChineseGenrePreview":{"Index":"bad"},"Message":42,`, false, false},
		{"preheld-genre-first", `"PublishedChineseGenrePreview":{"Index":"bad"},"Message":42,`, true, false},
		{"preheld-message-first", `"Message":42,"PublishedChineseGenrePreview":{"Index":"bad"},`, true, false},
		{"preheld-valid-genre", `"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, true, false},
		{"preheld-protected-first", `"RecordingSearch":42,"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, true, false},
		{"preheld-independent-time-message", `"Lookup":{"At":"bad","Variant":{"Revision":1}},"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, true, false},
		{"new-independent-time-message", `"Lookup":{"At":"bad","Variant":{"Revision":1}},"Message":42,"PublishedChineseGenrePreview":{"Index":0},`, false, false},
		{"preheld-independent-time-lookup-number", `"Lookup":{"At":"bad","Variant":{"Revision":1},"Number":"wrong"},"PublishedChineseGenrePreview":{"Index":0},`, true, false},
		{"preheld-oversized", `"Message":42,"PublishedChineseGenrePreview":{"Index":"bad"},"DraftNote":"` + strings.Repeat("x", MaxInitialRecordBytes) + `",`, true, false},
		{"message-first", `"Message":42,"PublishedChineseGenrePreview":{"Index":"bad"},`, false, false},
		{"bad-date-first", `"PublishedChineseGenrePreview":{"At":"bad"},"Message":42,`, false, false},
		{"unknown-field", `"PublishedChineseGenrePreview":{"Index":"bad"},"UnknownFuture":42,`, false, false},
		{"unrelated-date", `"PublishedChineseGenrePreview":{"Index":0},"Lookup":{"At":"bad"},`, false, false},
		{"linked-review", `"LinkPrior":{"Review":{"PublishedChineseGenreHistory":[{"Preview":{"Index":"bad"}}],"Message":42}},`, false, false},
		{"linked-genre-only", `"LinkPrior":{"Review":{"PublishedChineseGenreHistory":[{"Preview":{"Index":"bad"}}]}},`, false, true},
		{"correction-unrelated", `"TrackCorrections":{"GENRE":{"Before":null,"Values":[],"Source":"s","SourceHash":"h","Note":42,"At":"2025-01-01T00:00:00Z","GenreConversion":{"Index":"bad"}}},`, false, false},
		{"correction-genre-only", `"TrackCorrections":{"GENRE":{"Before":null,"Values":[],"Source":"s","SourceHash":"h","Note":"n","At":"2025-01-01T00:00:00Z","GenreConversion":{"Index":"bad"}}},`, false, true},
		{"journal", `"PublishedChineseGenrePreview":{"At":"bad"},"Pending":{"Directory":".staging/synthetic"},`, false, false},
		{"duplicate-journal", `"PublishedChineseGenrePreview":{"At":"bad"},"Pending":{"Directory":".staging/synthetic"},"pending":null,`, false, false},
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
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			assertCapacityHold(t, s, j.ID, true)
			if recoveryBody(t, s, j.ID) != raw {
				t.Fatal("hold changed saved bytes")
			}
			if err := s.checkOtherPublications(0); (err == nil) != tc.publishes {
				t.Fatalf("publication beside the hold: %v", err)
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
