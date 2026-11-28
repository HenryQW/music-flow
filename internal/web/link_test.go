package web

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

func TestManualDateLinkPageBlocks(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	j := f.job
	if err := f.store.SetFirstDate(j.ID, j.Revision, j.SourceHash, "2021-03-04", "Independent edition date evidence", true, true); err != nil {
		t.Fatal(err)
	}
	old := flow.Job{ID: 2, Revision: 1, State: "published", Source: "old.flac", SourceHash: j.SourceHash, ApprovedSourceHash: j.SourceHash, Approved: &j.Proposed}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", old.ID, old.Source, string(raw)); err != nil {
		t.Fatal(err)
	}
	w := f.request("GET", "/link?id=1&target=2", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Discard the separate manual DATE decision") || !strings.Contains(w.Body.String(), "/review/date?id=1") || strings.Contains(w.Body.String(), `action="/link"`) {
		t.Fatalf("manual date refusal is not visible: %d %s", w.Code, w.Body.String())
	}
}

func TestLinkWithoutSavedApproval(t *testing.T) {
	for _, changed := range []string{"none", "source", "output"} {
		t.Run(changed, func(t *testing.T) {
			dir := t.TempDir()
			input, output, data := filepath.Join(dir, "input"), filepath.Join(dir, "output"), filepath.Join(dir, "data")
			if e := os.Mkdir(input, 0700); e != nil {
				t.Fatal(e)
			}
			s, e := flow.Open(data, input, output)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			db, e := sql.Open("sqlite", filepath.Join(data, "music-flow.sqlite"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			hash := func(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
			jobs := []flow.Job{
				{ID: 1, Revision: 3, Source: "new.flac", SourceHash: hash("new"), State: "review", DraftNote: "Keep this review"},
				{ID: 2, Revision: 7, Source: "old.flac", SourceHash: hash("old"), State: "published", PublishedStem: "library/old",
					Owned: []flow.OwnedFile{{Path: "library/old.m4a", Hash: hash("published")}}},
			}
			bodies := make([]string, len(jobs))
			for i, j := range jobs {
				body, e := json.Marshal(j)
				if e != nil {
					t.Fatal(e)
				}
				bodies[i] = string(body)
				if _, e = db.Exec("INSERT INTO jobs(id,source,body) VALUES(?,?,?)", j.ID, j.Source, bodies[i]); e != nil {
					t.Fatal(e)
				}
			}
			files := map[string]string{
				filepath.Join(input, "new.flac"): "new", filepath.Join(input, "old.flac"): "old",
				filepath.Join(output, "library/old.m4a"): "published", filepath.Join(output, "library/unrelated.txt"): "unrelated",
				filepath.Join(output, ".staging/keep"): "private",
			}
			if changed == "source" {
				files[filepath.Join(input, "new.flac")] = "changed source"
			} else if changed == "output" {
				files[filepath.Join(output, "library/old.m4a")] = "external edit"
			}
			for path, text := range files {
				if e := os.WriteFile(path, []byte(text), 0600); e != nil {
					t.Fatal(e)
				}
			}
			snapshot := func() map[string]string {
				t.Helper()
				got := map[string]string{}
				for _, root := range []string{input, output} {
					if e := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
						if e != nil {
							return e
						}
						info, e := d.Info()
						if e != nil {
							return e
						}
						var b []byte
						if !d.IsDir() {
							b, e = os.ReadFile(path)
						}
						got[path] = string(b) + info.ModTime().String() + info.Mode().String()
						return e
					}); e != nil {
						t.Fatal(e)
					}
				}
				return got
			}
			beforeFiles := snapshot()
			server := &Server{store: s}
			for _, operation := range []string{"comparison", "mutation"} {
				if operation == "comparison" {
					p, e := server.linkView(t.Context(), "", jobs[0].ID, jobs[1].ID)
					if e != nil || p.Blocked != "The published track has no saved approval to transfer" || len(p.Fields) != 0 {
						t.Fatalf("comparison did not refuse missing approval: %+v %v", p, e)
					}
				} else if e := s.Link(jobs[0].ID, jobs[0].Revision, jobs[1].ID, jobs[1].Revision, "Same recording and exact edition"); e == nil || e.Error() != "the published track has no saved approval to transfer" {
					t.Fatalf("mutation did not refuse missing approval: %v", e)
				}
				for i, j := range jobs {
					var body string
					if e := db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&body); e != nil || body != bodies[i] {
						t.Fatalf("%s changed saved job %d: %v", operation, j.ID, e)
					}
					events, e := s.History(j.ID)
					if e != nil || len(events) != 0 {
						t.Fatalf("%s changed History for job %d: %+v %v", operation, j.ID, events, e)
					}
				}
				if !reflect.DeepEqual(snapshot(), beforeFiles) {
					t.Fatalf("%s changed source, output or staging files", operation)
				}
			}
		})
	}
}
