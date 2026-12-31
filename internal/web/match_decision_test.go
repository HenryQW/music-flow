package web

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// A match warning must lead to an answer: take the missing singer, or refuse the
// match. A date in the future must lead to the control that repairs it.
func TestReviewWarningsLeadToTheirRepair(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	result := flow.AutoMatchResult{Status: "matched", Song: &flow.AutoMatchSong{ID: mbRecording, Rules: 6, Fields: []flow.AutoMatchField{
		{Name: "Title", File: "Imported", Match: "Imported", Other: "The checked release has the title Chanson <x>", State: "same"},
		{Name: "Artist", File: "Artist", Match: "Artist feat. Beta <b>", State: "similar", Note: "Not in the file: Beta <b>", Missing: []string{"Beta <b>"}}}}}
	f.job.Proposed.Tags["DATE"] = []string{"2999-01-01"}
	f.job.Proposed.Tags["MUSICBRAINZ_TRACKID"], f.job.Proposed.Tags["MUSICBRAINZ_ALBUMID"] = []string{mbRecording}, []string{mbRelease}
	saveArrivalWebJob(t, f, f.job, false)
	f.saveAutoMatch(t, result)
	page := func(path string) string { return f.request("GET", path, "", "").Body.String() }
	has := func(body string, texts ...string) {
		t.Helper()
		for _, text := range texts {
			if !strings.Contains(body, text) {
				t.Fatalf("the page has no %q", text)
			}
		}
	}
	body := page("/review?id=1")
	has(body, "Approve publishes the values in the fields, not those of the match.", "They come from the file and from your edits, not from this match.",
		"Add Beta &lt;b&gt; to the artist field", "Refuse this match", "The checked release has the title Chanson &lt;x&gt;",
		`<a href="#review-date">Save primary fields and review date</a> under Secondary fields`, `id="review-date"`)
	tools := body[strings.Index(body, `<details class="review-tools"`):]
	if summary := tools[:strings.Index(tools, "</summary>")]; !strings.Contains(summary, "Secondary fields") || !strings.Contains(summary[:strings.Index(summary, ">")], "open") {
		t.Fatalf("the date control is in a closed part: %s", summary)
	}
	// The first submit button of the form saves a draft: Enter must not decide.
	if strings.Index(body, `form="review-form" name="save_primary"`) > strings.Index(body, `name="match_decision"`) {
		t.Fatal("Enter in a field decides about the match")
	}
	has(page("/review"), `href="/review?warnings=1"`, `Match warnings <span class="count">1</span>`)
	has(page("/review?warnings=1"), "The match has another list of singers than the file.")

	decide := func(action string) {
		t.Helper()
		form := f.form(t)
		values := url.Values{"csrf": {form.Get("csrf")}, "id": {"1"}, "revision": {form.Get("revision")}, "match_decision": {action + ":" + mbRecording}, "recording_title_note": {""}}
		for _, k := range flow.Core {
			values.Set(k, form.Get(k))
		}
		values.Set("TITLE", "Typed by hand")
		if w := f.browse("POST", "/review/match", values, "http://localhost:8080/review?id=1"); w.Code != 303 {
			t.Fatalf("%s: %d %.600s", action, w.Code, w.Body.String())
		}
	}
	decide("refuse")
	body = page("/review?id=1")
	has(body, "Catalogue match refused", "Take the refusal back", `id="manual-match"`,
		"The tags of the file already had these identifiers: MusicBrainz recording, MusicBrainz release.", "The recording identifier names the recording that you refused.",
		`<a href="#identifiers">Verify and embed</a>`, `id="identifiers"`)
	if strings.Contains(body, "The match has another") {
		t.Fatal("a refused match still warns")
	}
	has(page("/review?warnings=1"), "No track has a match warning")
	if list := page("/review"); !strings.Contains(list, "You refused the match.") || strings.Contains(list, "Matched recordings awaiting") {
		t.Fatal("a refused match waits for approval in the list")
	}
	// Another match does not hide the refusal, because it stops automatic intake.
	song := *result.Song
	other := song
	other.ID = "88888888-8888-4888-8888-888888888888"
	result.Song = &other
	f.saveAutoMatch(t, result)
	has(page("/review?id=1"), "Refuse this match", "You refused this recording for the present content of the file", `value="accept:`+mbRecording+`"`)
	// Without a saved search, only this list can give the reason.
	if enabled, revision, err := f.store.AutoMatchPolicy(); err != nil {
		t.Fatal(err)
	} else if err := f.store.SetAutoMatchEnabled(false, revision); enabled && err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("DELETE FROM auto_match_results"); err != nil {
		t.Fatal(err)
	}
	has(page("/review?id=1"), "Refused matches", `value="accept:`+mbRecording+`"`)
	result.Song = &song
	f.saveAutoMatch(t, result)
	decide("accept")
	if body = page("/review?id=1"); strings.Contains(body, "Take this refusal back") {
		t.Fatal("the page names a refusal that was taken back")
	}
	decide("singers")
	j, err := f.store.Get(1)
	if err != nil || j.Draft["ARTIST"] != "Artist\nBeta <b>" || j.Draft["TITLE"] != "Typed by hand" || j.State != "review" || j.Approved != nil {
		t.Fatalf("%+v %v", j.Draft, err)
	}
	has(page("/review?id=1&added=singers"), "The missing singers are in the artist field now")
	if body = page("/review?id=1"); strings.Contains(body, "The match has another") || strings.Contains(body, "to the artist field") {
		t.Fatal("the answered warning stays")
	}

	// An earlier match says why it is still here, and what it proves.
	result.Status, result.Failed, result.Changed = "kept", "provider <unavailable>", true
	f.saveAutoMatch(t, result)
	body = page("/review?id=1")
	has(body, "Match of the earlier file content", "The match is no proof for the present file.", "provider &lt;unavailable&gt;", "It is no proof for the present file.")
	if strings.Contains(body, "Add Beta") {
		t.Fatal("the page takes a singer from a match of other content")
	}
	// The attempts are over, so the page says how to search again.
	if strings.Contains(body, "Search again</button>") {
		t.Fatal("the page offers a new search while attempts are left")
	}
	if _, revision, err := f.store.AutoMatchPolicy(); err != nil {
		t.Fatal(err)
	} else if err := f.store.SetAutoMatchEnabled(true, revision); err != nil {
		t.Fatal(err)
	}
	has(page("/review?id=1"), "The search runs again by itself.")
	if _, err := f.db.Exec("UPDATE auto_match_results SET attempts=3,stopped=1"); err != nil {
		t.Fatal(err)
	}
	has(page("/review"), "Interrupted catalogue searches", "open a track and choose <strong>Search again</strong>")
	has(page("/review?id=1"), "made three attempts and stopped", "scan the source folder in Overview", `value="again:"`, "Search again</button>")
	decide("again")
	if body = page("/review?id=1"); !strings.Contains(body, "A search for this track waits or runs now.") || strings.Contains(body, "The last search failed.") || strings.Contains(body, "Search again</button>") {
		t.Fatal("the page does not say that a search waits")
	}
	var attempts, stopped int
	if err := f.db.QueryRow("SELECT attempts,stopped FROM auto_match_results WHERE job=1").Scan(&attempts, &stopped); err != nil || attempts+stopped != 0 {
		t.Fatal("the search did not start again", attempts, stopped, err)
	}
}

