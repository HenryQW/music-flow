package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

// ClassificationDraft is a manual, unapproved statement about one reviewed
// source and release identity. It never supplies tags or another member's authority.
// AcceptConsent is a separate later consent; only individual final approval
// promotes the draft, which then records AcceptedAt as Job.Classification.
type ClassificationDraft struct {
	Source, SourceHash      string
	Identity                TitleChoice
	Result, Reference, Note string
	At                      time.Time
	AcceptConsent           time.Time                  `json:",omitzero"`
	AcceptedAt              time.Time                  `json:",omitzero"`
	Automatic               *ClassificationObservation `json:",omitempty"`
}

var errClassificationDraft = errors.New("classification draft is unapproved: explicitly discard it, or give a definite result its separate acceptance consent before individual approval; initial-library processing accepts no draft")

// classificationAcceptProblem applies the authority rules of final approval
// before consent, so consent and its button appear only for a result that this
// review can still approve. Final approval rechecks everything.
func (s *Store) classificationAcceptProblem(j Job) error {
	d := j.DraftClassification
	if d == nil {
		return errors.New("save a classification draft before accepting it")
	}
	if d.Automatic != nil {
		jobs, err := s.list()
		if err != nil {
			return err
		}
		m := Metadata{Tags: map[string][]string{}}
		for _, key := range Core {
			m.Tags[key] = strings.Split(j.Shown(key), "\n")
		}
		e, err := prospectiveITunesEdition(j, m, jobs)
		if err != nil {
			return err
		}
		if e == nil || e.Binding != d.Automatic.Edition {
			return errors.New("automatic classification edition changed; discard the draft and review again")
		}
	}
	switch d.Result {
	case "Classical":
		// A mapping is saved only before the first approval, from accepted
		// release composer authority at this exact position.
		if j.Approved != nil {
			return errors.New("Classical classification cannot be accepted in a different-identity review: its own classical mapping is first-approval only; discard the draft")
		}
		if _, err := s.classicalPage(j); err != nil {
			return fmt.Errorf("Classical classification needs this approval's own classical mapping, which is unavailable: %w", err)
		}
	case "Non-classical":
		if j.DraftClassical != nil || j.Classical != nil {
			return errors.New("Non-classical classification contradicts the classical mapping for this review; resolve one decision separately")
		}
		if j.Release != nil {
			record, err := s.composerRecord(j.Release.ID)
			if err != nil {
				return err
			}
			if !record.AcceptedAt.IsZero() {
				return errors.New("Non-classical classification cannot be accepted: the release has accepted composer authority, so approval needs this track's own classical mapping")
			}
		}
	default:
		return errors.New("an Uncertain classification stays held for review and cannot be accepted")
	}
	return nil
}

// ClassificationAcceptProblem explains why the saved draft cannot receive
// acceptance consent, or returns "" when the consent action is available.
func (s *Store) ClassificationAcceptProblem(j Job) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.classificationAcceptProblem(j); err != nil {
		return err.Error()
	}
	return ""
}

// checkClassificationAcceptance runs during individual final approval, after
// the classical mapping check. An accepted draft must still describe this exact
// source and reviewed identity. Classical acceptance needs this approval's own
// mapping from accepted release composer authority; Non-classical cannot accompany
// any mapping. Uncertain is never accepted.
func (j Job) checkClassificationAcceptance(base Metadata) error {
	d := j.DraftClassification
	if d == nil {
		return nil
	}
	if err := d.checkIdentity(j, base.Value); err != nil {
		return err
	}
	switch d.Result {
	case "Classical":
		if j.DraftClassical == nil {
			return errors.New("Classical classification can be accepted only with this approval's own classical mapping from accepted release composer authority; discard the draft or complete that mapping")
		}
	case "Non-classical":
		if j.DraftClassical != nil || j.Classical != nil {
			return errors.New("Non-classical classification contradicts the classical mapping for this approval; resolve one decision separately")
		}
	default:
		return errors.New("an Uncertain classification stays held for review and cannot be accepted; discard it before approval")
	}
	return nil
}

func (d ClassificationDraft) checkIdentity(j Job, value func(string) string) error {
	identity, err := j.relationshipDraftIdentity(value)
	if err != nil {
		return err
	}
	if d.Source != j.Source || d.SourceHash != j.SourceHash || !reflect.DeepEqual(*identity, d.Identity) {
		return errors.New("classification source or reviewed identity changed; discard the draft and review again")
	}
	if d.Automatic != nil {
		p := j.RecordingObservation()
		if p == nil || p.ClassificationObservation == nil || !reflect.DeepEqual(d.Automatic, p.ClassificationObservation) || j.ITunesEditionDraft() == nil || j.ITunesEditionDraft().Binding != d.Automatic.Edition || j.CollectionObservation == nil || j.CollectionObservation.Retained == nil || !sameClassificationWire(d.Automatic.Collection, j.CollectionObservation.Retained.Wire) {
			return errors.New("automatic classification evidence changed; discard the draft and review again")
		}
	}
	return nil
}

func sameClassificationWire(a, b []byte) bool {
	x, err := json.Marshal(json.RawMessage(a))
	if err != nil {
		return false
	}
	y, err := json.Marshal(json.RawMessage(b))
	return err == nil && bytes.Equal(x, y)
}

// AcceptClassificationDraft records a separate acceptance consent on the exact
// saved draft. It changes no metadata, approval, file or queue; final approval
// rechecks everything before promotion.
func (s *Store) AcceptClassificationDraft(id int64, rev int, sourceHash string, draft map[string]string, confirmed bool) error {
	if !confirmed {
		return errors.New("classification acceptance consent is required for this separate action")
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
	d := j.DraftClassification
	if d == nil {
		return errors.New("save a classification draft before accepting it")
	}
	if !d.AcceptConsent.IsZero() {
		return errors.New("classification acceptance consent is already saved; discard the draft to change it")
	}
	review := j
	review.Draft = maps.Clone(j.Draft)
	if err = review.setDraft(draft); err != nil {
		return err
	}
	if err = d.checkIdentity(review, review.Shown); err != nil {
		return err
	}
	if err = s.classificationAcceptProblem(review); err != nil {
		return err
	}
	accepted := *d
	accepted.AcceptConsent = time.Now().UTC()
	j.DraftClassification = &accepted
	j.decision = "Classification acceptance consent saved, still UNAPPROVED. Final approval rechecks the exact source, identity and classical mapping before recording it; no metadata, files or queue changed."
	return s.save(&j)
}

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
		j.decision = "Manual classification draft saved UNAPPROVED with separate catalogue reference, reasoning and consent. Final approval is blocked until explicit discard or separate acceptance consent; no metadata, files or queue changed."
	}
	return s.save(&j)
}
