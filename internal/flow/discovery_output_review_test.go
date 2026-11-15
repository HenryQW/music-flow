package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Retain the exact raw body, History and both durable/derived queue views.
// A refused evidence check must change none of these, including unknown fields.
type outputReviewSnapshot struct {
	Raw     string
	History []Event
	Queued  map[int64]time.Time
	Changes []int64
}

func snapshotOutputReview(t *testing.T, s *Store, id int64) outputReviewSnapshot {
	t.Helper()
	var got outputReviewSnapshot
	s.mu.Lock()
	err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&got.Raw)
	got.Queued = maps.Clone(s.queued)
	if err == nil {
		rows, queryErr := s.db.Query("SELECT id FROM job_changes ORDER BY id")
		err = queryErr
		if err == nil {
			for rows.Next() {
				var id int64
				if err = rows.Scan(&id); err != nil {
					break
				}
				got.Changes = append(got.Changes, id)
			}
			if err == nil {
				err = rows.Err()
			}
			rows.Close()
		}
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	got.History = jobHistory(t, s, id)
	return got
}

func TestDiscoveryOutputReviewRejectsInvalidOwnership(t *testing.T) {
	for _, problem := range []string{"omitted", "null", "empty", "short", "uppercase", "nonhex", "padded", "number", "duplicate-hash", "case-alias", "unicode-alias", "duplicate-owned", "duplicate-owned-empty", "duplicate-path", "duplicate-path-field"} {
		for _, badIndex := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/invalid-%d", problem, badIndex), func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := absentSourcePublication(t, s, false)
				bytes := outputBytes(t, s, j)
				// Unknown nested Hash fields are unrelated evidence and must survive.
				if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FutureDecision',json('{"large":9007199254740993}'),'$.Approved.Future',json('[1,2]'),'$.Owned[0].Future',json('{"Hash":null}')) WHERE id=?`, j.ID); err != nil {
					t.Fatal(err)
				}
				var raw string
				if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var body map[string]json.RawMessage
				if err := json.Unmarshal([]byte(raw), &body); err != nil {
					t.Fatal(err)
				}
				var owned []map[string]json.RawMessage
				if err := json.Unmarshal(body["Owned"], &owned); err != nil {
					t.Fatal(err)
				}
				hash := j.Owned[badIndex].Hash
				invalid := ""
				switch problem {
				case "omitted":
					delete(owned[badIndex], "Hash")
				case "null":
					owned[badIndex]["Hash"] = json.RawMessage("null")
				case "number":
					owned[badIndex]["Hash"] = json.RawMessage("17")
				case "empty", "short", "uppercase", "nonhex", "padded":
					switch problem {
					case "short":
						invalid = "ab12"
					case "uppercase":
						invalid = strings.ToUpper(hash)
					case "nonhex":
						invalid = strings.Repeat("z", 64)
					case "padded":
						invalid = " " + hash
					}
					owned[badIndex]["Hash"], _ = json.Marshal(invalid)
				}
				encoded, err := json.Marshal(owned)
				if err != nil {
					t.Fatal(err)
				}
				if problem == "duplicate-hash" || problem == "case-alias" || problem == "unicode-alias" {
					key := "Hash"
					if problem == "case-alias" {
						key = "hAsH"
					} else if problem == "unicode-alias" {
						key = "Haſh"
					}
					needle := `"Hash":"` + hash + `"`
					replacement := needle + `,"` + key + `":"` + hash + `"`
					encoded = []byte(strings.Replace(string(encoded), needle, replacement, 1))
				}
				if problem == "duplicate-path-field" {
					path, _ := json.Marshal(j.Owned[badIndex].Path)
					needle := `"Path":` + string(path)
					encoded = []byte(strings.Replace(string(encoded), needle, needle+`,"pAtH":`+string(path), 1))
				}
				if problem == "duplicate-path" {
					var files []json.RawMessage
					if err := json.Unmarshal(encoded, &files); err != nil {
						t.Fatal(err)
					}
					files = append(files, files[badIndex])
					encoded, _ = json.Marshal(files)
				}
				body["Owned"] = encoded
				updated, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				if problem == "duplicate-owned" || problem == "duplicate-owned-empty" {
					other := string(encoded)
					if problem == "duplicate-owned-empty" {
						other = "[]"
					}
					updated = []byte(strings.TrimSuffix(string(updated), "}") + `,"oWnEd":` + other + "}")
				}
				if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", string(updated), j.ID); err != nil {
					t.Fatal(err)
				}
				// A different file really is missing. The complete ownership set
				// must validate before even this independently missing-file hold.
				missing := 1 - badIndex
				if err := s.output.Remove(j.Owned[missing].Path); err != nil {
					t.Fatal(err)
				}
				before := snapshotOutputReview(t, s, j.ID)
				for range 2 {
					if _, err := s.Scan(t.Context()); err == nil {
						t.Error("invalid saved ownership evidence did not report an error")
					}
					if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
						t.Fatal("invalid ownership caused a false hold or changed exact job/History/queue")
					}
					if o := s.Discovery().Outputs; o.State != "error" || o.Problem == "" {
						t.Fatal("invalid ownership evidence diagnostic hidden", o)
					}
				}
				if b, err := s.output.ReadFile(j.Owned[badIndex].Path); err != nil || string(b) != bytes[j.Owned[badIndex].Path] {
					t.Fatal("invalid evidence check changed surviving output", err)
				}
			})
		}
	}
}

