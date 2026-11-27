package flow

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// RelationshipPreview is an unapproved identity preview, never a published refresh.
// Revision binds its actionable values to the review that received them.
type RelationshipPreview struct {
	Source, SourceHash string
	Revision           int
	Identity           TitleChoice
	Evidence           *RelationshipEvidence
	Failure            string
	At                 time.Time
}

// RelationshipDraft saves only explicit choices, not changes to imported tags.
// Identity and Evidence retain the separate identity and original-credit decisions.
type RelationshipDraft struct {
	Source, SourceHash string
	Identity           TitleChoice
	Evidence           RelationshipEvidence
	Keys               []string
	Note               string
	At                 time.Time
}

func (j Job) relationshipDraftIdentity(value func(string) string) (*TitleChoice, error) {
	if !j.CanLookup() {
		return nil, errors.New("relationship drafts need a first approval or an explicitly different identity review with no pending work")
	}
	c := j.DraftTitle
	if c == nil || c.At.IsZero() || strings.TrimSpace(c.Note) == "" || len(c.Note) > 2000 {
		return nil, errors.New("review the exact MusicBrainz identity and original title separately with written evidence and consent first")
	}
	e := c.Evidence
	if e.Problem != "" || !mbid.MatchString(e.Release) || !mbid.MatchString(e.ReleaseTrack) || !mbid.MatchString(e.Recording) ||
		e.Disc < 1 || e.Media < e.Disc || e.Track < 1 || e.Tracks < e.Track {
		return nil, errors.New("the reviewed MusicBrainz identity is incomplete")
	}
	if problem := j.titleProblem(&e, value); problem != "" {
		return nil, errors.New(problem)
	}
	// Raw tags and other checks can contradict authority, never supply it.
	for _, field := range []struct{ key, value string }{
		{"MUSICBRAINZ_ALBUMID", e.Release}, {"MUSICBRAINZ_RELEASETRACKID", e.ReleaseTrack}, {"MUSICBRAINZ_TRACKID", e.Recording},
	} {
		f, _ := identifierFamily(field.key)
		for key, values := range j.Proposed.Tags {
			family, _ := identifierFamily(key)
			if family.group == f.group && len(values) > 0 && !f.same(values, []string{field.value}) {
				return nil, errors.New("imported identifier conflicts with the reviewed relationship identity: " + key)
			}
		}
	}
	if other := j.MusicBrainz; other != nil && other.SourceHash == j.SourceHash && !other.At.IsZero() {
		if other.Identifiers != e.Identifiers || conflicts(other.Checks(value, j.Duration)) != 0 ||
			(other.Media > 0 && other.Media != e.Media) || (other.Tracks > 0 && other.Tracks != e.Tracks) {
			return nil, errors.New("current MusicBrainz evidence conflicts with the reviewed relationship identity")
		}
	}
	if f := j.AcoustID; f != nil && f.SourceHash == j.SourceHash && !f.At.IsZero() {
		if ids := f.Recordings(); len(ids) > 0 && !slices.Contains(ids, e.Recording) {
			return nil, errors.New("fingerprint evidence conflicts with the reviewed relationship recording")
		}
	}
	return c, nil
}

// CheckRelationshipReview keeps release-value reuse inputs limited to a first
// approval. It changes no decisions and checks unscanned source changes.
func (s *Store) CheckRelationshipReview(id int64, rev int, sourceHash string) error {
	return s.checkRelationshipReview(id, rev, sourceHash, false)
}

// CheckRelationshipDraftReview also permits an explicitly different identity.
// Its separately reviewed DraftTitle is checked before preview and selection.
func (s *Store) CheckRelationshipDraftReview(id int64, rev int, sourceHash string) error {
	return s.checkRelationshipReview(id, rev, sourceHash, true)
}

// CheckQQMusicRelationshipDraftReview rechecks response inputs with the same
// bounded admission used by the QQ Music request.
func (s *Store) CheckQQMusicRelationshipDraftReview(id int64, rev int, sourceHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, _, err := s.qqMusicGetWithBody(id, MaxInitialRecordBytes, MaxInitialRecordBytes)
	if err != nil {
		return err
	}
	return s.checkRelationshipSource(j, rev, sourceHash, true)
}

func (s *Store) checkRelationshipReview(id int64, rev int, sourceHash string, different bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	return s.checkRelationshipSource(j, rev, sourceHash, different)
}

// checkRelationshipSource checks an already loaded job under the store lock.
func (s *Store) checkRelationshipSource(j Job, rev int, sourceHash string, different bool) error {
	if j.Revision != rev || j.SourceHash != sourceHash || !j.CanLookup() || (!different && j.Approved != nil) {
		return errors.New("review or source changed; reload and enter tag choices for the current source")
	}
	return s.checkTitleSource(j)
}

func (j Job) RelationshipDraftProblem() string {
	_, err := j.relationshipDraftIdentity(j.Shown)
	if err != nil {
		return err.Error()
	}
	return ""
}

