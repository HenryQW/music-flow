package flow

import (
	"maps"
	"strings"
)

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
	unchanged := maps.Equal(before, j.Draft) && note == j.DraftNote
	if !unchanged && j.Approved == nil {
		const saved = "Primary fields saved for review. Processing still needs approval."
		switch {
		case j.Message == "" || j.Message == importReviewMessage:
			j.Message = saved
		case strings.HasSuffix(j.Message, manualReviewFailure):
			j.Message = strings.TrimSuffix(j.Message, manualReviewFailure) + saved
		case strings.HasSuffix(j.Message, expiredReview):
			j.Message = strings.TrimSuffix(j.Message, expiredReview) + saved
		}
	}
	if err = checkNumericReviewSize(j); err != nil {
		return err
	}
	if unchanged {
		return nil
	}
	if legacyNote {
		// The legacy note was cleared above; do not erase an explicitly entered identical note.
		j.InitialReview = nil
	}
	return s.save(&j)
}
