package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

const artistPriorityRefresh = "Artist priority"

type artistRefreshRequestKey struct{}

// Only this new artist path adds the extra pre-dispatch/pre-pacing checks.
// Existing title and relationship permission and retry contracts stay unchanged.
func checkArtistProviderBoundary(ctx context.Context) error {
	if ctx.Value(artistRefreshRequestKey{}) != nil {
		return checkProviderRequest(ctx)
	}
	return nil
}

// PublishedArtistAuthority is field-specific lookup permission for this exact
// source. Historical identity and title decisions never supply this permission.
type PublishedArtistAuthority struct {
	ITunes      *ITunesArtistChoice        `json:",omitempty"`
	Choice      *TrackArtistChoice         `json:",omitempty"`
	Observation *TrackCreditObservation    `json:",omitempty"`
	Identity    *AcceptedRecordingIdentity `json:",omitempty"`
}

type ArtistRefreshOutcome struct {
	Source, Attempt, Presence, Eligibility, Reason, Failure string
	Authority                                               *PublishedArtistAuthority `json:",omitempty"`
	Selection                                               *Selection                `json:",omitempty"`
	Observation                                             *TrackCreditObservation   `json:",omitempty"`
}

// ArtistRefreshPreview retains exact authorities and fresh results separately
// from the immutable first-approval ArtistResolution.
type ArtistRefreshPreview struct {
	Order                                  []string
	Source, SourceHash, Snapshot, Provider string
	Saved, Values                          []string
	Outcomes                               []ArtistRefreshOutcome
	Complete                               bool
}

func (p ArtistRefreshPreview) EvidenceJSON() string {
	b, _ := json.MarshalIndent(p, "", "  ")
	return string(b)
}

// ArtistRefreshDecision is current field provenance, not identity or roles.
// The full preview keeps nonwinning failures, exact joins and all authorities.
type ArtistRefreshDecision struct {
	Preview                                     ArtistRefreshPreview
	Number                                      int
	Note, ApplicabilityNote                     string
	ArtistAt, RepresentationAt, ApplicabilityAt time.Time
}

func (d ArtistRefreshDecision) EvidenceJSON() string {
	b, _ := json.MarshalIndent(d, "", "  ")
	return string(b)
}

func (j Job) artistRefreshAuthorities(order []string) ([]ArtistRefreshOutcome, error) {
	var outcomes []ArtistRefreshOutcome
	for _, source := range order {
		o := ArtistRefreshOutcome{Source: source, Attempt: "unqueried", Presence: "unknown", Eligibility: "ineligible", Reason: "no independently reviewed artist authority for this exact source"}
		switch source {
		case "iTunes":
			c := j.ITunesArtist
			if c != nil && c.Source == j.Source && c.Selection.SourceHash == j.SourceHash {
				if c.At.IsZero() || c.Revision < 1 || originalRecordingTitleNote(c.Note) != nil {
					return nil, errors.New("current-source iTunes artist decision lacks complete evidence or consent")
				}
				if problem := j.itunesArtistProblem(&c.Selection, j.Approved.Value); problem != "" {
					return nil, errors.New(problem)
				}
				o.Authority = &PublishedArtistAuthority{ITunes: c}
			}
		case "MusicBrainz":
			var found *ArtistOutcome
			if r := j.ArtistResolution; r != nil {
				for i := range r.Outcomes {
					if r.Outcomes[i].Source == source {
						if found != nil {
							return nil, errors.New("retained MusicBrainz artist outcome is ambiguous")
						}
						found = &r.Outcomes[i]
					}
				}
			}
			if found != nil && found.MusicBrainz != nil {
				c := found.MusicBrainz
				if c.Source == j.Source && c.SourceHash == j.SourceHash {
					a := j.AcceptedRecordingIdentity
					if found.Attempt != "succeeded" || found.Presence != "supplied" || found.Eligibility != "eligible" || found.Reason != "" || found.Failure != "" || a == nil || a.Binding.Source != j.Source || a.Binding.SourceHash != j.SourceHash || a.Binding.SourceSeconds != j.Duration {
						return nil, errors.New("retained current-source MusicBrainz artist outcome or accepted identity is incomplete")
					}
					if err := j.checkPublishedAcceptedEvidence(); err != nil {
						return nil, err
					}
					if err := j.acceptedRelationshipContradictions(*a); err != nil {
						return nil, err
					}
					values, err := trackArtistValues(found.Observation, a)
					if err != nil {
						return nil, err
					}
					if c.ArtistAt.IsZero() || c.RepresentationAt.IsZero() || c.ApplicabilityAt.IsZero() || originalRecordingTitleNote(c.Note) != nil || originalRecordingTitleNote(c.ApplicabilityNote) != nil || c.Seal == "" || c.Seal != c.reference() || c.Identity != a.Reference() || c.Observation != found.Observation.Reference() || !slices.Equal(values, c.Values) {
						return nil, errors.New("retained MusicBrainz artist evidence, applicability or original independent consents changed")
					}
					o.Authority = &PublishedArtistAuthority{Choice: c, Observation: found.Observation, Identity: a}
				}
			}
		default:
			o.Reason = "not connected for artist refresh"
		}
		if o.Authority != nil {
			o.Eligibility, o.Reason = "eligible", "not queried"
		}
		outcomes = append(outcomes, o)
	}
	return outcomes, nil
}

