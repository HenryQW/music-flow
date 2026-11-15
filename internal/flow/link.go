package flow

import (
	"encoding/json"
	"errors"
	"fmt"
)

// LinkReview holds only the unapproved fields that Link replaces. Source
// metadata and media stay on the job; no file or approved metadata is copied.
type LinkReview struct {
	Lookup                *Lookup
	Selected              *Selection
	Draft                 map[string]string
	DraftNote             string
	Query                 *Query
	MusicBrainz           *Evidence
	RecordingSearch       *RecordingSearch
	DraftTitle            *TitleChoice
	DraftITunesTitle      *ITunesTitleChoice
	DraftITunesArtist     *ITunesArtistChoice
	DraftArtistResolution *ArtistResolution
	DraftResolution       *TitleResolution
	DraftInstrumental     *InstrumentalDecision
	DraftClassification   *ClassificationDraft
	DraftClassical        *ClassicalMapping
	RelationshipPreview   *RelationshipPreview
	DraftRelationships    *RelationshipDraft
	DraftRelease          *ReleaseReuse
	DraftEditionReuse     json.RawMessage `json:",omitempty"`
	AcoustID              *Fingerprint
	ChosenLyrics          *LyricChoice
	Message               string
	Warning               string
}

// LinkPrior permits cancellation of this pair only at its post-link revisions.
// Later saves permanently close this window, even if the state returns to review.
type LinkPrior struct {
	Target                   int64
	Revision, TargetRevision int
	Review                   LinkReview
}

// canCancelLink checks saved decisions, not files. A legacy link without its
// prior review cannot be restored by guessing from the imported tags.
func (j Job) canCancelLink(old Job) error {
	p := j.LinkPrior
	switch {
	case p == nil:
		return errors.New("this link has no saved prior review; cancellation is not available")
	case p.Target != old.ID || j.Replaces != old.ID || old.ReplacedBy != j.ID:
		return errors.New("the linked pair changed; cancellation is not available")
	case j.Revision != p.Revision || old.Revision != p.TargetRevision:
		return errors.New("a track changed after linking; cancellation cannot discard later decisions")
	case j.State != "review" || old.State != "replaced" || j.Pending != nil || old.Pending != nil:
		return errors.New("cancellation needs the unchanged review before approval, with no worker or publication journal")
	}
	return nil
}

// cancelLinkCheck also checks both source versions, owned files and the
// release as it would be after restoration. Call with the store lock held.
func (s *Store) cancelLinkCheck(j, old Job) error {
	if e := j.canCancelLink(old); e != nil {
		return e
	}
	for _, track := range []Job{j, old} {
		h, e := rootHash(s.input, track.Source)
		if e != nil {
			return fmt.Errorf("source %s: %w", track.Source, e)
		}
		if h != track.SourceHash {
			return fmt.Errorf("source %s changed; cancellation is not available", track.Source)
		}
		if e = checkOwned(s.output, track.Owned); e != nil {
			return e
		}
	}
	if j.Release != nil {
		jobs, e := s.list()
		if e != nil {
			return e
		}
		// The moved membership is unchanged at the recorded revision. Check
		// the earlier approval, not an inferred membership or the new source.
		old.Release = j.Release
		var restored []Job
		for _, member := range members(jobs, old.Release.ID) {
			if member.ID != j.ID {
				restored = append(restored, member)
			}
		}
		if e = releaseConflict(append(restored, old)); e != nil {
			return fmt.Errorf("restored release conflicts: %w", e)
		}
	}
	return nil
}

// LinkCancellation returns the affected pair and any refusal for the consent
// page. It changes no state and checks again when consent is submitted.
func (s *Store) LinkCancellation(id int64) (j, old Job, blocked error, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err = s.get(id)
	if err != nil {
		return
	}
	if j.Replaces == 0 {
		blocked = errors.New("this track has no source link to cancel")
		return
	}
	old, err = s.get(j.Replaces)
	if err == nil {
		blocked = s.cancelLinkCheck(j, old)
	}
	return
}

// CancelLink restores a future link only before any intervening decision.
// Ownership, membership and the prior review are saved together, with their
// history events. No file is moved, written, removed or queued.
func (s *Store) CancelLink(id int64, rev int, target int64, targetRev int, confirmed bool) error {
	if !confirmed {
		return errors.New("confirm restoration of the earlier track and the new track's prior unapproved review")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.get(id)
	if e != nil {
		return e
	}
	old, e := s.get(target)
	if e != nil {
		return e
	}
	if j.Revision != rev || old.Revision != targetRev {
		return errors.New("a track changed; reload before cancelling the link")
	}
	if e = s.cancelLinkCheck(j, old); e != nil {
		return e
	}
	prior := j.LinkPrior.Review
	old.Owned, old.PublishedStem, old.Release = j.Owned, j.PublishedStem, j.Release
	old.State, old.ReplacedBy = "published", 0
	old.Message = fmt.Sprintf("Source link to job %d cancelled before approval. Ownership, filename stem and original release membership restored; no file changed or work queued.", j.ID)
	j.Approved, j.ApprovalNote, j.FieldSources, j.Correction = nil, "", nil, nil
	j.AcceptedRecordingIdentity = nil
	j.AcceptedRecordingRelationships = nil
	j.TrackCorrections = nil
	j.Owned, j.PublishedStem, j.Release, j.Replaces = nil, "", nil, 0
	j.Lookup, j.Selected, j.Draft, j.Query = prior.Lookup, prior.Selected, prior.Draft, prior.Query
	j.MusicBrainz, j.AcoustID, j.ChosenLyrics = prior.MusicBrainz, prior.AcoustID, prior.ChosenLyrics
	j.RecordingSearch = prior.RecordingSearch
	j.Title, j.DraftTitle, j.Roles, j.Work = nil, prior.DraftTitle, nil, nil
	j.Instrumental, j.DraftInstrumental = nil, prior.DraftInstrumental
	j.DraftClassification = prior.DraftClassification
	j.Classical, j.DraftClassical = nil, prior.DraftClassical
	j.RelationshipPreview, j.DraftRelationships = prior.RelationshipPreview, prior.DraftRelationships
	j.AcceptedRelease, j.DraftRelease = nil, prior.DraftRelease
	j.AcceptedEditionReuse, j.DraftEditionReuse, j.RetiredEditionReuse = nil, prior.DraftEditionReuse, nil
	// Only a preview current at linking can be current after exact restoration.
	if p := j.RelationshipPreview; p != nil && p.Revision == j.LinkPrior.Revision-1 {
		p.Revision = j.Revision + 1
	}
	j.ITunesTitle, j.TitleResolution = nil, nil
	j.RefreshedTitleResolution = nil
	j.ITunesArtist, j.DraftITunesArtist = nil, prior.DraftITunesArtist
	j.ArtistResolution, j.DraftArtistResolution = nil, prior.DraftArtistResolution
	j.RefreshedArtist = nil
	j.DraftITunesTitle, j.DraftResolution = prior.DraftITunesTitle, prior.DraftResolution
	j.DraftNote, j.Message, j.Warning = prior.DraftNote, prior.Message, prior.Warning
	j.LinkPrior = nil
	j.decision = fmt.Sprintf("Source link to job %d cancelled before approval. Prior unapproved review restored; no file changed or work queued.", old.ID)
	if old.RefreshedArtist != nil {
		if err := checkPublishedArtistSize(old); err != nil {
			return err
		}
	}
	return s.save(&j, &old)
}
