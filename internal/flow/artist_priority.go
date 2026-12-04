package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// TrackArtistChoice approves one complete exact-name representation, not roles.
// All three consent times and full identity/observation references stay exact.
type TrackArtistChoice struct {
	Source, SourceHash, Identity, Observation   string
	Values                                      []string
	Note, ApplicabilityNote                     string
	ArtistAt, RepresentationAt, ApplicabilityAt time.Time
	Seal                                        string
}

func (c TrackArtistChoice) reference() string {
	c.Seal = ""
	return recordingRelationshipHash(c)
}

// ArtistOutcome keeps attempt, credit presence and independent eligibility apart.
// Saved observations remain visible even after this proposal becomes stale.
type ArtistOutcome struct {
	Source, Attempt, Presence, Eligibility, Reason, Failure string
	ITunes                                                  *ITunesArtistChoice     `json:",omitempty"`
	MusicBrainz                                             *TrackArtistChoice      `json:",omitempty"`
	Observation                                             *TrackCreditObservation `json:",omitempty"`
	QQMusic                                                 *QQMusicSelection       `json:",omitempty"`
}

type ArtistResolution struct {
	Order    []string
	Provider string
	Values   []string
	Outcomes []ArtistOutcome
}

func (r ArtistResolution) EvidenceJSON() string {
	b, _ := json.MarshalIndent(r, "", "  ")
	return string(b)
}

const ArtistOrderField = "artist_order"

func (j Job) TrackArtistChoice() *TrackArtistChoice {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.TrackArtistChoice
	}
	return nil
}

func (p TrackCreditObservation) Reference() string { return recordingRelationshipHash(p) }

// Recheck the complete saved fresh inventory against the independent inspection.
// This is deliberately artist-specific and supplies no shared identity authority.
func trackArtistValues(p *TrackCreditObservation, a *AcceptedRecordingIdentity) ([]string, error) {
	bad := errors.New("track artist observation or complete identity changed; review or discard the artist choice")
	if p == nil || a == nil || p.Source != a.Binding.Source || p.SourceHash != a.Binding.SourceHash || p.Authority != a.Reference() || p.Number < 1 || p.Revision < 1 || p.Status != "observed" || p.Failure != "" || p.At.IsZero() || p.AttemptedAt.IsZero() || p.Inventory == nil || p.Credit == nil {
		return nil, bad
	}
	inventory, saved, b := p.Inventory, a.Inspection.Preview, a.Binding
	if saved == nil || inventory.Number != p.Number || inventory.At.IsZero() || !text(inventory.Title) || checkRecordingIdentityLayout(inventory.Layout) != nil || inventory.Layout.Release != b.Release || inventory.Layout.Media != saved.Layout.Media || len(inventory.Layout.Positions) != len(saved.Layout.Positions) {
		return nil, bad
	}
	positions := map[string]LayoutPosition{}
	for _, position := range inventory.Layout.Positions {
		positions[position.ReleaseTrack] = position
	}
	for _, old := range saved.Layout.Positions {
		fresh, ok := positions[old.ReleaseTrack]
		if !ok || fresh.Disc != old.Disc || fresh.Track != old.Track || fresh.Tracks != old.Tracks || fresh.Recording != old.Recording {
			return nil, bad
		}
		if millis, oldMillis := inventory.Millis[old.ReleaseTrack], saved.Millis[old.ReleaseTrack]; millis > 0 && oldMillis > 0 && !durationWithin(millis, float64(oldMillis)/1000, 3000) {
			return nil, bad
		}
	}
	for id, millis := range inventory.Millis {
		if _, ok := positions[id]; !ok || millis < 0 {
			return nil, bad
		}
	}
	position, ok := positions[b.ReleaseTrack]
	if !ok || position.Recording != b.Recording || position.Disc != b.Disc || position.Track != b.Track || position.Tracks != b.Tracks || !reflect.DeepEqual(position, p.Credit.Position) || inventory.Millis[b.ReleaseTrack] <= 0 || !durationWithin(inventory.Millis[b.ReleaseTrack], b.SourceSeconds, 3000) {
		return nil, bad
	}
	if p.Credit.Status != "supplied" || len(p.Credit.Entries) == 0 || len(p.Credit.Entries) > maxTrackCreditEntries {
		return nil, errors.New("no complete supplied release-track artist credit is selectable; absent evidence stays unapproved")
	}
	names, ids := []string{}, map[string]bool{}
	for i, entry := range p.Credit.Entries {
		if !text(entry.Name) || entry.Name != strings.TrimSpace(entry.Name) || !mbid.MatchString(entry.Artist.ID) || ids[entry.Artist.ID] || slices.Contains(names, entry.Name) || (entry.Joinphrase != "" && !text(entry.Joinphrase)) || (i == len(p.Credit.Entries)-1 && entry.Joinphrase != "") {
			return nil, errors.New("artist credit cannot represent all exact names safely: invalid or padded text, repeated name or artist identifier, or nonempty final join phrase; evidence was kept")
		}
		ids[entry.Artist.ID] = true
		names = append(names, entry.Name)
	}
	return names, nil
}

