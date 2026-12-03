package flow

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

const recordingRelationshipOrigin = "first-approval-recording-observation"

// RecordingRelationshipReference never uses the published lookup Authority token.
// The origin distinguishes field provenance from every shared identity gate.
type RecordingRelationshipReference struct {
	Origin, Identity, Observation string
}

// RecordingRelationshipChoice binds independently written original-credit
// consent to full retained evidence. Seal detects unversioned decision changes;
// it is an integrity check, not authentication or a substitute for evidence.
type RecordingRelationshipChoice struct {
	Source, SourceHash, Identity, Observation string
	Keys                                      []string
	Note                                      string
	At                                        time.Time
	Seal                                      string
}

// AcceptedRecordingRelationships retains the full raw observation once outside
// AcceptedRecordingIdentity. Per-field evidence only references this origin.
type AcceptedRecordingRelationships struct {
	Origin      string
	Observation RecordingRelationshipObservation
	Choice      RecordingRelationshipChoice
}

func recordingRelationshipHash(v any) string {
	body, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(body))
}

func (p RecordingRelationshipObservation) Reference() string { return recordingRelationshipHash(p) }
func (c RecordingRelationshipChoice) reference() string {
	c.Seal = ""
	return recordingRelationshipHash(c)
}
func (a AcceptedRecordingRelationships) EvidenceJSON() string {
	b, _ := json.MarshalIndent(a, "", "  ")
	return string(b)
}

func (j Job) RecordingRelationshipChoice() *RecordingRelationshipChoice {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.RelationshipChoice
	}
	return nil
}

// Revalidate saved raw evidence, not earlier extraction or client-written text.
// The exact choice reference additionally binds every fresh title and qualifier.
func conditionalRelationshipEvidence(p *RecordingRelationshipObservation, a *AcceptedRecordingIdentity) (RelationshipEvidence, error) {
	bad := errors.New("conditional relationship observation or complete recording identity changed; review or discard the conditional choice")
	if p == nil || a == nil || p.Status != "observed" || p.Failure != "" || p.Number < 1 || p.Revision < 1 || p.At.IsZero() || p.AttemptedAt.IsZero() || p.Inventory == nil || p.Recording == nil || p.Authority != a.Reference() || p.Source != a.Binding.Source || p.SourceHash != a.Binding.SourceHash {
		return RelationshipEvidence{}, bad
	}
	inventory, saved, b := p.Inventory, a.Inspection.Preview, a.Binding
	if saved == nil || inventory.Number != p.Number || inventory.At.IsZero() || !text(inventory.Title) || checkRecordingIdentityLayout(inventory.Layout) != nil || inventory.Layout.Release != b.Release || inventory.Layout.Media != saved.Layout.Media || len(inventory.Layout.Positions) != len(saved.Layout.Positions) {
		return RelationshipEvidence{}, bad
	}
	positions := map[string]LayoutPosition{}
	for _, position := range inventory.Layout.Positions {
		positions[position.ReleaseTrack] = position
	}
	for _, old := range saved.Layout.Positions {
		fresh, ok := positions[old.ReleaseTrack]
		if !ok || fresh.Disc != old.Disc || fresh.Track != old.Track || fresh.Tracks != old.Tracks || fresh.Recording != old.Recording {
			return RelationshipEvidence{}, bad
		}
		if millis, oldMillis := inventory.Millis[old.ReleaseTrack], saved.Millis[old.ReleaseTrack]; millis > 0 && oldMillis > 0 && !durationWithin(millis, float64(oldMillis)/1000, 3000) {
			return RelationshipEvidence{}, bad
		}
	}
	for id, millis := range inventory.Millis {
		if _, ok := positions[id]; !ok || millis < 0 {
			return RelationshipEvidence{}, bad
		}
	}
	position, ok := positions[b.ReleaseTrack]
	millis := inventory.Millis[b.ReleaseTrack]
	if !ok || millis <= 0 || !durationWithin(millis, b.SourceSeconds, 3000) || p.Recording.ID != b.Recording || !text(p.Recording.Title) || p.Recording.Relations == nil {
		return RelationshipEvidence{}, bad
	}
	raw, err := json.Marshal(p.Recording)
	if err != nil || len(raw) > 4<<20 || checkRecordingRelationships(raw) != nil {
		return RelationshipEvidence{}, bad
	}
	for _, relation := range p.Recording.Relations {
		if !relation.valid() {
			return RelationshipEvidence{}, bad
		}
	}
	e := Evidence{Identifiers: Identifiers{Release: b.Release, ReleaseTrack: b.ReleaseTrack, Recording: b.Recording}, SourceHash: b.SourceHash, Number: p.Number, At: p.At,
		ReleaseID: b.Release, ReleaseTitle: inventory.Title, RecordingID: b.Recording, TrackTitle: position.Title,
		Disc: b.Disc, Media: b.Media, Track: b.Track, Tracks: b.Tracks, Millis: millis, Listed: true, TitleStructure: true, Fresh: true}
	found := relationshipEvidence(e, *p.Recording)
	if p.Hierarchy != nil {
		h := checkedHierarchy(p.Hierarchy.Works, *p.Recording)
		if !reflect.DeepEqual(h, *p.Hierarchy) {
			return RelationshipEvidence{}, bad
		}
		found.Hierarchy = &h
	}
	found.Conditional = &RecordingRelationshipReference{Origin: recordingRelationshipOrigin, Identity: a.Reference(), Observation: p.Reference()}
	return found, nil
}

