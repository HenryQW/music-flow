package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

// The candidates of the automatic search come first, with what tells them apart
// and an action for each. The saved result stays readable with matching off.
func TestReviewShowsAndUsesEachCandidate(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	const other = "99999999-9999-4999-8999-999999999999"
	millis := int64(1000)
	search := func(id, remark string) flow.AutoMatchSearch {
		return flow.AutoMatchSearch{Provider: "MusicBrainz", Title: "Song", Artist: "Artist", Recordings: []flow.RecordingSearchResult{{ID: id, Title: "Song <b>", Artist: "Artist", Disambiguation: remark, Millis: &millis, Albums: []string{"Album <i>"}, MoreAlbums: 2}}}
	}
	result := flow.AutoMatchResult{Status: "exhausted", Candidates: []string{"MusicBrainz:" + mbRecording, "MusicBrainz:" + other}, Searches: []flow.AutoMatchSearch{search(mbRecording, ""), search(other, "music video")}}
	f.saveAutoMatch(t, result)
	page := func() string { return f.request("GET", "/review?id=1", "", "").Body.String() }
	body := page()
	at := func(text string) int {
		i := strings.Index(body, text)
		if i < 0 {
			t.Fatalf("the page has no %q", text)
		}
		return i
	}
	if at(`id="match"`) > at(`id="manual-match"`) || strings.Count(body, `id="match"`) != 1 || !strings.Contains(body, `<a href="#match">Search</a>`) {
		t.Fatal("the link Search does not lead to the candidates")
	}
	for _, text := range []string{"Song &lt;b&gt;", "Album &lt;i&gt; and 2 more", "music video", "0:01", "Your file: Imported, ", `form="review-form" name="auto_candidate" value="MusicBrainz:` + other + `"`} {
		at(text)
	}
	if strings.Contains(body, "Automatic matching is off") {
		t.Fatal("matching is on")
	}
	_, revision, err := f.store.AutoMatchPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetAutoMatchEnabled(false, revision); err != nil {
		t.Fatal(err)
	}
	body = page()
	at("Automatic matching is off.")
	at("music video")

	form := f.form(t)
	values := url.Values{"csrf": {form.Get("csrf")}, "id": {"1"}, "revision": {form.Get("revision")}, "auto_candidate": {"MusicBrainz:" + other}, "identifier_note": {"Pending <identifier>"},
		"recording_title_note": {""}} // The page has this field after a saved identity draft.
	for _, k := range flow.Core {
		values.Set(k, form.Get(k))
	}
	values.Set("TITLE", "Typed by hand")
	w := f.browse("POST", "/review/candidate", values, "http://localhost:8080/review?id=1")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Pending &lt;identifier&gt;") || !strings.Contains(w.Body.String(), `id="recording-observation"`) {
		t.Fatalf("%d %s %.500s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	j, err := f.store.Get(1)
	if err != nil {
		t.Fatal(err)
	}
	if o := j.RecordingObservation(); o == nil || o.Result.ID != other || j.Draft["TITLE"] != "Typed by hand" || j.State != "review" {
		t.Fatalf("%+v %v", o, j.Draft)
	}

	// Both catalogues can have a chosen candidate. The approval panel says what counts.
	if body = page(); !strings.Contains(body, "Chosen from MusicBrainz") || !strings.Contains(body, "does not use it, because its identity is not reviewed") || strings.Contains(body, "Two candidates are chosen") {
		t.Fatal("the page does not say what the approval does with the MusicBrainz candidate")
	}
	j.Selected = &flow.Selection{SourceHash: j.SourceHash, At: time.Now().UTC(), UniqueTrack: true, Candidate: flow.Candidate{Store: "HK", CollectionID: 7, TrackID: 42, Title: "Other <title>", Artist: "Other artist", Disc: 1, Discs: 1, Track: 1, Tracks: 3, Millis: 1000}}
	saveArrivalWebJob(t, f, j, false)
	f.saveAutoMatch(t, result)
	body = page()
	if panel := at(`id="approval"`); at("Two candidates are chosen") < panel || at("Other &lt;title&gt;</span>, track 42: the approval saves it as evidence") < panel || at(`<a href="#chosen-candidates">`) > panel || strings.Count(body, `id="chosen-candidates"`) != 1 {
		t.Fatal("the approval panel does not name both candidates")
	}

	// Without a candidate the same link leads to the search.
	result.Candidates = nil
	f.saveAutoMatch(t, result)
	body = page()
	if strings.Count(body, `id="match"`) != 1 || at(`id="match"`) < at(`id="manual-match"`) {
		t.Fatal("no place for the link without candidates")
	}
}

// saveAutoMatch stores a finished search as the matcher does.
func (f *recordingIdentityWeb) saveAutoMatch(t *testing.T, result flow.AutoMatchResult) {
	t.Helper()
	if _, err := f.store.NextReviewID(t.Context(), 0); err != nil { // It notes the matching inputs.
		t.Fatal(err)
	}
	if err := f.db.QueryRow("SELECT token FROM auto_match_projection WHERE job=? AND eligible=1", f.job.ID).Scan(&result.MatchingToken); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(f.input, f.job.Source))
	if err != nil {
		t.Fatal(err)
	}
	st := info.Sys().(*syscall.Stat_t)
	witness := fmt.Sprintf("size=%d mtime=%d ctime=%d dev=%d ino=%d", info.Size(), info.ModTime().UnixNano(), st.Ctim.Nano(), st.Dev, st.Ino)
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT OR REPLACE INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness) VALUES(?,?,?,?,1,0,0,?)", f.job.ID, result.MatchingToken, result.Status, raw, witness); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT OR IGNORE INTO job_lifetimes(job) VALUES(?)", f.job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO auto_match_history(lifetime,source_hash,revision,at,body) VALUES((SELECT id FROM job_lifetimes WHERE job=?),?,1,1,?)", f.job.ID, f.job.SourceHash, raw); err != nil {
		t.Fatal(err)
	}
}

