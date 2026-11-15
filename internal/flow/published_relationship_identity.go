package flow

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// PublishedRelationshipAuthority is lookup permission, never a field decision.
// Full accepted evidence stays on Job, not in each preview or selected field.
// Shared layout consumers still require a separate reviewed TitleChoice.
type PublishedRelationshipAuthority struct {
	Legacy   *TitleChoice
	Accepted *AcceptedRecordingIdentity
	IDs      Identifiers
	Token    string
}

func (j Job) PublishedRelationshipIdentity() (*PublishedRelationshipAuthority, error) {
	if err := j.canRefreshPublished(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(j.ApprovalNote) == "" {
		return nil, errors.New("the current source needs explicit written identity approval")
	}
	a := &PublishedRelationshipAuthority{}
	conditional := j.Title != nil && j.Title.Origin == recordingDraftTitleOrigin
	if conditional {
		if j.TitleResolution == nil {
			return nil, errors.New("the historical conditional title resolution is missing")
		}
		if err := j.checkAcceptedTitleReference(j.Title); err != nil {
			return nil, err
		}
		if j.FieldSources["TITLE"] == "MusicBrainz" && j.Title.Evidence.TrackTitle != j.Approved.Value("TITLE") {
			return nil, errors.New("the saved conditional winning title is inconsistent")
		}
	}
	legacy := !conditional && (j.FieldSources["TITLE"] == "MusicBrainz" || j.Title != nil)
	if j.TitleResolution != nil {
		seenConditional := false
		for _, o := range j.TitleResolution.Outcomes {
			if o.Source == "MusicBrainz" && o.MusicBrainz != nil && o.MusicBrainz.Origin == recordingDraftTitleOrigin {
				if seenConditional || o.Eligibility != "eligible" || o.Reason != "" {
					return nil, errors.New("the conditional title outcome is ambiguous or invalid")
				}
				seenConditional = true
				if conditional && !reflect.DeepEqual(j.Title, o.MusicBrainz) {
					return nil, errors.New("the retained conditional title differs from its approved outcome")
				}
				if err := j.checkAcceptedTitleReference(o.MusicBrainz); err != nil {
					return nil, err
				}
				if !conditional && (j.Title == nil || j.Title.Authority != o.MusicBrainz.Authority) {
					return nil, errors.New("the retained conditional title decision is missing")
				}
				continue // Its optional identifier-check attempt can be failed or unqueried.
			}
			legacy = legacy || o.Source == "MusicBrainz" && (o.MusicBrainz != nil || o.Eligibility == "eligible" || o.Attempt == "succeeded")
		}
		if conditional && !seenConditional {
			return nil, errors.New("the historical conditional title outcome is missing")
		}
	}
	if legacy {
		var err error
		legacyJob := j
		if j.TitleResolution != nil {
			r := *j.TitleResolution
			r.Outcomes = nil
			for _, o := range j.TitleResolution.Outcomes {
				if o.MusicBrainz == nil || o.MusicBrainz.Origin != recordingDraftTitleOrigin {
					r.Outcomes = append(r.Outcomes, o)
				}
			}
			legacyJob.TitleResolution = &r
		}
		a.Legacy, err = legacyJob.RelationshipIdentity()
		if err != nil {
			return nil, err // Never bypass broken winning or historical authority.
		}
		a.IDs = a.Legacy.Evidence.Identifiers
	}
	if accepted := j.AcceptedRecordingIdentity; accepted != nil {
		b := accepted.Binding
		sameSource := b.Source == j.Source && b.SourceHash == j.SourceHash && b.SourceHash == j.ApprovedSourceHash
		if err := j.checkPublishedAcceptedEvidence(); err != nil {
			return nil, err
		}
		ids := Identifiers{Release: b.Release, ReleaseTrack: b.ReleaseTrack, Recording: b.Recording}
		if a.Legacy != nil && (a.IDs != ids || a.Legacy.Evidence.Disc != b.Disc || a.Legacy.Evidence.Media != b.Media || a.Legacy.Evidence.Track != b.Track || a.Legacy.Evidence.Tracks != b.Tracks) {
			return nil, errors.New("accepted relationship identity conflicts with separately reviewed title authority")
		}
		if sameSource {
			if b.SourceSeconds != j.Duration {
				return nil, errors.New("accepted relationship identity source duration changed")
			}
			if err := j.acceptedRelationshipContradictions(*accepted); err != nil {
				return nil, err
			}
			a.Accepted, a.IDs = accepted, ids
		} else if a.Legacy == nil {
			return nil, errors.New("accepted relationship identity belongs to another source path or version; retained upgrade/link evidence cannot authorize this lookup")
		}
		// Valid, agreeing historical evidence stays retained but unavailable to
		// the accepted-source path. It cannot veto independent legacy authority.
	}
	if a.Legacy == nil && a.Accepted == nil {
		return nil, errors.New("relationship refresh needs separately reviewed title authority or a valid accepted recording identity for this exact source")
	}
	// Identity only: bind all original notes, observations and consent times.
	body, err := json.Marshal(a)
	if err != nil {
		return nil, err
	}
	a.Token = fmt.Sprintf("%x", sha256.Sum256(body))
	return a, nil
}

// checkPublishedAcceptedEvidence also validates historical evidence after an
// explicitly approved same-identity source change. It grants no source approval.
func (j Job) checkPublishedAcceptedEvidence() error {
	a := j.AcceptedRecordingIdentity
	if a == nil || a.Revision < 1 || a.Binding.Inspection < 1 || !text(a.Result.Title) || a.Result.Artist != "" && !text(a.Result.Artist) || a.Result.Disambiguation != "" && !text(a.Result.Disambiguation) || a.Result.Millis != nil && (*a.Result.Millis <= 0 || !durationWithin(*a.Result.Millis, a.Binding.SourceSeconds, 3000)) {
		return errors.New("accepted relationship identity has invalid original recording evidence")
	}
	if err := a.checkMetadata(*j.Approved); err != nil {
		return err
	}
	return checkRecordingObservationSize(j)
}

// Reference identifies all accepted evidence, independently of mutable title
// decisions and their own notes and consent times.
func (a AcceptedRecordingIdentity) Reference() string {
	body, err := json.Marshal(a)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(body))
}

