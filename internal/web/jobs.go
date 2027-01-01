package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

// jobRow keeps only Jobs display values and action eligibility. Compute it
// from the complete saved Job; never retain metadata or provider evidence.
type jobRow struct {
	ID                             int64
	Revision                       int
	Source, State, Message, Notice string // State can be flow.StateSearching.
	OutputOverride, MatchState     string
	Reason                         string // why the song waits, see flow.ReviewReasons
	MatchDiffers                   string
	SearchCandidates               []string
	Choice                         flow.ReviewChoice
	Missing                        []string // the keys of the values that a person must enter
	SavedInitial                   bool
	Track                          Track
	HasRelease                     bool
	ReleaseID                      int64
	ShowMessage, Instrumental      bool
	Unverified, MissingOptional    []string
	Owned                          []string
	Pending, CapacityHold, Damaged bool
	Retry                          *flow.PublicationRetry
	Review, Skip, ReturnToReview   bool
	Cancel, CanRetry, Archive      bool
	CheckOutputs, Rebuild          bool
	InstrumentalAction, Lyrics     bool
	CorrectTrack, Verifiable       bool
	EditFieldPolicies              bool
	TimedLyrics                    bool // the approved plain lyrics have time codes
	Refreshable, LyricPolicy       bool
}

func compactJob(j flow.Job, defaultProfile int) jobRow {
	r := jobRow{
		ID: j.ID, SavedInitial: j.HasSavedInitialReview(), Revision: j.Revision, Source: j.Source, State: j.State, Message: j.Message, Track: track(j),
		ShowMessage:  j.State == "failed" || j.State == "held" || j.State == "active" || j.State == "replaced",
		Instrumental: j.Instrumental != nil, Pending: j.Pending != nil, CapacityHold: j.CapacityHold, Damaged: j.Damaged,
		Review: j.State == "review", Skip: (j.State == "review" || j.State == "failed") && j.Pending == nil,
		ReturnToReview: j.State == "skipped", Cancel: j.State == "queued" && j.Pending == nil,
		CanRetry: (j.Approved != nil || j.SkippedSourceHash != "") && (j.State == "failed" || j.State == "held"),
		Archive:  j.State == "held" && j.Pending != nil, CheckOutputs: j.State == "held" && j.Pending == nil,
		EditFieldPolicies: j.Approved != nil && canEditFieldPolicies(j),
		Rebuild:           j.State == "published", InstrumentalAction: j.State == "published" && j.Pending == nil,
		Lyrics:       j.State == "published" && j.Pending == nil && j.Instrumental == nil,
		CorrectTrack: j.CanCorrectTrack() == nil, Verifiable: j.Verifiable(), Refreshable: j.Refreshable() || j.PublishedCoverArtRefreshable(), LyricPolicy: j.LyricPolicyConflict() != "",
		TimedLyrics: j.TimedLyricsPossible(), SearchCandidates: j.SearchCandidates,
	}
	if j.State == "review" {
		r.Choice, r.Missing = j.ReviewChoice(), j.MissingValues()
	}
	if r.Review {
		r.Message = j.ReviewMessage(true)
		r.ShowMessage = r.Message != ""
	}
	if (j.CapacityHold || j.Damaged) && j.Source == "" {
		r.Track.Title = fmt.Sprintf("Saved job %d", j.ID)
	}
	if j.CapacityHold || j.Damaged {
		// The saved job can still be active or queued. Do not offer ordinary
		// held-job actions against this display-only state.
		r.Review, r.Skip, r.ReturnToReview, r.Cancel = false, false, false, false
		r.CanRetry, r.Archive, r.CheckOutputs, r.Rebuild = false, false, false, false
		r.InstrumentalAction, r.Lyrics, r.CorrectTrack, r.Verifiable, r.Refreshable, r.LyricPolicy = false, false, false, false, false, false
	}
	if j.Release != nil {
		r.HasRelease, r.ReleaseID = true, j.Release.ID
	}
	if j.Approved != nil {
		if j.State == "queued" && j.Profile != defaultProfile && !j.CapacityHold {
			r.OutputOverride = profileSummary(j.Profile)
		}
		r.Unverified = j.Approved.Unverified()
		if j.State == "published" {
			r.MissingOptional = j.Approved.MissingOptionalFields()
		}
	}
	for _, f := range j.Owned {
		r.Owned = append(r.Owned, f.Path)
	}
	if j.Retry != nil {
		retry := *j.Retry
		r.Retry = &retry
	}
	return r
}

// songView is a row of Songs with the parts of the page that its forms need.
type songView struct {
	jobRow
	CSRF      string
	JobCursor int64
	JobFilter flow.JobFilter
	Next      *songAction  // the one action that stands open in the row
	More      []songAction // the others, behind Details and actions
}

type songAction struct {
	jobRow
	CSRF      string
	JobCursor int64
	JobFilter flow.JobFilter
	Action    string
}

