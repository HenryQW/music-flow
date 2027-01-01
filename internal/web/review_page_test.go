package web

import (
	"fmt"
	"html"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

func readyPage() Page {
	j := flow.Job{ID: 7, State: "review", Source: "Synthetic.flac", SourceHash: "present", Duration: 60,
		Proposed: flow.Metadata{Tags: map[string][]string{"TITLE": {"Song"}, "ARTIST": {"Singer"}, "ALBUM": {"Album"}, "ALBUMARTIST": {"Singer"}, "DISCNUMBER": {"1/1"}, "TRACKNUMBER": {"1/3"}}}}
	return Page{Job: j, Fields: fields(j, nil), AutoMatch: flow.AutoMatchResult{Status: "matched", Song: &flow.AutoMatchSong{ID: mbRecording}}}
}

func approve(p *Page) {
	p.Job.Approved, p.Job.ApprovedSourceHash = &flow.Metadata{}, "earlier"
}

func chooseITunes(p *Page) *flow.Selection {
	p.Job.Selected = &flow.Selection{SourceHash: p.Job.SourceHash, Listed: 3, Total: 3, Candidate: flow.Candidate{Millis: 60000}}
	return p.Job.Selected
}

func chooseMusicBrainz(p *Page, reviewed bool) {
	result := flow.RecordingSearchResult{ID: mbRecording, Title: "Song"}
	search := &flow.RecordingSearch{Source: p.Job.Source, SourceHash: p.Job.SourceHash, ResultAt: time.Unix(1, 0), Results: []flow.RecordingSearchResult{result}}
	search.Selected = &flow.RecordingObservation{Source: p.Job.Source, SourceHash: p.Job.SourceHash, ListToken: search.ResultToken(), Result: result}
	if reviewed {
		search.Selected.IdentityDraft = &flow.RecordingIdentityDraft{}
	}
	p.Job.RecordingSearch = search
}

func TestApprovalIsHighlightedOnlyWithoutOpenPoints(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(*Page)
		open []string
	}{
		{"a match that agrees", func(*Page) {}, nil},
		{"one candidate of each service behind the match", func(p *Page) {
			p.AutoChoices = []flow.AutoMatchChoice{{Key: "MusicBrainz:" + mbRecording}, {Key: "iTunes:US:7:42"}}
		}, nil},
		{"a chosen candidate without a match", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "exhausted"}; chooseITunes(p) }, nil},
		{"an earlier match that still belongs to the file", func(p *Page) { p.AutoMatch.Status = "kept" }, nil},

		{"the match differs", func(p *Page) { p.MatchWarning = "title" }, []string{"differs"}},
		{"the match belongs to earlier content", func(p *Page) { p.AutoMatch.Status, p.AutoMatch.Changed = "kept", true }, []string{"content"}},
		{"the last search failed", func(p *Page) { p.AutoMatch.Status, p.AutoMatch.Failed = "kept", "HTTP 500" }, []string{"failed"}},
		{"the match is refused", func(p *Page) { p.MatchRefused = true }, []string{"refused"}},
		{"the match is refused and a candidate is chosen", func(p *Page) { p.MatchRefused = true; chooseITunes(p) }, []string{"refused"}},
		{"the results cannot be read", func(p *Page) { p.AutoMatch, p.AutoMatchUnavailable = flow.AutoMatchResult{}, true }, []string{"unavailable", "unmatched"}},
		{"no match and no candidate", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "exhausted"} }, []string{"unmatched"}},
		{"the search stopped", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "retry", Stopped: true} }, []string{"unmatched"}},
		{"a search waits", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "pending", Waiting: true} }, []string{"waiting", "unmatched"}},
		{"several candidates of one service beside the match", func(p *Page) {
			p.AutoChoices = []flow.AutoMatchChoice{{Key: "MusicBrainz:" + mbRecording}, {Key: "iTunes:US:7:42"}, {Key: "iTunes:US:8:42"}}
		}, []string{"several"}},
		{"a chosen candidate with another length", func(p *Page) { chooseITunes(p).Millis = 90000 }, []string{"length"}},
		{"a chosen candidate of an incomplete album", func(p *Page) { chooseITunes(p).Listed = 2 }, []string{"listed"}},
		{"a chosen candidate with other values", func(p *Page) { chooseITunes(p); p.ITunesFieldLabels = []string{"Title"} }, []string{"values"}},
		{"a chosen candidate of another kind", func(p *Page) {
			chooseITunes(p)
			p.AutoChoices = []flow.AutoMatchChoice{{Key: "iTunes:US:7:42", Provider: "iTunes US", Chosen: true, Kind: "The file does not say: live"}}
		}, []string{"choice"}},
		{"a MusicBrainz choice that the approval does not use", func(p *Page) { chooseMusicBrainz(p, false) }, []string{"identity"}},
		{"a MusicBrainz choice with a reviewed identity", func(p *Page) { chooseMusicBrainz(p, true) }, nil},
		{"a choice of each service", func(p *Page) { chooseITunes(p); chooseMusicBrainz(p, false) }, []string{"identity", "both"}},
		{"a date in the future", func(p *Page) { p.FutureDate = "2999-01-01" }, []string{"date"}},
		{"a value that the person cleared", func(p *Page) { p.Fields = fields(p.Job, map[string]string{"ALBUM": " "}) }, []string{"missing"}},
		{"a missing value", func(p *Page) { p.Job.Proposed.Tags["ALBUM"] = nil; p.Fields = fields(p.Job, nil) }, []string{"missing"}},
		{"an identifier with two values", func(p *Page) { p.Job.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording, mbRelease} }, []string{"identifiers"}},
		{"the same identifier after a decision", func(p *Page) {
			p.Job.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording, mbRelease}
			p.Decisions = map[string]string{"MUSICBRAINZ_TRACKID": "omit"}
		}, nil},
		{"an unfinished cover image", func(p *Page) {
			p.Job.DraftCoverArt = &flow.SelectedCoverArt{Source: p.Job.Source, SourceHash: p.Job.SourceHash, Status: "incomplete"}
		}, []string{"cover"}},
		{"a cover image without permission", func(p *Page) {
			p.Job.DraftCoverArt = &flow.SelectedCoverArt{Source: p.Job.Source, SourceHash: p.Job.SourceHash, Status: "staged", SHA256: "a"}
		}, []string{"cover"}},
		{"a cover image with permission", func(p *Page) {
			p.Job.DraftCoverArt = &flow.SelectedCoverArt{Source: p.Job.Source, SourceHash: p.Job.SourceHash, Status: "staged", SHA256: "a", EmbedSHA256: "a"}
		}, nil},
		{"the source changed after the approval", approve, []string{"source"}},
		{"another recording or edition", func(p *Page) { approve(p); p.Job.NewIdentity = p.Job.SourceHash }, []string{"other"}},
		{"an edition reuse without evidence", func(p *Page) { p.Job.DraftEditionReuse = []byte(`{}`) }, []string{"edition"}},
		{"an unfinished step", func(p *Page) { p.Job.ReviewSteps.InspectRelease = true }, []string{"steps"}},
		{"a refused action", func(p *Page) { p.Error = "The action failed." }, []string{"error"}},
	} {
		p := readyPage()
		c.set(&p)
		var open []string
		for _, point := range p.OpenPoints() {
			open = append(open, point.Name)
			if point.Text == "" || point.Link == "" || point.Do == "" {
				t.Errorf("%s: the point %s has no text or no link", c.name, point.Name)
			}
		}
		if !slices.Equal(open, c.open) || p.ReadyToApprove() != (len(c.open) == 0) {
			t.Errorf("%s: open points %v, want %v", c.name, open, c.open)
		}
	}
}