func (j Job) CanPriorityArtistRefresh() error {
	if err := j.canRefreshPublished(); err != nil {
		return err
	}
	if j.Source == "" || j.SourceHash == "" {
		return errors.New("artist refresh needs an exact approved source path and hash")
	}
	if j.FieldPolicies["ARTIST"].Locked {
		return errors.New("ARTIST is locked; unlock it before refreshing the artist")
	}
	_, corrected := j.TrackCorrections["ARTIST"]
	if j.FieldSources["ARTIST"] == "manual" || corrected {
		return errors.New("manual ARTIST corrections stay protected, including equal text")
	}
	if j.Classical != nil || j.DraftClassical != nil || j.DraftClassification != nil || j.FieldSources["ARTIST"] == classicalSource {
		return errors.New("classical mappings and unresolved classification cannot use artist priority refresh")
	}
	if len(j.Owned) == 0 {
		return errors.New("artist refresh needs owned published output to check")
	}
	if strings.TrimSpace(j.ApprovalNote) == "" {
		return errors.New("the current source needs explicit written identity approval")
	}
	if err := j.Approved.Validate(); err != nil {
		return err
	}
	for _, m := range []Metadata{j.Proposed, *j.Approved} {
		for key := range m.Tags {
			if normalized(key) == "ARTIST" && key != "ARTIST" {
				return errors.New("raw artist aliases require review, not artist refresh")
			}
		}
	}
	outcomes, err := j.artistRefreshAuthorities([]string{"iTunes", "MusicBrainz"})
	if err != nil {
		return err
	}
	for _, o := range outcomes {
		if o.Authority != nil {
			return nil
		}
	}
	return errors.New("artist refresh needs complete separately reviewed artist authority bound to this exact source path and hash; historical links, title decisions and identity alone give no authority")
}

func (j Job) PriorityArtistRefreshable() bool { return j.CanPriorityArtistRefresh() == nil }

// Normalize only fields written by preview saves. All other source, approval,
// consent, identity and field decisions participate, even without a revision.
func artistRefreshSnapshot(j Job, peers []Job) string {
	j.Refresh, j.InitialReview = nil, nil
	j.Revision, j.Message = 0, ""
	return recordingRelationshipHash(struct {
		Job   Job
		Peers []Job
	}{j, peers})
}

