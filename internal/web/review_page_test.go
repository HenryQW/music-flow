package web

import (
	"html"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/HenryQW/music-flow/internal/flow"
)

// readyPage is a song with a match that agrees and with nothing open.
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

// The page leads to the approval only when nothing is open.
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
		{"a date in the future", func(p *Page) { p.FutureDate = "2999-01-01" }, []string{"date"}},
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

// The first reason that holds gives the headline, and a state of the search does
// not get lost behind it.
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
		{"You chose a match. Check the values, then approve.", "The search found no match.", func(p *Page) { p.AutoMatch = flow.AutoMatchResult{Status: "exhausted"}; chooseITunes(p) }},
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
		shows string // proves the state of the page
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

// Go to the next song leaves the present one in Review and returns to the newest
// song after the oldest one.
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