func (j Job) checkDraftRelationships(identity TitleChoice, evidence RelationshipEvidence, value func(string) string) error {
	c, err := j.relationshipDraftIdentity(value)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(*c, identity) {
		return errors.New("the reviewed relationship identity changed; preview and select again")
	}
	e, saved := evidence.Identity, c.Evidence
	if e.SourceHash != j.SourceHash || e.At.IsZero() || e.Failure != "" || e.Identifiers != saved.Identifiers ||
		e.Disc != saved.Disc || e.Media != saved.Media || e.Track != saved.Track || e.Tracks != saved.Tracks {
		return errors.New("the relationship preview differs from the reviewed identity or source")
	}
	for _, values := range []func(string) string{j.Proposed.Value, value} {
		if problem := e.titleProblem(values, j.Duration); problem != "" {
			return errors.New(problem)
		}
	}
	return nil
}

func (j Job) draftRelationshipFields(e RelationshipEvidence, m Metadata) []RefreshField {
	var fields []RefreshField
	field := func(key, value, status, reason string) {
		f := RefreshField{Key: key, Saved: m.Value(key), Fetched: value}
		switch {
		case m.Designated[key] != "":
			f.Reason = "Kept: explicitly designated as an identifier or uncertain tag."
		// Saved field-source labels belong to the earlier approval, not a
		// different identity. New optional values start from Proposed.
		case j.Approved == nil && j.FieldSources[key] == "manual":
			f.Reason = "Kept: your manual correction."
		case status != "available":
			f.Reason = status + ": " + reason
		case value == "":
			f.Reason = "Missing: no complete nonempty value."
		default:
			f.Offered = true
		}
		fields = append(fields, f)
	}
	for _, r := range e.Roles {
		field(r.Key, strings.Join(r.Names, "\n"), r.Status, r.Reason)
	}
	w := e.checkedWork()
	field("WORK", w.Title, w.Status, w.Reason)
	return fields
}

// RelationshipDraftFields offers only a current successful preview. Equal text
// still needs independent consent; equality is not original-credit evidence.
func (j Job) RelationshipDraftFields() []RefreshField {
	p := j.RelationshipPreview
	if p == nil || p.Evidence == nil || p.Failure != "" || p.Revision != j.Revision || p.Source != j.Source || p.SourceHash != j.SourceHash ||
		j.checkDraftRelationships(p.Identity, *p.Evidence, j.Shown) != nil {
		return nil
	}
	return j.draftRelationshipFields(*p.Evidence, j.Proposed)
}

