package flow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const titlePriorityRefresh = "Title priority"

// approvedITunesTitle uses a reviewed title identity, never Selected or drafts.
// Older evidence can belong to a confirmed same-identity source replacement.
func (j Job) approvedITunesTitle() (*ITunesTitleChoice, error) {
	c := j.ITunesTitle
	if j.FieldSources["TITLE"] == "iTunes" {
		if c == nil || c.Selection.Title != j.Approved.Value("TITLE") {
			return nil, errors.New("the current iTunes title has no consistent reviewed title decision")
		}
	} else {
		c = nil
		if r := j.TitleResolution; r != nil {
			for _, o := range r.Outcomes {
				if o.Source != "iTunes" {
					continue
				}
				if c != nil || o.Eligibility != "eligible" || o.Attempt != "succeeded" || o.Reason != "" || o.Failure != "" || o.ITunes == nil {
					return nil, errors.New("the approved iTunes title outcome is missing, ambiguous or ineligible")
				}
				c = o.ITunes
			}
		}
	}
	if c == nil || c.At.IsZero() || strings.TrimSpace(c.Note) == "" || len(c.Note) > 2000 || c.Selection.SourceHash == "" {
		return nil, errors.New("no complete, separately reviewed iTunes title identity is saved")
	}
	check := j
	check.SourceHash, check.Proposed = c.Selection.SourceHash, *j.Approved
	// Include known contradictions from the current source as well as the
	// original evidence version. Raw tags never supply lookup authority.
	if e := j.MusicBrainz; e != nil && e.SourceHash == j.SourceHash {
		copy := *e
		copy.SourceHash = check.SourceHash
		check.MusicBrainz = &copy
	}
	if e := j.AcoustID; e != nil && e.SourceHash == j.SourceHash {
		copy := *e
		copy.SourceHash = check.SourceHash
		check.AcoustID = &copy
	}
	if problem := check.itunesTitleProblem(&c.Selection, j.Approved.Value); problem != "" {
		return nil, errors.New(problem)
	}
	return c, nil
}

// publishedTitleIdentity adds the title refresh's metadata requirement without
// changing relationship or layout lookup contracts.
func (j Job) publishedTitleIdentity() (*PublishedRelationshipAuthority, error) {
	a, err := j.PublishedRelationshipIdentity()
	if err != nil {
		return nil, err
	}
	if a.Accepted != nil {
		if err := j.Approved.Validate(); err != nil {
			return nil, fmt.Errorf("accepted title lookup needs valid approved metadata: %w", err)
		}
	}
	return a, nil
}

// titleRefreshSources records identity eligibility separately from requests.
func (j Job) titleRefreshSources(order []string) *TitleResolution {
	r := &TitleResolution{Order: slices.Clone(order), Provider: "saved", Value: j.Approved.Value("TITLE")}
	for _, source := range order {
		o := TitleOutcome{Source: source, Attempt: "unqueried", Eligibility: "ineligible", Reason: "not connected for title refresh"}
		var err error
		switch source {
		case "iTunes":
			o.ITunes, err = j.approvedITunesTitle()
		case "MusicBrainz":
			var authority *PublishedRelationshipAuthority
			authority, err = j.publishedTitleIdentity()
			if err == nil {
				o.MusicBrainz, o.Authority = authority.Legacy, authority.Token
			}
		default:
			r.Outcomes = append(r.Outcomes, o)
			continue
		}
		if err != nil {
			o.Reason = err.Error()
		} else {
			o.Eligibility, o.Reason = "eligible", "not queried"
		}
		r.Outcomes = append(r.Outcomes, o)
	}
	return r
}

func (j Job) CanPriorityTitleRefresh() error {
	if err := j.canRefreshPublished(); err != nil {
		return err
	}
	if j.FieldSources["TITLE"] == "manual" {
		return errors.New("manual titles are preserved and cannot use title refresh")
	}
	if strings.TrimSpace(j.ApprovalNote) == "" {
		return errors.New("the current source needs explicit written identity approval")
	}
	var problems []string
	for _, o := range j.titleRefreshSources([]string{"iTunes", "MusicBrainz"}).Outcomes {
		if o.Eligibility == "eligible" {
			return nil
		}
		problems = append(problems, o.Source+": "+o.Reason)
	}
	return errors.New("title refresh needs a separately reviewed saved title identity or an accepted recording identity for this exact source; candidates and drafts give no authority. " + strings.Join(problems, "; "))
}