func (f *recordingIdentityWeb) matchForm(t *testing.T, name, value string) url.Values {
	t.Helper()
	form := f.form(t)
	values := url.Values{name: {value}}
	for _, key := range append([]string{"csrf", "id", "revision"}, flow.Core...) {
		values.Set(key, form.Get(key))
	}
	return values
}

func TestCandidateFailureAtChoice(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	c := flow.Candidate{Store: "US", CollectionID: 7, TrackID: 42, Title: "Invented", Artist: "Artist", Album: "Album", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 1000}
	const key = "iTunes:US:7:42"
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "exhausted", Candidates: []string{key}, Searches: []flow.AutoMatchSearch{{Provider: "iTunes", Store: "US", ITunes: []flow.Candidate{c}}}})
	form := f.matchForm(t, "auto_candidate", key)
	w := f.browse("POST", "/review/candidate", form, "http://localhost:8080/review?id=1")
	j, err := f.store.Get(1)
	if err != nil || j.Selected != nil || j.Lookup == nil || j.Lookup.Failure == "" || j.Draft["TITLE"] != form.Get("TITLE") {
		t.Fatalf("failed choice changed the selection or lost the draft: %v, %d", err, w.Code)
	}
	_, result, found := strings.Cut(w.Body.String(), `id="candidate-result"`)
	row, _, _ := strings.Cut(result, "</li>")
	if !found || !strings.Contains(row, j.Lookup.Failure) || !strings.Contains(row, `value="`+key+`"`) || !strings.Contains(row, `formaction="/review/candidate#candidate-result"`) {
		t.Errorf("no reason beside the candidate after provider failure: %d %s", w.Code, w.Header().Get("Location"))
	}
}

