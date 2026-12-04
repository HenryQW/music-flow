package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RecordingRelationshipObservation is lookup evidence only. It is never a
// RelationshipPreview, field choice, title decision or accepted provenance.
// Revision is the original start revision; link cancellation never rebinds it.
type RecordingRelationshipObservation struct {
	Source, SourceHash, Authority string
	Number, Revision              int
	Status, Failure               string
	AttemptedAt, At               time.Time
	Inventory                     *RecordingReleaseObservation `json:",omitempty"`
	Recording                     *mbRecordingRelations        `json:",omitempty"`
	Hierarchy                     *WorkHierarchy               `json:",omitempty"`
}

func (p RecordingRelationshipObservation) EvidenceJSON() string {
	b, _ := json.MarshalIndent(p, "", "  ")
	return string(b)
}

func (j Job) RecordingRelationshipObservation() *RecordingRelationshipObservation {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.RelationshipObservation
	}
	return nil
}

// No shared identity consumer calls this first-only, observation-only gate.
func (j Job) recordingRelationshipIdentity() (*AcceptedRecordingIdentity, error) {
	if j.Approved != nil || !j.CanLookup() || j.RecordingIdentityDraft() == nil {
		return nil, errors.New("relationship observation needs a separately saved recording identity draft before the first approval, in Review with no pending work")
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, key := range Core {
		m.Tags[key] = strings.Split(j.Shown(key), "\n")
	}
	return j.prospectiveRecordingIdentity(m)
}

// The button binds the complete prospective identity and the previous attempt
// generation. No other ordinary action accepts or consumes this button.
func (j Job) RecordingRelationshipToken() string {
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return ""
	}
	number := 0
	if p := j.RecordingRelationshipObservation(); p != nil {
		number = p.Number
	}
	return fmt.Sprintf("%s:%d", a.Reference(), number)
}

func checkRecordingRelationshipSize(j Job) error {
	// Count current bytes too, before jobForSave can retire a prepared review.
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if len(b) > MaxInitialRecordBytes {
		return errors.New("current relationship observation job exceeds 524288 encoded bytes; no evidence was removed")
	}
	return checkRecordingObservationSize(j)
}

// Caller holds the store lock. Source bytes, output, complete identity and
// generation are checked even when the mutable job revision has not changed.
func (s *Store) currentRecordingRelationship(before Job) (Job, error) {
	j, err := s.current(before.ID, before)
	if err != nil {
		return j, err
	}
	p, saved := j.RecordingRelationshipObservation(), before.RecordingRelationshipObservation()
	if p == nil || saved == nil || p.Source != j.Source || p.SourceHash != j.SourceHash || j.Source != before.Source ||
		p.Number != saved.Number || p.Revision != saved.Revision || p.Authority != saved.Authority || p.Status != "incomplete" || !p.AttemptedAt.Equal(saved.AttemptedAt) {
		return j, errors.New("relationship observation attempt changed; late result was discarded")
	}
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return j, err
	}
	if a.Reference() != p.Authority {
		return j, errors.New("complete recording identity reference changed; relationship result was discarded")
	}
	if err = s.checkTitleSource(j); err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	if err == nil {
		err = s.recordingIdentityRelease(j, a.Binding)
	}
	if err == nil {
		err = checkRecordingRelationshipSize(j)
	}
	return j, err
}

func (s *Store) beginRecordingRelationship(id int64, rev int, token string, draft map[string]string) (Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, err
	}
	if j.Revision != rev || token == "" || token != j.RecordingRelationshipToken() {
		return j, errors.New("recording identity or relationship attempt changed; reload before requesting an observation")
	}
	if err = checkRecordingRelationshipSize(j); err != nil {
		return j, err
	}
	// Save core edits against the prior displayed proposal, before retiring
	// only this path's earlier relationship attempt and its evidence.
	if err = j.setDraft(draft); err != nil {
		return j, err
	}
	a, err := j.recordingRelationshipIdentity()
	if err != nil {
		return j, err
	}
	number := 1
	if p := j.RecordingRelationshipObservation(); p != nil {
		if p.Number < 1 || p.Number == int(^uint(0)>>1) {
			return j, errors.New("relationship observation generation is invalid")
		}
		number = p.Number + 1
	}
	j.RecordingSearch.Selected.RelationshipChoice = nil
	j.RecordingSearch.Selected.RelationshipObservation = &RecordingRelationshipObservation{Source: j.Source, SourceHash: j.SourceHash,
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
	j.decision = "Relationship observation started UNAPPROVED. Earlier relationship observation retired; core edits saved unapproved. No field or credit consent, metadata changes or processing permission."
	err = s.save(&j)
	return j, err
}

