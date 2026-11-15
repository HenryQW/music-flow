package flow

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// Fill valid synthetic non-core metadata, not source bytes or provider evidence.
func collectionTextSizePad(t *testing.T, s *Store, j Job, target int) Job {
	t.Helper()
	j.Proposed.Tags["COMMENT"] = make([]string, 8)
	raw, err := json.Marshal(jobForSave(j))
	if err != nil {
		t.Fatal(err)
	}
	remaining := target - len(raw)
	for i := range j.Proposed.Tags["COMMENT"] {
		n := min(65536, remaining)
		if n < 0 {
			t.Fatal("fixture target is too small")
		}
		j.Proposed.Tags["COMMENT"][i] = strings.Repeat("x", n)
		remaining -= n
	}
	if remaining != 0 {
		t.Fatal("fixture exceeds valid metadata limits")
	}
	if err := j.Proposed.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(j)
	if err != nil || len(raw) != target {
		t.Fatal("fixture did not reach its bounded saved size", len(raw), target, err)
	}
	return mustJob(t, s)
}

func collectionTextSizeUnrelated(t *testing.T, s *Store) {
	t.Helper()
	j := Job{Source: "unrelated-size-control.flac", State: "review", Duration: 1, Proposed: Metadata{Tags: releaseTags("1/1", "1/1", "Unrelated")}}
	path := filepath.Join(s.InputPath, j.Source)
	if err := os.WriteFile(path, []byte("unrelated opaque synthetic source"), 0600); err != nil {
		t.Fatal(err)
	}
	var err error
	j.SourceHash, err = fileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	if err := s.PrepareInitial(j.ID, j.Revision, j.SourceHash, s.Settings().Priority, initialInput(j), true); err != nil {
		t.Fatal("numeric lookup poisoned unrelated initial preparation", err)
	}
}

func TestCollectionTextSizeResultBoundary(t *testing.T) {
	for _, tc := range []struct {
		name            string
		size            int
		numeric, refuse bool
	}{
		{"oversized numeric", 540000, true, true},
		{"nearby numeric success", 500000, true, false},
		{"legacy remains unchanged", 540000, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			link := "https://music.apple.com/" + strings.Repeat("z", tc.size-len("https://music.apple.com/"))
			body := strings.Replace(collectionBody, `"trackName":`, `"trackViewUrl":"`+link+`","trackName":`, 1)
			if len(body) >= 4<<20 {
				t.Fatal("fixture exceeds existing response cap")
			}
			starts := make(chan collectionTextSnapshot, 1)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.URL.Path == "/lookup" {
					fmt.Fprint(w, collectionBody)
					return
				}
				if r.URL.Query().Get("country") == "TW" {
					starts <- collectionTextState(t, s)
					fmt.Fprint(w, `{"results":[]}`)
					return
				}
				fmt.Fprint(w, body)
			})
			if tc.numeric {
				j = collectionNullSelected(t, s, j)
			}
			before := j
			draft := map[string]string{"ALBUM": "Valid saved album edit", NoteField: "Valid saved search note"}
			err := s.Lookup(t.Context(), j.ID, j.Revision, draft, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true})
			started := <-starts
			after := collectionTextState(t, s)
			if tc.refuse {
				if err == nil || !strings.Contains(err.Error(), "524288") {
					t.Errorf("numeric result bypassed size boundary: saved bytes=%d, error=%v", len(after.raw), err)
				}
				if !reflect.DeepEqual(started, after) {
					t.Error("result refusal changed already committed valid draft, lookup, History, queue or files")
				}
				if !reflect.DeepEqual(before.Lookup, after.job.Lookup) || !reflect.DeepEqual(before.Selected, after.job.Selected) || !reflect.DeepEqual(before.DraftITunesTitle, after.job.DraftITunesTitle) || !reflect.DeepEqual(before.DraftITunesArtist, after.job.DraftITunesArtist) {
					t.Error("result refusal erased earlier successful candidates, numeric choice or decisions")
				}
			} else {
				if err != nil {
					t.Fatal("supported result refused", err)
				}
				if after.job.Lookup.Origin != "" || after.job.Lookup.Candidates[0].TrackURL != link {
					t.Fatal("successful result lost exact untruncated link or ordinary origin")
				}
				if tc.numeric && len(after.raw) > MaxInitialRecordBytes {
					t.Fatal("below-bound control was oversized")
				}
			}
			if started.job.Revision != before.Revision+1 || started.job.Query.Store != TraditionalChineseStores || started.job.Draft["ALBUM"] != draft["ALBUM"] || started.job.DraftNote != draft[NoteField] || !reflect.DeepEqual(before.Lookup, started.job.Lookup) || !reflect.DeepEqual(before.DraftResolution, started.job.DraftResolution) {
				t.Fatal("start did not preserve truthful earlier lookup and valid submitted controls")
			}
			wantCalls := int32(2)
			if tc.numeric {
				wantCalls++
			}
			if calls.Load() != wantCalls {
				t.Fatal("lookup retried or dispatched outside the requested plan", calls.Load())
			}
			if tc.refuse && err != nil {
				// Cached valid wire data must not bypass saved-job admission on retry.
				old := after
				err = s.Lookup(t.Context(), old.job.ID, old.job.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist"})
				cached := collectionTextState(t, s)
				expected := old.job
				expected.Revision++
				if err == nil || !strings.Contains(err.Error(), "524288") || calls.Load() != wantCalls || !reflect.DeepEqual(expected, cached.job) || !reflect.DeepEqual(old.history, cached.history) || old.source != cached.source || old.output != cached.output {
					t.Fatal("cache hit bypassed size refusal or rewrote retained evidence", err)
				}
			}
			if tc.numeric {
				collectionTextSizeUnrelated(t, s)
			}
		})
	}
}