func (j Job) checkAcceptedTitleReference(c *TitleChoice) error {
	if c == nil || c.Authority == "" && c.Origin != recordingDraftTitleOrigin {
		return nil // Existing separately reviewed title decisions stay unchanged.
	}
	if err := j.checkPublishedAcceptedEvidence(); err != nil {
		return err
	}
	a := j.AcceptedRecordingIdentity
	if c.Origin == recordingDraftTitleOrigin {
		return checkRecordingTitle(c, a)
	}
	b, e := a.Binding, c.Evidence
	if c.At.IsZero() || strings.TrimSpace(c.Note) == "" || len(c.Note) > 2000 || e.At.IsZero() || e.SourceHash == "" || e.Failure != "" || e.Problem != "" {
		return errors.New("the identity-backed title lacks its separate original-title evidence and consent")
	}
	if problem := e.titleProblem(j.Approved.Value, j.Duration); problem != "" {
		return errors.New("the identity-backed title evidence conflicts with the approval: " + problem)
	}
	if c.Authority != a.Reference() || e.Identifiers != (Identifiers{Release: b.Release, ReleaseTrack: b.ReleaseTrack, Recording: b.Recording}) || e.Disc != b.Disc || e.Media != b.Media || e.Track != b.Track || e.Tracks != b.Tracks {
		return errors.New("the reviewed title's exact accepted identity reference changed or conflicts; review is required")
	}
	return nil
}

