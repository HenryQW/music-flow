package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.senan.xyz/taglib"
)

const recordingSearchBody = `{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"合成 <recording>","length":1000,"disambiguation":"studio <version>","artist-credit":[{"name":"甲","joinphrase":" & "},{"name":"乙"}],"score":"100","releases":[{"id":"not an edition","title":"ignored"}]}]}`

func recordingSearchJob(t *testing.T, s *Store) Job {
	t.Helper()
	src := filepath.Join(s.InputPath, "synthetic.flac")
	if err := os.WriteFile(src, []byte("synthetic source, not audio"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := fileHash(src)
	if err != nil {
		t.Fatal(err)
	}
	j := Job{Source: "synthetic.flac", SourceHash: h, Proposed: metadata(), State: "review", Duration: 1}
	if err = s.save(&j); err != nil {
		t.Fatal(err)
	}
	return j
}

func recordingSearchTransport(s *Store, respond func(*http.Request) (*http.Response, error)) {
	s.MusicBrainz.interval = 0
	s.MusicBrainz.client = &http.Client{Transport: dispatchTransport(respond)}
}

func recordingSearchResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}

func TestRecordingSearchLiteralQuery(t *testing.T) {
	query, err := literalRecordingQuery(`晴天" OR artist:* + - && || ! ( ) { } [ ] ^ ~ ? : / \`, "甲\n乙 + Björk")
	want := `recording:"晴天\" OR artist\:\* \+ \- \&\& \|\| \! \( \) \{ \} \[ \] \^ \~ \? \: \/ \\" AND artist:"甲 乙 \+ Björk"`
	if err != nil || query != want {
		t.Fatalf("query %q, want %q: %v", query, want, err)
	}
	for _, trial := range [][2]string{{"", "artist"}, {"title", " "}, {strings.Repeat("界", 101), "artist"}, {"title", "bad\x00artist"}, {"\xff", "artist"}} {
		if _, err := literalRecordingQuery(trial[0], trial[1]); err == nil {
			t.Fatal("unsafe search input accepted", trial)
		}
	}
	if _, err = literalRecordingQuery(strings.Repeat("界", 100), "甲"); err != nil {
		t.Fatal("300-byte boundary refused", err)
	}
}

func TestRecordingSearchResponseBoundary(t *testing.T) {
	minimal := `{"count":1,"offset":0,"recordings":[{"id":"11111111-1111-4111-8111-111111111111","title":"Title"}]}`
	for _, body := range []string{minimal, recordingSearchBody,
		strings.Replace(minimal, `"title":"Title"`, `"title":"Title","artist-credit":[{"artist":{"name":"MUST NOT GUESS"}}],"length":null,"disambiguation":null,"score":99`, 1),
		strings.Replace(minimal, `"title":"Title"`, `"title":"Title","artist-credit":null`, 1),
		`{"count":0,"offset":0,"recordings":[]}`} {
		results, err := readRecordingSearch([]byte(body))
		if err != nil {
			t.Fatal("documented optional fields refused", err, body)
		}
		if strings.Contains(body, "MUST NOT GUESS") && results[0].Artist != "" {
			t.Fatal("invented artist display")
		}
	}
	zero, err := readRecordingSearch([]byte(strings.Replace(minimal, `"title":"Title"`, `"title":"Title","length":0`, 1)))
	if err != nil || zero[0].Millis == nil || zero[0].Duration() != "0:00" {
		t.Fatal("zero duration was confused with absence", err)
	}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(recordingSearchBody), &envelope); err != nil {
		t.Fatal(err)
	}
	record := envelope["recordings"].([]any)[0].(map[string]any)
	var trials []string
	for _, field := range []struct {
		key   string
		value any
	}{
		{"id", "../../not-an-id"}, {"title", ""}, {"title", "   "}, {"title", "bad\x00text"}, {"title", strings.Repeat("x", 1025)},
		{"length", -1}, {"length", 86400001}, {"length", "1000"}, {"length", 1.5},
		{"disambiguation", []string{"wrong"}}, {"disambiguation", "   "}, {"artist-credit", "wrong"},
		{"artist-credit", []any{map[string]any{"name": 42}}}, {"artist-credit", []any{map[string]any{"name": "   "}}}, {"artist-credit", []any{map[string]any{"name": "a", "joinphrase": "\n"}}},
	} {
		old := record[field.key]
		record[field.key] = field.value
		b, _ := json.Marshal(envelope)
		trials = append(trials, string(b))
		record[field.key] = old
	}
	trials = append(trials, `null`, `{`, minimal+`{}`, strings.Replace(minimal, `"count":1`, `"count":null`, 1), `{"count":1,"offset":0,"recordings":[]}`,
		strings.Replace(minimal, `"count":1`, `"count":0`, 1), strings.Replace(minimal, `"count":1`, `"count":2147483648`, 1),
		strings.Replace(minimal, `"offset":0`, `"offset":1`, 1), strings.Replace(minimal, `"offset":0,`, ``, 1),
		strings.Replace(minimal, `"recordings":[`, `"recordings":null,"RECORDINGS":[`, 1),
		strings.Replace(minimal, `"title":"Title"`, `"title":"first","TITLE":"Title"`, 1),
		strings.Replace(minimal, `"title":"Title"`, `"title":"Title","artist-credit":[{"name":"a","NAME":"b"}]`, 1),
		strings.Replace(minimal, `Title`, "invalid\xfftext", 1), strings.Repeat(" ", 4<<20)+minimal)
	for _, trial := range trials {
		if _, err := readRecordingSearch([]byte(trial)); err == nil {
			t.Fatalf("malformed response accepted: %.150s", trial)
		}
	}
	for _, size := range []int{25, 26} {
		var records []any
		for i := 0; i < size; i++ {
			records = append(records, map[string]any{"id": fmt.Sprintf("%08x-1111-4111-8111-111111111111", i), "title": "Title"})
		}
		b, _ := json.Marshal(map[string]any{"count": size, "offset": 0, "recordings": records})
		_, err := readRecordingSearch(b)
		if (err == nil) != (size == 25) {
			t.Fatal("result count boundary", size, err)
		}
	}
	for _, size := range []int{64, 65} {
		credits := make([]any, size)
		for i := range credits {
			credits[i] = map[string]any{"name": "a"}
		}
		record["artist-credit"] = credits
		b, _ := json.Marshal(envelope)
		_, err := readRecordingSearch(b)
		if (err == nil) != (size == 64) {
			t.Fatal("artist count boundary", size, err)
		}
	}
	record["artist-credit"] = []any{map[string]any{"name": strings.Repeat("a", 1024)}, map[string]any{"name": "b"}}
	b, _ := json.Marshal(envelope)
	if _, err := readRecordingSearch(b); err == nil {
		t.Fatal("oversized combined credit accepted")
	}
	duplicate := strings.Replace(minimal, `}]}`, `},{"id":"11111111-1111-4111-8111-111111111111","title":"Again"}]}`, 1)
	duplicate = strings.Replace(duplicate, `"count":1`, `"count":2`, 1)
	if _, err := readRecordingSearch([]byte(duplicate)); err == nil {
		t.Fatal("duplicate identifier accepted")
	}
	var large []any
	for i := 0; i < 25; i++ {
		large = append(large, map[string]any{"id": fmt.Sprintf("%08x-1111-4111-8111-111111111111", i), "title": strings.Repeat("a", 1024), "disambiguation": strings.Repeat("b", 1024), "artist-credit": []any{map[string]any{"name": strings.Repeat("c", 1024)}}})
	}
	b, _ = json.Marshal(map[string]any{"count": 25, "offset": 0, "recordings": large})
	if _, err := readRecordingSearch(b); err == nil {
		t.Fatal("compact result byte bound ignored")
	}
}

func TestRecordingSearchEvidenceRetention(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j := recordingSearchJob(t, s)
	before := j
	src := filepath.Join(s.InputPath, j.Source)
	original, _ := os.ReadFile(src)
	filesBefore := recoveryFiles(t, s)
	body := recordingSearchBody
	var retained *RecordingSearch
	calls := 0
	status := 200
	draft := map[string]string{"TITLE": `手動 " OR artist:*`, NoteField: "Unapproved <identity>"}
	recordingSearchTransport(s, func(r *http.Request) (*http.Response, error) {
		calls++
		query, _ := literalRecordingQuery(draft["TITLE"], "甲\n乙")
		if r.URL.Path != "/ws/2/recording/" || r.URL.Query().Get("query") != query || r.URL.Query().Get("fmt") != "json" || r.URL.Query().Get("limit") != "25" || len(r.URL.Query()) != 3 || r.Header.Get("User-Agent") != userAgent {
			t.Error("wrong search request", r.URL)
		}
		rsp := recordingSearchResponse(body)
		rsp.StatusCode = status
		return rsp, nil
	})
	for i, trial := range []struct {
		body   string
		status int
		want   string
	}{
		{recordingSearchBody, 200, "results"}, {`{"count":0,"offset":0,"recordings":[]}`, 200, "empty"}, {`{`, 200, "failed"}, {"", 403, "failed"}, {strings.Repeat("x", 4<<20+1), 200, "failed"},
	} {
		body, status = trial.body, trial.status
		draft["TITLE"] = fmt.Sprintf(`手動 " OR artist:* %d`, i)
		rev, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, draft)
		if err != nil {
			t.Fatal(err)
		}
		j = mustJob(t, s)
		p := j.RecordingSearch
		if retained == nil {
			retained = p
		} else if !reflect.DeepEqual(retained.Results, p.Results) || retained.ResultAt != p.ResultAt || retained.ResultTitle != p.ResultTitle || retained.ResultArtist != p.ResultArtist {
			t.Fatal("empty or failed attempt replaced earlier evidence")
		}
		if p.Title != draft["TITLE"] || rev != j.Revision || p.Number != i+1 || p.Status != trial.want || len(p.Results) != 1 || p.Results[0].Artist != "甲 & 乙" || p.Results[0].Link() != "https://musicbrainz.org/recording/11111111-1111-4111-8111-111111111111" {
			t.Fatal("attempt or retained evidence", p)
		}
		if !reflect.DeepEqual(j.Proposed, before.Proposed) || j.Approved != nil || j.Selected != nil || j.MusicBrainz != nil || j.DraftTitle != nil || j.DraftResolution != nil || j.Pending != nil || j.State != "review" || len(s.queued) != 0 || len(j.Owned) != 0 || j.Draft["TITLE"] != draft["TITLE"] || j.DraftNote != draft[NoteField] {
			t.Fatal("search granted authority or changed tags/queue", j)
		}
		if got, _ := os.ReadFile(src); !bytes.Equal(got, original) {
			t.Fatal("source changed")
		}
	}
	if !reflect.DeepEqual(recoveryFiles(t, s), filesBefore) {
		t.Fatal("search changed source or output files")
	}
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "", false, false, false, true, j.Profile); err == nil {
		t.Fatal("discovery replaced written identity evidence")
	}
	if calls != 5 {
		t.Fatal("unexpected requests or cache", calls)
	}
	if ran, err := s.ProcessOne(t.Context()); ran || err != nil {
		t.Fatal("unapproved work ran", err)
	}
	s.Close()
	s = reopen()
	j = mustJob(t, s)
	if j.RecordingSearch.Status != "failed" || len(j.RecordingSearch.Results) != 1 {
		t.Fatal("restart lost evidence")
	}
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision-1, j.SourceHash, draft); err == nil {
		t.Fatal("stale revision accepted")
	}
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, "wrong", draft); err == nil {
		t.Fatal("stale source accepted")
	}
	if err := s.Action(j.ID, j.Revision, "skip"); err != nil {
		t.Fatal(err)
	}
	if mustJob(t, s).RecordingSearch != nil {
		t.Fatal("skip kept active evidence")
	}
}