func artistMetadata(j Job, value func(string) string) Metadata {
	m := j.Proposed
	m.Tags = map[string][]string{}
	for key, values := range j.Proposed.Tags {
		m.Tags[key] = values
	}
	for _, key := range Core {
		m.Tags[key] = strings.Split(value(key), "\n")
	}
	return m
}

func (j Job) trackArtistEvidence(m Metadata) (*AcceptedRecordingIdentity, []string, error) {
	if j.Approved != nil || !j.CanLookup() || j.Classical != nil || j.DraftClassical != nil || j.DraftClassification != nil {
		return nil, nil, errors.New("MusicBrainz artist choice requires first-only Review without a competing classical mapping or unresolved classification draft")
	}
	for key := range m.Tags {
		if normalized(key) == "ARTIST" && key != "ARTIST" {
			return nil, nil, errors.New("artist credit conflicts with an exact raw tag alias; evidence was kept")
		}
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return nil, nil, err
	}
	values, err := trackArtistValues(j.TrackCreditObservation(), a)
	return a, values, err
}

func (j Job) checkTrackArtistChoice(m Metadata) error {
	c := j.TrackArtistChoice()
	if c == nil {
		return nil
	}
	a, values, err := j.trackArtistEvidence(m)
	if err != nil {
		return err
	}
	if c.Source != j.Source || c.SourceHash != j.SourceHash || c.ArtistAt.IsZero() || c.RepresentationAt.IsZero() || c.ApplicabilityAt.IsZero() || originalRecordingTitleNote(c.Note) != nil || originalRecordingTitleNote(c.ApplicabilityNote) != nil || c.Seal == "" || c.Seal != c.reference() || c.Identity != a.Reference() || c.Observation != j.TrackCreditObservation().Reference() || !slices.Equal(values, c.Values) {
		return errors.New("saved MusicBrainz artist choice, applicability evidence or three independent consents changed or are missing; discard and review again")
	}
	return nil
}

func (j Job) TrackArtistProblem() string {
	_, _, err := j.trackArtistEvidence(artistMetadata(j, j.Shown))
	if err != nil {
		return err.Error()
	}
	return ""
}

func (j Job) TrackArtistValues() []string {
	_, values, err := j.trackArtistEvidence(artistMetadata(j, j.Shown))
	if err != nil {
		return nil
	}
	return values
}

func (j Job) TrackArtistToken() string {
	if j.TrackArtistProblem() != "" {
		return ""
	}
	return j.TrackCreditObservation().Reference()
}

func (j Job) TrackArtistDiscardToken() string {
	if c := j.TrackArtistChoice(); c != nil {
		return recordingRelationshipHash(c)
	}
	return ""
}

func (s *Store) checkArtistOrder(order string) error {
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("artist source order changed or is missing; reload and explicitly resolve artists with the displayed order")
	}
	return nil
}

// Check current capacity before edits can shrink a record or retire a review.
// This locked local save never grants processing or provider-request authority.
func (s *Store) artistReview(id int64, rev int, draft map[string]string, check func(*Job) error) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, err
	}
	if j.Revision != rev || !j.CanLookup() || j.Approved != nil {
		return j, errors.New("artist review changed or is not first approval; reload before this action")
	}
	if err = checkTrackCreditSize(j); err != nil {
		return j, err
	}
	// Compare with the old proposal before selection, discard or resolution.
	if err = j.setDraft(draft); err != nil {
		return j, err
	}
	if err = check(&j); err != nil {
		return j, err
	}
	err = s.save(&j)
	return j, err
}