func (j Job) recordingRelationshipFields(e RelationshipEvidence, m Metadata) []RefreshField {
	fields := j.draftRelationshipFields(e, m)
	for i := range fields {
		f := &fields[i]
		// Native tag reads retain exact keys. Do not introduce a canonical
		// field beside an alias or bypass that alias's protected decision.
		for key := range m.Tags {
			if normalized(key) == f.Key && key != f.Key {
				f.Offered, f.Reason = false, "Kept: a raw tag alias conflicts with this exact relationship field."
			}
		}
		for key := range m.Designated {
			if normalized(key) == f.Key {
				f.Offered, f.Reason = false, "Kept: an identifier or uncertain tag decision."
			}
		}
		for key := range m.Verified {
			if normalized(key) == f.Key {
				f.Offered, f.Reason = false, "Kept: a separate identifier decision."
			}
		}
		for key, source := range j.FieldSources {
			if normalized(key) == f.Key && source == "manual" {
				f.Offered, f.Reason = false, "Kept: an explicit manual correction."
			}
		}
		_, manual := j.Draft[f.Key]
		if j.FieldSources[f.Key] == "manual" || manual {
			f.Offered, f.Reason = false, "Kept: explicit manual correction, including equal text."
		}
		if f.Key == "COMPOSER" && (j.Classical != nil || j.DraftClassical != nil) {
			f.Offered, f.Reason = false, "Kept: accepted or drafted classical mapping; discard the conflicting choice separately."
		}
	}
	if e.Hierarchy != nil {
		f := RefreshField{Key: hierarchyField, Reason: e.Hierarchy.Reason}
		if e.Hierarchy.Status == "available" {
			f.Offered = true
			f.Fetched = fmt.Sprintf("Work: %s\nMovement: %s\nMovement %d of %d", e.Hierarchy.Work, e.Hierarchy.Movement, e.Hierarchy.Number, e.Hierarchy.Count)
			for key := range e.Hierarchy.Values() {
				for raw := range m.Tags {
					if normalized(raw) == key && raw != key {
						f.Offered, f.Reason = false, "Kept: a raw tag alias conflicts with the hierarchy."
					}
				}
				for raw := range m.Designated {
					if normalized(raw) == key {
						f.Offered, f.Reason = false, "Kept: a designated tag conflicts with the hierarchy."
					}
				}
				for raw := range m.Verified {
					if normalized(raw) == key {
						f.Offered, f.Reason = false, "Kept: a verified tag conflicts with the hierarchy."
					}
				}
				for raw, source := range j.FieldSources {
					if normalized(raw) == key && source == "manual" {
						f.Offered, f.Reason = false, "Kept: a manual correction conflicts with the hierarchy."
					}
				}
				if _, manual := j.Draft[key]; manual {
					f.Offered, f.Reason = false, "Kept: a manual correction conflicts with the hierarchy."
				}
			}
		}
		fields = append(fields, f)
	}
	return fields
}

func (j Job) RecordingRelationshipFields() []RefreshField {
	a, err := j.recordingRelationshipIdentity()
	if err != nil || j.DraftRelationships != nil {
		return nil
	}
	e, err := conditionalRelationshipEvidence(j.RecordingRelationshipObservation(), a)
	if err != nil {
		return nil
	}
	return j.recordingRelationshipFields(e, j.Proposed)
}

