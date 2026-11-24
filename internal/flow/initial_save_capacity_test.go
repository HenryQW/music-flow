package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func initialCapacityTrack(t *testing.T, s *Store) Job {
	t.Helper()
	path := "synthetic.flac"
	if err := os.WriteFile(filepath.Join(s.InputPath, path), []byte("synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := rootHash(s.input, path)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Source: path, SourceHash: hash, State: "review", Proposed: Metadata{Tags: releaseTags("1", "1", "Synthetic 曲")}, RefreshNote: "x"}
	j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("synthetic evidence ", 3000)}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}

func initialCoreInput(j Job) ApprovalInput {
	in := initialInput(j)
	in.Metadata = Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		in.Metadata.Tags[key] = j.Proposed.Tags[key]
	}
	return in
}

func initialRawSave(t *testing.T, s *Store, j Job) {
	t.Helper()
	b, err := json.Marshal(j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(b), j.ID); err != nil {
		t.Fatal(err)
	}
}

// Unknown unselected fields and whitespace must count exactly and stay intact.
func initialFillRaw(t *testing.T, s *Store, size int) {
	t.Helper()
	var id int64
	if err := s.db.QueryRow("SELECT coalesce(max(id),0) FROM jobs").Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i := 0; size > 0; i++ {
		id++
		n := min(size, MaxInitialRecordBytes)
		// Saved jobs carry their SQL source in the body; group checks refuse a
		// peer whose two sources disagree.
		source := fmt.Sprintf("unselected-%d", i)
		body := fmt.Sprintf(`{"ID":%d,"Source":%q,"future":{"evidence":""}}`, id, source)
		body += strings.Repeat(" ", n-len(body))
		if _, err := s.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", id, source, body); err != nil {
			t.Fatal(err)
		}
		size -= n
	}
}

func initialRawState(t *testing.T, s *Store) []string {
	t.Helper()
	var jobs, preview, history string
	for query, out := range map[string]*string{
		"SELECT json_group_array(json_array(id,source,body)) FROM jobs":      &jobs,
		"SELECT json_group_array(json_array(id,body)) FROM initial_previews": &preview,
		"SELECT count(*) FROM history":                                       &history,
	} {
		if err := s.db.QueryRow(query).Scan(out); err != nil {
			t.Fatal(err)
		}
	}
	return []string{jobs, preview, history}
}

func TestInitialStoredJobIdentity(t *testing.T) {
	for _, trial := range []struct {
		name    string
		aliases map[int64]int64
	}{
		{"duplicate", map[int64]int64{1: 2}},
		{"swapped", map[int64]int64{1: 2, 2: 1}},
		{"converging", map[int64]int64{1: 3, 2: 3}},
		{"unselected", map[int64]int64{3: 2}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			seen, _, _ := initialLibrary(t, s, 3)
			if trial.name == "unselected" {
				delete(seen, 3)
			}
			j, err := s.Get(1)
			if err != nil {
				t.Fatal(err)
			}
			number, err := s.PreviewInitial(seen)
			if err != nil {
				t.Fatal(err)
			}
			// Corrupt an already open store, after startup validation.
			for key, alias := range trial.aliases {
				if _, err = s.db.Exec("UPDATE jobs SET body=json_set(body,'$.ID',?) WHERE id=?", alias, key); err != nil {
					t.Fatal(err)
				}
			}
			before := initialRawState(t, s)
			refused := func(err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), "does not match row key") {
					t.Fatal("corrupt identity was not refused at the read boundary", err)
				}
				if !reflect.DeepEqual(before, initialRawState(t, s)) {
					t.Fatal("identity refusal changed jobs, History or old preview")
				}
			}
			refused(s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialCoreInput(j), true))
			for key := range trial.aliases {
				_, err = s.InitialJob(key)
				refused(err)
				_, err = s.InitialReviewView(key, j.Revision, j.SourceHash)
				refused(err)
			}
			_, err = s.PreviewInitial(seen)
			refused(err)
			_, err = s.Initial()
			refused(err)
			refused(s.ApplyInitial(number, true))
		})
	}
}