func (j Job) acceptedRelationshipContradictions(a AcceptedRecordingIdentity) error {
	b := a.Binding
	for _, m := range []Metadata{j.Proposed, *j.Approved} {
		for _, f := range []struct{ key, value string }{{"MUSICBRAINZ_ALBUMID", b.Release}, {"MUSICBRAINZ_RELEASETRACKID", b.ReleaseTrack}, {"MUSICBRAINZ_TRACKID", b.Recording}} {
			family, _ := identifierFamily(f.key)
			for key, values := range m.Tags {
				other, _ := identifierFamily(key)
				if other.group == family.group && len(values) > 0 && !family.same(values, []string{f.value}) {
					return errors.New("saved identifier contradicts accepted relationship identity: " + key)
				}
			}
		}
		for _, f := range []struct {
			key      string
			n, total int
		}{{"DISCNUMBER", b.Disc, b.Media}, {"TRACKNUMBER", b.Track, b.Tracks}} {
			if value := m.Value(f.key); value != "" {
				n, total, ok := position(value)
				if !ok || n != f.n || total != 0 && total != f.total {
					return errors.New("saved position contradicts accepted relationship identity: " + f.key)
				}
			}
		}
	}
	observed := []*Evidence{j.MusicBrainz}
	for _, title := range []*TitleChoice{j.Title, j.DraftTitle} {
		if title != nil {
			observed = append(observed, &title.Evidence)
		}
	}
	for _, resolution := range []*TitleResolution{j.TitleResolution, j.RefreshedTitleResolution} {
		if resolution != nil {
			for _, o := range resolution.Outcomes {
				if o.MusicBrainz != nil {
					observed = append(observed, &o.MusicBrainz.Evidence)
				}
			}
		}
	}
	for _, e := range observed {
		if e == nil || e.At.IsZero() || e.SourceHash != j.SourceHash {
			continue
		}
		for _, pair := range [][2]string{{e.Release, b.Release}, {e.ReleaseID, b.Release}, {e.ReleaseTrack, b.ReleaseTrack}, {e.Recording, b.Recording}, {e.RecordingID, b.Recording}} {
			if pair[0] != "" && pair[0] != pair[1] {
				return errors.New("saved MusicBrainz observation contradicts accepted relationship identity")
			}
		}
		if e.Disc > 0 && e.Disc != b.Disc || e.Media > 0 && e.Media != b.Media || e.Track > 0 && e.Track != b.Track || e.Tracks > 0 && e.Tracks != b.Tracks || e.Millis > 0 && !durationWithin(e.Millis, j.Duration, 3000) || e.Failure == "" && e.ReleaseID == b.Release && e.ReleaseTrack == b.ReleaseTrack && !e.Listed {
			return errors.New("saved MusicBrainz position or duration contradicts accepted relationship identity")
		}
	}
	if f := j.AcoustID; f != nil && !f.At.IsZero() && f.SourceHash == j.SourceHash {
		if ids := f.Recordings(); len(ids) > 0 && !slices.Contains(ids, b.Recording) {
			return errors.New("saved fingerprint contradicts accepted relationship identity")
		}
	}
	return nil
}

// checkFresh requires the entire supported inventory, not only the chosen row.
func (a PublishedRelationshipAuthority) checkFresh(j Job, r mbRelease, layout ReleaseLayout, e Evidence) string {
	if a.Accepted == nil {
		return j.refreshIdentityProblem(e, a.Legacy.Evidence)
	}
	b := a.Accepted.Binding
	saved := a.Accepted.Inspection.Preview.Layout
	if layout.Release != b.Release || layout.Media != saved.Media || len(layout.Positions) != len(saved.Positions) {
		return "the fresh release inventory differs from the accepted complete inventory"
	}
	positions := map[[2]int]LayoutPosition{}
	for _, p := range layout.Positions {
		positions[[2]int{p.Disc, p.Track}] = p
	}
	for _, p := range saved.Positions {
		q, ok := positions[[2]int{p.Disc, p.Track}]
		if !ok || q.Tracks != p.Tracks || q.ReleaseTrack != p.ReleaseTrack || q.Recording != p.Recording {
			return "the fresh release inventory conflicts with an accepted position, release track or recording"
		}
	}
	for _, m := range r.Media {
		for _, t := range m.Tracks {
			if old := a.Accepted.Inspection.Preview.Millis[t.ID]; old > 0 && t.Length != nil && *t.Length > 0 && !durationWithin(*t.Length, float64(old)/1000, 3000) {
				return "the fresh release duration contradicts the accepted inventory"
			}
		}
	}
	return a.previewProblem(j, e)
}

func (a PublishedRelationshipAuthority) previewProblem(j Job, e Evidence) string {
	if a.Accepted == nil {
		return j.refreshIdentityProblem(e, a.Legacy.Evidence)
	}
	b := a.Accepted.Binding
	if e.Identifiers != a.IDs || e.At.IsZero() || e.Failure != "" || e.Problem != "" || !e.TitleStructure || !e.Listed || e.ReleaseID != b.Release || e.RecordingID != b.Recording || e.SourceHash != j.SourceHash || e.Disc != b.Disc || e.Media != b.Media || e.Track != b.Track || e.Tracks != b.Tracks || e.Millis <= 0 || !durationWithin(e.Millis, j.Duration, 3000) {
		return "the refreshed release track contradicts the accepted recording, position or duration"
	}
	return ""
}

// Recheck the exact authority after admission, pacing and every response.
func (s *Store) recheckRelationshipRefresh(id int64, rev int, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRefresh(&j, rev, "MusicBrainz relationships"); err != nil {
		return err
	}
	a, err := j.PublishedRelationshipIdentity()
	if err != nil {
		return err
	}
	if a.Token != token {
		return errors.New("relationship authority changed; the provider result was discarded")
	}
	return nil
}