func (j Job) SelectedRecordingRelationshipFields() []RefreshField {
	c := j.RecordingRelationshipChoice()
	if c == nil {
		return nil
	}
	return slices.DeleteFunc(j.RecordingRelationshipFields(), func(f RefreshField) bool { return !slices.Contains(c.Keys, f.Key) })
}

func (j Job) RecordingRelationshipChoiceProblem() string {
	if j.RecordingRelationshipChoice() == nil {
		return ""
	}
	m := j.Proposed
	m.Tags = make(map[string][]string, len(j.Proposed.Tags))
	for key, values := range j.Proposed.Tags {
		m.Tags[key] = values
	}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	_, _, err := j.applyRecordingRelationships(&m)
	if err != nil {
		return err.Error()
	}
	return ""
}

func (j Job) RecordingRelationshipSelectionToken() string {
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return ""
	}
	p := j.RecordingRelationshipObservation()
	if _, err := conditionalRelationshipEvidence(p, a); err != nil {
		return ""
	}
	return p.Reference()
}

// Discard binds the stored decision itself, including stale or invalid fields.
// It requires no currently valid lookup authority and never rebinds consent.
func (j Job) RecordingRelationshipDiscardToken() string {
	if c := j.RecordingRelationshipChoice(); c != nil {
		return recordingRelationshipHash(c)
	}
	return ""
}

func conditionalRelationshipNote(note string) error {
	if err := originalRecordingTitleNote(note); err != nil {
		return errors.New("conditional relationship evidence needs 1 to 2000 valid bytes without surrounding whitespace")
	}
	return nil
}

func selectedConditionalRelationships(fields []RefreshField, keys []string, tags map[string][]string, hierarchy *WorkHierarchy) error {
	if slices.Contains(keys, hierarchyField) && slices.Contains(keys, "WORK") {
		return errors.New("select either the direct work or the hierarchy, not both")
	}
	remaining := slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return key == hierarchyField })
	if len(remaining) != len(keys) {
		if len(remaining) != len(keys)-1 || hierarchy == nil || hierarchy.Status != "available" || !slices.ContainsFunc(fields, func(f RefreshField) bool { return f.Key == hierarchyField && f.Offered }) {
			return errors.New("hierarchy is repeated or is not offered")
		}
		if tags != nil {
			for key, value := range hierarchy.Values() {
				tags[key] = []string{value}
			}
		}
	}
	if len(remaining) == 0 {
		if len(keys) == 0 {
			return errors.New("choose at least one offered relationship field")
		}
		return nil
	}
	return selectedRelationshipFields(fields, remaining, tags)
}