func TestDiscoveryOutputReviewCanonicalOwnershipControls(t *testing.T) {
	for _, discrepancy := range []bool{false, true} {
		t.Run(fmt.Sprint(discrepancy), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := absentSourcePublication(t, s, false)
			if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Owned[0].Future',json('{"Hash":null}'),'$.Approved.Future',json('{"large":9007199254740993}')) WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
			if discrepancy {
				if err := s.output.WriteFile(j.Owned[0].Path, []byte("changed audio"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshotOutputReview(t, s, j.ID)
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal("canonical ownership was refused", err)
			}
			after := snapshotOutputReview(t, s, j.ID)
			if !discrepancy {
				if !reflect.DeepEqual(before, after) {
					t.Fatal("canonical no-change check churned job/History/queue")
				}
				return
			}
			var old, now map[string]json.RawMessage
			if err := json.Unmarshal([]byte(before.Raw), &old); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(after.Raw), &now); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"State", "Message", "Revision"} {
				delete(old, key)
				delete(now, key)
			}
			if !reflect.DeepEqual(old, now) || mustJob(t, s).State != "held" || len(after.History) != len(before.History)+1 || !reflect.DeepEqual(after.History[:len(before.History)], before.History) || !reflect.DeepEqual(before.Queued, after.Queued) {
				t.Fatal("canonical hold changed protected data or historical events")
			}
		})
	}
}

func TestDiscoveryOutputReviewContinuesForDiagnostics(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("run as a non-root user for real permission errors")
	}
	for _, order := range []string{"changed-audio-first", "missing-audio-first", "unreadable-audio-first"} {
		t.Run(order, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := absentSourcePublication(t, s, false)
			changed, unreadable := 0, 1
			if order == "unreadable-audio-first" {
				changed, unreadable = 1, 0
			}
			if order == "missing-audio-first" {
				if err := s.output.Remove(j.Owned[changed].Path); err != nil {
					t.Fatal(err)
				}
			} else if err := s.output.WriteFile(j.Owned[changed].Path, []byte("external changed bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			p := filepath.Join(s.OutputPath, j.Owned[unreadable].Path)
			if err := os.Chmod(p, 0000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0600) })
			history := jobHistory(t, s, j.ID)
			if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "permission denied") {
				t.Error("first discrepancy hid another owned file's read failure", err)
			}
			got := mustJob(t, s)
			want := j
			want.State, want.Message, want.Revision = "held", got.Message, j.Revision+1
			if !reflect.DeepEqual(got, want) || !strings.Contains(got.Message, j.Owned[changed].Path) || strings.Contains(got.Message, j.Owned[unreadable].Path) {
				t.Fatal("hold did not retain only the independently proved discrepancy", got.State, got.Message)
			}
			o := s.Discovery().Outputs
			if o.State != "error" || !strings.Contains(o.Problem, j.Owned[unreadable].Path) || !strings.Contains(o.Problem, "permission denied") {
				t.Error("output audit falsely reported a clean check", o)
			}
			after := jobHistory(t, s, j.ID)
			if len(after) != len(history)+1 || !reflect.DeepEqual(after[:len(history)], history) {
				t.Fatal("hold rewrote History")
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, mustJob(t, s)) || !reflect.DeepEqual(after, jobHistory(t, s, j.ID)) {
				t.Fatal("unchanged hold churned after diagnostic")
			}
		})
	}
}