// Choosing names neither changes identity nor grants processing permission.
func (s *Store) ReviewTrackArtists(id int64, rev int, token string, draft map[string]string, note, applicabilityNote string, artistConsent, representationConsent, applicabilityConsent bool) (int, error) {
	if !artistConsent || !representationConsent || !applicabilityConsent {
		return rev, errors.New("MusicBrainz artist, exact-name representation and non-classical applicability consents are all independently required")
	}
	if originalRecordingTitleNote(note) != nil {
		return rev, errors.New("MusicBrainz artist evidence needs 1 to 2000 valid bytes without surrounding whitespace for exact-edition original/performance credits")
	}
	if originalRecordingTitleNote(applicabilityNote) != nil {
		return rev, errors.New("MusicBrainz artist applicability evidence needs 1 to 2000 valid bytes without surrounding whitespace: establish the non-classical rule for this recording and exact edition, and every displayed name as a performing artist, not merely a composer")
	}
	j, err := s.artistReview(id, rev, draft, func(j *Job) error {
		if err := s.checkArtistOrder(draft[ArtistOrderField]); err != nil {
			return err
		}
		if j.TrackArtistChoice() != nil {
			return errors.New("discard the saved MusicBrainz artist choice before replacement")
		}
		a, values, err := j.trackArtistEvidence(artistMetadata(*j, j.Shown))
		if err != nil {
			return err
		}
		if token == "" || token != j.TrackCreditObservation().Reference() {
			return errors.New("track artist observation changed; reload before selection")
		}
		if err = s.checkArtistSource(*j, a); err != nil {
			return err
		}
		if err = s.checkTrackArtistClassical(*j); err != nil {
			return err
		}
		now := time.Now().UTC()
		c := &TrackArtistChoice{Source: j.Source, SourceHash: j.SourceHash, Identity: a.Reference(), Observation: token, Values: values, Note: note, ApplicabilityNote: applicabilityNote, ArtistAt: now, RepresentationAt: now, ApplicabilityAt: now}
		c.Seal = c.reference()
		j.RecordingSearch.Selected.TrackArtistChoice = c
		if err = j.checkArtistChoices(artistMetadata(*j, j.Shown)); err != nil {
			return err
		}
		j.DraftArtistResolution = j.resolveArtists(s.settings.Priority, j.Shown)
		j.decision = "Complete exact MusicBrainz artist names saved UNAPPROVED with independent original/performance-credit and non-classical applicability evidence, plus separate artist, representation and applicability consents. Artist priority explicitly resolved with displayed order. No role, identity, identifier, files or processing authority."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

var errComposerRecordRead = errors.New("cannot read saved composer record")

func (s *Store) checkTrackArtistClassical(j Job) error {
	return s.checkTrackArtistClassicalObserved(j, nil)
}

func (s *Store) checkTrackArtistClassicalObserved(j Job, observations composerObservations) error {
	return checkTrackArtistClassicalUsing(s.db, j, observations)
}

func checkTrackArtistClassicalUsing(q holdQuery, j Job, observations composerObservations) error {
	if j.Release != nil {
		p, err := composerRecordObserved(q, j.Release.ID, observations)
		if err != nil {
			return errors.Join(errComposerRecordRead, err)
		}
		if !p.AcceptedAt.IsZero() {
			return errors.New("accepted Classical edition requires its independent principal mapping; track artist evidence was kept")
		}
	}
	return nil
}

func (s *Store) checkArtistSource(j Job, a *AcceptedRecordingIdentity) error {
	if err := s.checkTitleSource(j); err != nil {
		return err
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	if a != nil {
		return s.recordingIdentityRelease(j, a.Binding)
	}
	return nil
}

func (s *Store) DiscardTrackArtists(id int64, rev int, token string, draft map[string]string, consent bool) (int, error) {
	if !consent {
		return rev, errors.New("MusicBrainz artist discard consent is required separately")
	}
	j, err := s.artistReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil || token == "" || token != j.TrackArtistDiscardToken() {
			return errors.New("MusicBrainz artist choice changed; reload before discard")
		}
		if err := s.checkArtistSource(*j, nil); err != nil {
			return err
		}
		j.RecordingSearch.Selected.TrackArtistChoice = nil
		// Keep the displayed resolution. Only explicit resolve can rerank it.
		j.decision = "MusicBrainz artist choice explicitly discarded. Complete observation and old artist proposal retained; explicitly resolve artists before final approval. Core edits saved against the old proposal. No files or queue changed."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

func (j Job) checkArtistChoices(m Metadata) error {
	if err := j.checkTrackArtistChoice(m); err != nil {
		return err
	}
	// Nonwinning iTunes decisions must remain valid independently too.
	if c := j.DraftITunesArtist; c != nil {
		if originalRecordingTitleNote(c.Note) != nil || c.Revision < 1 {
			return errors.New("saved iTunes artist evidence or consent revision changed; review or discard it")
		}
		if problem := j.artistChoiceProblem(m.Value); problem != "" {
			return errors.New(problem)
		}
	}
	return nil
}

func (j Job) resolveArtists(order []string, value func(string) string) *ArtistResolution {
	r := &ArtistResolution{Order: slices.Clone(order), Provider: "imported", Values: slices.Clone(j.Proposed.Tags["ARTIST"])}
	for _, source := range order {
		o := ArtistOutcome{Source: source, Attempt: "unqueried", Presence: "unknown", Eligibility: "ineligible", Reason: "not connected for artist selection"}
		switch source {
		case "iTunes":
			o.Attempt, o.Failure = j.itunesAttempt()
			if p := j.Lookup; p != nil && !p.At.IsZero() {
				o.Presence = "absent"
			}
			if j.Selection() != nil {
				o.Presence = "supplied"
			}
			o.ITunes = j.DraftITunesArtist
			o.Reason = j.artistChoiceProblem(value)
			if o.Reason == "" {
				o.Eligibility = "eligible"
			}
		case "QQ Music":
			o.QQMusic, _ = j.checkedQQMusicSelection()
			if o.QQMusic != nil && o.QQMusic.ArtistEvidence != "" && !j.FieldPolicies["ARTIST"].Locked {
				o.Attempt, o.Presence, o.Eligibility, o.Reason = "succeeded", "supplied", "eligible", ""
			}
		case "MusicBrainz":
			o.Observation = j.TrackCreditObservation()
			if p := o.Observation; p != nil {
				o.Attempt, o.Failure = p.Status, p.Failure
				if p.Status == "observed" {
					o.Attempt = "succeeded"
				}
				if p.Credit != nil {
					o.Presence = p.Credit.Status
				}
			}
			o.MusicBrainz = j.TrackArtistChoice()
			o.Reason = "this exact track credit has no independent original/performance-credit, representation and non-classical applicability decision"
			if o.MusicBrainz != nil {
				if err := j.checkTrackArtistChoice(artistMetadata(j, value)); err != nil {
					o.Reason = err.Error()
				} else {
					o.Reason, o.Eligibility = "", "eligible"
				}
			}
		}
		if r.Provider == "imported" && o.Eligibility == "eligible" {
			r.Provider = source
			if source == "iTunes" {
				r.Values = []string{o.ITunes.Selection.Artist}
			} else if source == "QQ Music" {
				r.Values = []string{o.QQMusic.Candidate.Artist}
			} else {
				r.Values = slices.Clone(o.MusicBrainz.Values)
			}
		}
		r.Outcomes = append(r.Outcomes, o)
	}
	return r
}

func (s *Store) ResolveArtists(id int64, rev int, draft map[string]string, order string) (int, error) {
	j, err := s.artistReview(id, rev, draft, func(j *Job) error {
		if j.Approved != nil {
			return errors.New("artist priority is limited to first approval; different-identity iTunes review stays separate")
		}
		if err := s.checkArtistOrder(order); err != nil {
			return err
		}
		if err := j.checkArtistChoices(artistMetadata(*j, j.Shown)); err != nil {
			return err
		}
		a, err := j.prospectiveRecordingIdentity(artistMetadata(*j, j.Shown))
		if err != nil {
			return err
		}
		if err = s.checkArtistSource(*j, a); err != nil {
			return err
		}
		if j.TrackArtistChoice() != nil {
			if err = s.checkTrackArtistClassical(*j); err != nil {
				return err
			}
		}
		j.DraftArtistResolution = j.resolveArtists(s.settings.Priority, j.Shown)
		j.decision = "Artist priority explicitly resolved with displayed current order. Manual edits stay first; imported ordered artists are fallback. No provider request, identity, role, identifier, files or processing authority."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

func (j Job) checkArtistResolution(order []string, m Metadata) error {
	if j.Approved != nil {
		return nil
	}
	if j.DraftClassical != nil {
		if err := j.mappingConflicts(j.DraftClassical.Tags, m); err != nil {
			return err
		}
	}
	if err := j.checkArtistChoices(m); err != nil {
		return err
	}
	r := j.DraftArtistResolution
	if r == nil {
		if j.TrackArtistChoice() != nil || j.DraftITunesArtist != nil {
			return errors.New("explicitly resolve artists before first approval")
		}
		return nil
	}
	if !slices.Equal(r.Order, order) || !reflect.DeepEqual(r, j.resolveArtists(order, m.Value)) {
		return errors.New("artist order or evidence changed; explicitly resolve artists with the displayed current order before final approval")
	}
	return nil
}

func (j Job) ArtistResolutionProblem(order []string) string {
	m := artistMetadata(j, j.Shown)
	if d := j.FirstChineseArtist; d != nil {
		if err := j.checkFirstChineseArtist(order, m); err != nil {
			return err.Error()
		}
		m.Tags["ARTIST"] = slices.Clone(d.Preview.Originals)
	}
	if err := j.checkArtistResolution(order, m); err != nil {
		return err.Error()
	}
	return ""
}

func checkArtistResolutionSize(r *ArtistResolution) error {
	if r == nil {
		return nil
	}
	for _, o := range r.Outcomes {
		if o.Observation != nil {
			b, err := json.Marshal(o)
			if err != nil {
				return err
			}
			if len(b) > maxRecordingObservationBytes {
				return fmt.Errorf("retained artist observation exceeds %d encoded bytes; no evidence was truncated", maxRecordingObservationBytes)
			}
		}
	}
	return nil
}