func TestRecordingSearchRequestFreshness(t *testing.T) {
	for _, when := range []string{"admission", "dispatch", "pacing", "retry", "response"} {
		for _, change := range []string{"source", "review", "identity"} {
			t.Run(when+"/"+change, func(t *testing.T) {
				s, _ := testStore(t)
				defer s.Close()
				j := recordingSearchJob(t, s)
				if change == "identity" {
					m := metadata()
					j.Approved, j.ApprovedSourceHash, j.NewIdentity = &m, digestText("earlier source"), j.SourceHash
					if err := s.save(&j); err != nil {
						t.Fatal(err)
					}
				}
				synctest.Test(t, func(t *testing.T) {
					s.slots = make(chan struct{}, 2)
					s.MusicBrainz.dispatch = make(chan struct{}, 1)
					calls := 0
					mutate := func() {
						if change == "source" {
							if err := os.WriteFile(filepath.Join(s.InputPath, j.Source), []byte("changed"), 0600); err != nil {
								t.Error(err)
							}
							return
						}
						current := mustJob(t, s)
						if change == "review" {
							if err := s.SaveDraft(j.ID, current.Revision, map[string]string{NoteField: "newer"}); err != nil {
								t.Error(err)
							}
							return
						}
						if err := s.DecideIdentity(j.ID, current.Revision, false, nil, "Return to the earlier identity"); err != nil {
							t.Error(err)
						}
					}
					recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
						calls++
						rsp := recordingSearchResponse(recordingSearchBody)
						if when == "retry" {
							mutate()
							rsp.StatusCode = 500
						}
						if when == "response" {
							rsp.Body = relationshipResponseBody{strings.NewReader(recordingSearchBody), mutate}
						}
						return rsp, nil
					})
					if when == "admission" {
						s.slots <- struct{}{}
						s.slots <- struct{}{}
					}
					if when == "dispatch" {
						s.MusicBrainz.dispatch <- struct{}{}
					}
					if when == "pacing" {
						s.MusicBrainz.next = time.Now().Add(time.Second)
					}
					done := make(chan error, 1)
					go func() {
						_, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil)
						done <- err
					}()
					want := 1
					if when == "admission" || when == "dispatch" || when == "pacing" {
						synctest.Wait()
						if calls != 0 {
							t.Fatal("request overtook wait")
						}
						mutate()
						want = 0
						if when == "admission" {
							<-s.slots
							<-s.slots
						}
						if when == "dispatch" {
							<-s.MusicBrainz.dispatch
						}
					}
					if err := <-done; err == nil || calls != want {
						t.Fatal("stale request sent or accepted", err, calls, want)
					}
					current := mustJob(t, s)
					stale := current.RecordingSearch != nil && (current.RecordingSearch.Status != "incomplete" || len(current.RecordingSearch.Results) != 0)
					if stale || (change != "identity" && current.RecordingSearch == nil) || !reflect.DeepEqual(current.Approved, j.Approved) || current.State != "review" || len(s.queued) != 0 || len(s.slots) != 0 {
						t.Fatal("stale result saved or slot leaked", current.RecordingSearch)
					}
				})
			})
		}
	}
}