func TestDiscoveryOutputReviewLaterReadRevalidation(t *testing.T) {
	for _, change := range []string{"cancel", "deadline", "restore-first", "queued", "pending", "ownership", "path"} {
		t.Run(change, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := absentSourcePublication(t, s, false)
			bytes := outputBytes(t, s, j)
			if err := s.output.WriteFile(j.Owned[0].Path, []byte("external audio bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			base, cancel := context.WithCancel(t.Context())
			defer cancel()
			if change == "deadline" {
				var stop context.CancelFunc
				base, stop = context.WithTimeout(base, 100*time.Millisecond)
				defer stop()
			}
			want := snapshotOutputReview(t, s, j.ID)
			entered := false
			ctx := &outputPassContext{Context: base, target: filepath.Join(s.OutputPath, j.Owned[1].Path), action: func() {
				entered = true
				switch change {
				case "cancel":
					cancel()
				case "deadline":
					<-base.Done()
				case "restore-first":
					if err := s.output.WriteFile(j.Owned[0].Path, []byte(bytes[j.Owned[0].Path]), 0600); err != nil {
						t.Error(err)
					}
				case "queued", "pending":
					s.mu.Lock()
					if change == "queued" {
						j.State = "queued"
					} else {
						j.Pending = &Journal{Directory: ".staging/saved", Old: j.Owned}
					}
					err := s.save(&j)
					s.mu.Unlock()
					if err != nil {
						t.Error(err)
					}
				case "ownership", "path":
					query := "UPDATE jobs SET body=json_set(body,'$.Owned[0].Hash','invalid concurrent digest') WHERE id=?"
					if change == "path" {
						query = "UPDATE jobs SET body=json_set(body,'$.Owned[0].Path',NULL) WHERE id=?"
					}
					s.mu.Lock()
					_, err := s.db.Exec(query, j.ID)
					s.mu.Unlock()
					if err != nil {
						t.Error(err)
					}
				}
				want = snapshotOutputReview(t, s, j.ID)
			}}
			err := s.scanAbsentOutputPass(ctx)
			if !entered || err == nil {
				t.Error("audit skipped the later read or finalized stale evidence", entered, err)
			}
			if change == "cancel" && !errors.Is(err, context.Canceled) || change == "deadline" && !errors.Is(err, context.DeadlineExceeded) {
				t.Error("later-read cancellation/deadline was not preserved", err)
			}
			if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, want) {
				t.Fatal("audit overwrote later-read interleaving, exact raw job, History or queue")
			}
		})
	}
}

