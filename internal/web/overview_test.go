package web

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// overviewLibrary has another number of songs in each state.
func overviewLibrary(t *testing.T, f *recordingIdentityWeb) {
	t.Helper()
	id := int64(1)
	for n, state := range []string{"held", "failed", "review", "queued", "published", "skipped", "replaced"} {
		for i := range n + 2 {
			id++
			j := flow.Job{ID: id, Revision: 1, State: state, Source: fmt.Sprintf("%s-%d.flac", state, i), SourceHash: f.job.SourceHash, Duration: 1, Profile: 1, Message: "Invented reason.", Proposed: f.job.Proposed}
			saveArrivalWebJob(t, f, j, true)
		}
	}
	if err := f.store.SetPausedReviewed(true, f.store.Settings().SettingsVersion()); err != nil {
		t.Fatal(err)
	}
}

// Each number on the map is the number of the list that its link opens.
func TestOverviewNumbersAreTheirLists(t *testing.T) {
	for _, matching := range []bool{true, false} {
		f := recordingIdentityWebFixture(t)
		overviewLibrary(t, f)
		if !matching {
			if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
				t.Fatal(err)
			}
		}
		body := f.request("GET", "/", "", "").Body.String()
		number := func(pattern, page string) int {
			m := regexp.MustCompile(pattern).FindStringSubmatch(page)
			if m == nil {
				t.Fatalf("matching %t: no %s", matching, pattern)
			}
			n, _ := strconv.Atoi(m[1])
			return n
		}
		// Each full page shows the same number at Review, also a page that counts in another way.
		counts, err := f.store.SongCounts()
		if err != nil || !matching && counts.Review == 0 {
			t.Fatal(counts, err)
		}
		for _, link := range []string{"/", "/jobs", "/review", "/review?warnings=1", "/review?id=1", "/jobs?state=failed&q=failed", "/settings", "/repair", "/match-history?id=1"} {
			page, shown := f.request("GET", link, "", ""), 0
			if m := regexp.MustCompile(`class="waiting">(\d+)<`).FindStringSubmatch(page.Body.String()); m != nil {
				shown, _ = strconv.Atoi(m[1])
			}
			if page.Code != 200 || shown != counts.Review {
				t.Errorf("matching %t: %s is %d and shows %d at Review, not %d", matching, link, page.Code, shown, counts.Review)
			}
		}
		seen := map[string]int{}
		read := func(link string, n int) {
			page := f.request("GET", html.UnescapeString(link), "", "")
			if got := number(`(\d+) of \d+ song`, page.Body.String()); page.Code != 200 || got != n {
				t.Errorf("matching %t: the map says %d, %s has %d songs", matching, n, link, got)
			}
			seen[link] = n
		}
		for _, step := range regexp.MustCompile(`(?s)id="map-step-\d" href="([^"]+)">.*?class="step-number">(\d+)<`).FindAllStringSubmatch(body, -1) {
			n, _ := strconv.Atoi(step[2])
			read(step[1], n)
		}
		for _, stop := range regexp.MustCompile(`id="map-[a-z]+" href="(/jobs\?[^"]+)">(?:<span class="sign[^>]*>)?(?:<svg.*?</svg>)?(?:</span>)?(?:<span>)?(\d+) `).FindAllStringSubmatch(body, -1) {
			n, _ := strconv.Atoi(stop[2])
			read(stop[1], n)
		}
		all := seen["/jobs"]
		sum, reasons := 0, 0
		for link, n := range seen {
			switch {
			case strings.Contains(link, "reason="):
				reasons += n
			case link != "/jobs":
				sum += n
			}
		}
		review := seen["/jobs?state=review"]
		if len(seen) < 9 || all != 36 || sum != all || reasons != review {
			t.Errorf("matching %t: %d songs, their groups give %d; %d in review, their reasons give %d: %v", matching, all, sum, review, reasons, seen)
		}
		if total := number(`(\d+) waiting`, f.request("GET", "/review", "", "").Body.String()); total != review {
			t.Errorf("matching %t: the map has %d in review, Review has %d", matching, review, total)
		}
	}
}

// The poll answers from memory and loads the map again only after a change.
func TestOverviewPollLoadsTheMapAfterAChange(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	poll := regexp.MustCompile(`hx-get="(/overview/status\?[^"]+)"`)
	next := func(page string) string {
		m := poll.FindStringSubmatch(page)
		if m == nil {
			t.Fatal("no poll")
		}
		return html.UnescapeString(m[1])
	}
	const reload = `hx-get="/" hx-trigger="load"`
	address := next(f.request("GET", "/", "", "").Body.String())
	same := f.request("GET", address, "", "").Body.String()
	if strings.Contains(same, reload) || next(same) != address {
		t.Fatal("the map loads again without a change")
	}
	old := regexp.MustCompile(`since=\d+`).ReplaceAllString(address, "since=1")
	if !strings.Contains(f.request("GET", old, "", "").Body.String(), reload) {
		t.Error("an old map stays")
	}
	if err := f.store.SetPausedReviewed(true, f.store.Settings().SettingsVersion()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.request("GET", address, "", "").Body.String(), reload) {
		t.Error("each change reads all songs at once")
	}
	since, _ := strconv.ParseInt(regexp.MustCompile(`since=(\d+)`).FindStringSubmatch(address)[1], 10, 64)
	if !strings.Contains(f.request("GET", strings.Replace(address, fmt.Sprintf("since=%d", since), fmt.Sprintf("since=%d", since-5), 1), "", "").Body.String(), reload) {
		t.Error("the map does not show that the worker paused")
	}
	if w := f.request("GET", "/overview/status?seen=&since=x", "", ""); w.Code != http.StatusBadRequest {
		t.Error("invalid poll", w.Code)
	}
}

