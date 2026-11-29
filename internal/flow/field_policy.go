package flow

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// A lock pins the review value. Matching consent is independent.
type FieldPolicy struct {
	Locked       bool    `json:",omitempty"`
	ExcludeMatch bool    `json:",omitempty"`
	CoreValue    string  `json:",omitempty"` // Editable review default, including an explicit blank.
	Duration     float64 `json:",omitempty"` // Measured source duration when DURATION is locked.
	Digest       string  `json:",omitempty"` // Binds exact values without duplicating long lyric or custom tags.
}

func (j Job) PolicyFields() []string {
	keys := map[string]bool{}
	for _, k := range Core {
		keys[k] = true
	}
	for _, k := range []string{"ARTWORK", "DATE", "GENRE", "LYRICS", "COMPOSER", "CONDUCTOR", "WORK", "LANGUAGE", "DURATION", "ACOUSTID_FINGERPRINT"} {
		keys[k] = true
	}
	for k := range j.Proposed.Tags {
		keys[k] = true
	}
	if j.Approved != nil {
		for k := range j.Approved.Tags {
			keys[k] = true
		}
	}
	for k := range j.FieldPolicies {
		keys[k] = true
	}
	return slices.Sorted(maps.Keys(keys))
}

func (j Job) MatchExcluded(key string) bool {
	for k, p := range j.FieldPolicies {
		if p.ExcludeMatch && strings.EqualFold(k, key) {
			return true
		}
	}
	return false
}

func fieldDigest(m Metadata, k string) string {
	var v any = m.Tags[k]
	switch k {
	case "LYRICS":
		v = []any{m.Tags[k], m.Lyrics, m.TimedLyrics}
	case "ARTWORK":
		v = []any{m.Tags[k], m.ArtworkSHA256, m.ArtworkBytes}
	}
	b, _ := json.Marshal(v) // Only strings, slices, integers and booleans above.
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (j Job) checkLockedMetadata() error {
	for k, p := range j.FieldPolicies {
		if !p.Locked {
			continue
		}
		m := j.Approved
		if m == nil {
			// Editable core fields have their own pinned review value. Other fields
			// still come from the source, so a rescan must respect their locks.
			if slices.Contains(Core, k) {
				continue
			}
			m = &j.Proposed
		}
		if p.Digest != fieldDigest(*m, k) || k == "DURATION" && p.Duration != j.Duration {
			return fmt.Errorf("%s is locked; unlock this field to apply an external change", k)
		}
	}
	return nil
}

func guardFieldPolicyEdit(before, after Job) error {
	if maps.Equal(before.FieldPolicies, after.FieldPolicies) {
		return nil
	}
	if !after.fieldPolicyEdit || before.Revision != after.Revision {
		return errors.New("field controls changed; reload this song")
	}
	return nil
}

// Explicit manual corrections move the pin with the operator's edit.
func (j *Job) repinManualField(m Metadata, k string) {
	p := j.FieldPolicies[k]
	if !p.Locked {
		return
	}
	p.Digest = fieldDigest(m, k)
	if slices.Contains(Core, k) {
		p.CoreValue = m.Value(k)
	}
	if p != j.FieldPolicies[k] {
		j.FieldPolicies = maps.Clone(j.FieldPolicies)
		j.FieldPolicies[k] = p
		j.fieldPolicyEdit = true
	}
}

// Both tracks' restrictions survive a link. Incompatible incoming locks block it.
func (j *Job) inheritFieldPolicies(old Job) {
	if len(old.FieldPolicies) == 0 {
		return
	}
	merged := maps.Clone(old.FieldPolicies)
	for k, p := range j.FieldPolicies {
		inherited := merged[k]
		if p.Locked {
			inherited.Digest, inherited.CoreValue, inherited.Duration, inherited.Locked = p.Digest, p.CoreValue, p.Duration, true
		}
		inherited.ExcludeMatch = inherited.ExcludeMatch || p.ExcludeMatch
		merged[k] = inherited
	}
	j.FieldPolicies, j.fieldPolicyEdit = merged, true
}

// SetFieldPolicies replaces the flags from a revision-checked review. Snapshots are always derived locally.
func (s *Store) SetFieldPolicies(id int64, rev int, policies map[string]FieldPolicy, draft map[string]string) error {
	s.automationDispatch.Lock()
	defer s.automationDispatch.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	j, body, err := s.getWithBody(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || scanBusy(j) || j.ReplacedBy != 0 {
		return errors.New("track changed or is busy; reload before changing field controls")
	}
	if len(draft) > 0 {
		if j.State != "review" {
			return errors.New("only a track in review can save manual inputs")
		}
		if err = j.setDraft(draft); err != nil {
			return err
		}
	}
	fields := j.PolicyFields()
	next := map[string]FieldPolicy{}
	for k, selection := range policies {
		if !slices.Contains(fields, k) {
			return fmt.Errorf("unknown metadata field %q", k)
		}
		if !selection.Locked && !selection.ExcludeMatch {
			continue
		}
		p := FieldPolicy{Locked: selection.Locked, ExcludeMatch: selection.ExcludeMatch}
		if p.Locked {
			if prior := j.FieldPolicies[k]; prior.Locked {
				p.CoreValue, p.Digest, p.Duration = prior.CoreValue, prior.Digest, prior.Duration
			} else {
				m := j.Proposed
				if j.Approved != nil {
					m = *j.Approved
				}
				if slices.Contains(Core, k) {
					p.CoreValue = j.Shown(k)
					if j.Approved == nil {
						m.Tags = map[string][]string{k: strings.Split(p.CoreValue, "\n")}
					}
				}
				p.Digest = fieldDigest(m, k)
				if k == "DURATION" {
					p.Duration = j.Duration
				}
			}
		}
		next[k] = p
	}
	cancelMatch := false
	if s.autoMatchJob == id && s.autoMatchCancel != nil {
		for k, p := range next {
			if p.ExcludeMatch && !j.MatchExcluded(k) {
				cancelMatch = true
				break
			}
		}
	}
	j.FieldPolicies, j.fieldPolicyEdit = next, true
	j.decision = "Updated metadata field controls."
	if err := s.saveIfBody(&j, body); err != nil {
		return err
	}
	if cancelMatch {
		s.autoMatchCancel()
	}
	return nil
}

func (j Job) fingerprintExcluded() bool {
	return j.MatchExcluded("DURATION") || j.MatchExcluded("ACOUSTID_FINGERPRINT")
}

// Keep excluded fields out of comparisons without modifying the source snapshot.
func (j Job) matchFields(m Metadata) Metadata {
	if len(j.FieldPolicies) == 0 {
		return m
	}
	m.Tags = maps.Clone(m.Tags)
	for key := range m.Tags {
		if j.MatchExcluded(key) {
			delete(m.Tags, key)
		}
	}
	return m
}
