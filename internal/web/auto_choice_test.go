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
	if at(`id="match"`) > at(`id="manual-match"`) || strings.Count(body, `id="match"`) != 1 || !strings.Contains(body, `<a href="#match">Match manually</a>`) {
		t.Fatal("Match manually does not lead to the candidates")
	}
	for _, text := range []string{"Song &lt;b&gt;", "Album &lt;i&gt; and 2 more", "music video", "0:01", `form="review-form" name="auto_candidate" value="MusicBrainz:` + other + `"`} {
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
	if err := f.db.QueryRow("SELECT token FROM auto_match_projection WHERE job=1 AND eligible=1").Scan(&result.MatchingToken); err != nil {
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
	if _, err = f.db.Exec("INSERT OR REPLACE INTO auto_match_results(job,token,status,body,attempts,due,stopped,witness) VALUES(1,?,?,?,1,0,0,?)", result.MatchingToken, result.Status, raw, witness); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT OR IGNORE INTO job_lifetimes(job) VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec("INSERT INTO auto_match_history(lifetime,source_hash,revision,at,body) VALUES((SELECT id FROM job_lifetimes WHERE job=1),?,1,1,?)", f.job.SourceHash, raw); err != nil {
		t.Fatal(err)
	}
}