func checkPublishedArtistSize(j Job) error {
	if err := checkTrackCreditSize(j); err != nil {
		return err
	}
	var previews []*ArtistRefreshPreview
	if j.Refresh != nil {
		previews = append(previews, j.Refresh.Artist)
	}
	if j.RefreshedArtist != nil {
		previews = append(previews, &j.RefreshedArtist.Preview)
	}
	for _, p := range previews {
		if p == nil {
			continue
		}
		for _, o := range p.Outcomes {
			for _, evidence := range []any{o.Authority, o.Observation, o.Selection} {
				b, err := json.Marshal(evidence)
				if err != nil {
					return err
				}
				if len(b) > maxRecordingObservationBytes {
					return errors.New("complete artist refresh observation exceeds 131072 encoded bytes; no evidence was truncated")
				}
			}
		}
	}
	return nil
}

// Caller holds the store lock. Freeze complete release peers, not a folder or
// title-derived edition. Rechecks refuse membership or accepted-value changes.
func (s *Store) artistRefreshPeers(j Job) ([]Job, error) {
	if err := s.checkTrackArtistClassical(j); err != nil {
		return nil, err
	}
	jobs, err := s.list()
	if err != nil {
		return nil, err
	}
	if err = checkRelease(jobs, j, *j.Approved); err != nil {
		return nil, err
	}
	var peers []Job
	for _, peer := range jobs {
		if peer.ID == j.ID {
			continue
		}
		if j.Release != nil && peer.Release != nil && peer.Release.ID == j.Release.ID || j.Release == nil && peer.Release == nil && filepath.Dir(peer.Source) == filepath.Dir(j.Source) {
			peers = append(peers, peer)
		}
	}
	if a := j.AcceptedRecordingIdentity; a != nil && a.Binding.Source == j.Source && a.Binding.SourceHash == j.SourceHash {
		if err = s.recordingIdentityRelease(j, a.Binding); err != nil {
			return nil, err
		}
	}
	return peers, nil
}

func (s *Store) currentArtistRefresh(before Job) (Job, error) {
	j, err := s.get(before.ID)
	if err != nil {
		return j, err
	}
	if j.Revision != before.Revision || j.Refresh == nil || before.Refresh == nil || j.Refresh.From() != artistPriorityRefresh || j.Refresh.Number != before.Refresh.Number || j.Refresh.Revision != j.Revision || j.Refresh.SourceHash != j.SourceHash || j.Refresh.Artist == nil || before.Refresh.Artist == nil {
		return j, errors.New("artist refresh changed; late response or stale consent was refused")
	}
	if err = j.CanPriorityArtistRefresh(); err != nil {
		return j, err
	}
	if err = checkPublishedArtistSize(j); err != nil {
		return j, err
	}
	p := j.Refresh.Artist
	authorities, err := j.artistRefreshAuthorities(p.Order)
	if err != nil {
		return j, err
	}
	if len(authorities) != len(p.Outcomes) {
		return j, errors.New("complete artist authority inventory changed")
	}
	for i, authority := range authorities {
		if p.Outcomes[i].Source != authority.Source || !reflect.DeepEqual(p.Outcomes[i].Authority, authority.Authority) {
			return j, errors.New("exact saved artist authority changed")
		}
	}
	if !slices.Equal(p.Saved, j.Approved.Tags["ARTIST"]) {
		return j, errors.New("saved artist array changed")
	}
	if !slices.Equal(p.Order, s.settings.Priority) || !reflect.DeepEqual(p, before.Refresh.Artist) {
		return j, errors.New("artist order or exact preview changed; request a new preview")
	}
	peers, err := s.artistRefreshPeers(j)
	if err != nil {
		return j, err
	}
	if p.Source != j.Source || p.SourceHash != j.SourceHash || p.Snapshot != artistRefreshSnapshot(j, peers) {
		return j, errors.New("artist source, release membership or complete authority changed; request a new preview")
	}
	// Unlike a publication action, refusal changes no job or prior evidence.
	if err = s.checkTitleSource(j); err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	return j, err
}

