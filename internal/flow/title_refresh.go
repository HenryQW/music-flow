package flow

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// refreshIdentityProblem compares the returned exact tuple and all accepted totals,
// including totals absent from the approved tags but present in the evidence.
func (j Job) refreshIdentityProblem(e, saved Evidence) string {
	if e.Identifiers != saved.Identifiers || e.At.IsZero() || e.SourceHash != j.SourceHash || e.Failure != "" {
		return "the refreshed title does not describe the saved identity and current source"
	}
	if problem := e.titleProblem(j.Approved.Value, j.Duration); problem != "" {
		return problem
	}
	if e.Disc != saved.Disc || e.Media != saved.Media || e.Track != saved.Track || e.Tracks != saved.Tracks {
		return "the release now has different accepted disc or track positions or totals"
	}
	return ""
}

// PreviewTitleRefresh bypasses the cache for the accepted release, never source
// tags or an iTunes candidate. It uses the shared metadata job and paced client.
func (s *Store) PreviewTitleRefresh(ctx context.Context, id int64, rev int) error {
	j, err := s.beginRefresh(id, rev, "MusicBrainz")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	done, err := s.metadataJob(ctx)
	var release mbRelease
	if err == nil {
		defer done()
		if err = s.recheckRefresh(id, j.Revision, "MusicBrainz"); err != nil {
			return err
		}
		release, err = s.MusicBrainz.Release(ctx, j.Title.Evidence.Release, true)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.get(id)
	if e != nil {
		return e
	}
	if current.Revision != j.Revision {
		return errors.New("the track changed during the refresh, so its result was discarded; reload and try again")
	}
	j = current
	r := j.Refresh
	if e = s.checkPublished(&j); e != nil {
		// checkPublished can save a hold. Save the non-actionable result too.
		r.Failure = "Files changed during the MusicBrainz refresh; its result was discarded."
		j.Message = r.Failure + " " + e.Error()
		if saveErr := s.save(&j); saveErr != nil {
			return saveErr
		}
		return e
	}
	r.At = time.Now().UTC()
	how := fmt.Sprintf("Metadata refresh %d from MusicBrainz release %s, release track %s, recording %s, cache bypassed", r.Number, j.Title.Evidence.Release, j.Title.Evidence.ReleaseTrack, j.Title.Evidence.Recording)
	var provider *ProviderError
	var mismatch *releaseIdentityMismatch
	switch {
	case errors.As(err, &mismatch):
		r.Conflict = how + ": " + mismatch.Message + " No title is offered."
		err = nil
	case errors.As(err, &provider):
		r.Failure = how + " failed: " + provider.Message
	case err != nil:
		r.Failure = how + " failed; no title is offered. Preview again."
	default:
		found := evidence(release, j.Title.Evidence.Identifiers)
		found.Number, found.SourceHash, found.At, found.Fresh = r.Number, j.SourceHash, r.At, true
		r.Failure = ""
		if problem := j.refreshIdentityProblem(found, j.Title.Evidence); problem != "" {
			r.Conflict = how + ": " + problem + ". No title is offered."
		} else {
			r.Title = &found
		}
	}
	j.Message = how + ": " + j.RefreshStatus() + ". Approval and files are unchanged."
	if r.Failure != "" || r.Conflict != "" {
		j.Message = r.Failure + r.Conflict + " Approval and files are unchanged."
	}
	r.Revision = j.Revision + 1
	if e = s.save(&j); e != nil {
		return e
	}
	if err != nil && provider == nil {
		return err
	}
	return nil
}