func TestPageSaysWhyTheSongWaits(t *testing.T) {
	stopped := flow.AutoMatchResult{Status: "retry", Stopped: true}
	for _, c := range []struct {
		want, also string
		set        func(*Page)
	}{
		{"The source file changed after you approved this song", "", approve},
		{"The source file changed after you approved this song", "The search stopped after three attempts.", func(p *Page) { approve(p); p.AutoMatch = stopped }},
		{"You said that the approved match is wrong", "", func(p *Page) { approve(p); p.Job.WrongMatch = true }},
		{"You review this file as another recording or edition", "", func(p *Page) { approve(p); p.Job.WrongMatch, p.Job.NewIdentity = true, p.Job.SourceHash }},
		{"You refused this match", "", func(p *Page) { p.MatchRefused = true }},
		{"The match belongs to earlier content of this file", "", func(p *Page) { p.AutoMatch.Changed = true; p.MatchWarning = "title" }},
		{"The match names a singer that your file does not have", "", func(p *Page) { p.MatchWarning, p.MissingSingers = "list of singers", []string{"One"} }},
		{"The match names singers that your file does not have", "", func(p *Page) { p.MatchWarning, p.MissingSingers = "list of singers", []string{"One", "Two"} }},
		{"The match has another kind of recording than your file", "", func(p *Page) { p.MatchWarning, p.MissingSingers = "kind of recording", []string{"One"} }},
		{"The match has another title than your file", "The search stopped after three attempts.", func(p *Page) { p.AutoMatch.Stopped = true; p.MatchWarning = "title" }},
		{"The search stopped after three attempts", "", func(p *Page) { p.AutoMatch = stopped }},
		{"The search was interrupted", "", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "retry"}; p.AutoMatchOff = true }},
		{"The search will run again by itself", "", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "retry"} }},
		{"The search waits or runs now", "", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "pending", Waiting: true} }},
		{"The last search failed", "", func(p *Page) {
			p.AutoMatch.Failed = "No answer."
			p.Fields = fields(p.Job, map[string]string{"DISCNUMBER": ""})
		}},
		{"The search stopped after three attempts", "", func(p *Page) {
			p.AutoMatch.Stopped = true
			p.Fields = fields(p.Job, map[string]string{"DISCNUMBER": ""})
		}},
		{"You chose an iTunes match. It changes no value.", "", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "exhausted"}; chooseITunes(p) }},
		{"You chose a MusicBrainz match. The approval does not use it.", "", func(p *Page) { chooseMusicBrainz(p, false) }},
		{"You chose a MusicBrainz match and reviewed its identity.", "", func(p *Page) { chooseMusicBrainz(p, true) }},
		{"You chose an iTunes match and a MusicBrainz match.", "", func(p *Page) { chooseITunes(p); chooseMusicBrainz(p, false) }},
		{"One match is possible. Is it your file?", "", func(p *Page) {
			p.AutoMatch, p.AutoChoices = flow.AutoMatchResult{Status: "exhausted"}, make([]flow.AutoMatchChoice, 1)
		}},
		{"2 matches are possible. Which one is your file?", "", func(p *Page) {
			p.AutoMatch, p.AutoChoices = flow.AutoMatchResult{Status: "exhausted"}, []flow.AutoMatchChoice{{Key: "MusicBrainz:1"}, {Key: "iTunes:US:7:42"}}
		}},
		{"The search found no match", "", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "exhausted"} }},
		{"A match was found, without a warning", "", func(p *Page) {
			p.AutoChoices = []flow.AutoMatchChoice{{Key: "MusicBrainz:1"}, {Key: "iTunes:US:7:42"}}
		}},
		{"This song needs a match or a check by hand", "", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{} }},
		{"This song needs a match or a check by hand", "", func(p *Page) { p.AutoMatchUnavailable = true; p.MatchWarning = "title" }},
	} {
		p := readyPage()
		c.set(&p)
		if w := p.Why(); w.Headline != c.want || w.Also != c.also {
			t.Errorf("headline %q and %q, want %q and %q", w.Headline, w.Also, c.want, c.also)
		}
	}
}