func TestCollectionTextSizeStartBoundary(t *testing.T) {
	for _, tc := range []struct {
		name            string
		length          int
		numeric, refuse bool
	}{
		{"oversized numeric edits", 3000, true, true},
		{"nearby numeric edits", 256, true, false},
		{"legacy edits remain unchanged", 3000, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := collectionNullReview(t, s)
			collectionTextSentinel(t, s)
			var calls atomic.Int32
			collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprint(w, collectionBody) })
			if tc.numeric {
				j = collectionNullSelected(t, s, j)
			}
			j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-1024)
			before := collectionTextState(t, s)
			count := calls.Load()
			album := strings.Repeat("a", tc.length)
			err := s.Lookup(t.Context(), j.ID, j.Revision, map[string]string{"ALBUM": album}, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true})
			after := collectionTextState(t, s)
			if tc.refuse {
				if err == nil || !strings.Contains(err.Error(), "524288") {
					t.Errorf("oversized start saved %d bytes, error=%v", len(after.raw), err)
				}
				if calls.Load() != count || !reflect.DeepEqual(before, after) {
					t.Fatal("start refusal dispatched or changed exact job, History, queue or files")
				}
			} else {
				if err != nil || calls.Load() != count+1 || after.job.Draft["ALBUM"] != album {
					t.Fatal("valid edit control or legacy behavior changed", err)
				}
				if tc.numeric && len(after.raw) > MaxInitialRecordBytes {
					t.Fatal("below-bound start control exceeded ceiling")
				}
			}
			if tc.numeric {
				collectionTextSizeUnrelated(t, s)
			}
		})
	}
}

func TestCollectionTextSizeFailedProviderBoundary(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionTextSentinel(t, s)
	started := make(chan collectionTextSnapshot, 1)
	var calls atomic.Int32
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/lookup" {
			fmt.Fprint(w, collectionBody)
			return
		}
		started <- collectionTextState(t, s)
		w.WriteHeader(403)
	})
	j = collectionNullSelected(t, s, j)
	j.Query = &Query{Store: TraditionalChineseStores, By: "artist"}
	j = collectionTextSizePad(t, s, j, MaxInitialRecordBytes-128)
	before := j
	err := s.Lookup(t.Context(), j.ID, j.Revision, nil, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true})
	begin := <-started
	after := collectionTextState(t, s)
	if len(begin.raw) > MaxInitialRecordBytes {
		t.Fatal("failure fixture did not have a valid start")
	}
	if err == nil || !strings.Contains(err.Error(), "524288") {
		t.Errorf("provider failure saved %d bytes past numeric bound, error=%v", len(after.raw), err)
	}
	if calls.Load() != 2 || !reflect.DeepEqual(begin, after) || !reflect.DeepEqual(before.Lookup, after.job.Lookup) {
		t.Error("oversized failure audit changed truthful committed state, old candidates or History")
	}
	collectionTextSizeUnrelated(t, s)
}

func TestCollectionTextSizeUsesProjectedSave(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := collectionNullReview(t, s)
	collectionProvider(t, s, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, collectionBody) })
	j = collectionNullSelected(t, s, j)
	input := initialInput(j)
	input.Metadata.Tags["COMMENT"] = make([]string, 8)
	for i := range input.Metadata.Tags["COMMENT"] {
		input.Metadata.Tags["COMMENT"][i] = strings.Repeat("x", 60000)
	}
	j = prepareInitial(t, s, j, input)
	if j.InitialReview == nil {
		t.Fatal("valid saved initial review missing")
	}
	album := strings.Repeat("a", 60000)
	projected := j
	projected.Draft = map[string]string{"TITLE": j.Draft["TITLE"], "ARTIST": j.Draft["ARTIST"], "ALBUM": album}
	raw, _ := json.Marshal(projected)
	if len(raw) <= MaxInitialRecordBytes {
		t.Fatal("control did not exceed raw size before stale initial-review retirement")
	}
	if err := s.Lookup(t.Context(), j.ID, j.Revision, map[string]string{"ALBUM": album}, Query{Store: TraditionalChineseStores, By: "artist", Fresh: true}); err != nil {
		t.Fatal("guard counted retired initial review instead of projected saved job", err)
	}
	got := mustJob(t, s)
	raw, _ = json.Marshal(got)
	if got.InitialReview != nil || got.Draft["ALBUM"] != album || len(raw) > MaxInitialRecordBytes {
		t.Fatal("projected save lost valid edit or retained stale initial review")
	}
}
