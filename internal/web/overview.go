package web

import (
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/HenryQW/music-flow/internal/flow"
)

// overviewAge is the longest time that an open Overview keeps its numbers. The
// poll sees finished work in seconds; a decision in another tab waits for this.
const overviewAge = time.Minute

// overviewRest is the shortest time between two reads of all songs for one open
// page, so that a busy worker keeps the database for itself.
const overviewRest = 5 * time.Second

// Overview is the map of all songs. Its numbers come from one moment, and each
// one is the number of the list behind its link.
type Overview struct {
	Seen           string // the work that the poll compares
	Since          int64
	Steps          []flowStep
	Rest           []flowStop // the songs that are not on the path
	Unreadable     int        // saved records without a state that the app knows
	Refused, Links int
	Held, Failed   *jobRow // the only song in this state, with its reason
	StagingEntries int
	MatchingOff    bool
	AutoApproval   bool
	PolicyUnread   bool
}

// flowStep is one step of the path. Class gives the colour: turn, work, done or stop.
type flowStep struct {
	Icon, Name, Class string
	Number            *int
	Strong, Text      string
	Link              string
	Stops             []flowStop
	Last              bool // Strong stands after Text, which explains the number.
	Cut               bool // Nothing goes into this step now.
}

// flowStop is a branch of a step, or a setting of it on first use.
type flowStop struct{ ID, Icon, Text, Link string }

