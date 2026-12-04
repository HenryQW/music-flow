package web

import (
	"fmt"

	"github.com/HenryQW/music-flow/internal/flow"
)

// jobRow keeps only Jobs display values and action eligibility. Compute it
// from the complete saved Job; never retain metadata or provider evidence.
type jobRow struct {
	ID                             int64
	Revision                       int
	Source, State, Message, Notice string
	OutputOverride, MatchState     string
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
	Refreshable, LyricPolicy       bool
}

func compactJob(j flow.Job, defaultProfile int) jobRow {
	r := jobRow{
		ID: j.ID, SavedInitial: j.HasSavedInitialReview(), Revision: j.Revision, Source: j.Source, State: j.State, Message: j.Message, Track: track(j),
		ShowMessage:  j.State == "failed" || j.State == "held" || j.State == "active" || j.State == "replaced" || (j.State == "review" && (j.Approved != nil || j.Lookup != nil)),
		Instrumental: j.Instrumental != nil, Pending: j.Pending != nil, CapacityHold: j.CapacityHold,
		Review: j.State == "review", Skip: (j.State == "review" || j.State == "failed") && j.Pending == nil,
		ReturnToReview: j.State == "skipped", Cancel: j.State == "queued" && j.Pending == nil,
		CanRetry: (j.Approved != nil || j.SkippedSourceHash != "") && (j.State == "failed" || j.State == "held"),
		Archive:  j.State == "held" && j.Pending != nil, CheckOutputs: j.State == "held" && j.Pending == nil,
		EditFieldPolicies: j.Approved != nil && canEditFieldPolicies(j),
		Rebuild:           j.State == "published", InstrumentalAction: j.State == "published" && j.Pending == nil,
		Lyrics:       j.State == "published" && j.Pending == nil && j.Instrumental == nil,
		CorrectTrack: j.CanCorrectTrack() == nil, Verifiable: j.Verifiable(), Refreshable: j.Refreshable() || j.PublishedCoverArtRefreshable(), LyricPolicy: j.LyricPolicyConflict() != "",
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
