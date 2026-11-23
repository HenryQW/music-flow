package flow

import "errors"

// DiscardITunesEditionDraft removes only the unapproved decision. It also works
// after its evidence becomes stale; frozen initial reviews must first be unfrozen.
func (s *Store) DiscardITunesEditionDraft(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("separate consent is required to discard the eligibility decision")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanLookup() || j.ITunesEditionDraft() == nil {
		return errors.New("eligibility review changed, is frozen, or was already discarded")
	}
	j.RecordingSearch.Selected.ITunesEditionDraft = nil
	j.discardITunesEdition = true
	j.decision = "Unapproved iTunes digital-edition eligibility decision explicitly discarded; no metadata or processing changed."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}
