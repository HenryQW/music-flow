package flow

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// The disabled LRCLIB lyric retrieval check uses only the synthetic records in
// testdata/lrclib through the fixture transport below. It opens no connection.

var lrclibFixtures = os.DirFS("testdata/lrclib")

var (
	lanternResult = LRCLIBResult{4101, "Lanterns on Still Water", "Fixture Ensemble", "Offline Samples", 15, false, false, true, true, true}
	tideResult    = LRCLIBResult{4102, "Tide Clock Interlude", "Fixture Ensemble", "Offline Samples", 15, true, false, false, false, true}
)

// lrclibLyricJob is a review whose draft and latest search match the
// Lanterns fixture. extra results are appended to the saved result set.
func lrclibLyricJob(extra ...LRCLIBResult) Job {
	return lrclibJobFor("Lanterns on Still Water", append([]LRCLIBResult{lanternResult, tideResult}, extra...)...)
}

func lrclibJobFor(title string, results ...LRCLIBResult) Job {
	return Job{Source: "a/synthetic.flac", SourceHash: "hash-1", Duration: 15.4,
		Draft: map[string]string{"TITLE": title, "ARTIST": "Fixture Ensemble", "ALBUM": "Offline Samples"},
		LRCLIBSearch: &LRCLIBSearch{Source: "a/synthetic.flac", SourceHash: "hash-1", Number: 1, Status: "results",
			Title: title, Artist: "Fixture Ensemble", Results: results,
			ResultTitle: title, ResultArtist: "Fixture Ensemble", ResultAt: time.Date(2026, 11, 28, 6, 0, 0, 0, time.UTC), ResultRevision: 3}}
}

func lrclibFixtureClient(fixtures fs.FS) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: lrclibFixtureTransport{fixtures}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// countingFS records whether a refused selection reached the transport.
type countingFS struct {
	fs.FS
	reads *int
}

func (c countingFS) Open(name string) (fs.File, error) { *c.reads++; return c.FS.Open(name) }