func TestReviewKeepsEarlierSearchWithMatchingOff(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "retry", Changed: true, Saved: []flow.AutoMatchResult{{Status: "exhausted", SourceHash: "other", Candidates: []string{"iTunes:US:7:42"}}}})
	if _, err := f.db.Exec("UPDATE auto_match_results SET attempts=0,token='earlier'"); err != nil {
		t.Fatal(err)
	}
	body := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(body, "Automatic matching is off. The earlier search is saved for the earlier file content.") || strings.Contains(body, "iTunes:US:7:42") {
		t.Error("the page must explain the hidden search without offering its candidates")
	}
	if !strings.Contains(body, `Start automatic matching in <a href="/settings">Settings</a>`) {
		t.Error("no way to start a search of the new content")
	}
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "kept", Changed: true, Song: &flow.AutoMatchSong{ID: mbRecording}})
	for path, text := range map[string]string{"/review": "The match is for earlier file content", "/review?id=1": "The match belongs to earlier content of this file"} {
		body := f.request("GET", path, "", "").Body.String()
		if strings.Contains(body, "Search stopped") || strings.Contains(body, "The search stopped") || !strings.Contains(body, text) || !strings.Contains(body, `Start automatic matching in <a href="/settings">Settings</a>`) {
			t.Errorf("%s gives no usable action for the old match", path)
		}
	}
}

func TestStaleCandidateErrorTarget(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	const first = "88888888-8888-4888-8888-888888888888"
	const second = "99999999-9999-4999-8999-999999999999"
	keys := []string{"MusicBrainz:" + first, "MusicBrainz:" + second, "iTunes:US:7:42"}
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "exhausted", Candidates: keys, Searches: []flow.AutoMatchSearch{
		{Provider: "MusicBrainz", Title: "Synthetic", Artist: "Artist", Recordings: []flow.RecordingSearchResult{{ID: first, Title: "First"}, {ID: second, Title: "Second"}}},
		{Provider: "iTunes", Store: "US", ITunes: []flow.Candidate{{Store: "US", CollectionID: 7, TrackID: 42, Title: "Third"}}},
	}})
	body := f.request("GET", "/review?id=1", "", "").Body.String()
	form := f.matchForm(t, "auto_candidate", keys[0])
	choose := func(key string) string {
		t.Helper()
		form.Set("auto_candidate", key)
		return f.browse("POST", "/review/candidate", form, "http://localhost:8080/review?id=1").Body.String()
	}
	if got := choose(keys[0]); !strings.Contains(got, "Chosen from MusicBrainz") {
		t.Fatal("the first tab did not select the recording")
	}
	form.Set("TITLE", "Stale edit")
	for _, changed := range []bool{false, true} {
		if changed {
			j, err := f.store.Get(1)
			if err != nil {
				t.Fatal(err)
			}
			j.SourceHash, j.RecordingSearch, j.Revision = "other", nil, j.Revision+1
			saveArrivalWebJob(t, f, j, false)
		}
		for _, key := range keys[1:] {
			_, button, _ := strings.Cut(body, `name="auto_candidate" value="`+key+`" formaction="/review/candidate#`)
			anchor, _, ok := strings.Cut(button, `"`)
			answer := choose(key)
			target := `id="` + anchor + `"`
			_, panel, _ := strings.Cut(answer, target)
			reason, _, _ := strings.Cut(panel, "</p>")
			if !ok || strings.Count(answer, target) != 1 || !strings.Contains(strings.ToLower(reason), "review changed") {
				t.Errorf("%s, changed file %t: the failure is not at #%s", key, changed, anchor)
			}
			if !changed && (!strings.Contains(reason, "Edits from this tab were not saved") || !strings.Contains(reason, `href="#submitted-tag-inputs"`)) {
				t.Errorf("%s: the candidate does not point to the unsaved edits", key)
			}
			// The read-only record of the old submission can still show this value.
			_, title, found := strings.Cut(answer, `id="field-TITLE"`)
			field, _, _ := strings.Cut(title, "</textarea>")
			if !found || strings.Contains(field, "Stale edit") {
				t.Errorf("%s, changed file %t: stale edit in current review", key, changed)
			}
		}
	}
}