// Each address from before opens, and each thing that Jobs had has a place.
func TestPlacesOfTheOldJobsPage(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	overviewLibrary(t, f)
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	if w := f.request("GET", "/?state=held&q=held", "", ""); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/jobs?state=held&q=held" {
		t.Error("a saved filter of the first page", w.Code, w.Header().Get("Location"))
	}
	for path, want := range map[string][]string{
		"/":                          {"The worker is paused", "until you resume the worker", "Nothing is copied before you approve it.", `action="/scan"`, `action="/jobs/retry-failed"`, "Confirm that the import has finished before approval.", "New copies: "},
		"/jobs":                      {`href="/versions"`, `action="/settings/worker"`, `action="/jobs/retry-failed"`, "External changes are never accepted automatically.", "Skip discards unapproved genre observations.", "Scan: "},
		"/jobs?state=review":         {"This song needs a match or a check by hand."},
		"/jobs?around=2":             {`id="job-2"`},
		"/repair":                    {`href="/scan-recovery"`, `href="/versions"`, `href="/jobs?state=held"`},
		"/versions":                  {"Song versions"},
		"/scan-recovery":             {"Scan recovery"},
		"/releases":                  {"Albums"},
		"/review":                    {"waiting"},
		"/settings":                  {"Settings"},
		"/jobs/status?generation=0":  {"Scan: "},
		"/jobs?lyrics=timed":         {"Songs that can get timed lyrics"},
		"/jobs?state=review&reason=": {`id="job-list"`},
	} {
		w := f.request("GET", path, "", "")
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		for _, text := range want {
			if !strings.Contains(w.Body.String(), text) {
				t.Errorf("%s does not have %q", path, text)
			}
		}
	}
	for _, path := range []string{"/jobs?state=review&reason=other", "/jobs?state=held&reason=ready"} {
		if w := f.request("GET", path, "", ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	cookies := f.cookies
	f.cookies = nil
	for _, path := range []string{"/", "/repair", "/overview/status?seen=1&since=1"} {
		if w := f.request("GET", path, "", ""); w.Code != http.StatusSeeOther {
			t.Errorf("%s without a sign-in: %d", path, w.Code)
		}
	}
	f.cookies = cookies
}

// A wait or an interrupted record must show on the first page.
func TestOverviewShowsWhatStopsTheWork(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	body, _ := json.Marshal(f.job)
	if _, err := f.db.Exec(`UPDATE jobs SET body=json_set(?, '$.State', 'held', '$.Message', 'The invented copy changed.', '$.Pending', json('{"Directory":".staging/job-1-synthetic"}')) WHERE id=1`, string(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("INSERT INTO qq_music_cooldown(id,until) VALUES(1,'pending')"); err != nil {
		t.Fatal(err)
	}
	page := f.request("GET", "/", "", "").Body.String()
	for _, want := range []string{"New copies wait.", "New publications wait", `href="/jobs?around=1#job-1"`, "1 song is on hold", "Provider requests need investigation", `href="/repair#providers"`} {
		if !strings.Contains(page, want) {
			t.Errorf("Overview does not say %q", want)
		}
	}
	if strings.Contains(page, "Nothing needs you now") {
		t.Error("Overview says that nothing is needed")
	}
}

// Without a song, the page shows the steps with the settings that apply.
func TestOverviewFirstUse(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if _, err := f.db.Exec("DELETE FROM jobs"); err != nil {
		t.Fatal(err)
	}
	page := func() string { return f.request("GET", "/", "", "").Body.String() }
	for _, want := range []string{f.store.InputPath, f.store.OutputPath + "/library", "Sends titles and artist names to MusicBrainz and iTunes.", "You approve each song. Automatic approval is off.", "Scan the source folder"} {
		if !strings.Contains(page(), html.EscapeString(want)) {
			t.Errorf("first use does not say %q", want)
		}
	}
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	if body := page(); strings.Contains(body, "Sends titles") || !strings.Contains(body, "Sends nothing.") {
		t.Error("first use names a search that is off")
	}
	csrf := regexp.MustCompile(`name="csrf" value="([a-f0-9]+)"`).FindStringSubmatch(page())[1]
	w := f.request("POST", "/settings/worker", url.Values{"csrf": {csrf}, "settings_version": {f.store.Settings().SettingsVersion()}, "worker": {"pause"}, "return": {"overview"}}.Encode(), "")
	if target := w.Header().Get("Location"); w.Code != http.StatusSeeOther || target != "/" {
		t.Fatal("the worker form does not return to Overview", w.Code, target)
	}
	if !strings.Contains(page(), "Paused: approved songs wait") {
		t.Error("first use hides that the worker is paused")
	}
}