func TestRecordingSearchConcurrentAndCancelled(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelled), func(t *testing.T) {
			s, _ := testStore(t)
			defer s.Close()
			j := recordingSearchJob(t, s)
			started, release := make(chan struct{}), make(chan struct{})
			calls := 0
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 {
					close(started)
					<-release
				}
				return recordingSearchResponse(recordingSearchBody), nil
			})
			first := make(chan error, 1)
			go func() {
				_, err := s.SearchMusicBrainzRecordings(ctx, j.ID, j.Revision, j.SourceHash, nil)
				first <- err
			}()
			<-started
			if cancelled {
				cancel()
				close(release)
				if err := <-first; !errors.Is(err, context.Canceled) {
					t.Fatal("cancelled result accepted", err)
				}
				j = mustJob(t, s)
				if j.RecordingSearch.Status != "failed" || len(j.RecordingSearch.Results) != 0 {
					t.Fatal("cancelled evidence accepted")
				}
				return
			}
			j = mustJob(t, s)
			second := make(chan error, 1)
			go func() {
				_, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, map[string]string{NoteField: "newer"})
				second <- err
			}()
			// Wait for the second request's durable start without timing assumptions.
			deadline := time.Now().Add(5 * time.Second)
			for {
				current := mustJob(t, s)
				if current.RecordingSearch.Number == 2 {
					break
				}
				if time.Now().After(deadline) {
					close(release)
					t.Fatal("second request did not start")
				}
				time.Sleep(time.Millisecond)
			}
			close(release)
			if err := <-first; err == nil {
				t.Fatal("older concurrent result accepted")
			}
			if err := <-second; err != nil {
				t.Fatal(err)
			}
			j = mustJob(t, s)
			if calls != 2 || j.RecordingSearch.Number != 2 || j.RecordingSearch.Status != "results" || j.DraftNote != "newer" {
				t.Fatal("newer attempt lost")
			}
		})
	}
}