func songsURL(state, reason string) string {
	query := url.Values{}
	if state != "" {
		query.Set("state", state)
	}
	if reason != "" {
		query.Set("reason", reason)
	}
	if len(query) == 0 {
		return "/jobs"
	}
	return "/jobs?" + query.Encode()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// seenWork names the state of the work without a read of the database.
func seenWork(p flow.JobsProgress) string {
	return fmt.Sprintf("%d.%t.%d.%d.%t", p.Generation, p.Paused, p.Queued, len(p.Processing), p.Scanning)
}

// reasonStops are the branches of Review and the reason filter of Songs.
var reasonStops = map[string]struct{ icon, one, many string }{
	flow.ReasonReady:   {"status-review", "ready to approve", "ready to approve"},
	flow.ReasonValue:   {"icon-edit", "needs a value", "need a value"},
	flow.ReasonDiffers: {"icon-warning", "match differs", "matches differ"},
	flow.ReasonManual:  {"icon-match", "to match or check by hand", "to match or check by hand"},
	flow.ReasonStopped: {"icon-search", "search stopped", "searches stopped"},
	flow.ReasonBatch:   {"status-queued", "saved for the batch selection", "saved for the batch selection"},
}

func (o *Overview) build(counts flow.SongCounts, paused bool, block *flow.PublicationBlock, scanning bool) {
	at := func(state string) int { return counts.States[state] }
	stop := func(n int, id, icon, one, many, link string) []flowStop {
		if n == 0 {
			return nil
		}
		return []flowStop{{id, icon, plural(n, one, many), link}}
	}
	total, searching, review := counts.Total, at(flow.StateSearching), at("review")
	work, published := at("active")+at("queued"), at("published")

	find := flowStep{Icon: "find", Name: "Find", Number: &total, Text: "songs found in the source folder", Link: songsURL("", "")}
	if total == 1 {
		find.Text = "song found in the source folder"
	}
	if scanning {
		find.Class, find.Text, find.Strong, find.Last = "work", find.Text+".", "A scan runs now.", true
	}
	find.Stops = append(stop(o.Refused, "map-refused", "status-failed", "file refused", "files refused", "/jobs#scan-refusals"),
		stop(o.Links, "map-links", "status-skipped", "link not followed", "links not followed", "/jobs#scan-links")...)

	match := flowStep{Icon: "match", Name: "Match", Number: &searching, Text: "songs: the app looks for their data", Link: songsURL(flow.StateSearching, "")}
	switch {
	case o.MatchingOff:
		match.Strong, match.Text = "Off.", "Songs go to Review without a search."
	case searching == 0:
		match.Text = "no search now"
	default:
		match.Class = "work"
		if searching == 1 {
			match.Text = "song: the app looks for its data"
		}
	}

	wait := flowStep{Icon: "review", Name: "Review", Number: &review, Text: "nothing waits for you", Link: songsURL("review", "")}
	if review > 0 {
		wait.Class, wait.Strong, wait.Text = "turn", "songs wait for you", ""
		if review == 1 {
			wait.Strong = "song waits for you"
		}
	}
	for _, reason := range flow.ReviewReasons {
		r := reasonStops[reason]
		wait.Stops = append(wait.Stops, stop(counts.Reasons[reason], "map-"+reason, r.icon, r.one, r.many, songsURL("review", reason))...)
	}

	convert := flowStep{Icon: "convert", Name: "Convert and check", Number: &work, Text: fmt.Sprintf("songs: %d in work, %d queued", at("active"), at("queued")), Link: songsURL(flow.StateWork, "")}
	switch {
	case paused:
		convert.Class, convert.Cut, convert.Strong = "stop", true, "Paused."
		convert.Text = plural(at("queued"), "approved song waits", "approved songs wait")
		if at("queued") == 0 {
			convert.Text = "No approved song waits now."
		}
	case work == 0:
		convert.Text = "no work now"
	default:
		convert.Class = "work"
	}
	convert.Stops = stop(at("failed"), "map-failed", "status-failed", "failed", "failed", songsURL("failed", ""))

	publish := flowStep{Icon: "publish", Name: "Publish", Number: &published, Text: "songs in the library", Link: songsURL("published", "")}
	if published == 1 {
		publish.Text = "song in the library"
	}
	if block != nil {
		publish.Class, publish.Cut = "stop", true
		publish.Text, publish.Strong, publish.Last = publish.Text+".", "New copies wait.", true
	} else if published > 0 {
		publish.Class = "done"
	}
	publish.Stops = stop(at("held"), "map-held", "status-held", "on hold", "on hold", songsURL("held", ""))
	o.Steps = []flowStep{find, match, wait, convert, publish}

	o.Rest = append(stop(at("skipped"), "map-skipped", "status-skipped", "skipped", "skipped", songsURL("skipped", "")),
		stop(at("replaced"), "map-replaced", "status-skipped", "replaced by a newer file", "replaced by newer files", songsURL("replaced", ""))...)
	o.Unreadable = total
	for _, state := range stateOrder {
		o.Unreadable -= at(state)
	}
}

// firstUse shows the same path with its present settings.
func (o *Overview) firstUse(p Page) {
	match := flowStep{Icon: "match", Name: "Match", Strong: "On.", Text: "Sends titles and artist names to MusicBrainz and iTunes.", Stops: []flowStop{{"map-matching", "icon-settings", "Change matching", "/settings#auto-match-title"}}}
	if o.MatchingOff {
		match.Strong, match.Text = "Off.", "Sends nothing. You match each song by hand."
	}
	approval := "You approve each song. Automatic approval is off."
	if o.AutoApproval {
		approval = "Automatic approval is on. It can approve a song without you."
	}
	if o.PolicyUnread {
		approval = "The app cannot read the setting for automatic approval."
	}
	format := flowStep{Icon: "convert", Name: "Convert and check", Text: "New copies:", Last: true, Strong: profileSummary(p.Settings.Profile), Stops: []flowStop{{"map-format", "icon-settings", "Change the format", "/settings#format"}}}
	o.Steps = []flowStep{
		{Icon: "find", Name: "Find", Class: "turn", Text: "Source folder, read only:", Last: true, Strong: p.Input},
		match,
		{Icon: "review", Name: "Review", Text: approval},
		format,
		{Icon: "publish", Name: "Publish", Text: "Give your player only this folder:", Last: true, Strong: p.Output + "/library"},
	}
	if p.Settings.Paused {
		o.Steps[3].Class, o.Steps[3].Cut = "stop", true
		o.Steps[3].Stops = append([]flowStop{{"map-paused", "status-held", "Paused: approved songs wait", "/settings#worker"}}, o.Steps[3].Stops...)
	}
}

func (s *Server) overviewPage(csrf string) (Page, error) {
	// A completion during the reads must remain visible to the next poll.
	progress := s.store.JobsProgress()
	p := Page{Title: "Overview", CSRF: csrf, Settings: s.store.Settings(), Input: s.store.InputPath, Output: s.store.OutputPath, JobsProgress: progress, ProviderHolds: s.store.ProviderHolds()}
	o := &p.Overview
	o.Seen, o.Since = seenWork(progress), time.Now().Unix()
	var e error
	if p.Counts, e = s.store.SongCounts(); e != nil {
		return p, e
	}
	p.HasCounts = true
	if _, o.Refused, e = s.store.ScanRefusals(1); e != nil {
		return p, e
	}
	if _, o.Links, e = s.store.ScanLinks(1); e != nil {
		return p, e
	}
	p.publicationBlock(s.store)
	matching, _, e := s.store.AutoMatchPolicy()
	if e != nil {
		return p, e
	}
	o.MatchingOff = !matching
	if p.Counts.Total == 0 && o.Refused == 0 {
		policy, e := s.store.AutomationPolicy()
		o.AutoApproval, o.PolicyUnread = policy.Active(), e != nil
		o.firstUse(p)
		return p, nil
	}
	o.build(p.Counts, p.Settings.Paused, p.PublicationBlock, progress.Scanning)
	o.Held, o.Failed = s.onlySong(p.Counts, "held"), s.onlySong(p.Counts, "failed")
	if staging := s.store.ScanStaging(); staging.Incomplete || !progress.Busy() {
		// Entries of running work are no leftovers.
		o.StagingEntries = staging.Matches + staging.Publication
		p.ScanStaging = staging
	}
	return p, nil
}

func (p *Page) publicationBlock(store *flow.Store) {
	var e error
	if p.PublicationBlock, e = store.PublicationBlock(); e != nil {
		log.Printf("publication check failed: %v", e)
		p.PublicationBlock = &flow.PublicationBlock{Reason: "the saved jobs could not be checked for an interrupted publication"}
	}
}

// onlySong reads the one song in a state, so that the page can say what is
// wrong with it. The song can have another state by now.
func (s *Server) onlySong(counts flow.SongCounts, state string) *jobRow {
	if counts.States[state] != 1 {
		return nil
	}
	j, err := s.store.ListedSong(counts.Newest[state])
	if err != nil || j.State != state || j.CapacityHold || j.Message == "" {
		return nil
	}
	row := compactJob(j, 0)
	return &row
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request, csrf string) {
	// This address showed the list before. A saved link with a filter stays valid.
	query := r.URL.Query()
	for key := range query {
		if key != "notice" {
			http.Redirect(w, r, "/jobs?"+r.URL.RawQuery, http.StatusSeeOther)
			return
		}
	}
	p, e := s.overviewPage(csrf)
	if e != nil {
		p.ScanStaging = s.store.ScanStaging()
		s.jobPageError(w, r, p, "Cannot read jobs.")
		return
	}
	fragment := ""
	if partial(r) {
		fragment = "overview-live"
	}
	p.Notice = query.Get("notice")
	s.render(w, p, http.StatusOK, fragment)
}

// overviewStatus answers the poll from memory. Only finished or new work, or an
// old page, makes the browser load the numbers again.
func (s *Server) overviewStatus(w http.ResponseWriter, r *http.Request, csrf string) {
	query := r.URL.Query()
	since, err := strconv.ParseInt(query.Get("since"), 10, 64)
	seen := query.Get("seen")
	if err != nil || seen == "" || len(seen) > 100 {
		http.Error(w, "Invalid Overview version.", http.StatusBadRequest)
		return
	}
	progress := s.store.JobsProgress()
	p := Page{CSRF: csrf, JobsProgress: progress, Overview: Overview{Seen: seen, Since: since}}
	age := time.Since(time.Unix(since, 0))
	p.RefreshJobs = age >= overviewAge || age >= overviewRest && seenWork(progress) != seen
	s.render(w, p, http.StatusOK, "overview-status")
}

// repair shows the places for rare problems. Nothing here changes by itself.
func (s *Server) repair(w http.ResponseWriter, r *http.Request, csrf string) {
	p := s.repairPage(csrf)
	p.Notice = r.URL.Query().Get("notice")
	s.render(w, p, http.StatusOK, "")
}

func (s *Server) repairPage(csrf string) Page {
	p := Page{Title: "Repair", CSRF: csrf, ScanStaging: s.store.ScanStaging(), ProviderHolds: s.store.ProviderHolds()}
	var e error
	if p.StagedCopies, p.StagedBytes, e = s.store.StagedCopies(); e != nil {
		log.Printf("private copies check failed: %v", e)
		p.StagedUnread = true
	}
	return p
}

// navigationCounts gives the number at Review in the navigation. A page without
// it is still useful, so an unreadable library only removes the number.
func (s *Server) navigationCounts() (flow.SongCounts, bool) {
	total, err := s.store.ReviewTotal()
	if err != nil {
		log.Printf("song count for the navigation failed: %v", err)
	}
	return flow.SongCounts{Review: total}, err == nil
}

// SongsTitle names the list that the filter of Songs selects.
func (p Page) SongsTitle() string {
	f := p.JobFilter
	switch {
	case f.Lyrics:
		return "Songs that can get timed lyrics"
	case f.Reason == flow.ReasonReady:
		return "Songs that are ready to approve"
	case f.Reason == flow.ReasonValue:
		return "Songs that need a value"
	case f.Reason == flow.ReasonDiffers:
		return "Songs with a match that differs from the file"
	case f.Reason == flow.ReasonManual:
		return "Songs to match or check by hand"
	case f.Reason == flow.ReasonStopped:
		return "Songs with a stopped search"
	case f.Reason == flow.ReasonBatch:
		return "Songs saved for the batch selection"
	case f.State == "":
		return "All songs"
	case f.State == flow.StateWork:
		return "Songs in work or queued"
	case f.State == flow.StateSearching:
		return "Songs in search"
	case f.State == "review":
		return "Songs that need your review"
	case f.State == "held":
		return "Songs on hold"
	}
	return stateLabel(f.State) + " songs"
}

// ReasonCount is one link of the reason filter.
type ReasonCount struct {
	Reason, Icon, Text string
	Count              int
}

// ReasonCounts lists the reasons that have songs, and the chosen reason.
func (p Page) ReasonCounts() (list []ReasonCount) {
	for _, reason := range flow.ReviewReasons {
		if n := p.Counts.Reasons[reason]; n > 0 || reason == p.JobFilter.Reason {
			r := reasonStops[reason]
			text := strings.ToUpper(r.many[:1]) + r.many[1:]
			list = append(list, ReasonCount{reason, r.icon, text, n})
		}
	}
	return list
}