func newSongView(p Page, r jobRow) songView {
	v := songView{jobRow: r, CSRF: p.CSRF, JobCursor: p.JobCursor, JobFilter: p.JobFilter}
	next := r.next()
	for _, a := range r.actions() {
		action := songAction{r, p.CSRF, p.JobCursor, p.JobFilter, a}
		if a == next {
			v.Next = &action
		} else {
			v.More = append(v.More, action)
		}
	}
	return v
}

// actions lists each action that this song has now. The page offers no other one.
func (r jobRow) actions() (list []string) {
	for _, a := range []struct {
		name string
		ok   bool
	}{
		{"capacity-hold", r.CapacityHold}, {"lyric-policy", r.LyricPolicy}, {"outputs", r.CheckOutputs}, {"retry", r.CanRetry}, {"archive", r.Archive},
		{"select-batch", r.Review && r.SavedInitial}, {"review", r.Review}, {"return", r.ReturnToReview}, {"cancel", r.Cancel},
		{"timed-lyrics", r.TimedLyrics}, {"lyrics", r.Lyrics && !r.TimedLyrics}, {"metadata", r.EditFieldPolicies}, {"correct", r.CorrectTrack},
		{"refresh", r.Refreshable}, {"identifiers", r.Verifiable}, {"instrumental", r.InstrumentalAction}, {"history", !r.Damaged}, {"rebuild", r.Rebuild}, {"skip", r.Skip},
	} {
		if a.ok {
			list = append(list, a.name)
		}
	}
	return list
}

// next is the first action that takes the song further, or empty when the song
// needs no person. It never is a decision that the row cannot explain, such as
// Skip, and it never approves.
func (r jobRow) next() string {
	if r.State == flow.StateSearching {
		return ""
	}
	for _, a := range r.actions() {
		switch a {
		case "capacity-hold", "lyric-policy", "outputs", "retry", "select-batch", "review", "return", "cancel", "timed-lyrics":
			return a
		}
	}
	return ""
}

// Step is the place on the path, as on the Overview, or 0 for a song that left it.
func (r jobRow) Step() int {
	return map[string]int{flow.StateSearching: 2, "review": 3, "active": 4, "queued": 4, "failed": 4, "published": 5, "held": 5}[r.State]
}

func (r jobRow) StepName() string {
	return [...]string{"", "Find", "Match", "Review", "Convert and check", "Publish"}[r.Step()]
}

// Dots draws the five steps: the ones behind the song, its place, and the rest.
func (r jobRow) Dots() (dots [5]string) {
	for i := range dots {
		if at := r.Step(); i+1 < at {
			dots[i] = "past"
		} else if i+1 == at {
			dots[i] = "here"
		}
	}
	return dots
}

// Open says what the page of the song asks for, and names the part of the page that
// opens. It follows the sentence of Why.
func (r jobRow) Open() opens {
	waits, _ := r.candidates().headline()
	switch {
	case r.SavedInitial:
		return opens{"Review individually", ""}
	case r.Reason == flow.ReasonDiffers:
		return opens{"Check the difference", "auto-match-outcome"}
	case r.Reason == flow.ReasonValue && len(r.Missing) == 1:
		return opens{"Enter the value", "field-" + r.Missing[0]}
	case r.Reason == flow.ReasonValue && len(r.Missing) > 1:
		return opens{"Enter the values", "field-" + r.Missing[0]}
	case r.Reason == flow.ReasonStopped, r.MatchState == "interrupted":
		return opens{"Check the stopped search", "auto-match-outcome"}
	case waits == "chosen":
		return opens{"Check your choice", "auto-match-outcome"}
	case waits == "choose":
		return opens{"Choose a match", "match"}
	case waits == "none":
		return opens{"Match by hand", "match"}
	case r.MatchState == "pending", r.MatchState == "retry":
		return opens{"View matching progress", ""}
	case r.pointOpen():
		return opens{"Check the open point", "approval"}
	case r.MatchState == "matched", r.MatchState == "kept", r.MatchState == "changed":
		return opens{"Review", "auto-match-outcome"}
	}
	return opens{"Review", ""}
}

// agrees reports a match without a difference.
func (r jobRow) agrees() bool {
	return (r.MatchState == "matched" || r.MatchState == "kept") && r.Reason != flow.ReasonDiffers
}

// pointOpen reports that only a point beside Approve keeps the song from ready.
func (r jobRow) pointOpen() bool {
	waits, _ := r.candidates().headline()
	return r.agrees() && r.Reason == flow.ReasonManual && waits == ""
}

// opens is a link to the page of a song: what to do there, and at which part.
type opens struct{ Do, Part string }

