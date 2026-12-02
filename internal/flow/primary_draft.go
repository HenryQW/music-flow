package flow

import "maps"

// SavePrimaryDraft preserves a completed review when the submitted draft is unchanged.
func (s *Store) SavePrimaryDraft(id int64, rev int, sourceHash string, draft map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRelationshipSource(j, rev, sourceHash, true); err != nil {
		return err
	}
	legacyNote := j.LegacyBatchDraftNote()
	if legacyNote {
		j.DraftNote = ""
	}
	before, note := maps.Clone(j.Draft), j.DraftNote
	if err = j.setDraft(draft); err != nil {
		return err
	}
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	if maps.Equal(before, j.Draft) && note == j.DraftNote {
		return nil
	}
	if legacyNote {
		// The legacy note was cleared above; do not erase an explicitly entered identical note.
		j.InitialReview = nil
	}
	return s.save(&j)
}