func (s *Store) beginArtistRefresh(id int64, rev int, order string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, err
	}
	if j.Revision != rev {
		return j, errors.New("track changed; reload before artist refresh")
	}
	if err = s.checkArtistOrder(order); err != nil {
		return j, err
	}
	if err = j.CanPriorityArtistRefresh(); err != nil {
		return j, err
	}
	if err = checkPublishedArtistSize(j); err != nil {
		return j, err
	}
	if err = s.checkTitleSource(j); err != nil {
		return j, err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return j, err
	}
	peers, err := s.artistRefreshPeers(j)
	if err != nil {
		return j, err
	}
	outcomes, err := j.artistRefreshAuthorities(s.settings.Priority)
	if err != nil {
		return j, err
	}
	number := 1
	if j.Refresh != nil {
		if j.Refresh.Number < 1 || j.Refresh.Number == int(^uint(0)>>1) {
			return j, errors.New("refresh generation is invalid")
		}
		number = j.Refresh.Number + 1
	}
	p := &ArtistRefreshPreview{Order: slices.Clone(s.settings.Priority), Source: j.Source, SourceHash: j.SourceHash, Snapshot: artistRefreshSnapshot(j, peers), Provider: "saved", Saved: slices.Clone(j.Approved.Tags["ARTIST"]), Values: slices.Clone(j.Approved.Tags["ARTIST"]), Outcomes: outcomes}
	j.Refresh = &Refresh{Number: number, Revision: j.Revision + 1, SourceHash: j.SourceHash, At: time.Now().UTC(), Provider: artistPriorityRefresh, Artist: p, Failure: "Artist refresh is incomplete. Request a new preview; no application is authorized."}
	j.Message = "Artist priority refresh started with the displayed order and exact current-source artist authorities. Earlier preview retired. Approval and files stay unchanged."
	if err = checkPublishedArtistSize(j); err != nil {
		return j, err
	}
	err = s.save(&j)
	return j, err
}