// ObserveRecordingRelationships makes only the explicitly requested bounded
// fresh inventory and exact recording requests. Nothing consumes its evidence.
func (s *Store) ObserveRecordingRelationships(ctx context.Context, id int64, rev int, token string, draft map[string]string) (int, error) {
	before, err := s.beginRecordingRelationship(id, rev, token, draft)
	if err != nil {
		return rev, err
	}
	rev = before.Revision
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	check := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, err := s.currentRecordingRelationship(before)
		return err
	}
	ctx = context.WithValue(ctx, providerRequestCheckKey{}, check)
	done, err := s.metadataJob(ctx)
	var inventory *RecordingReleaseObservation
	var recording *mbRecordingRelations
	var hierarchy *WorkHierarchy
	if err == nil {
		defer done()
		if err = check(); err == nil {
			a, _ := before.recordingRelationshipIdentity() // Already validated at start.
			var r mbRelease
			var layout ReleaseLayout
			r, layout, err = s.MusicBrainz.releaseLayout(ctx, a.Binding.Release)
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
					inventory = &RecordingReleaseObservation{Number: before.RecordingRelationshipObservation().Number, Title: r.Title, Layout: layout, Millis: millis, At: time.Now().UTC()}
				}
			}
			if err == nil {
				err = check()
			}
			if err == nil {
				var found mbRecordingRelations
				found, err = s.MusicBrainz.recordingRelations(ctx, a.Binding.Recording)
				if err == nil {
					err = ctx.Err()
				}
				if err == nil {
					err = check()
				}
				if err == nil && found.ID != a.Binding.Recording {
					err = errors.New("returned recording identifier differs from the exact requested recording")
				}
				if err == nil {
					recording = &found
					hierarchy, err = s.MusicBrainz.workHierarchy(ctx, found)
				}
			}
		}
	}
	return s.finishRecordingRelationship(ctx, before, inventory, recording, hierarchy, err)
}

// Keep the final source/reference check and bounded result/failure save under
// the same store lock. A late result cannot update a restored link snapshot.
func (s *Store) finishRecordingRelationship(ctx context.Context, before Job, inventory *RecordingReleaseObservation, recording *mbRecordingRelations, hierarchy *WorkHierarchy, err error) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rev := before.Revision
	j, stateErr := s.currentRecordingRelationship(before)
	if stateErr != nil {
		return rev, stateErr // Never attach even a failure to changed authority.
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	p := j.RecordingRelationshipObservation()
	p.At, p.Status = time.Now().UTC(), "observed"
	if err == nil {
		p.Inventory, p.Recording, p.Hierarchy = inventory, recording, hierarchy
		err = checkRecordingObservationSize(j)
	}
	if err != nil {
		// Refuse the entire result, never truncate evidence to fit or revive
		// an earlier observation. Local/cancelled failures are not responses.
		p.Inventory, p.Recording, p.Hierarchy, p.Status = nil, nil, nil, "failed"
		p.Failure = err.Error()
		if len(p.Failure) > 1000 {
			p.Failure = "Relationship observation failed; no result was saved. Request a new observation."
		}
	}
	if sizeErr := checkRecordingObservationSize(j); sizeErr != nil {
		return rev, errors.Join(err, sizeErr)
	}
	j.decision = "Relationship observation: " + p.Status + ". UNAPPROVED only; no field or credit consent, metadata, files or queue changed."
	if saveErr := s.save(&j); saveErr != nil {
		return rev, saveErr
	}
	return j.Revision, err
}
