package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// TrackCreditObservation is exact catalogue evidence, not field or role consent.
// Only a separately reviewed TrackArtistChoice can authorize its complete names.
// Revision is the original start revision; link cancellation never rebinds it.
type TrackCreditObservation struct {
	Source, SourceHash, Authority string
	Number, Revision              int
	Status, Failure               string
	AttemptedAt, At               time.Time
	Inventory                     *RecordingReleaseObservation `json:",omitempty"`
	Credit                        *TrackCreditEvidence         `json:",omitempty"`
}

func (p TrackCreditObservation) EvidenceJSON() string {
	b, _ := json.MarshalIndent(p, "", "  ")
	return string(b)
}

func (j Job) TrackCreditObservation() *TrackCreditObservation {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.TrackCreditObservation
	}
	return nil
}

// The button binds the complete prospective identity and the previous attempt
// generation. No other ordinary action accepts or consumes this button.
func (j Job) TrackCreditToken() string {
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return ""
	}
	number := 0
	if p := j.TrackCreditObservation(); p != nil {
		number = p.Number
	}
	return fmt.Sprintf("%s:%d", a.Reference(), number)
}

func checkTrackCreditSize(j Job) error {
	// Count current bytes too, before jobForSave can retire a prepared review.
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if len(b) > MaxInitialRecordBytes {
		return errors.New("current track artist-credit observation job exceeds 524288 encoded bytes; no evidence was removed")
	}
	return checkRecordingObservationSize(j)
}

// Caller holds the store lock. Source bytes, output, complete identity and
// generation are checked even when the mutable job revision has not changed.
func (s *Store) currentTrackCredit(before Job) (Job, error) {
	j, err := s.current(before.ID, before)
	if err != nil {
		return j, err
	}
	p, saved := j.TrackCreditObservation(), before.TrackCreditObservation()
	if p == nil || saved == nil || p.Source != j.Source || p.SourceHash != j.SourceHash || j.Source != before.Source ||
		p.Number != saved.Number || p.Revision != saved.Revision || p.Authority != saved.Authority || p.Status != "incomplete" || !p.AttemptedAt.Equal(saved.AttemptedAt) {
		return j, errors.New("track artist-credit observation attempt changed; late result was discarded")
	}
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return j, err
	}
	if a.Reference() != p.Authority {
		return j, errors.New("complete recording identity reference changed; track artist-credit result was discarded")
	}
	if err = s.checkTitleSource(j); err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	if err == nil {
		err = s.recordingIdentityRelease(j, a.Binding)
	}
	if err == nil {
		err = checkTrackCreditSize(j)
	}
	return j, err
}

func (s *Store) beginTrackCredit(id int64, rev int, token string, draft map[string]string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, err
	}
	if j.Revision != rev || token == "" || token != j.TrackCreditToken() {
		return j, errors.New("recording identity or track artist-credit attempt changed; reload before requesting an observation")
	}
	if err = checkTrackCreditSize(j); err != nil {
		return j, err
	}
	// Save core edits against the prior displayed proposal, before retiring
	// only this path's earlier track artist-credit attempt and its evidence.
	if err = j.setDraft(draft); err != nil {
		return j, err
	}
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return j, err
	}
	number := 1
	if p := j.TrackCreditObservation(); p != nil {
		if p.Number < 1 || p.Number == int(^uint(0)>>1) {
			return j, errors.New("track artist-credit observation generation is invalid")
		}
		number = p.Number + 1
	}
	j.RecordingSearch.Selected.TrackArtistChoice = nil
	j.RecordingSearch.Selected.TrackCreditObservation = &TrackCreditObservation{Source: j.Source, SourceHash: j.SourceHash,
		Authority: a.Reference(), Number: number, Revision: j.Revision + 1, Status: "incomplete", AttemptedAt: time.Now().UTC()}
	// Reuse the exact same checks before admission and before every send.
	if err = s.checkTitleSource(j); err != nil {
		return j, err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return j, err
	}
	if err = s.recordingIdentityRelease(j, a.Binding); err != nil {
		return j, err
	}
	if err = checkRecordingObservationSize(j); err != nil {
		return j, err
	}
	j.decision = "Track artist-credit observation started UNAPPROVED. Earlier track artist-credit observation retired; core edits saved unapproved. No ARTIST, role, identifier, metadata, identity, completed-import, queue or processing authority."
	err = s.save(&j)
	return j, err
}