// PreviewPriorityArtistRefresh uses only the existing clients' admission,
// dispatch, pacing and transient retry. Every boundary repeats the same check.
func (s *Store) PreviewPriorityArtistRefresh(ctx context.Context, id int64, rev int, order string) error {
	before, err := s.beginArtistRefresh(id, rev, order)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.currentArtistRefresh(before)
		return err
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	ctx = context.WithValue(ctx, artistRefreshRequestKey{}, true)
	p := *before.Refresh.Artist
	p.Outcomes = slices.Clone(p.Outcomes)
	done, admissionErr := s.metadataJob(ctx)
	if admissionErr == nil {
		defer done()
		admissionErr = check()
	}
	if admissionErr == nil {
		for i := range p.Outcomes {
			o := &p.Outcomes[i]
			if o.Authority == nil {
				continue
			}
			if p.Provider != "saved" {
				o.Reason = "not needed after a higher-ranked eligible artist list"
				continue
			}
			if err = check(); err != nil {
				return err
			}
			o.Attempt, o.Reason = "succeeded", ""
			var values []string
			if o.Source == "iTunes" {
				var observed artistITunesWire
				observed, err = s.Catalogue.artistLookup(ctx, o.Authority.ITunes.Selection)
				if err == nil {
					o.Presence, o.Selection = observed.Presence, observed.Selection
					if o.Selection != nil {
						o.Selection.SourceHash, o.Selection.At = before.SourceHash, time.Now().UTC()
						saved, fresh := o.Authority.ITunes.Selection, o.Selection
						if fresh.Disc != saved.Disc || fresh.Discs != saved.Discs || fresh.Track != saved.Track || fresh.Tracks != saved.Tracks {
							o.Reason = "iTunes positions or totals changed"
						} else {
							o.Reason = before.itunesArtistProblem(fresh, before.Approved.Value)
						}
						if o.Reason == "" {
							values = []string{fresh.Artist}
						}
					}
				}
			} else {
				a := o.Authority.Identity
				var release mbRelease
				var layout ReleaseLayout
				var credit *TrackCreditEvidence
				release, layout, credit, err = s.MusicBrainz.artistTrackCredit(ctx, a.Binding.Release, a.Binding.ReleaseTrack)
				if err == nil {
					millis := map[string]int64{}
					for _, medium := range release.Media {
						for _, track := range medium.Tracks {
							if track.Length != nil {
								millis[track.ID] = *track.Length
							}
						}
					}
					now := time.Now().UTC()
					observation := &TrackCreditObservation{Source: before.Source, SourceHash: before.SourceHash, Authority: a.Reference(), Number: before.Refresh.Number, Revision: before.Revision, Status: "observed", AttemptedAt: before.Refresh.At, At: now, Inventory: &RecordingReleaseObservation{Number: before.Refresh.Number, Title: release.Title, Layout: layout, Millis: millis, At: now}, Credit: credit}
					o.Observation, o.Presence = observation, credit.Status
					// trackArtistValues rechecks full inventory and exact occurrence,
					// then the same whole-list representation as first approval.
					values, err = trackArtistValues(observation, a)
					if err != nil {
						o.Reason, err = err.Error(), nil
					}
				}
			}
			if e := check(); e != nil {
				return e
			}
			if ctx.Err() != nil {
				admissionErr = ctx.Err()
				o.Attempt, o.Eligibility, o.Failure = "cancelled", "ineligible", admissionErr.Error()
				break
			}
			var provider *ProviderError
			var malformed *artistResponseError
			switch {
			case errors.As(err, &provider):
				o.Attempt, o.Eligibility, o.Failure = "failed", "ineligible", provider.Message
			case errors.As(err, &malformed):
				o.Attempt, o.Eligibility, o.Presence, o.Failure = "malformed", "ineligible", "unknown", malformed.Error()
			case err != nil:
				return err
			case len(values) == 0:
				o.Eligibility = "ineligible"
				if o.Reason == "" {
					o.Reason = "no supplied eligible artist value; approved ordered values stay unchanged"
				}
			default:
				p.Provider, p.Values = o.Source, slices.Clone(values)
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, stateErr := s.currentArtistRefresh(before)
	if stateErr != nil {
		return stateErr
	}
	if ctx.Err() != nil {
		admissionErr = ctx.Err()
	}
	if admissionErr != nil {
		for i := range p.Outcomes {
			if p.Outcomes[i].Attempt == "unqueried" && p.Outcomes[i].Authority != nil {
				p.Outcomes[i].Reason = "not queried: local admission or cancellation stopped this operation"
			}
		}
		j.Refresh.Failure = "Artist refresh stopped locally: " + admissionErr.Error()
	} else {
		p.Complete, j.Refresh.Failure = true, ""
	}
	j.Refresh.Artist, j.Refresh.At, j.Refresh.Revision = &p, time.Now().UTC(), j.Revision+1
	j.Message = "Artist priority refresh outcomes saved separately. Approved values and files stay unchanged; new independent review is required for changed values."
	if err = checkPublishedArtistSize(j); err != nil {
		return err
	}
	if err = s.save(&j); err != nil {
		return err
	}
	return admissionErr
}

func (j Job) PriorityArtistOffered() bool {
	if j.CanPriorityArtistRefresh() != nil || j.Refresh == nil || j.Refresh.From() != artistPriorityRefresh || j.Refresh.Revision != j.Revision || j.Refresh.Failure != "" || j.Refresh.Artist == nil {
		return false
	}
	p := j.Refresh.Artist
	return p.Complete && p.Provider != "saved" && !slices.Equal(p.Saved, p.Values)
}

func (s *Store) ApplyPriorityArtistRefresh(id int64, rev, number int, order, token, note, applicabilityNote string, artistConsent, representationConsent, applicabilityConsent bool) error {
	if !artistConsent || originalRecordingTitleNote(note) != nil {
		return errors.New("artist consent and independent original/performance-credit evidence are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if rev < 1 || number < 1 || j.Revision != rev || j.Refresh == nil || j.Refresh.Number != number || j.Refresh.Artist == nil || token == "" || token != recordingRelationshipHash(j.Refresh.Artist) {
		return errors.New("artist preview or exact evidence changed; request a new preview")
	}
	if err = s.checkArtistOrder(order); err != nil {
		return err
	}
	j, err = s.currentArtistRefresh(j)
	if err != nil {
		return err
	}
	if !j.PriorityArtistOffered() {
		return errors.New("no changed complete artist list is offered; equal arrays grant no new provenance")
	}
	p := j.Refresh.Artist
	var winner *ArtistRefreshOutcome
	for i := range p.Outcomes {
		o := &p.Outcomes[i]
		if o.Source == p.Provider {
			if winner != nil {
				return errors.New("ambiguous selected artist source")
			}
			winner = o
		}
	}
	if winner == nil || winner.Attempt != "succeeded" || winner.Eligibility != "eligible" || winner.Authority == nil {
		return errors.New("artist preview lacks a complete eligible selected source")
	}
	if p.Provider == "MusicBrainz" {
		if !representationConsent || !applicabilityConsent || originalRecordingTitleNote(applicabilityNote) != nil {
			return errors.New("separate exact-name representation consent and non-classical applicability evidence and consent are required")
		}
		values, err := trackArtistValues(winner.Observation, winner.Authority.Identity)
		if err != nil {
			return err
		}
		if !slices.Equal(values, p.Values) {
			return errors.New("complete MusicBrainz outgoing artist representation changed")
		}
	} else if p.Provider == "iTunes" {
		c, saved := winner.Selection, winner.Authority.ITunes
		if c == nil || saved == nil || c.Store != saved.Selection.Store || c.CollectionID != saved.Selection.CollectionID || c.TrackID != saved.Selection.TrackID || c.Disc != saved.Selection.Disc || c.Discs != saved.Selection.Discs || c.Track != saved.Selection.Track || c.Tracks != saved.Selection.Tracks || !slices.Equal(p.Values, []string{c.Artist}) {
			return errors.New("exact iTunes artist changed")
		}
		if problem := j.itunesArtistProblem(c, j.Approved.Value); problem != "" {
			return errors.New(problem)
		}
	} else {
		return errors.New("unsupported artist refresh source")
	}
	m := *j.Approved
	m.Tags = maps.Clone(m.Tags)
	m.Tags["ARTIST"] = slices.Clone(p.Values)
	if err = m.Validate(); err != nil {
		return err
	}
	now := time.Now().UTC()
	d := &ArtistRefreshDecision{Preview: *p, Number: number, Note: note, ArtistAt: now}
	if p.Provider == "MusicBrainz" {
		d.ApplicabilityNote, d.RepresentationAt, d.ApplicabilityAt = applicabilityNote, now, now
	}
	if p.Provider == "iTunes" {
		j.ITunesArtist = &ITunesArtistChoice{Source: j.Source, Selection: *winner.Selection, Note: note, At: now, Revision: j.Revision + 1}
	}
	j.RefreshedArtist, j.Approved, j.Refresh = d, &m, nil
	j.FieldSources = maps.Clone(j.FieldSources)
	if j.FieldSources == nil {
		j.FieldSources = map[string]string{}
	}
	j.FieldSources["ARTIST"] = p.Provider
	j.queue()
	j.Warning = m.Warnings()
	j.Message = fmt.Sprintf("Artist priority refresh approved: ARTIST from %s. Historical artist resolution and all unrelated metadata stay unchanged. Previous files stay until normal validated replacement.", p.Provider)
	if err = checkPublishedArtistSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (j Job) PriorityArtistPreviewToken() string {
	if j.Refresh == nil || j.Refresh.Artist == nil {
		return ""
	}
	return recordingRelationshipHash(j.Refresh.Artist)
}
