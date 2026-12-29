package flow

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"go.senan.xyz/taglib"
)

func TestPublishedGenreMalformedPreviewDoesNotBlockQueue(t *testing.T) {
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
	other := Job{Source: "unrelated-synthetic.flac", State: "queued"}
	if err := s.save(&other); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	changed := strings.Replace(raw, `"Index":1`, `"Index":"unsupported"`, 1)
	if changed == raw {
		t.Fatal("preview index marker absent")
	}
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", changed, j.ID); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	assertCapacityHold(t, s, j.ID, true)
	if got := recoveryBody(t, s, j.ID); got != changed {
		t.Fatal("restart changed unsupported evidence")
	}
	if _, ok := s.queued[other.ID]; !ok {
		t.Fatal("unrelated work was removed from the queue")
	}
	if err := s.checkOtherPublications(other.ID); err != nil {
		t.Fatalf("journal-free hold blocked unrelated publication: %v", err)
	}
}

func TestPublishedGenreUnrelatedTypeErrorIsHeld(t *testing.T) {
	s, _ := testStore(t)
	j := Job{Source: "synthetic.flac", State: "queued", Message: "synthetic message"}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw := recoveryBody(t, s, j.ID)
	changed := strings.Replace(raw, `"Message":"synthetic message"`, `"Message":42`, 1)
	if changed == raw {
		t.Fatal("message marker absent")
	}
	changed = strings.TrimSuffix(changed, "}") + `,"PublishedChineseGenrePreview":{"Index":0}}`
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
	if err := reopened.db.QueryRow("SELECT cause FROM edition_capacity_holds WHERE job=?", j.ID).Scan(&cause); err != nil || !strings.Contains(cause, "Job.Message") {
		t.Fatalf("the hold does not name the reason: %q %v", cause, err)
	}
}

func TestPublishedGenreDuplicateSnapshotCannotHideCorrection(t *testing.T) {
	s, _, j := genreConversionFixture(t)
	if err := s.PreviewPublishedChineseGenreConversion(context.Background(), j.ID, j.Revision, 1, "Written Chinese language evidence", true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if err := s.ApplyPublishedChineseGenreConversion(j.ID, j.Revision, true, true); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	encoded, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &record); err != nil {
		t.Fatal(err)
	}
	delete(record, "PublishedChineseGenreHistory")
	first, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, member string
		wantError    bool
	}{
		{"before-first", `"Before":` + string(first) + `,"before":{"TrackCorrections":null},"After":{}`, true},
		{"before-last", `"Before":{},"before":` + string(first) + `,"After":{}`, true},
		{"after-first", `"Before":{},"After":` + string(first) + `,"after":{"TrackCorrections":null}`, true},
		{"after-last", `"Before":{},"After":{},"after":` + string(first), true},
		{"single", `"Before":` + string(first) + `,"After":{}`, false},
		{"unprotected-duplicate", `"Before":{},"before":{},"After":{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot := []byte(`{"Members":[{` + tc.member + `}]}`)
			if err := checkInitialInspectionWires(snapshot); (err != nil) != tc.wantError {
				t.Fatalf("snapshot error = %v, want error %t", err, tc.wantError)
			}
		})
	}
}