// Without a date in the file, the control is outside Secondary fields.
func TestFutureDateLinksToTheRightControl(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	delete(f.job.Proposed.Tags, "DATE")
	f.job.RecordingSearch = &flow.RecordingSearch{Selected: &flow.RecordingObservation{DateChoice: &flow.ReleaseDateChoice{Date: "2999-01-01"}}}
	saveArrivalWebJob(t, f, f.job, false)
	body := f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(body, `<p class="optional-date" id="review-date">`) || strings.Count(body, `id="review-date"`) != 1 || !strings.Contains(body, `<a href="#review-date">Save primary fields and review date</a>, and enter`) {
		t.Fatal("the warning does not lead to the date control")
	}
}

func TestReviewSearchAgainInTwoTabs(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "retry", Summary: "The provider refused the request."})
	if _, err := f.db.Exec("UPDATE auto_match_results SET attempts=3,stopped=1"); err != nil {
		t.Fatal(err)
	}
	form := f.matchForm(t, "match_decision", "again:")
	save := primarySaveForm(t, f)
	choose := f.matchForm(t, "auto_candidate", "MusicBrainz:"+mbRecording)
	saved := f.matchForm(t, "candidate", "42")
	form.Set("TITLE", "First edit")
	post := func() *httptest.ResponseRecorder {
		return f.browse("POST", "/review/match", form, "http://localhost:8080/review?id=1")
	}
	if w := post(); w.Code != 303 || w.Header().Get("Location") != "/review?id=1#auto-match-outcome" {
		t.Fatal("first search", w.Code)
	}
	for _, attempts := range []int{0, 1} {
		if attempts > 0 {
			f.saveAutoMatch(t, flow.AutoMatchResult{Status: "retry", Summary: "The provider did not answer."})
		}
		form.Set("TITLE", "Stale <edit>")
		w := post()
		body := w.Body.String()
		if strings.Count(body, "Edits from this tab were not saved") != 1 || !strings.Contains(body, "Stale &lt;edit&gt;") || !strings.Contains(body, "Another request already started") {
			t.Errorf("attempts %d: refused edits missing from response %d", attempts, w.Code)
		}
		if body := f.request("GET", "/review?id=1&search=started", "", "").Body.String(); strings.Contains(body, "Another request already started") {
			t.Error("refusal repeated on GET")
		}
	}
	for path, values := range map[string]url.Values{"/review/save-primary": save, "/review/candidate": choose, "/review/select": saved} {
		values.Set("TITLE", "Stale <edit>")
		w := f.browse("POST", path, values, "http://localhost:8080/review?id=1")
		body := w.Body.String()
		if w.Code != 400 || !strings.Contains(body, "Edits from this tab were not saved") || !strings.Contains(body, "Stale &lt;edit&gt;") || !strings.Contains(body, `href="/review?id=1"`) {
			t.Errorf("%s lost the unsaved edits or the return link", path)
		}
		if get := f.request("GET", path, "", ""); get.Code != 303 || get.Header().Get("Location") != "/review" {
			t.Errorf("reopening %s gave %d", path, get.Code)
		}
	}
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "exhausted"})
	if body := f.request("GET", "/review?id=1&search=started", "", "").Body.String(); strings.Contains(body, "Another request already started") {
		t.Error("the duplicate notice outlived the search")
	}
	if j, err := f.store.Get(1); err != nil || j.Draft["TITLE"] != "First edit" || j.Revision != f.job.Revision+1 {
		t.Fatal("duplicate request wrote the stale draft", err)
	}
}

func TestReviewSearchRetryAndStop(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	f.saveAutoMatch(t, flow.AutoMatchResult{Status: "retry", Summary: "iTunes refused the request.; MusicBrainz refused the request."})
	body := f.request("GET", "/review?id=1", "", "").Body.String()
	if strings.Contains(body, ".; MusicBrainz") {
		t.Error("the saved failure has two separators")
	}
	if !strings.Contains(body, "Catalogue search will try again") || !strings.Contains(body, "The search runs again by itself.") {
		t.Error("the heading does not explain the retry")
	}
	if _, err := f.db.Exec("UPDATE auto_match_results SET attempts=3,stopped=1"); err != nil {
		t.Fatal(err)
	}
	body = f.request("GET", "/review?id=1", "", "").Body.String()
	if !strings.Contains(body, "Catalogue search interrupted") || strings.Contains(body, "The search runs again by itself.") {
		t.Error("the stopped search promises another attempt")
	}
	if body = f.request("GET", "/review", "", "").Body.String(); !strings.Contains(body, "Interrupted catalogue searches on this page") {
		t.Error("the list does not say which tracks it includes")
	}
}