// Why says in one sentence why the song is where it is. A saved message stands
// after it, so a state that always has one needs no sentence here.
func (r jobRow) Why() string {
	switch r.State {
	case flow.StateSearching:
		return "The app looks for the data of this song. It comes to Review when the search ends."
	case "queued":
		switch {
		case r.Cancel:
			return "Approved. It waits for the worker. Cancel moves it to Skipped."
		default:
			return "Approved. It waits for the worker."
		}
	case "published":
		if r.TimedLyrics {
			return "In your library. Timed lyrics are possible: the approved text has time codes, but it was published as plain text."
		}
		return "In your library."
	case "failed":
		if !r.CanRetry && !r.Pending {
			return "It has no saved approval to use again. Retry all failed songs sends it back to review."
		}
	case "skipped":
		return "Left out until you return it to review or its source file changes."
	case "review":
		switch {
		case r.Reason == flow.ReasonDiffers:
			return "The match differs from the file. Compare the values before you approve."
		case r.Reason == flow.ReasonStopped:
			return "The search stopped without an answer. Check the source or provider first, then search again."
		case r.Reason == flow.ReasonBatch:
			return "Its review is saved for the batch selection."
		case r.MatchState == "refused":
			return "You refused the match."
		case r.MatchState == "changed":
			return "The match is for earlier file content. Automatic matching is off."
		}
		agrees := ""
		switch {
		case r.agrees() && r.MatchState == "kept":
			agrees = "An earlier match agrees with the file. No new search has replaced it yet."
		case r.agrees():
			agrees = "The match agrees with the file."
		}
		switch state, headline := r.candidates().headline(); {
		case state == "chosen":
			return headline
		case state == "choose":
			return strings.TrimSpace(agrees + " " + headline)
		case state == "none":
			return headline + ". Match it by hand."
		case r.Reason == flow.ReasonValue && len(r.Missing) > 0:
			labels := make([]string, len(r.Missing))
			for i, key := range r.Missing {
				labels[i] = fieldText[key][0]
			}
			return agrees + " " + missingWords(labels) + "."
		case r.pointOpen():
			return agrees + " A point is open. Check it before you approve."
		case agrees != "":
			return agrees + " It waits for your approval."
		case r.ShowMessage: // the saved message says what to check
			return ""
		}
		return "This song needs a match or a check by hand."
	}
	return ""
}

// FailedOnPage reports that the notice about failed songs stands at their rows.
func (p Page) FailedOnPage() bool {
	return slices.ContainsFunc(p.JobRows, func(r jobRow) bool { return r.State == "failed" })
}

// ProblemListed reports that the list of refused files on this page already has
// the latest problem of the scan. The status then does not say it again.
func (p Page) ProblemListed() bool {
	return p.JobFilter.State == "" && !p.JobFilter.Lyrics && slices.ContainsFunc(p.Refusals, func(r flow.ScanRefusal) bool {
		return p.JobsProgress.Discovery.Problem == fmt.Sprintf("%q: %s", r.Path, r.Reason)
	})
}

func jobFilter(query url.Values) (flow.JobFilter, error) {
	f := flow.JobFilter{State: query.Get("state"), Reason: query.Get("reason"), Text: strings.TrimSpace(query.Get("q")), Lyrics: query.Get("lyrics") == "timed"}
	if len(query["state"]) > 1 || len(query["reason"]) > 1 || len(query["q"]) > 1 || len(query["lyrics"]) > 1 || query.Get("lyrics") != "" && !f.Lyrics || f.State != "" && f.State != flow.StateWork && !slices.Contains(stateOrder, f.State) ||
		f.Reason != "" && (f.State != "review" || !slices.Contains(flow.ReviewReasons, f.Reason)) {
		return flow.JobFilter{}, errors.New("Invalid Songs filter.")
	}
	if len(f.Text) > 256 || !utf8.ValidString(f.Text) {
		return flow.JobFilter{}, errors.New("The search text is too long or is not valid text.")
	}
	return f, nil
}

// FilterQuery keeps the filter of this page in the address of another page.
func (p Page) FilterQuery() template.URL {
	query := ""
	if p.JobFilter.State != "" {
		query += "&state=" + url.QueryEscape(p.JobFilter.State)
	}
	if p.JobFilter.Reason != "" {
		query += "&reason=" + url.QueryEscape(p.JobFilter.Reason)
	}
	if p.JobFilter.Text != "" {
		query += "&q=" + url.QueryEscape(p.JobFilter.Text)
	}
	if p.JobFilter.Lyrics {
		query += "&lyrics=timed"
	}
	return template.URL(query)
}

// WithoutText is this page without the search text.
func (p Page) WithoutText() Page {
	p.JobFilter = p.JobFilter.WithoutText()
	return p
}

// StateCount is one link of the state filter.
type StateCount struct {
	State string
	Count int
}

// StateCounts lists the states that have tracks, and the chosen state.
func (p Page) StateCounts() (list []StateCount) {
	for _, state := range stateOrder {
		if n := p.Counts.States[state]; n > 0 || state == p.JobFilter.State {
			list = append(list, StateCount{state, n})
		}
	}
	return list
}

// lyricFileName is the name of the timed lyric file that belongs to a source.
func lyricFileName(source string) string {
	name := path.Base(source)
	return strings.TrimSuffix(name, path.Ext(name)) + ".lrc"
}

// fileSize is a size for a person, such as "38.2 MiB".
func fileSize(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KiB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}