func retrieveFixture(t *testing.T, fixtures fs.FS, j Job, id int64) LRCLIBLyricOutcome {
	t.Helper()
	sel, err := selectLRCLIBRecord(j, id)
	if err != nil {
		t.Fatal(err)
	}
	out, err := retrieveLRCLIBLyrics(t.Context(), lrclibFixtureClient(fixtures), j, sel)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLRCLIBLyricRetrievalOutcomes(t *testing.T) {
	lantern, err := fs.ReadFile(lrclibFixtures, "get/4101.json")
	if err != nil {
		t.Fatal(err)
	}
	tide, err := fs.ReadFile(lrclibFixtures, "get/4102.json")
	if err != nil {
		t.Fatal(err)
	}
	variant := func(id int64, body []byte, pairs ...string) fs.FS {
		return fstest.MapFS{"get/" + strconv.FormatInt(id, 10) + ".json": {Data: []byte(strings.NewReplacer(pairs...).Replace(string(body)))}}
	}
	out := retrieveFixture(t, lrclibFixtures, lrclibLyricJob(), 4101)
	if out.Status != "candidate" || len(out.Reasons) != 0 || !strings.HasPrefix(out.Timed, "[00:01.00] Paper lanterns") || !strings.HasPrefix(out.Plain, "Paper lanterns") || len(out.ResponseSHA256) != 64 || out.Selection.SearchRevision != 3 {
		t.Fatalf("exact record: %+v", out)
	}
	// The provider flag alone yields no lyrics and no instrumental decision.
	tideJob := lrclibJobFor("Tide Clock Interlude", lanternResult, tideResult)
	out = retrieveFixture(t, lrclibFixtures, tideJob, 4102)
	if out.Status != "instrumental-flag" || out.Plain != "" || out.Timed != "" || len(out.Reasons) != 0 {
		t.Fatalf("instrumental flag: %+v", out)
	}
	// Every record has a Lyricsfile, so the summary flag cannot conflict.
	noFile := tideResult
	noFile.HasLyricsfile = false
	if out = retrieveFixture(t, lrclibFixtures, lrclibJobFor("Tide Clock Interlude", lanternResult, noFile), 4102); out.Status != "instrumental-flag" {
		t.Fatalf("summary without Lyricsfile flag: %+v", out)
	}

	// The search for the draft title returned a live version. The record
	// matches its summary and the query, but not the draft.
	live := lanternResult
	live.Title = "Lanterns on Still Water (Live)"
	liveFS := variant(4101, lantern, `"Lanterns on Still Water"`, `"Lanterns on Still Water (Live)"`)
	deluxe := lanternResult
	deluxe.Album = "Offline Samples (Deluxe)"
	deluxeFS := variant(4101, lantern, `"albumName":"Offline Samples"`, `"albumName":"Offline Samples (Deluxe)"`)
	guest := lanternResult
	guest.Artist = "Fixture Ensemble feat. Guest"
	guestFS := variant(4101, lantern, `"artistName":"Fixture Ensemble"`, `"artistName":"Fixture Ensemble feat. Guest"`)
	albumless := lanternResult
	albumless.Album = ""
	albumlessFS := variant(4101, lantern, `"albumName":"Offline Samples"`, `"albumName":""`)
	wordTide := tideResult
	wordTide.HasWordSync = true
	wordTideFS := variant(4102, tide, `"hasWordSync":false`, `"hasWordSync":true`)
	changedQuery := lrclibLyricJob()
	changedQuery.Draft["TITLE"] = "Lanterns (Live)"
	noDuration := lrclibLyricJob()
	noDuration.Duration = 0
	longer := lrclibLyricJob()
	longer.Duration = 18
	draftInstrumental := lrclibLyricJob()
	draftInstrumental.DraftInstrumental = &InstrumentalDecision{Source: "a/synthetic.flac", SourceHash: "hash-1"}
	chosenLyrics := lrclibJobFor("Tide Clock Interlude", lanternResult, tideResult)
	chosenLyrics.ChosenLyrics = &LyricChoice{SourceHash: "hash-1"}
	for name, c := range map[string]struct {
		fixtures fs.FS
		j        Job
		id       int64
		reason   string
	}{
		"record title is another version": {liveFS, lrclibJobFor("Lanterns on Still Water", live, tideResult), 4101, "record title differs from the current draft"},
		"record album is another edition": {deluxeFS, lrclibJobFor("Lanterns on Still Water", deluxe, tideResult), 4101, "record album differs from the current draft"},
		"selected record has no album":    {albumlessFS, lrclibJobFor("Lanterns on Still Water", albumless, tideResult), 4101, "record has no album"},
		"record artist differs":           {guestFS, lrclibJobFor("Lanterns on Still Water", guest, tideResult), 4101, "record artist differs from the current draft"},
		"album changed since search":      {deluxeFS, lrclibLyricJob(), 4101, "differs from the selected search result"},
		// A result without an album cannot be told apart from the selection.
		"competing albumless result":  {lrclibFixtures, lrclibLyricJob(LRCLIBResult{4103, "Lanterns on Still Water", "Fixture Ensemble", "", 15.9, false, false, true, false, false}), 4101, "result 4103 also matches"},
		"competing respelled result":  {lrclibFixtures, lrclibLyricJob(LRCLIBResult{4103, "lanterns on  still water", "FIXTURE ENSEMBLE", "Offline Samples", 16.5, false, false, true, false, true}), 4101, "result 4103 also matches"},
		"duration beyond 2 seconds":   {lrclibFixtures, longer, 4101, "more than 2 seconds"},
		"unmeasured source":           {lrclibFixtures, noDuration, 4101, "not measured"},
		"query no longer current":     {lrclibFixtures, changedQuery, 4101, "original search query"},
		"plain and timed disagree":    {variant(4101, lantern, `Leave the window open wide\n","syncedLyrics"`, `Close the window\n","syncedLyrics"`), lrclibLyricJob(), 4101, "plain and timed lyrics differ"},
		"invalid timed lyrics":        {variant(4101, lantern, `[00:12.80] Leave`, `Leave`), lrclibLyricJob(), 4101, "Timed lyrics are unusable"},
		"instrumental with lyrics":    {variant(4101, lantern, `"instrumental":false`, `"instrumental":true`), lrclibLyricJob(), 4101, "marked instrumental but has lyric text"},
		"instrumental blank text":     {variant(4102, tide, `"plainLyrics":null`, `"plainLyrics":" \n"`), tideJob, 4102, "marked instrumental but has lyric text"},
		"instrumental, lyrics chosen": {lrclibFixtures, chosenLyrics, 4102, "current review has chosen lyrics"},
		"instrumental, word timings":  {wordTideFS, lrclibJobFor("Tide Clock Interlude", lanternResult, wordTide), 4102, "Lyricsfile has word timings"},
		"lyrics, instrumental draft":  {lrclibFixtures, draftInstrumental, 4101, "instrumental draft"},
	} {
		out := retrieveFixture(t, c.fixtures, c.j, c.id)
		if out.Status != "review" || !strings.Contains(strings.Join(out.Reasons, " "), c.reason) {
			t.Errorf("%s: %+v", name, out)
		}
	}
}

func TestLRCLIBLyricSelectionBinding(t *testing.T) {
	if _, err := selectLRCLIBRecord(lrclibLyricJob(), 999); err == nil {
		t.Fatal("selected an ID outside the saved results")
	}
	// Earlier results stay saved after a later attempt; they are not current.
	for name, change := range map[string]func(*LRCLIBSearch){
		"latest attempt failed":     func(p *LRCLIBSearch) { p.Status, p.Number = "failed", 2 },
		"latest attempt empty":      func(p *LRCLIBSearch) { p.Status, p.Number = "empty", 2 },
		"latest attempt incomplete": func(p *LRCLIBSearch) { p.Status, p.Number = "incomplete", 2 },
		"duplicate result IDs":      func(p *LRCLIBSearch) { p.Results = append(p.Results, p.Results[0]) },
		"result without title":      func(p *LRCLIBSearch) { p.Results[1].Title = " " },
		"no result revision":        func(p *LRCLIBSearch) { p.ResultRevision = 0 },
	} {
		j := lrclibLyricJob()
		change(j.LRCLIBSearch)
		if _, err := selectLRCLIBRecord(j, 4101); err == nil {
			t.Errorf("%s: selected from a result set that is not current and valid", name)
		}
	}
	reads := 0
	fixtures := countingFS{lrclibFixtures, &reads}
	for name, change := range map[string]func(*Job){
		"source version":       func(j *Job) { j.SourceHash = "hash-2" },
		"newer search":         func(j *Job) { j.LRCLIBSearch.ResultRevision = 5 },
		"later failed attempt": func(j *Job) { j.LRCLIBSearch.Status = "failed" },
		"different query":      func(j *Job) { j.LRCLIBSearch.ResultTitle = "Other" },
		"changed summary":      func(j *Job) { j.LRCLIBSearch.Results[0].Duration = 20 },
		"corrupt retained set": func(j *Job) { j.LRCLIBSearch.Results[1].ID = 4101 },
		"approved source":      func(j *Job) { j.Approved = &Metadata{} },
		"evidence removed":     func(j *Job) { j.LRCLIBSearch = nil },
	} {
		j := lrclibLyricJob()
		sel, err := selectLRCLIBRecord(j, 4101)
		if err != nil {
			t.Fatal(err)
		}
		change(&j)
		if _, err := retrieveLRCLIBLyrics(t.Context(), lrclibFixtureClient(fixtures), j, sel); err == nil {
			t.Errorf("%s: stale selection retrieved", name)
		}
	}
	if reads != 0 {
		t.Fatal("a refused selection reached the transport")
	}
}

// redirectTransport counts requests and answers each with a redirect.
type redirectTransport struct{ requests *int }

func (t redirectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	*t.requests++
	return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"https://mirror.invalid/api/get/4101"}}, Body: http.NoBody, Request: r}, nil
}

