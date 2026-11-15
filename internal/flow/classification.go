package flow

import (
	"errors"
	"maps"
	"strings"
	"time"
	"unicode/utf8"
)

// ClassificationDraft is a manual, unapproved statement about one reviewed
// source and release identity. It never supplies tags or another member's authority.
type ClassificationDraft struct {
	Source, SourceHash      string
	Identity                TitleChoice
	Result, Reference, Note string
	At                      time.Time
}

var errClassificationDraft = errors.New("classification draft is unapproved: review its saved evidence and explicitly discard it in Review before approval; this per-track draft grants no accepted edition or mapping authority")

func (j Job) ClassificationDraftProblem() string {
	_, err := j.relationshipDraftIdentity(j.Shown)
	if err != nil {
		return err.Error()
	}
	return ""
}

// SetClassificationDraft saves only this draft and History. Submitted core edits
// are checked on a private copy and remain unsaved in the ordinary form.
func (s *Store) SetClassificationDraft(id int64, rev int, sourceHash string, draft map[string]string, save bool, result, reference, note string, confirmed bool) error {
	if !confirmed {
		return errors.New("classification consent is required for this separate draft action")
	}
	reference, note = strings.TrimSpace(reference), strings.TrimSpace(note)
	if save {
		if result != "Classical" && result != "Non-classical" && result != "Uncertain" {
			return errors.New("classification result must be Classical, Non-classical or Uncertain")
		}
		if reference == "" || len(reference) > 2000 || !utf8.ValidString(reference) || strings.ContainsRune(reference, 0) {
			return errors.New("classification reference must contain 1 to 2000 bytes of valid catalogue reference text")
		}
		if note == "" || len(note) > 2000 || !utf8.ValidString(note) || strings.ContainsRune(note, 0) {
			return errors.New("classification reasoning must contain 1 to 2000 bytes of valid evidence text")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if err = s.checkRelationshipSource(j, rev, sourceHash, true); err != nil {
		return err
	}
	if save && j.DraftClassification != nil {
		return errors.New("discard the classification draft explicitly before saving a replacement")
	}
	if !save && j.DraftClassification == nil {
		return errors.New("no classification draft exists to discard")
	}
	// Do not let validation mutate saved manual edits through a shared map.
	review := j
	review.Draft = maps.Clone(j.Draft)
	if err = review.setDraft(draft); err != nil {
		return err
	}
	j.DraftClassification = nil
	j.decision = "Manual classification draft discarded. No metadata, files or queue changed; other form edits remain unsaved."
	if save {
		identity, err := review.relationshipDraftIdentity(review.Shown)
		if err != nil {
			return err
		}
		j.DraftClassification = &ClassificationDraft{Source: j.Source, SourceHash: j.SourceHash, Identity: *identity,
			Result: result, Reference: reference, Note: note, At: time.Now().UTC()}
		j.decision = "Manual classification draft saved UNAPPROVED with separate catalogue reference, reasoning and consent. Final approval is blocked until explicit discard; no metadata, files or queue changed."
	}
	return s.save(&j)
}
