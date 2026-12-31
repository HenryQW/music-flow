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
	SavedInitial                   bool
	Track                          Track
	HasRelease                     bool
	ReleaseID                      int64
	ShowMessage, Instrumental      bool
	Unverified, MissingOptional    []string
	Owned                          []string
	Pending, CapacityHold          bool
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
		Instrumental: j.Instrumental != nil, Pending: j.Pending != nil, CapacityHold: j.CapacityHold,
		Review: j.State == "review", Skip: (j.State == "review" || j.State == "failed") && j.Pending == nil,
		ReturnToReview: j.State == "skipped", Cancel: j.State == "queued" && j.Pending == nil,
		CanRetry: (j.Approved != nil || j.SkippedSourceHash != "") && (j.State == "failed" || j.State == "held"),
		Archive:  j.State == "held" && j.Pending != nil, CheckOutputs: j.State == "held" && j.Pending == nil,
		EditFieldPolicies: j.Approved != nil && canEditFieldPolicies(j),
		Rebuild:           j.State == "published", InstrumentalAction: j.State == "published" && j.Pending == nil,
		Lyrics:       j.State == "published" && j.Pending == nil && j.Instrumental == nil,
		CorrectTrack: j.CanCorrectTrack() == nil, Verifiable: j.Verifiable(), Refreshable: j.Refreshable() || j.PublishedCoverArtRefreshable(), LyricPolicy: j.LyricPolicyConflict() != "",
		TimedLyrics: j.TimedLyricsPossible(),
	}
	if r.Review {
		r.Message = j.ReviewMessage(true)
		r.ShowMessage = r.Message != ""
	}
	if j.CapacityHold && j.Source == "" {
		r.Track.Title = fmt.Sprintf("Saved job %d", j.ID)
	}
	if j.CapacityHold {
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