func TestInitialPreparationSaveCapacity(t *testing.T) {
	for _, bound := range []string{"record", "total"} {
		t.Run(bound, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := initialCapacityTrack(t, s)
			if bound == "record" {
				b, _ := json.Marshal(j)
				j.Message = strings.Repeat("x", MaxInitialRecordBytes-len(b)-512)
				initialRawSave(t, s, j)
			} else {
				b, _ := json.Marshal(j)
				initialFillRaw(t, s, MaxInitialJobBytes-len(b)-512)
			}
			if err := s.CheckInitialCapacity(); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec(`INSERT INTO initial_previews(body) VALUES('{"Members":[{}]}')`); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			in := initialCoreInput(j)
			in.Note = strings.Repeat("e", 1900)
			err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, in, true)
			if !errors.Is(err, ErrInitialCapacity) || !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("oversized preparation changed jobs, History or prior preview", err)
			}
			// Ordinary edits intentionally remain outside initial-only bounds.
			values := form(j)
			values[NoteField] = in.Note
			if err = s.SaveDraft(j.ID, j.Revision, values); err != nil {
				t.Fatal("initial admission restricted an ordinary edit", err)
			}
			if err = s.CheckInitialCapacity(); !errors.Is(err, ErrInitialCapacity) {
				t.Fatal("ordinary edit did not exercise the initial-only limit", err)
			}
		})
	}
}