func (s *Store) recheckRelationshipDraft(before Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.current(before.ID, before)
	if err == nil {
		_, err = j.relationshipDraftIdentity(j.Shown)
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	return err
}

// PreviewRelationshipDraft retires old values and selections before requests.
// The shared metadata slot covers all requests, checks and the final save.
// The returned revision is the last review saved by this action, even on failure.
func (s *Store) PreviewRelationshipDraft(ctx context.Context, id int64, rev int, sourceHash string, draft map[string]string) (int, error) {
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		c, err := j.relationshipDraftIdentity(j.Shown)
		if err != nil {
			return err
		}
		if j.SourceHash != sourceHash {
			return errors.New("relationship source version changed; reload the review")
		}
		if err = s.checkTitleSource(*j); err != nil {
			return err
		}
		j.RelationshipPreview = &RelationshipPreview{Source: j.Source, SourceHash: j.SourceHash, Identity: *c,
			Failure: "Relationship preview is incomplete; no values are offered. Preview again."}
		j.DraftRelationships = nil
		j.decision = "Relationship preview started. Previous preview and selections retired; review edits saved unapproved."
		return nil
	})
	if err != nil {
		return rev, err
	}
	rev = j.Revision
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, func() error {
		return s.recheckRelationshipDraft(j)
	})
	done, err := s.metadataJob(ctx)
	var found RelationshipEvidence
	if err == nil {
		defer done()
		err = s.recheckRelationshipDraft(j)
		if err == nil {
			var release mbRelease
			release, err = s.MusicBrainz.Release(ctx, j.DraftTitle.Evidence.Release, true)
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				found.Identity = evidence(release, j.DraftTitle.Evidence.Identifiers)
				found.Identity.SourceHash, found.Identity.At, found.Identity.Fresh = j.SourceHash, time.Now().UTC(), true
				err = j.checkDraftRelationships(*j.DraftTitle, found, j.Shown)
			}
			if err == nil {
				err = s.recheckRelationshipDraft(j)
			}
			if err == nil {
				var recording mbRecordingRelations
				recording, err = s.MusicBrainz.recordingRelations(ctx, found.Identity.Recording)
				if err == nil && recording.ID != found.Identity.Recording {
					err = errors.New("the returned recording differs from the reviewed recording")
				}
				if err == nil {
					found = relationshipEvidence(found.Identity, recording)
				}
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := s.current(id, j)
	if e != nil {
		return rev, e
	}
	j = current
	if e = s.checkTitleSource(j); e != nil {
		err = e
	}
	if err == nil {
		err = ctx.Err()
	}
	p := j.RelationshipPreview
	p.At, p.Revision = time.Now().UTC(), j.Revision+1
	if err != nil {
		p.Failure = err.Error()
	} else if err = j.checkDraftRelationships(p.Identity, found, j.Shown); err != nil {
		p.Failure = err.Error()
	} else {
		p.Failure, p.Evidence = "", &found
	}
	j.decision = "Relationship preview completed. Review remains unapproved; no files changed or work queued."
	if e = s.save(&j); e != nil {
		return rev, e
	}
	return j.Revision, err
}

// SelectRelationshipDraft accepts keys, never submitted optional tag values.
func (s *Store) SelectRelationshipDraft(id int64, rev, preview int, sourceHash string, draft map[string]string, keys []string, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("relationship consent is required for these separate original-credit choices")
	}
	note = strings.TrimSpace(note)
	if note == "" || len(note) > 2000 {
		return errors.New("relationship evidence must contain 1 to 2000 bytes for the selected original credits")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.RecordingRelationshipChoice() != nil {
		return errors.New("discard the conditional relationship choice before selecting legacy fields, even for disjoint fields")
	}
	if j.Revision != rev || j.SourceHash != sourceHash || j.RelationshipPreview == nil || j.RelationshipPreview.Revision != preview {
		return errors.New("relationship preview or review changed; preview again")
	}
	if err = j.setDraft(draft); err != nil {
		return err
	}
	fields := j.RelationshipDraftFields()
	if len(fields) == 0 {
		return errors.New("relationship preview is no longer current; preview again")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = selectedRelationshipFields(fields, keys, nil); err != nil {
		return err
	}
	p := j.RelationshipPreview
	j.DraftRelationships = &RelationshipDraft{Source: j.Source, SourceHash: j.SourceHash, Identity: p.Identity,
		Evidence: *p.Evidence, Keys: slices.Clone(keys), Note: note, At: time.Now().UTC()}
	j.decision = "Relationship choices saved UNAPPROVED with separate original-credit evidence and consent. Approve separately; no files changed or work queued."
	return s.save(&j)
}

func (j Job) SelectedRelationshipFields() []RefreshField {
	if d := j.DraftRelationships; d != nil {
		return slices.DeleteFunc(j.draftRelationshipFields(d.Evidence, j.Proposed), func(f RefreshField) bool { return !slices.Contains(d.Keys, f.Key) })
	}
	return nil
}

func (s *Store) DiscardRelationshipDraft(id int64, rev int, sourceHash string, draft map[string]string, confirmed bool) error {
	if !confirmed {
		return errors.New("relationship consent is required to discard the unapproved choices")
	}
	_, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.SourceHash != sourceHash || j.DraftRelationships == nil {
			return errors.New("no current unapproved relationship choices can be discarded")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		j.RelationshipPreview, j.DraftRelationships = nil, nil
		j.decision = "Unapproved relationship choices discarded; review edits saved. No files changed or work queued."
		return nil
	})
	return err
}

func selectedRelationshipFields(fields []RefreshField, keys []string, tags map[string][]string) error {
	if len(keys) == 0 {
		return errors.New("choose at least one offered relationship field")
	}
	seen := map[string]bool{}
	for _, key := range keys {
		i := slices.IndexFunc(fields, func(f RefreshField) bool { return f.Key == key && f.Offered })
		if seen[key] || i < 0 || (key != "COMPOSER" && key != "CONDUCTOR" && key != "WORK") {
			return fmt.Errorf("%s is repeated or is not an offered relationship field", key)
		}
		seen[key] = true
		if tags != nil {
			tags[key] = strings.Split(fields[i].Fetched, "\n")
		}
	}
	return nil
}

// applyRelationshipDraft runs before approval modifies any saved state. base is
// already a metadata copy with the final identifier decisions and core edits.
func (j Job) applyRelationshipDraft(base *Metadata) error {
	d := j.DraftRelationships
	if d == nil {
		return nil
	}
	if j.RecordingRelationshipChoice() != nil {
		return errors.New("discard one relationship choice path before approval; legacy and conditional choices cannot compete")
	}
	if d.Source != j.Source || d.SourceHash != j.SourceHash || d.At.IsZero() || strings.TrimSpace(d.Note) == "" || len(d.Note) > 2000 {
		return errors.New("relationship choices do not belong to this source or lack original-credit consent; preview again")
	}
	if err := j.checkDraftRelationships(d.Identity, d.Evidence, base.Value); err != nil {
		return err
	}
	return selectedRelationshipFields(j.draftRelationshipFields(d.Evidence, *base), d.Keys, base.Tags)
}
