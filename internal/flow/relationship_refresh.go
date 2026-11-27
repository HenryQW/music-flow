package flow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// RoleChoice keeps the exact preview and the independent selected role decision.
// Unselected roles in Evidence are context, not approved credits.
type RoleChoice struct {
	Evidence RelationshipEvidence
	Note     string
	At       time.Time
}

// WorkChoice records a work-text decision independently of artist roles.
// Other fields in Evidence are context, not approved values or identifiers.
type WorkChoice struct {
	Evidence RelationshipEvidence
	Note     string
	At       time.Time
}

// checkedWork derives the offered value from the retained raw relationship.
// Legacy summaries remain visible even when they cannot authorize a new choice.
func (e RelationshipEvidence) checkedWork() WorkEvidence {
	w := workEvidence(e.Works)
	if w != e.Work {
		return WorkEvidence{Status: "conflict", Reason: "Saved work evidence differs from its direct relationship."}
	}
	return w
}

// RelationshipIdentity resolves only approved, separately reviewed evidence.
// A broken winning title cannot fall back to a different saved outcome.
func (j Job) RelationshipIdentity() (*TitleChoice, error) {
	if err := j.canRefreshPublished(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(j.ApprovalNote) == "" {
		return nil, errors.New("the current source needs explicit written identity approval")
	}
	if j.Title != nil && j.Title.Origin == recordingDraftTitleOrigin {
		return nil, errors.New("conditional saved-inspection titles do not authorize shared title-identity consumers; use the exact-source published identity action")
	}
	if err := j.checkAcceptedTitleReference(j.Title); err != nil {
		return nil, err
	}
	retained := j.Title != nil && j.Title.Authority != ""
	var choice *TitleChoice
	if j.FieldSources["TITLE"] == "MusicBrainz" {
		if err := j.CanTitleRefresh(); err != nil {
			return nil, err
		}
		choice = j.Title
	} else {
		r := j.TitleResolution
		source := j.FieldSources["TITLE"]
		if (source != "iTunes" && source != "manual") || r == nil {
			return nil, errors.New("relationship refresh needs an approved title resolution with a separately reviewed MusicBrainz identity")
		}
		// The resolution is historical. A later title refresh or manual edit
		// can change its winning text without changing the approved identity.
		for _, outcome := range r.Outcomes {
			if outcome.Source != "MusicBrainz" {
				continue
			}
			// An unreviewed first-approval outcome is not title authority. A
			// later independently approved title can supply it without rewriting
			// that historical resolution. Broken reviewed outcomes still refuse.
			if retained && outcome.MusicBrainz == nil && outcome.Eligibility != "eligible" && outcome.Attempt != "succeeded" {
				continue
			}
			if choice != nil || outcome.Eligibility != "eligible" || outcome.Attempt != "succeeded" || outcome.Reason != "" || outcome.Failure != "" || outcome.MusicBrainz == nil {
				return nil, errors.New("the approved MusicBrainz outcome is missing, ambiguous or ineligible")
			}
			choice = outcome.MusicBrainz
		}
	}
	if choice == nil && retained {
		choice = j.Title
	}
	if retained && choice != nil && (choice.Evidence.Identifiers != j.Title.Evidence.Identifiers || choice.Evidence.Disc != j.Title.Evidence.Disc || choice.Evidence.Media != j.Title.Evidence.Media || choice.Evidence.Track != j.Title.Evidence.Track || choice.Evidence.Tracks != j.Title.Evidence.Tracks) {
		return nil, errors.New("the retained title identity conflicts with the historical MusicBrainz outcome")
	}
	if err := j.checkAcceptedTitleReference(choice); err != nil {
		return nil, err
	}
	if choice == nil || choice.At.IsZero() || strings.TrimSpace(choice.Note) == "" || len(choice.Note) > 2000 {
		return nil, errors.New("the approved MusicBrainz identity needs its complete written title decision and consent time")
	}
	e := choice.Evidence
	if e.At.IsZero() || e.SourceHash == "" || e.Failure != "" || e.Problem != "" ||
		!mbid.MatchString(e.Release) || !mbid.MatchString(e.ReleaseTrack) || !mbid.MatchString(e.Recording) ||
		e.Disc < 1 || e.Media < e.Disc || e.Track < 1 || e.Tracks < e.Track {
		return nil, errors.New("the approved MusicBrainz relationship identity is incomplete or inconsistent")
	}
	if problem := e.titleProblem(j.Approved.Value, j.Duration); problem != "" {
		return nil, errors.New("the approved MusicBrainz relationship identity conflicts with the approval: " + problem)
	}
	// Saved tags and optional checks can contradict this decision, but can
	// never supply missing authority. Do not use a new source's raw tags.
	for _, field := range []struct{ key, value string }{
		{"MUSICBRAINZ_ALBUMID", e.Release}, {"MUSICBRAINZ_RELEASETRACKID", e.ReleaseTrack}, {"MUSICBRAINZ_TRACKID", e.Recording},
	} {
		f, _ := identifierFamily(field.key)
		for key, values := range j.Approved.Tags {
			family, _ := identifierFamily(key)
			if family.group == f.group && len(values) > 0 && !f.same(values, []string{field.value}) {
				return nil, errors.New("the approved identifier conflicts with the relationship identity: " + key)
			}
		}
	}
	if other := j.MusicBrainz; other != nil && !other.At.IsZero() && (other.SourceHash == j.SourceHash || other.SourceHash == e.SourceHash) {
		if other.Identifiers != e.Identifiers || conflicts(other.Checks(j.Approved.Value, j.Duration)) != 0 ||
			(other.Media > 0 && other.Media != e.Media) || (other.Tracks > 0 && other.Tracks != e.Tracks) {
			return nil, errors.New("saved MusicBrainz evidence conflicts with the relationship identity")
		}
	}
	if f := j.AcoustID; f != nil && !f.At.IsZero() && (f.SourceHash == j.SourceHash || f.SourceHash == e.SourceHash) {
		if ids := f.Recordings(); len(ids) > 0 && !slices.Contains(ids, e.Recording) {
			return nil, errors.New("saved fingerprint evidence conflicts with the relationship recording")
		}
	}
	return choice, nil
}

func (j Job) CanRelationshipRefresh() error {
	_, err := j.PublishedRelationshipIdentity()
	return err
}

func (j Job) RelationshipRefreshable() bool { return j.CanRelationshipRefresh() == nil }

func (j Job) relationshipFields() []RefreshField {
	authority, err := j.PublishedRelationshipIdentity()
	if err != nil || j.Refresh.Relationships == nil || j.Refresh.Relationships.Authority != authority.Token {
		return nil
	}
	var fields []RefreshField
	field := func(key, value, status, reason string) {
		f := RefreshField{Key: key, Saved: j.Approved.Value(key), Fetched: value}
		switch {
		case j.Classical != nil && key == "COMPOSER":
			f.Reason = "Kept: immutable accepted classical mapping."
		case j.Approved.Designated[key] != "":
			f.Reason = "Kept: explicitly designated as an identifier or uncertain tag."
		case j.FieldSources[key] == "manual":
			f.Reason = "Kept: your manual correction."
		case status != "available":
			f.Reason = status + ": " + reason
		case f.Fetched == "":
			f.Reason = "Missing: no complete nonempty value."
		case f.Saved == f.Fetched:
			f.Reason = "Unchanged."
		default:
			f.Offered = true
		}
		fields = append(fields, f)
	}
	for _, role := range j.Refresh.Relationships.Roles {
		field(role.Key, strings.Join(role.Names, "\n"), role.Status, role.Reason)
	}
	w := j.Refresh.Relationships.checkedWork()
	field("WORK", w.Title, w.Status, w.Reason)
	return fields
}

// PreviewRelationshipRefresh uses the saved exact tuple and checks actual files
// both before and after the bounded provider job. No metadata changes here.
func (s *Store) PreviewRelationshipRefresh(ctx context.Context, id int64, rev int) error {
	j, err := s.beginRefresh(id, rev, "MusicBrainz relationships")
	if err != nil {
		return err
	}
	identity, err := j.PublishedRelationshipIdentity()
	if err != nil {
		return err
	}
	saved := identity.IDs
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
		return s.recheckRelationshipRefresh(id, j.Revision, identity.Token)
	})
	done, err := s.metadataJob(ctx)
	var found Evidence
	var recording mbRecordingRelations
	problem := ""
	if err == nil {
		defer done()
		if err = s.recheckRelationshipRefresh(id, j.Revision, identity.Token); err != nil {
			return err
		}
		var release mbRelease
		var layout ReleaseLayout
		if identity.Accepted != nil {
			release, layout, err = s.MusicBrainz.releaseLayout(ctx, saved.Release)
		} else {
			release, err = s.MusicBrainz.Release(ctx, saved.Release, true)
		}
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			found = evidence(release, saved)
			found.SourceHash, found.At, found.Fresh = j.SourceHash, time.Now().UTC(), true
			problem = identity.checkFresh(j, release, layout, found)
			if problem == "" {
				if err = s.recheckRelationshipRefresh(id, j.Revision, identity.Token); err != nil {
					return err
				}
				recording, err = s.MusicBrainz.recordingRelations(ctx, found.Recording)
				if err == nil && recording.ID != found.Recording {
					problem = "the returned recording differs from the accepted recording"
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.get(id)
	if e != nil {
		return e
	}
	if current.Revision != j.Revision {
		return errors.New("the track changed during the refresh; its relationship result was discarded")
	}
	j = current
	r := j.Refresh
	currentIdentity, identityErr := j.PublishedRelationshipIdentity()
	if identityErr != nil || currentIdentity.Token != identity.Token {
		return errors.New("the relationship authority changed during the refresh; its result was discarded")
	}
	if e = s.checkPublished(&j); e != nil {
		r.Failure = "Files changed during the relationship refresh; its result was discarded."
		j.Message = r.Failure + " " + e.Error()
		if saveErr := s.save(&j); saveErr != nil {
			return saveErr
		}
		return e
	}
	if err == nil {
		err = ctx.Err()
	}
	r.At = time.Now().UTC()
	var provider *ProviderError
	var mismatch *releaseIdentityMismatch
	switch {
	case errors.As(err, &mismatch):
		r.Conflict = mismatch.Message
		err = nil
	case errors.As(err, &provider):
		r.Failure = provider.Message
	case err != nil:
		r.Failure = "Relationship refresh stopped; no values are offered. Preview again."
	case problem != "":
		r.Failure, r.Conflict = "", problem
	default:
		found.Number = r.Number
		evidence := relationshipEvidence(found, recording)
		evidence.Authority = identity.Token
		r.Failure, r.Relationships = "", &evidence
	}
	j.Message = fmt.Sprintf("MusicBrainz relationship preview %d for release %s, release track %s, recording %s: %s. %s%s Approval and files are unchanged.", r.Number, saved.Release, saved.ReleaseTrack, saved.Recording, j.RefreshStatus(), r.Failure, r.Conflict)
	r.Revision = j.Revision + 1
	if j.AcceptedRecordingIdentity != nil {
		if e = checkRecordingObservationSize(j); e != nil {
			return e
		}
	}
	if e = s.save(&j); e != nil {
		return e
	}
	if err != nil && provider == nil {
		return err
	}
	return nil
}

// ApplyRelationshipRefresh requires independent field choices, written original
// credit evidence and consent. It uses normal validated publication.
func (s *Store) ApplyRelationshipRefresh(id int64, rev, number int, keys []string, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm that documented original credits agree with each chosen value before applying it")
	}
	return s.applyRefresh(id, rev, number, keys, note, "MusicBrainz relationships")
}