func TestInitialExactSaveBoundary(t *testing.T) {
	for _, bound := range []string{"record", "total", "mapped-record", "mapped-total"} {
		t.Run(bound, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			var j Job
			if strings.HasPrefix(bound, "mapped-") {
				j = composerFixture(t, s)
				acceptMappingAuthority(t, s, j)
				j = saveMapping(t, s, j)
				// Ensure the approved metadata copy grows beyond the removed drafts.
				j.Proposed.Tags["COMMENT"] = []string{strings.Repeat("synthetic evidence ", 3000)}
				j.RefreshNote = "x"
				initialRawSave(t, s, j)
				j = prepareInitial(t, s, j, initialInput(j))
			} else {
				j = initialCapacityTrack(t, s)
				j = prepareInitial(t, s, j, initialCoreInput(j))
			}
			// Exercise both revision and actual preview-number digit growth.
			j.Revision, j.InitialReview.Revision = 9, 9
			initialRawSave(t, s, j)
			jobs, _ := s.list()
			composers, err := s.initialComposers(jobs, revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			rows, err := s.initialCandidates(jobs, revisions(j), composers)
			if err != nil {
				t.Fatal(err)
			}
			final := *initialApprovals(rows, 9)[0]
			final.Revision++
			final.InitialReview = nil
			b, _ := json.Marshal(final)
			if strings.HasSuffix(bound, "record") {
				j.RefreshNote += strings.Repeat("x", MaxInitialRecordBytes-len(b))
				initialRawSave(t, s, j)
			} else {
				var unselected int
				if err = s.db.QueryRow("SELECT coalesce(sum(length(CAST(body AS BLOB))),0) FROM jobs WHERE id<>?", j.ID).Scan(&unselected); err != nil {
					t.Fatal(err)
				}
				initialFillRaw(t, s, MaxInitialJobBytes-len(b)-unselected)
			}
			// Replaced raw whitespace must be subtracted too, not re-encoded.
			if _, err = s.db.Exec("UPDATE jobs SET body=body || ? WHERE id=?", "\n  ", j.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("INSERT INTO initial_previews(id,body) VALUES(8,'{}')"); err != nil {
				t.Fatal(err)
			}
			number, err := s.PreviewInitial(revisions(j))
			if err != nil || number != 9 {
				t.Fatal("exact final boundary refused", number, err)
			}
			before := initialRawState(t, s)
			p, err := s.Initial()
			if err != nil || p.Problem != "" {
				t.Fatal("exact boundary display refused", err, p.Problem)
			}
			// The next real LastInsertId is 10. Its final message is one byte
			// longer; the failed transaction must retain preview 9 and its ID.
			if _, err = s.PreviewInitial(revisions(j)); !errors.Is(err, ErrInitialCapacity) {
				t.Fatal("one-over final boundary accepted", err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("failed replacement changed durable data")
			}
			if err = s.ApplyInitial(number, true); err != nil {
				t.Fatal("exact final boundary apply refused", err)
			}
			var size int
			query := "SELECT max(length(CAST(body AS BLOB))) FROM jobs"
			want := MaxInitialRecordBytes
			if strings.HasSuffix(bound, "total") {
				query, want = "SELECT sum(length(CAST(body AS BLOB))) FROM jobs", MaxInitialJobBytes
			}
			if err = s.db.QueryRow(query).Scan(&size); err != nil || size != want {
				t.Fatal("projection differed from exact stored bytes", size, want, err)
			}
			if err = s.CheckInitialCapacity(); err != nil {
				t.Fatal("successful initial save exceeded admission", err)
			}
		})
	}
}

func TestInitialProjectedGrowthAfterPreview(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := initialCapacityTrack(t, s)
	j = prepareInitial(t, s, j, initialCoreInput(j))
	number, err := s.PreviewInitial(revisions(j))
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := s.initialPreview()
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Initial()
	if err != nil || p.Problem != "" || !reflect.DeepEqual(frozen, p.Preview) {
		t.Fatal("projection changed frozen snapshots", err, p.Problem)
	}
	final := jobForSave(*initialApprovals(p.Preview.Members, number)[0])
	b, _ := json.Marshal(final)
	initialFillRaw(t, s, MaxInitialJobBytes-len(b)+1)
	if err = s.CheckInitialCapacity(); err != nil {
		t.Fatal("current data must still fit", err)
	}
	before := initialRawState(t, s)
	path := filepath.Join(s.InputPath, j.Source)
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.Initial()
	if !errors.Is(err, ErrInitialCapacity) || blocked.Preview != nil || len(blocked.Jobs) != 0 {
		t.Fatal("display did not refuse projected growth without source reads", err)
	}
	if err = os.WriteFile(path, []byte("synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.ApplyInitial(number, true); !errors.Is(err, ErrInitialCapacity) {
		t.Fatal("apply accepted growth after preview", err)
	}
	if !reflect.DeepEqual(before, initialRawState(t, s)) {
		t.Fatal("growth refusal changed jobs, History or preview")
	}
}

func TestInitialUnknownSelectedFields(t *testing.T) {
	for _, path := range []string{"$.Future", "$.Proposed.Future", "$.InitialReview.Input.Metadata.Future"} {
		t.Run(path, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := initialCapacityTrack(t, s)
			j = prepareInitial(t, s, j, initialCoreInput(j))
			number, err := s.PreviewInitial(revisions(j))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("UPDATE jobs SET body=json_set(body,?,json('{\"evidence\":\"retain\"}')) WHERE id=?", path, j.ID); err != nil {
				t.Fatal(err)
			}
			before := initialRawState(t, s)
			if err = s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialCoreInput(j), true); !errors.Is(err, errInitialRecord) {
				t.Fatal("preparation could erase unknown evidence", err)
			}
			if _, err = s.PreviewInitial(revisions(j)); !errors.Is(err, errInitialRecord) {
				t.Fatal("preview could erase unknown evidence", err)
			}
			if p, err := s.Initial(); err != nil || p.Problem != errInitialRecord.Error() {
				t.Fatal("display offered consent for unknown evidence", err, p.Problem)
			}
			if err = s.ApplyInitial(number, true); !errors.Is(err, errInitialRecord) {
				t.Fatal("application could erase unknown evidence", err)
			}
			if !reflect.DeepEqual(before, initialRawState(t, s)) {
				t.Fatal("refusal changed raw evidence, History or preview")
			}
		})
	}
}