func TestLRCLIBRecordBounds(t *testing.T) {
	lantern, err := fs.ReadFile(lrclibFixtures, "get/4101.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readLRCLIBRecord(lantern, 4101); err != nil {
		t.Fatal(err)
	}
	body := string(lantern)
	for name, bad := range map[string]string{
		"other ID":        strings.Replace(body, `"id":4101`, `"id":4109`, 1),
		"unknown field":   strings.Replace(body, `"id":4101`, `"id":4101,"extra":1`, 1),
		"repeated field":  strings.Replace(body, `"id":4101`, `"id":4101,"ID":4101`, 1),
		"name mismatch":   strings.Replace(body, `"name":"Lanterns on Still Water"`, `"name":"Other"`, 1),
		"null lyricsfile": body[:strings.Index(body, `"lyricsfile":`)] + `"lyricsfile":null}`,
		"missing field":   strings.Replace(body, `"hasWordSync":false,`, ``, 1),
	} {
		if _, err := readLRCLIBRecord([]byte(bad), 4101); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// A missing record is the documented 404, not an empty outcome.
	j := lrclibLyricJob(LRCLIBResult{4200, "Absent", "Fixture Ensemble", "", 15, false, false, true, false, true})
	sel, _ := selectLRCLIBRecord(j, 4200)
	var provider *ProviderError
	if _, err := retrieveLRCLIBLyrics(t.Context(), lrclibFixtureClient(lrclibFixtures), j, sel); !errors.As(err, &provider) || !strings.Contains(provider.Message, "no record") {
		t.Fatal(err)
	}
	// An injected client that follows redirects never sends the redirect.
	requests := 0
	sel, _ = selectLRCLIBRecord(lrclibLyricJob(), 4101)
	if _, err := retrieveLRCLIBLyrics(t.Context(), &http.Client{Transport: redirectTransport{&requests}}, lrclibLyricJob(), sel); !errors.As(err, &provider) || !strings.Contains(provider.Message, "redirected") || requests != 1 {
		t.Fatalf("%v after %d requests", err, requests)
	}
}

// lrclibFixtureTransport answers only GET https://lrclib.net/api/get/{id}
// from get/{id}.json in fixtures. It never opens a network connection.
type lrclibFixtureTransport struct{ fixtures fs.FS }

func (t lrclibFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	id, ok := strings.CutPrefix(r.URL.Path, "/api/get/")
	if n, e := strconv.ParseInt(id, 10, 64); r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "lrclib.net" || !ok || e != nil || n <= 0 || strconv.FormatInt(n, 10) != id || r.URL.RawQuery != "" || r.Header.Get("User-Agent") != userAgent {
		return nil, errors.New("the LRCLIB fixture transport accepts only the documented by-ID request")
	}
	status := http.StatusOK
	body, err := fs.ReadFile(t.fixtures, "get/"+id+".json")
	if errors.Is(err, fs.ErrNotExist) {
		status, body, err = http.StatusNotFound, []byte(`{"message":"Failed to find specified track","name":"TrackNotFound","statusCode":404}`), nil
	}
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)), Request: r}, nil
}
