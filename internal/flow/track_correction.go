package flow

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// TrackCorrection records the exact values and independent field evidence for
// one manually corrected field. Its source version is never rewritten by a
// same-identity upgrade or link. Another identity cannot inherit this evidence.
type TrackCorrection struct {
	Before, Values           []string
	Source, SourceHash, Note string
	At                       time.Time
}

func (j Job) CanCorrectTrack() error {
	switch {
	case j.State != "published" || j.Pending != nil:
		return errors.New("title and artist correction needs a published track with no queued or active work or pending publication journal")
	case j.Approved == nil || j.SourceHash == "" || j.ApprovedSourceHash != j.SourceHash || strings.TrimSpace(j.ApprovalNote) == "":
		return errors.New("the current source needs saved written identity approval before correction")
	case len(j.Owned) == 0:
		return errors.New("title and artist correction needs owned published output to check")
	}
	return nil
}

// CanCorrectGenre adds the canonical optional-field boundary to direct correction.
// A genre description grants no classification, credit or provider authority.
func (j Job) CanCorrectGenre() error {
	if err := j.CanCorrectTrack(); err != nil {
		return err
	}
	for _, m := range []Metadata{*j.Approved, j.Proposed} {
		for key := range m.Tags {
			if normalized(key) == "GENRE" && key != "GENRE" {
				return errors.New("GENRE has a noncanonical raw alias; resolve it separately before correction")
			}
		}
	}
	for key := range j.Approved.Designated {
		if normalized(key) == "GENRE" {
			return errors.New("GENRE has an identifier or uncertain designation; correction cannot replace that decision")
		}
	}
	for key := range j.Approved.Verified {
		if normalized(key) == "GENRE" {
			return errors.New("GENRE has a verified-identifier decision; correction cannot replace that decision")
		}
	}
	for key := range j.FieldSources {
		if normalized(key) == "GENRE" && key != "GENRE" {
			return errors.New("GENRE has noncanonical field provenance; correction cannot replace it")
		}
	}
	return j.Approved.checkLyricContent()
}

// CorrectTrack changes selected fields only. All checks precede the single
// transaction that saves approval, field evidence, queue and generic History.
// Provider decisions remain historical identity evidence, not manual values.
func (s *Store) CorrectTrack(id int64, rev int, tags map[string][]string, note string, sameIdentity, confirmed bool) error {
	if !confirmed {
		return errors.New("correction consent is required for the selected values and queued replacement")
	}
	if !sameIdentity {
		return errors.New("confirm that the recording and exact edition remain unchanged")
	}
	_, genre := tags["GENRE"]
	note = strings.TrimSpace(note)
	if !utf8.ValidString(note) || note == "" || len(note) > 2000 {
		if genre {
			return errors.New("genre rationale must contain 1 to 2000 bytes of independent descriptive judgement or usable evidence")
		}
		return errors.New("correction evidence must contain 1 to 2000 bytes of original-credit evidence")
	}
	if genre && len(tags) != 1 {
		return errors.New("correct GENRE alone with its own descriptive rationale and replacement consent, separate from original-credit evidence")
	}
	if len(tags) == 0 {
		return errors.New("select Title or Artists, or both, to correct")
	}
	for key, values := range tags {
		if key != "TITLE" && key != "ARTIST" && key != "GENRE" {
			return fmt.Errorf("correction cannot change %s; select only Title or Artists", key)
		}
		if key == "GENRE" && len(values) != 1 {
			return errors.New("GENRE needs exactly one nonempty scalar value")
		}
		if len(values) == 0 || (key == "TITLE" && len(values) != 1) {
			return fmt.Errorf("%s needs a nonempty value; Title must have one value", key)
		}
		for _, value := range values {
			if !utf8.ValidString(value) || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("%s needs nonempty separate values without line breaks", key)
			}
		}
		if err := validateTags(map[string][]string{key: values}); err != nil {
			return fmt.Errorf("%s is invalid: %w", key, err)
		}
		// Ordinary Review trims the joined field, not each artist value.
		if text := strings.Join(values, "\n"); text != strings.TrimSpace(text) {
			return fmt.Errorf("%s cannot start or end with whitespace; ordinary Review would remove it", key)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev {
		return errors.New("track changed; reload before correcting title or artists")
	}
	if genre {
		err = j.CanCorrectGenre()
	} else {
		err = j.CanCorrectTrack()
	}
	if err != nil {
		return err
	}
	if genre {
		if err = checkPublishedArtistSize(j); err != nil {
			return err
		}
	}
	for key, values := range tags {
		if j.Classical != nil && key == "ARTIST" {
			return errors.New("principal artists are protected by accepted classical mapping")
		}
		if slices.Equal(values, j.Approved.Tags[key]) {
			return fmt.Errorf("%s is unchanged; select only fields with changed values", key)
		}
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	hash, err := rootHash(s.input, j.Source)
	if err != nil {
		return err
	}
	if hash != j.SourceHash {
		return errors.New("source changed; scan and review it before correcting title or artists")
	}
	m := *j.Approved
	m.Tags = maps.Clone(m.Tags)
	if j.FieldSources == nil {
		j.FieldSources = map[string]string{}
	}
	if j.TrackCorrections == nil {
		j.TrackCorrections = map[string]TrackCorrection{}
	}
	at := time.Now().UTC()
	var fields []string
	for _, key := range []string{"TITLE", "ARTIST", "GENRE"} {
		values, selected := tags[key]
		if !selected {
			continue
		}
		j.TrackCorrections[key] = TrackCorrection{Before: slices.Clone(m.Tags[key]), Values: slices.Clone(values), Source: j.Source, SourceHash: hash, Note: note, At: at}
		m.Tags[key], j.FieldSources[key] = slices.Clone(values), "manual"
		fields = append(fields, key)
	}
	if err = m.Validate(); err != nil {
		return err
	}
	if genre && !slices.Equal(m.Published()["GENRE"], tags["GENRE"]) {
		return errors.New("GENRE would be omitted by the publication policy; no correction was saved")
	}
	j.Approved = &m
	j.Refresh, j.LyricRefresh, j.RelationshipPreview = nil, nil, nil
	j.queue()
	j.Message = "Direct correction approved: " + strings.Join(fields, ", ") + ". Separate original-credit evidence and confirmation of unchanged recording and exact edition saved. Other metadata and the output profile stay unchanged. The published copy stays until the replacement is validated. Waiting for the worker."
	if genre {
		j.Warning = m.Warnings()
		j.Message = "Direct correction approved: GENRE. Independent descriptive rationale, unchanged recording and exact edition confirmation, and replacement consent saved. This replaces the complete canonical genre set without classification or credit authority. Other metadata and the output profile stay unchanged. The published copy stays until the replacement is validated. Waiting for the worker."
		if err = checkPublishedArtistSize(j); err != nil {
			return err
		}
	}
	return s.save(&j)
}