func TestDiscoveryOutputPathRejectsInvalidCompleteSet(t *testing.T) {
	cases := []struct {
		name, path string
	}{
		{"omitted", ""}, {"null", ""}, {"empty", ""},
		{"absolute", "/library/unconfined.m4a"},
		{"parent", "../unconfined.m4a"},
		{"contained-parent", "library/../unconfined.m4a"},
		{"nul", "library/bad\x00name.m4a"},
		{"root", "."},
		{"dot-alias", "library/./alias.m4a"},
	}
	for _, c := range cases {
		for _, badIndex := range []int{0, 1} {
			for _, discrepancy := range []string{"missing", "changed"} {
				t.Run(fmt.Sprintf("%s/invalid-%d/%s", c.name, badIndex, discrepancy), func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					j := absentSourcePublication(t, s, false)
					bytes := outputBytes(t, s, j)
					if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.FutureDecision',json('{"large":9007199254740993}'),'$.Approved.Future',json('[1,2]'),'$.Owned[0].Future',json('{"Path":null}')) WHERE id=?`, j.ID); err != nil {
						t.Fatal(err)
					}
					key := fmt.Sprintf("$.Owned[%d].Path", badIndex)
					var err error
					if c.name == "omitted" {
						_, err = s.db.Exec("UPDATE jobs SET body=json_remove(body,?) WHERE id=?", key, j.ID)
					} else {
						var path any = c.path
						if c.name == "null" {
							path = nil
						}
						_, err = s.db.Exec("UPDATE jobs SET body=json_set(body,?,?) WHERE id=?", key, path, j.ID)
					}
					if err != nil {
						t.Fatal(err)
					}
					other := j.Owned[1-badIndex].Path
					if discrepancy == "missing" {
						if err := s.output.Remove(other); err != nil {
							t.Fatal(err)
						}
						delete(bytes, other)
					} else {
						bytes[other] = "independent external edit"
						if err := s.output.WriteFile(other, []byte(bytes[other]), 0600); err != nil {
							t.Fatal(err)
						}
					}
					before := snapshotOutputReview(t, s, j.ID)
					for range 2 {
						if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "invalid saved ownership") || !strings.Contains(err.Error(), "path") {
							t.Error("invalid saved path did not produce an accurate ownership diagnostic", err)
						}
						if got := snapshotOutputReview(t, s, j.ID); !reflect.DeepEqual(got, before) {
							t.Fatal("invalid path caused Held or changed exact raw job, unknown fields, History or queue views")
						}
					}
					for _, file := range j.Owned {
						actual, err := s.output.ReadFile(file.Path)
						want, present := bytes[file.Path]
						if present && (err != nil || string(actual) != want) || !present && !errors.Is(err, os.ErrNotExist) {
							t.Fatal("invalid evidence check changed original output bytes or recreated a missing file", file.Path, err)
						}
					}
					if _, err := s.input.Lstat(j.Source); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("invalid evidence check recreated source", err)
					}
				})
			}
		}
	}
}