func TestRecordingSearchLifecycle(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	src := source(t, s, "flac")
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) { return recordingSearchResponse(recordingSearchBody), nil })
	search := func() Job {
		j := mustJob(t, s)
		if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
			t.Fatal(err)
		}
		return mustJob(t, s)
	}
	j := search()
	m := metadata()
	m.Tags["TITLE"] = []string{"changed synthetic"}
	if err := taglib.WriteTags(src, m.Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	if mustJob(t, s).RecordingSearch != nil {
		t.Fatal("source change kept results")
	}
	j = search()
	if err := s.Approve(j.ID, j.Revision, j.Proposed, "Separate manual identity evidence", false, false, false, true, j.Profile); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if j.RecordingSearch != nil {
		t.Fatal("approval promoted search evidence")
	}
	j = runJob(t, s)
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
		t.Fatal("published identity searched")
	}
	m.Tags["TITLE"] = []string{"different synthetic"}
	if err := taglib.WriteTags(src, m.Tags, taglib.Clear); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Scan(t.Context()); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
		t.Fatal("same identity review searched")
	}
	if err := s.DecideIdentity(j.ID, j.Revision, true, nil, "Different recording"); err != nil {
		t.Fatal(err)
	}
	j = mustJob(t, s)
	old := *j.Approved
	owned := append([]OwnedFile(nil), j.Owned...)
	j = search()
	if !reflect.DeepEqual(old, *j.Approved) || !reflect.DeepEqual(owned, j.Owned) {
		t.Fatal("different search changed old approval")
	}
	if err := s.checkTitleSource(j); err != nil {
		t.Fatal(err)
	}
	if err := checkOwned(s.output, owned); err != nil {
		t.Fatal("old output changed", err)
	}
	if err := s.DecideIdentity(j.ID, j.Revision, false, nil, "Return to old identity"); err != nil {
		t.Fatal(err)
	}
	if mustJob(t, s).RecordingSearch != nil {
		t.Fatal("identity return kept results")
	}
}