func (s *Store) SelectRecordingRelationships(id int64, rev int, token string, draft map[string]string, keys []string, note string, consent bool, designated map[string]string) (int, error) {
	if !consent {
		return rev, errors.New("conditional relationship consent is required separately for these original-credit choices")
	}
	if err := conditionalRelationshipNote(note); err != nil {
		return rev, err
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if err := checkRecordingRelationshipSize(*j); err != nil {
			return err
		}
		if j.RecordingRelationshipChoice() != nil {
			return errors.New("discard the saved conditional relationship choice before replacement")
		}
		if j.DraftRelationships != nil {
			return errors.New("discard the legacy relationship choices before selecting conditional fields, even for disjoint fields")
		}
		a, err := j.recordingRelationshipIdentity()
		if err != nil {
			return err
		}
		p := j.RecordingRelationshipObservation()
		if token == "" || p == nil || token != p.Reference() {
			return errors.New("conditional relationship observation changed; reload before selection")
		}
		e, err := conditionalRelationshipEvidence(p, a)
		if err != nil {
			return err
		}
		base := j.Proposed
		if err = base.designate(designated); err != nil {
			return err
		}
		if err = selectedConditionalRelationships(j.recordingRelationshipFields(e, base), keys, nil, e.Hierarchy); err != nil {
			return fmt.Errorf("conditional relationship fields: %w", err)
		}
		if err = s.checkTitleSource(*j); err != nil {
			return err
		}
		if err = checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		if err = s.recordingIdentityRelease(*j, a.Binding); err != nil {
			return err
		}
		c := &RecordingRelationshipChoice{Source: j.Source, SourceHash: j.SourceHash, Identity: a.Reference(), Observation: p.Reference(), Keys: slices.Clone(keys), Note: note, At: time.Now().UTC()}
		c.Seal = c.reference()
		j.RecordingSearch.Selected.RelationshipChoice = c
		j.decision = "Conditional relationship fields saved UNAPPROVED with independent original-credit evidence and consent. No processing, files or queue changed."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

func (s *Store) DiscardRecordingRelationships(id int64, rev int, token string, draft map[string]string, consent bool) (int, error) {
	if !consent {
		return rev, errors.New("conditional relationship discard consent is required separately")
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil || token == "" || token != j.RecordingRelationshipDiscardToken() {
			return errors.New("conditional relationship choice changed; reload before discard")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		j.RecordingSearch.Selected.RelationshipChoice = nil
		j.decision = "Conditional relationship choice explicitly discarded. Identity, conditional title and observation preserved; core edits saved unapproved. No files or queue changed."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

// Validate every saved choice against final effective metadata before applying
// exact server-derived values to its private copy. No competing path can win.
func (j Job) applyRecordingRelationships(base *Metadata) (*AcceptedRecordingRelationships, RelationshipEvidence, error) {
	c := j.RecordingRelationshipChoice()
	if c == nil {
		return nil, RelationshipEvidence{}, nil
	}
	fail := func(err error) (*AcceptedRecordingRelationships, RelationshipEvidence, error) {
		return nil, RelationshipEvidence{}, err
	}
	if j.Approved != nil || !j.CanLookup() || j.DraftRelationships != nil {
		return fail(errors.New("conditional relationships require first-only Review and explicit discard of competing legacy choices"))
	}
	if c.Source != j.Source || c.SourceHash != j.SourceHash || c.At.IsZero() || c.Seal == "" || c.Seal != c.reference() {
		return fail(errors.New("conditional relationship choice changed or lacks independent original-credit consent; discard and select again"))
	}
	if err := conditionalRelationshipNote(c.Note); err != nil {
		return fail(err)
	}
	a, err := j.prospectiveRecordingIdentity(*base)
	if err != nil {
		return fail(err)
	}
	p := j.RecordingRelationshipObservation()
	if a == nil || c.Identity != a.Reference() || p == nil || c.Observation != p.Reference() {
		return fail(errors.New("conditional relationship complete identity or observation reference changed; discard and select again"))
	}
	e, err := conditionalRelationshipEvidence(p, a)
	if err != nil {
		return fail(err)
	}
	if err = selectedConditionalRelationships(j.recordingRelationshipFields(e, *base), c.Keys, base.Tags, e.Hierarchy); err != nil {
		return fail(fmt.Errorf("conditional relationship fields: %w", err))
	}
	return &AcceptedRecordingRelationships{Origin: recordingRelationshipOrigin, Observation: *p, Choice: *c}, e, nil
}

func (j Job) checkAcceptedRecordingRelationships() error {
	a := j.AcceptedRecordingRelationships
	referenced := func(key string, e RelationshipEvidence, note string, at time.Time) error {
		if e.Conditional == nil {
			return nil
		}
		if a == nil || j.AcceptedRecordingIdentity == nil {
			return errors.New("conditional relationship provenance lost its complete retained evidence")
		}
		expected, err := conditionalRelationshipEvidence(&a.Observation, j.AcceptedRecordingIdentity)
		if err != nil {
			return err
		}
		if a.Origin != recordingRelationshipOrigin || a.Choice.Seal != a.Choice.reference() || a.Choice.At.IsZero() || conditionalRelationshipNote(a.Choice.Note) != nil || a.Choice.Identity != j.AcceptedRecordingIdentity.Reference() || a.Choice.Observation != a.Observation.Reference() || (!slices.Contains(a.Choice.Keys, key) && !(key == "WORK" && slices.Contains(a.Choice.Keys, hierarchyField))) || note != a.Choice.Note || !at.Equal(a.Choice.At) || !reflect.DeepEqual(expected, e) {
			return errors.New("accepted conditional relationship provenance changed")
		}
		return nil
	}
	for key, role := range j.Roles {
		if err := referenced(key, role.Evidence, role.Note, role.At); err != nil {
			return err
		}
	}
	if j.Work != nil {
		return referenced("WORK", j.Work.Evidence, j.Work.Note, j.Work.At)
	}
	return nil
}