// Enter in a field presses the first submit button of the form in the page. It
// saves the draft, or does nothing. It never approves or decides about a match.
func TestEnterNeverApprovesOrDecides(t *testing.T) {
	differs := flow.AutoMatchResult{Status: "matched", Song: &flow.AutoMatchSong{ID: mbRecording, Fields: []flow.AutoMatchField{
		{Name: "Artist", File: "Artist", Match: "Artist feat. Beta", State: "similar", Note: "Not in the file: Beta", Missing: []string{"Beta"}}}}}
	for _, c := range []struct {
		name  string
		set   func(*recordingIdentityWeb)
		saves bool
		shows string
	}{
		{"match differs", func(f *recordingIdentityWeb) { f.saveAutoMatch(t, differs) }, true, `value="singers:`},
		{"no match", func(f *recordingIdentityWeb) {
			f.job.RecordingSearch = nil
			saveArrivalWebJob(t, f, f.job, false)
			f.saveAutoMatch(t, flow.AutoMatchResult{Status: "exhausted"})
		}, true, "The search found no match"},
		{"changed source", func(f *recordingIdentityWeb) {
			approved := f.job.Proposed
			f.job.RecordingSearch, f.job.Approved, f.job.ApprovedSourceHash = nil, &approved, strings.Repeat("0", 64)
			saveArrivalWebJob(t, f, f.job, false)
		}, false, "The source file changed after you approved this song"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			c.set(f)
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			if !strings.Contains(page, c.shows) || !strings.Contains(page, `formaction="/approve/next"`) {
				t.Fatalf("the page is not in the state of the test: no %q", c.shows)
			}
			button := defaultButton(page, "review-form")
			if _, disabled := button["disabled"]; !c.saves {
				if !disabled {
					t.Fatalf("Enter presses %v", button)
				}
				return
			}
			values := classicalApprovalForm(t, page)
			values.Set("TITLE", "Unsaved edit")
			values.Set(button["name"], button["value"])
			saved := f.request("POST", button["formaction"], values.Encode(), "")
			j, err := f.store.Get(1)
			if saved.Code != http.StatusOK || err != nil || j.Draft["TITLE"] != "Unsaved edit" || j.Approved != nil || j.State != "review" || j.RefusedMatch != nil {
				t.Fatalf("Enter presses %v: status %d, error %v", button, saved.Code, err)
			}
			if button["formaction"] != "/review/save-primary" {
				t.Fatalf("Enter presses %v", button)
			}
		})
	}
}