// ObserveTrackCredit requests one fresh exact release without field or role
// consent. A separate TrackArtistChoice can review its complete exact names.
func (s *Store) ObserveTrackCredit(ctx context.Context, id int64, rev int, token string, draft map[string]string) (int, error) {
	before, err := s.beginTrackCredit(id, rev, token, draft)
	if err != nil {
		return rev, err
	}
	rev = before.Revision
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.currentTrackCredit(before)
		return err
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	var inventory *RecordingReleaseObservation
	var credit *TrackCreditEvidence
	if err == nil {
		defer done()
		if err = check(); err == nil {
			a, _ := before.recordingRelationshipIdentity() // Already validated at start.
			var r mbRelease
			var layout ReleaseLayout
			r, layout, credit, err = s.MusicBrainz.releaseTrackCredit(ctx, a.Binding.Release, a.Binding.ReleaseTrack)
			if err == nil {
				err = ctx.Err()
			}
			if err == nil {
				err = check()
			}
			if err == nil {
				e := evidence(r, Identifiers{Release: a.Binding.Release, ReleaseTrack: a.Binding.ReleaseTrack, Recording: a.Binding.Recording})
				e.SourceHash, e.At = before.SourceHash, time.Now().UTC()
				authority := PublishedRelationshipAuthority{Accepted: a, IDs: e.Identifiers}
				if problem := authority.checkFresh(before, r, layout, e); problem != "" {
					err = errors.New(problem)
				} else {
					millis := map[string]int64{}
					for _, medium := range r.Media {
						for _, track := range medium.Tracks {
							if track.Length != nil {
								millis[track.ID] = *track.Length
							}
						}
					}
					inventory = &RecordingReleaseObservation{Number: before.TrackCreditObservation().Number, Title: r.Title, Layout: layout, Millis: millis, At: time.Now().UTC()}
				}
			}
		}
	}
	return s.finishTrackCredit(ctx, before, inventory, credit, err)
}

// Keep the final source/reference check and bounded result/failure save under
// the same store lock. A late result cannot update a restored link snapshot.
func (s *Store) finishTrackCredit(ctx context.Context, before Job, inventory *RecordingReleaseObservation, credit *TrackCreditEvidence, err error) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rev := before.Revision
	j, stateErr := s.currentTrackCredit(before)
	if stateErr != nil {
		return rev, stateErr // Never attach even a failure to changed authority.
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	p := j.TrackCreditObservation()
	p.At, p.Status = time.Now().UTC(), "observed"
	if err == nil {
		p.Inventory, p.Credit = inventory, credit
		err = checkRecordingObservationSize(j)
	}
	if err != nil {
		// Refuse the entire result, never truncate evidence to fit or revive
		// an earlier observation. Local/cancelled failures are not responses.
		p.Inventory, p.Credit, p.Status = nil, nil, "failed"
		p.Failure = err.Error()
		if len(p.Failure) > 1000 {
			p.Failure = "Track artist-credit observation failed; no result was saved. Request a new observation."
		}
	}
	if sizeErr := checkRecordingObservationSize(j); sizeErr != nil {
		return rev, errors.Join(err, sizeErr)
	}
	j.decision = "Track artist-credit observation: " + p.Status + ". UNAPPROVED only; no ARTIST, role, identifier, metadata, identity, completed-import, queue or processing authority."
	if saveErr := s.save(&j); saveErr != nil {
		return rev, saveErr
	}
	return j.Revision, err
}