func TestDiscoveryOutputPathUnicodeSpaceControl(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	unicodeSource := filepath.Join(s.InputPath, "演奏 者", " 专辑 ", "03 曲 目.flac")
	if err := os.MkdirAll(filepath.Dir(unicodeSource), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(src, unicodeSource); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j := mustJob(t, s)
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = runJob(t, s)
	if j.State != "published" || len(j.Owned) != 2 || !strings.Contains(j.Owned[0].Path, "演奏 者/ 专辑 /03 曲 目") {
		t.Fatal("control did not publish real app-generated Unicode/space paths", j.State, j.Owned)
	}
	bytes := outputBytes(t, s, j)
	if err := os.Remove(unicodeSource); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE jobs SET body=json_set(body,'$.Owned[0].Future',json('{"Path":null}'),'$.Approved.Future',json('{"large":9007199254740993}')) WHERE id=?`, j.ID); err != nil {
		t.Fatal(err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	for range 2 {
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal("valid generated path set was rejected", err)
		}
		if !reflect.DeepEqual(snapshotOutputReview(t, s, j.ID), before) || !reflect.DeepEqual(outputBytes(t, s, j), bytes) {
			t.Fatal("valid path no-change control changed raw state, History, queue or output")
		}
	}
	if err := s.output.Remove(j.Owned[1].Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal("valid complete set could not hold an independently missing file", err)
	}
	got := mustJob(t, s)
	want := j
	want.State, want.Message, want.Revision = "held", got.Message, j.Revision+1
	after := snapshotOutputReview(t, s, j.ID)
	if !reflect.DeepEqual(got, want) || !strings.Contains(got.Message, j.Owned[1].Path) || !reflect.DeepEqual(before.Queued, after.Queued) || len(after.History) != len(before.History)+1 || !reflect.DeepEqual(after.History[:len(before.History)], before.History) {
		t.Fatal("valid missing-file hold changed protected data or prior History")
	}
	var old, now map[string]json.RawMessage
	if err := json.Unmarshal([]byte(before.Raw), &old); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(after.Raw), &now); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"State", "Message", "Revision"} {
		delete(old, key)
		delete(now, key)
	}
	if !reflect.DeepEqual(old, now) {
		t.Fatal("valid hold changed ownership paths or unknown fields")
	}
	if b, err := s.output.ReadFile(j.Owned[0].Path); err != nil || string(b) != bytes[j.Owned[0].Path] {
		t.Fatal("valid missing-file hold changed surviving audio", err)
	}
	if _, err := s.output.Lstat(j.Owned[1].Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("valid hold recreated missing lyric", err)
	}
	if _, err := s.input.Lstat(j.Source); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("valid hold recreated source", err)
	}
}

// Direct text writes preserve the malformed JSON string bytes under test.
// Re-encoding a string with encoding/json would repair the fixture first.
func saveOutputUnicodeFixture(t *testing.T, s *Store, id int64, raw string) {
	t.Helper()
	if _, err := s.db.Exec("UPDATE jobs SET body=? WHERE id=?", raw, id); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&stored); err != nil || stored != raw {
		t.Fatal("storage did not preserve the exact malformed-Unicode fixture", err)
	}
}

func replaceOutputUnicodeField(t *testing.T, raw, field, original, value string) string {
	t.Helper()
	encoded, err := json.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	old := `"` + field + `":` + string(encoded)
	if strings.Count(raw, old) != 1 {
		t.Fatal("fixture must replace one exact saved ownership field", field)
	}
	return strings.Replace(raw, old, `"`+field+`":`+value, 1)
}

func outputUnicodeUnknownFields(raw string) string {
	return strings.TrimSuffix(raw, "}") + `,"FutureUnicode":"\ud800","FutureBytes":"` + "\xff" + `","FutureObject":{"Path":"\udc00","Hash":"\ud800","large":9007199254740993}}`
}

func TestDiscoveryOutputUnicodeRejectsRawPath(t *testing.T) {
	for _, malformed := range []struct{ name, value string }{
		{"high-surrogate", `"library/phantom-\ud800.m4a"`},
		{"low-surrogate", `"library/phantom-\udc00.m4a"`},
		{"invalid-utf8", "\"library/phantom-\xff.m4a\""},
	} {
		for _, index := range []int{0, 1} {
			for _, otherMissing := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/item-%d/other-missing-%t", malformed.name, index, otherMissing), func(t *testing.T) {
					s, _ := testStore(t)
					defer s.Close()
					j := absentSourcePublication(t, s, false)
					bytes := outputBytes(t, s, j)
					raw := snapshotOutputReview(t, s, j.ID).Raw
					raw = replaceOutputUnicodeField(t, raw, "Path", j.Owned[index].Path, malformed.value+`,"Future":{"Path":"\udc00","Hash":"\ud800"}`)
					raw = outputUnicodeUnknownFields(raw)
					saveOutputUnicodeFixture(t, s, j.ID, raw)
					if otherMissing {
						if err := s.output.Remove(j.Owned[1-index].Path); err != nil {
							t.Fatal(err)
						}
						delete(bytes, j.Owned[1-index].Path)
					}
					before := snapshotOutputReview(t, s, j.ID)
					for range 2 {
						if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "Unicode") || !strings.Contains(err.Error(), "Path") {
							t.Error("malformed raw Path did not report an accurate Unicode evidence error", err)
						}
						if !reflect.DeepEqual(before, snapshotOutputReview(t, s, j.ID)) {
							t.Fatal("lossy Path decoding caused Held or changed raw job, unknown fields, History or queue views")
						}
					}
					for _, file := range j.Owned {
						actual, err := s.output.ReadFile(file.Path)
						want, present := bytes[file.Path]
						if present && (err != nil || string(actual) != want) || !present && !errors.Is(err, os.ErrNotExist) {
							t.Fatal("Unicode refusal changed output bytes or recreated a missing file", file.Path, err)
						}
					}
					if _, err := s.input.Lstat(j.Source); !errors.Is(err, os.ErrNotExist) {
						t.Fatal("Unicode refusal recreated source", err)
					}
				})
			}
		}
	}
}

func TestDiscoveryOutputUnicodeHashAlreadyFailsClosed(t *testing.T) {
	for _, malformed := range []struct{ name, value string }{
		{"high-surrogate", `\ud800`}, {"low-surrogate", `\udc00`}, {"invalid-utf8", "\xff"},
	} {
		t.Run(malformed.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := absentSourcePublication(t, s, false)
			bytes := outputBytes(t, s, j)
			raw := snapshotOutputReview(t, s, j.ID).Raw
			value := `"` + j.Owned[1].Hash[:5] + malformed.value + j.Owned[1].Hash[5:] + `"`
			raw = outputUnicodeUnknownFields(replaceOutputUnicodeField(t, raw, "Hash", j.Owned[1].Hash, value))
			saveOutputUnicodeFixture(t, s, j.ID, raw)
			if err := s.output.Remove(j.Owned[0].Path); err != nil {
				t.Fatal(err)
			}
			before := snapshotOutputReview(t, s, j.ID)
			if _, err := s.Scan(t.Context()); err == nil || !strings.Contains(err.Error(), "canonical lowercase SHA-256") {
				t.Fatal("existing whole-set digest safeguard did not reject lossy Hash text", err)
			}
			if !reflect.DeepEqual(before, snapshotOutputReview(t, s, j.ID)) {
				t.Fatal("malformed Hash changed raw job, unknown fields, History or queue")
			}
			if b, err := s.output.ReadFile(j.Owned[1].Path); err != nil || string(b) != bytes[j.Owned[1].Path] {
				t.Fatal("Hash refusal changed surviving lyric", err)
			}
		})
	}
}

func assertOutputUnicodeHold(t *testing.T, s *Store, j Job, before outputReviewSnapshot, audio string) {
	t.Helper()
	if err := s.output.Remove(j.Owned[1].Path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal("valid raw Unicode blocked independent missing-file evidence", err)
	}
	got := mustJob(t, s)
	want := j
	want.State, want.Message, want.Revision = "held", got.Message, j.Revision+1
	after := snapshotOutputReview(t, s, j.ID)
	if !reflect.DeepEqual(got, want) || !strings.Contains(got.Message, j.Owned[1].Path) || !reflect.DeepEqual(before.Queued, after.Queued) || len(after.History) != len(before.History)+1 || !reflect.DeepEqual(after.History[:len(before.History)], before.History) {
		t.Fatal("valid Unicode hold changed protected fields or prior History")
	}
	var old, now map[string]json.RawMessage
	if err := json.Unmarshal([]byte(before.Raw), &old); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(after.Raw), &now); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"State", "Message", "Revision"} {
		delete(old, key)
		delete(now, key)
	}
	if !reflect.DeepEqual(old, now) {
		t.Fatal("valid Unicode hold rewrote paths, raw escapes or unrelated unknown data")
	}
	if b, err := s.output.ReadFile(j.Owned[0].Path); err != nil || string(b) != audio {
		t.Fatal("valid Unicode hold changed surviving audio", err)
	}
	if _, err := s.output.Lstat(j.Owned[1].Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("valid Unicode hold recreated missing lyric", err)
	}
	if _, err := s.input.Lstat(j.Source); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("valid Unicode hold recreated source", err)
	}
}

func TestDiscoveryOutputUnicodeKeysAndUnknownFields(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := absentSourcePublication(t, s, false)
	bytes := outputBytes(t, s, j)
	raw := snapshotOutputReview(t, s, j.ID).Raw
	path, _ := json.Marshal(j.Owned[0].Path)
	value := string(path) + `,"Pa\ud800th":"library/phantom.m4a","Ha\udc00sh":"invalid","Pa` + "\xff" + `th":"library/other.m4a","Future":{"Path":"\udc00"}`
	raw = outputUnicodeUnknownFields(replaceOutputUnicodeField(t, raw, "Path", j.Owned[0].Path, value))
	raw = strings.TrimSuffix(raw, "}") + `,"Ow\ud800ned":[{"Path":"library/phantom.m4a","Hash":"invalid"}]}`
	saveOutputUnicodeFixture(t, s, j.ID, raw)
	if got, err := s.Get(j.ID); err != nil || !reflect.DeepEqual(got, j) {
		t.Fatal("malformed unknown key changed a decoded relevant field", err)
	}
	before := snapshotOutputReview(t, s, j.ID)
	for range 2 {
		if _, err := s.Scan(t.Context()); err != nil {
			t.Fatal("irrelevant unknown Unicode data was globally rejected", err)
		}
		if !reflect.DeepEqual(before, snapshotOutputReview(t, s, j.ID)) || !reflect.DeepEqual(bytes, outputBytes(t, s, j)) {
			t.Fatal("unknown raw Unicode data changed job, History, queue or output")
		}
	}
	assertOutputUnicodeHold(t, s, j, before, bytes[j.Owned[0].Path])
}

func TestDiscoveryOutputUnicodeValidPathControls(t *testing.T) {
	for _, c := range []struct{ name, filename, literal, escaped string }{
		{"literal-replacement", "literal-�", "", ""},
		{"escaped-replacement", "escaped-�", "�", `\ufffd`},
		{"surrogate-pair", "pair-𝄞", "𝄞", `\ud834\udd1e`},
		{"escaped-backslash", `slash-\ud800`, "", ""},
		{"unicode-spaces", " 曲 名 ", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			src := source(t, s, "flac")
			path := filepath.Join(s.InputPath, " Unicode 空 格 ", c.filename+".flac")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(src, path); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Scan(t.Context()); err != nil {
				t.Fatal(err)
			}
			j := mustJob(t, s)
			if err := s.Approve(j.ID, j.Revision, j.Proposed, "Synthetic identity", false, false, false, true, j.Profile); err != nil {
				t.Fatal(err)
			}
			j = runJob(t, s)
			if j.State != "published" || len(j.Owned) != 2 {
				t.Fatal("special Unicode fixture did not publish", j.State, j.Message)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			bytes := outputBytes(t, s, j)
			raw := snapshotOutputReview(t, s, j.ID).Raw
			for _, file := range j.Owned {
				value, _ := json.Marshal(file.Path)
				if c.literal != "" {
					value = []byte(strings.ReplaceAll(string(value), c.literal, c.escaped))
				}
				raw = replaceOutputUnicodeField(t, raw, "Path", file.Path, string(value)+`,"Future":{"Path":"\ud800"}`)
			}
			raw = outputUnicodeUnknownFields(raw)
			saveOutputUnicodeFixture(t, s, j.ID, raw)
			before := snapshotOutputReview(t, s, j.ID)
			for range 2 {
				if _, err := s.Scan(t.Context()); err != nil {
					t.Fatal("valid raw Unicode spelling was rejected", err)
				}
				if !reflect.DeepEqual(before, snapshotOutputReview(t, s, j.ID)) || !reflect.DeepEqual(bytes, outputBytes(t, s, j)) {
					t.Fatal("valid Unicode no-change control changed raw state, History, queue or bytes")
				}
			}
			assertOutputUnicodeHold(t, s, j, before, bytes[j.Owned[0].Path])
		})
	}
}