func (j Job) PriorityTitleRefreshable() bool { return j.CanPriorityTitleRefresh() == nil }

// providerRequestCheck runs after provider pacing, including before a retry.
// The callback is local to this request and never changes a shared client.
type providerRequestCheckKey struct{}

func checkProviderRequest(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if check, ok := ctx.Value(providerRequestCheckKey{}).(func() error); ok {
		if err := check(); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// lockProviderRequest keeps rate waits, final checks and request completion in
// one dispatch section. A queued request can still stop at its own deadline.
func lockProviderRequest(ctx context.Context, dispatch chan struct{}) (func(), error) {
	select {
	case dispatch <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-dispatch
			return nil, err
		}
		return func() { <-dispatch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Store) checkRefreshOrder(j Job) error {
	if j.Refresh == nil || j.Refresh.Resolution == nil || !slices.Equal(j.Refresh.Resolution.Order, s.settings.Priority) {
		return errors.New("source order changed; request a new title refresh preview")
	}
	return nil
}

// checkPriorityTitleAuthority binds the exact permission used at admission,
// including original accepted notes and consent times, not just its tuple.
func (j Job) checkPriorityTitleAuthority() error {
	if j.Refresh == nil || j.Refresh.Resolution == nil {
		return errors.New("request a new title priority preview")
	}
	for _, o := range j.Refresh.Resolution.Outcomes {
		if o.Source != "MusicBrainz" || o.Authority == "" {
			continue
		}
		a, err := j.publishedTitleIdentity()
		if err != nil {
			return err
		}
		if a.Token != o.Authority {
			return errors.New("the exact title lookup authority changed; request a new preview")
		}
	}
	return nil
}

// PreviewPriorityTitleRefresh stops at the first eligible returned title, even
// when its text is unchanged. A failed higher source stays visible on fallback.
func (s *Store) PreviewPriorityTitleRefresh(ctx context.Context, id int64, rev int, order string) error {
	j, err := s.beginRefreshOrder(id, rev, titlePriorityRefresh, order)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
		return s.recheckRefresh(id, j.Revision, titlePriorityRefresh)
	})
	done, err := s.metadataJob(ctx)
	if err != nil {
		return err
	}
	defer done()
	r := j.Refresh
	for i := range r.Resolution.Outcomes {
		o := &r.Resolution.Outcomes[i]
		if o.Eligibility != "eligible" {
			continue
		}
		if r.Resolution.Provider != "saved" {
			o.Reason = "not needed after a higher-priority eligible title"
			continue
		}
		if err = s.recheckRefresh(id, j.Revision, titlePriorityRefresh); err != nil {
			return err
		}
		o.Attempt, o.Reason = "succeeded", ""
		var problem string
		switch o.Source {
		case "MusicBrainz":
			authority, e := j.publishedTitleIdentity()
			if e != nil {
				return e
			}
			var release mbRelease
			var layout ReleaseLayout
			if authority.Accepted != nil {
				release, layout, err = s.MusicBrainz.releaseLayout(ctx, authority.IDs.Release)
			} else {
				release, err = s.MusicBrainz.Release(ctx, authority.IDs.Release, true)
			}
			if err == nil {
				found := evidence(release, authority.IDs)
				found.Number, found.SourceHash, found.At, found.Fresh = r.Number, j.SourceHash, time.Now().UTC(), true
				problem = authority.checkFresh(j, release, layout, found)
				if problem == "" {
					problem = found.titleProblem(j.Approved.Value, j.Duration)
				}
				if problem == "" {
					r.Title, r.Resolution.Provider, r.Resolution.Value = &found, o.Source, found.TrackTitle
				}
			}
		case "iTunes":
			saved := o.ITunes.Selection
			var release Release
			release, err = s.Catalogue.Album(ctx, saved.Store, saved.CollectionID, true)
			if err == nil {
				var found Selection
				found, err = confirm(saved.Candidate, release)
				if err == nil {
					found.SourceHash, found.At = j.SourceHash, time.Now().UTC()
					check := j
					check.Proposed = *j.Approved
					problem = check.itunesTitleProblem(&found, j.Approved.Value)
					if found.Disc != saved.Disc || found.Discs != saved.Discs || found.Track != saved.Track || found.Tracks != saved.Tracks {
						problem = "iTunes positions or totals changed from the accepted identity"
					}
					if problem == "" {
						r.Fetched, r.Resolution.Provider, r.Resolution.Value = &found, o.Source, found.Title
					}
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if e := s.recheckRefresh(id, j.Revision, titlePriorityRefresh); e != nil {
			return e
		}
		var provider *ProviderError
		var mismatch *releaseIdentityMismatch
		var invalid *releaseLayoutResponseError
		if errors.As(err, &mismatch) {
			o.Eligibility, o.Reason = "ineligible", mismatch.Message
		} else if errors.As(err, &provider) {
			o.Attempt, o.Eligibility, o.Failure = "failed", "ineligible", provider.Message
		} else if errors.As(err, &invalid) {
			o.Attempt, o.Eligibility, o.Failure = "failed", "ineligible", invalid.Error()
		} else if err != nil {
			return err
		} else if problem != "" {
			o.Eligibility, o.Reason = "ineligible", problem
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRefresh(&current, j.Revision, titlePriorityRefresh); err != nil {
		return err
	}
	if err = s.checkRefreshOrder(current); err != nil {
		return err
	}
	if err = current.checkPriorityTitleAuthority(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.Failure, r.At, r.Revision = "", time.Now().UTC(), current.Revision+1
	current.Refresh = r
	current.Message = fmt.Sprintf("Title priority refresh %d completed. Source attempts are saved separately. Approval and files are unchanged.", r.Number)
	if current.AcceptedRecordingIdentity != nil {
		if err = checkRecordingObservationSize(current); err != nil {
			return err
		}
	}
	return s.save(&current)
}

// priorityRefreshProblem repeats the selected identity checks at application.
func (j Job) priorityRefreshProblem() string {
	if err := j.CanPriorityTitleRefresh(); err != nil {
		return err.Error()
	}
	r := j.Refresh
	if r == nil || r.Resolution == nil {
		return "request a completed title priority preview"
	}
	if err := j.checkPriorityTitleAuthority(); err != nil {
		return err.Error()
	}
	switch r.Resolution.Provider {
	case "saved":
		return ""
	case "MusicBrainz":
		identity, err := j.publishedTitleIdentity()
		if err != nil {
			return err.Error()
		}
		if r.Title == nil || r.Resolution.Value != r.Title.TrackTitle {
			return "the MusicBrainz preview has no exact title"
		}
		// Older legacy previews lack an authority reference. They remain valid
		// only through separately reviewed title authority, never identity alone.
		bound := false
		for _, o := range r.Resolution.Outcomes {
			bound = bound || o.Source == "MusicBrainz" && o.Authority == identity.Token
		}
		if !bound && (identity.Legacy == nil || identity.Accepted != nil) {
			return "request a fresh preview bound to the exact accepted title lookup authority"
		}
		if problem := r.Title.titleProblem(j.Approved.Value, j.Duration); problem != "" {
			return problem
		}
		return identity.previewProblem(j, *r.Title)
	case "iTunes":
		identity, err := j.approvedITunesTitle()
		if err != nil {
			return err.Error()
		}
		saved, found := identity.Selection, r.Fetched
		if found == nil || found.Store != saved.Store || found.CollectionID != saved.CollectionID || found.TrackID != saved.TrackID ||
			found.Disc != saved.Disc || found.Discs != saved.Discs || found.Track != saved.Track || found.Tracks != saved.Tracks || r.Resolution.Value != found.Title {
			return "the iTunes preview differs from the accepted identity or title"
		}
		j.Proposed = *j.Approved
		return j.itunesTitleProblem(found, j.Approved.Value)
	}
	return "the title preview has no supported source"
}

func (s *Store) ApplyPriorityTitleRefresh(id int64, rev, number int, keys []string, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm that documented original credits agree with each chosen value before applying it")
	}
	return s.applyRefresh(id, rev, number, keys, note, titlePriorityRefresh)
}