// defaultButton gives the attributes of the submit button that a browser uses for
// Enter: the first one in the page that belongs to the form.
func defaultButton(page, form string) map[string]string {
	tag := regexp.MustCompile(`<(/?)(form|button|input)\b((?:[^>"]|"[^"]*")*)>`)
	attribute := regexp.MustCompile(`([\w-]+)(?:="([^"]*)")?`)
	inside := false
	for _, m := range tag.FindAllStringSubmatch(page, -1) {
		attributes := map[string]string{}
		for _, a := range attribute.FindAllStringSubmatch(m[3], -1) {
			attributes[a[1]] = html.UnescapeString(a[2])
		}
		if m[2] == "form" {
			inside = m[1] == "" && attributes["id"] == form
			continue
		}
		owner, named := attributes["form"]
		kind := attributes["type"]
		submits := m[1] == "" && (kind == "submit" || kind == "image" || m[2] == "button" && kind == "")
		if submits && (named && owner == form || !named && inside) {
			return attributes
		}
	}
	return nil
}

func TestGoToTheNextSong(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	if err := f.store.SetAutoMatchEnabled(false, 0); err != nil {
		t.Fatal(err)
	}
	next := func(path string) string { return f.request("GET", path, "", "").Header().Get("Location") }
	if to := next("/review/next?id=1&skip=1"); !strings.HasPrefix(to, "/jobs?") {
		t.Fatal("the only song leads to", to)
	}
	for id, source := range map[int64]string{2: "Second.flac", 3: "Third.flac"} {
		other := f.job
		other.ID, other.Source, other.RecordingSearch = id, source, nil
		saveArrivalWebJob(t, f, other, true)
	}
	for path, want := range map[string]string{"id=3&skip=1": "/review?id=2", "id=2&skip=1": "/review?id=1", "id=1&skip=1": "/review?id=3", "id=2": "/review?id=3"} {
		if to := next("/review/next?" + path); to != want {
			t.Errorf("%s leads to %s, not to %s", path, to, want)
		}
	}
	if j, err := f.store.Get(1); err != nil || j.State != "review" || j.Revision != f.job.Revision {
		t.Fatal("the skipped song changed", err)
	}
}