func TestSavedCandidateFailureAtChoice(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	c := flow.Candidate{Store: "US", CollectionID: 7, TrackID: 42, Title: "Other", Artist: "Different", Album: "Album", Disc: 1, Discs: 1, Track: 1, Tracks: 1, Millis: 1000}
	near := c
	near.TrackID, near.Title, near.Artist = 43, "Imported", "Artist"
	f.job.Lookup = &flow.Lookup{SourceHash: f.job.SourceHash, Store: c.Store, At: time.Now().UTC(), Candidates: []flow.Candidate{near, c}}
	saveArrivalWebJob(t, f, f.job, false)
	form := f.matchForm(t, "candidate", "42")
	form.Set("TITLE", "Imported")
	w := f.browse("POST", "/review/select", form, "http://localhost:8080/review?id=1")
	j, err := f.store.Get(1)
	if err != nil || j.Lookup.Failure == "" || j.Selected != nil {
		t.Fatal("missing saved provider failure", err)
	}
	target, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != 303 || target.Fragment != "candidate-result" {
		t.Fatal("missing link to the failed candidate", w.Code, target)
	}
	w = f.request("GET", target.RequestURI(), "", "")
	before, result, ok := strings.Cut(w.Body.String(), `id="candidate-result"`)
	row, _, _ := strings.Cut(result, "</li>")
	details := before[max(0, strings.LastIndex(before, "<details")):]
	if !ok || !strings.Contains(row, j.Lookup.Failure) || !strings.Contains(row, `id="choose-42"`) || !strings.Contains(details, " open>") {
		t.Errorf("saved candidate failure hidden, status %d", w.Code)
	}
	// A stale repeat must point to the same row, with the new refusal.
	w = f.browse("POST", "/review/select", form, "http://localhost:8080/review?id=1")
	_, result, ok = strings.Cut(w.Body.String(), `id="candidate-result"`)
	row, _, _ = strings.Cut(result, "</li>")
	if !ok || !strings.Contains(strings.ToLower(row), "review changed") || !strings.Contains(row, `id="choose-42"`) || !strings.Contains(row, "Could not choose this candidate") {
		t.Error("stale refusal is not beside the saved candidate")
	}
	if !strings.Contains(row, "Edits from this tab were not saved") || !strings.Contains(row, `href="#submitted-tag-inputs"`) {
		t.Error("the saved candidate does not point to the unsaved edits")
	}
}

func TestRestoredReviewMessageOnAllPages(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	f.job.Draft = map[string]string{"TITLE": "Edit"}
	f.job.Message = "The earlier file content is back. Restored the primary draft. Restored the MusicBrainz choice."
	saveArrivalWebJob(t, f, f.job, false)
	for _, path := range []string{"/review", "/review?id=1", "/jobs"} {
		if body := f.request("GET", path, "", "").Body.String(); !strings.Contains(body, f.job.Message) {
			t.Error(path, "lost the restored review message")
		}
	}
}

func TestMusicBrainzChoiceLeavesITunesFailureInPast(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.job.Message = "The iTunes check failed."
	f.job.Lookup = &flow.Lookup{SourceHash: f.job.SourceHash, Failure: f.job.Message, FailedAt: time.Now().Add(-time.Minute)}
	saveArrivalWebJob(t, f, f.job, false)
	if _, err := f.store.SelectRecordingResult(f.job.ID, f.job.Revision, f.job.RecordingSearch.ResultToken()+":"+mbRecording, nil); err != nil {
		t.Fatal(err)
	}
	body := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(body, "Earlier recorded iTunes failure: "+f.job.Message) || !strings.Contains(body, "You chose a MusicBrainz match") {
		t.Error("the current choice and the earlier failure are not distinct")
	}
}