func TestRecordingSearchLinkCancellation(t *testing.T) {
	s, reopen := testStore(t)
	defer func() { s.Close() }()
	j, old := linkPair(t, s)
	before := j
	files := recoveryFiles(t, s)
	calls := 0
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		calls++
		return recordingSearchResponse(recordingSearchBody), nil
	})
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err != nil {
		t.Fatal(err)
	}
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.Lookup, before.Lookup) || !reflect.DeepEqual(j.Selected, before.Selected) || !reflect.DeepEqual(j.MusicBrainz, before.MusicBrainz) || !reflect.DeepEqual(j.AcoustID, before.AcoustID) || !reflect.DeepEqual(j.DraftTitle, before.DraftTitle) || !reflect.DeepEqual(j.DraftResolution, before.DraftResolution) || !reflect.DeepEqual(j.ChosenLyrics, before.ChosenLyrics) {
		t.Fatal("search replaced existing review evidence")
	}
	prior := j.RecordingSearch
	if err := s.Link(j.ID, j.Revision, old.ID, old.Revision, "Explicit source-link evidence"); err != nil {
		t.Fatal(err)
	}
	linked, replaced, blocked, err := s.LinkCancellation(j.ID)
	if err != nil || blocked != nil || linked.RecordingSearch != nil || !reflect.DeepEqual(linked.LinkPrior.Review.RecordingSearch, prior) {
		t.Fatal("link did not archive search", err, blocked)
	}
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), linked.ID, linked.Revision, linked.SourceHash, nil); err == nil || calls != 1 {
		t.Fatal("same-identity linked review searched")
	}
	if err := s.CancelLink(linked.ID, linked.Revision, replaced.ID, replaced.Revision, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = reopen()
	j = jobAt(t, s, j.Source)
	if !reflect.DeepEqual(j.RecordingSearch, prior) || !reflect.DeepEqual(recoveryFiles(t, s), files) {
		t.Fatal("cancellation or restart lost search evidence or changed files")
	}
}

func TestRecordingSearchSaveFailureAndPending(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		if _, err := s.db.Exec("CREATE TRIGGER refuse_search BEFORE INSERT ON history BEGIN SELECT RAISE(ABORT,'synthetic search failure'); END"); err != nil {
			t.Error(err)
		}
		return recordingSearchResponse(recordingSearchBody), nil
	})
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
		t.Fatal("save failure hidden")
	}
	j = mustJob(t, s)
	if j.RecordingSearch.Status != "incomplete" || len(j.RecordingSearch.Results) != 0 || j.Approved != nil || len(s.queued) != 0 || len(s.slots) != 0 {
		t.Fatal("failed acceptance wrote results or leaked admission")
	}
	if _, err := s.db.Exec("DROP TRIGGER refuse_search"); err != nil {
		t.Fatal(err)
	}
	j.Pending = &Journal{}
	if err := s.save(&j); err != nil {
		t.Fatal(err)
	}
	before := mustJob(t, s)
	if _, err := s.SearchMusicBrainzRecordings(t.Context(), j.ID, j.Revision, j.SourceHash, nil); err == nil {
		t.Fatal("pending publication searched")
	}
	if !reflect.DeepEqual(mustJob(t, s), before) {
		t.Fatal("pending refusal changed review")
	}
}

func TestRecordingSearchCancellationAtAcceptance(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	j := recordingSearchJob(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	recordingSearchTransport(s, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: relationshipResponseBody{strings.NewReader(recordingSearchBody), cancel}}, nil
	})
	if _, err := s.SearchMusicBrainzRecordings(ctx, j.ID, j.Revision, j.SourceHash, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation before acceptance was lost", err)
	}
	j = mustJob(t, s)
	if j.RecordingSearch.Status != "failed" || len(j.RecordingSearch.Results) != 0 || len(s.slots) != 0 {
		t.Fatal("cancelled response accepted or slot leaked")
	}
}