// The lists name the same state as the page of the song.
func TestListsSayWhatThePageOfTheSongSays(t *testing.T) {
	many := func(n int) (result flow.AutoMatchResult) {
		result.Status, result.Names = "exhausted", map[string]string{}
		for i := range n {
			key := fmt.Sprintf("iTunes:US:7:%d", 40+i)
			result.Candidates, result.Names[key] = append(result.Candidates, key), "Song"
		}
		return result
	}
	matched := func(n int) flow.AutoMatchResult {
		result := many(n)
		result.Status, result.Song = "matched", &flow.AutoMatchSong{ID: mbRecording, Fields: []flow.AutoMatchField{{Name: "Title", File: "Imported", Match: "Imported", State: "same"}}}
		return result
	}
	failed := matched(1)
	failed.Status, failed.Failed = "kept", "No answer."
	iTunes := func(j *flow.Job) {
		j.Selected = &flow.Selection{SourceHash: j.SourceHash, At: time.Now().UTC(), UniqueTrack: true, Candidate: flow.Candidate{Store: "US", CollectionID: 7, TrackID: 40, Title: "Song", Millis: 1000}}
	}
	for _, c := range []struct {
		name   string
		result flow.AutoMatchResult
		choose func(*flow.Job)
		page   string // the headline
		list   string // the whole sentence of the row
		button string
	}{
		{"none", many(0), nil, "The search found no match", "The search found no match. Match it by hand.", "Match by hand"},
		{"one", many(1), nil, "One match is possible. Is it your file?", "One match is possible. Is it your file?", "Choose a match"},
		{"many", many(24), nil, "24 matches are possible. Which one is your file?", "24 matches are possible. Which one is your file?", "Choose a match"},
		{"a match", matched(1), nil, "A match was found, without a warning", "The match agrees with the file. It waits for your approval.", "Review"},
		{"a match, disc missing", matched(1), func(j *flow.Job) { j.Proposed.Tags["DISCNUMBER"] = nil }, "Disc is missing", "The match agrees with the file. Disc is missing.", "Enter the value"},
		{"a failed search, disc missing", failed, func(j *flow.Job) { j.Proposed.Tags["DISCNUMBER"] = nil }, "The last search failed", "The search stopped without an answer. Check the source or provider first, then search again.", "Check the stopped search"},
		{"a match, two values missing", matched(1), func(j *flow.Job) { j.Draft = map[string]string{"TRACKNUMBER": "", "DISCNUMBER": " "} }, "Disc and Track are missing", "The match agrees with the file. Disc and Track are missing.", "Enter the values"},
		{"a match, a point is open", matched(1), func(j *flow.Job) { j.Proposed.Tags["MUSICBRAINZ_TRACKID"] = []string{mbRecording, mbRelease} }, "A match was found, without a warning", "The match agrees with the file. A point is open. Check it before you approve.", "Check the open point"},
		{"many beside a match", matched(3), nil, "3 matches are possible. Which one is your file?", "The match agrees with the file. 3 matches are possible. Which one is your file?", "Choose a match"},
		{"iTunes chosen of many", many(24), iTunes, "You chose an iTunes match. It changes no value.", "You chose an iTunes match. It changes no value.", "Check your choice"},
		{"iTunes chosen beside a match", matched(1), iTunes, "You chose an iTunes match. It changes no value.", "You chose an iTunes match. It changes no value.", "Check your choice"},
		{"MusicBrainz chosen", many(24), func(*flow.Job) {}, "You chose a MusicBrainz match. The approval does not use it.", "You chose a MusicBrainz match. The approval does not use it.", "Check your choice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := recordingIdentityWebFixture(t)
			if c.name != "MusicBrainz chosen" {
				f.job.RecordingSearch = nil
			}
			if c.choose != nil {
				c.choose(&f.job)
			}
			saveArrivalWebJob(t, f, f.job, false)
			f.saveAutoMatch(t, c.result)
			page := f.request("GET", "/review?id=1", "", "").Body.String()
			headline := regexp.MustCompile(`<span[^>]* hidden>[^<]*</span>|<[^>]*>`).ReplaceAllString(between(page, `id="auto-match-outcome">`, `</h2>`), "")
			if headline != c.page {
				t.Errorf("the page has the headline %q", headline)
			}
			// Only a song without an open point is in the group that is ready.
			reason, err := f.store.ReviewReason(1)
			if open := strings.Contains(page, `btn-secondary" type="submit" name="complete" value="yes" formaction="/approve/next"`); err != nil || reason == flow.ReasonReady && open {
				t.Errorf("the song is in the group %s, but its page has an open point, %v", reason, err)
			}
			if c.button == "Enter the value" && (reason != flow.ReasonValue || !strings.Contains(page, `href="#field-DISCNUMBER" data-missing-first data-first-action>Enter Disc</a>`)) {
				t.Errorf("the group is %s, and the first action is not the missing field", reason)
			}
			for _, path := range []string{"/review", "/jobs"} {
				page := f.request("GET", path, "", "").Body.String()
				if got := between(page, `<p class="song-why">`, `</p>`); got != c.list {
					t.Errorf("%s says %q", path, got)
				}
				if got := between(page, `-review" href="/review?id=1`, `<`); !strings.HasSuffix(got, ">"+c.button) {
					t.Errorf("%s has the button %q", path, got)
				}
			}
		})
	}
}

func between(page, start, end string) string {
	_, rest, _ := strings.Cut(page, start)
	text, _, _ := strings.Cut(rest, end)
	return html.UnescapeString(text)
}

// The browser asks before it leaves a form with this mark. Without an edit there
// is no mark, also after an action that failed.
func TestPageMarksTextThatIsNotSaved(t *testing.T) {
	f := recordingIdentityWebFixture(t)
	marked := func(page string) bool {
		tag := regexp.MustCompile(`<form[^>]* id="review-form"[^>]*>`).FindString(page)
		if tag == "" {
			t.Fatal("the page has no review form")
		}
		return strings.Contains(tag, "data-unsaved")
	}
	page := f.request("GET", "/review?id=1", "", "").Body.String()
	if marked(page) {
		t.Fatal("a page without an edit has the mark")
	}
	for _, c := range []struct {
		name, key, value string
		want             bool
	}{{"no edit", "", "", false}, {"a title", "TITLE", "Typed <title>", true}, {"a note", "note", "Typed note\r\nof two lines", true}, {"title evidence", "title_note", "Typed evidence", true}} {
		values := classicalApprovalForm(t, page)
		values.Set("profile", "") // refused: no format
		if c.key != "" {
			values.Set(c.key, c.value)
		}
		w := f.request("POST", "/approve", values.Encode(), "")
		if w.Code != http.StatusBadRequest || marked(w.Body.String()) != c.want {
			t.Errorf("%s: status %d, mark %t", c.name, w.Code, !c.want)
		}
	}
	if j, err := f.store.Get(1); err != nil || j.Revision != f.job.Revision {
		t.Fatal("a refused action saved a value", err)
	}
}
