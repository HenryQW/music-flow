package flow

import (
	"bytes"
	"encoding/json"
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
	Conversion               *ChineseTitlePreview          `json:",omitempty"`
	ArtistConversion         *ChineseArtistPreview         `json:",omitempty"`
	GenreConversion          *PublishedChineseGenrePreview `json:",omitempty"`
}

type trackCorrectionEvidenceError struct{}

func (*trackCorrectionEvidenceError) Error() string {
	return "unsupported saved track correction evidence"
}

// Refuse malformed saved corrections before a typed save can rewrite them.
func (c *TrackCorrection) UnmarshalJSON(raw []byte) error {
	names := []string{"Before", "Values", "Source", "SourceHash", "Note", "At"}
	var fields map[string]json.RawMessage
	if !validJSONUnicode(raw) || json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, append(names, "Conversion", "ArtistConversion", "GenreConversion")...) != nil {
		return &trackCorrectionEvidenceError{}
	}
	for _, name := range names {
		found := false
		for key, value := range fields {
			if strings.EqualFold(key, name) {
				found = len(value) > 0 && (name == "Before" || !bytes.Equal(bytes.TrimSpace(value), []byte("null")))
				if found && (name == "Before" || name == "Values") {
					var values []*string
					if json.Unmarshal(value, &values) != nil {
						found = false
					}
					for _, v := range values {
						if v == nil {
							found = false
						}
					}
				}
				break
			}
		}
		if !found {
			return &trackCorrectionEvidenceError{}
		}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Conversion") || strings.EqualFold(key, "ArtistConversion") || strings.EqualFold(key, "GenreConversion") {
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) || validateCorrectionConversion(value) != nil {
				return &trackCorrectionEvidenceError{}
			}
		}
	}
	type wire TrackCorrection
	var value wire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil {
		return &trackCorrectionEvidenceError{}
	}
	*c = TrackCorrection(value)
	return nil
}

// validateCorrectionConversion preserves old previews with absent fields while
// refusing present nulls that Go would rewrite as zero values.
func validateCorrectionConversion(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return &trackCorrectionEvidenceError{}
	}
	for key, value := range fields {
		if strings.EqualFold(key, "Originals") {
			var values []*string
			if json.Unmarshal(value, &values) != nil {
				return &trackCorrectionEvidenceError{}
			}
			for _, v := range values {
				if v == nil {
					return &trackCorrectionEvidenceError{}
				}
			}
			continue
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return &trackCorrectionEvidenceError{}
		}
	}
	return nil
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
	return s.correctTrack(id, rev, tags, note, sameIdentity, confirmed, nil, nil, nil)
}

func (s *Store) correctTrack(id int64, rev int, tags map[string][]string, note string, sameIdentity, confirmed bool, conversion *ChineseTitlePreview, artistConversion *ChineseArtistPreview, genreConversion *PublishedChineseGenrePreview) error {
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
		if key == "GENRE" && len(values) != 1 && genreConversion == nil {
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
	if conversion != nil {
		if j.Approved == nil || j.ChineseTitlePreview == nil || *j.ChineseTitlePreview != *conversion || conversion.Revision != rev || conversion.Source != j.Source || conversion.SourceHash != j.SourceHash || conversion.Original != j.Approved.Value("TITLE") || len(tags) != 1 || len(tags["TITLE"]) != 1 || tags["TITLE"][0] != conversion.Converted {
			return errors.New("the conversion preview is no longer current; preview it again")
		}
	}
	if artistConversion != nil {
		if err = s.checkChineseArtist(j); err != nil {
			return err
		}
		if !artistConversion.matches(j, tags, rev) {
			return errors.New("the artist conversion preview is no longer current; preview again")
		}
	}
	if genreConversion != nil {
		if err = s.checkPublishedChineseGenre(j); err != nil {
			return err
		}
		if !genreConversion.matches(j, tags, rev) {
			return errors.New("the genre conversion preview is no longer current; preview again")
		}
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
	var genreBefore *TrackCorrection
	genreSource := j.FieldSources["GENRE"]
	if genreConversion != nil {
		if c, ok := j.TrackCorrections["GENRE"]; ok {
			genreBefore = &c
		}
		if len(j.PublishedChineseGenreHistory) >= maxChineseTitleHistory {
			return errors.New("genre conversion history is full")
		}
	}
	var artistBefore *TrackCorrection
	artistSource := j.FieldSources["ARTIST"]
	if artistConversion != nil {
		if c, ok := j.TrackCorrections["ARTIST"]; ok {
			artistBefore = &c
		}
	}
	var fields []string
	for _, key := range []string{"TITLE", "ARTIST", "GENRE"} {
		values, selected := tags[key]
		if !selected {
			continue
		}
		j.TrackCorrections[key] = TrackCorrection{Before: slices.Clone(m.Tags[key]), Values: slices.Clone(values), Source: j.Source, SourceHash: hash, Note: note, At: at, Conversion: conversion}
		if key == "ARTIST" && artistConversion != nil {
			c := j.TrackCorrections[key]
			c.Note, c.ArtistConversion = "", artistConversion
			j.TrackCorrections[key] = c
		}
		if key == "GENRE" && genreConversion != nil {
			c := j.TrackCorrections[key]
			c.Note, c.GenreConversion = "", genreConversion
			j.TrackCorrections[key] = c
		}
		m.Tags[key], j.FieldSources[key] = slices.Clone(values), "manual"
		if conversion == nil && artistConversion == nil && genreConversion == nil {
			j.repinManualField(m, key)
		}
		fields = append(fields, key)
	}
	if err = m.Validate(); err != nil {
		return err
	}
	if genre && !slices.Equal(m.Published()["GENRE"], tags["GENRE"]) {
		return errors.New("GENRE would be omitted by the publication policy; no correction was saved")
	}
	if artistConversion != nil && len(j.ChineseArtistHistory) >= maxChineseTitleHistory {
		return errors.New("artist conversion history is full")
	}
	if conversion != nil && len(j.ChineseTitleHistory) >= maxChineseTitleHistory {
		return errors.New("conversion history is full; this title cannot be converted safely")
	}
	j.Approved = &m
	if conversion != nil {
		j.ChineseTitleHistory = append(j.ChineseTitleHistory, ChineseTitleDecision{Preview: *conversion, AcceptedAt: at})
	}
	if artistConversion != nil {
		j.ChineseArtistHistory = append(j.ChineseArtistHistory, ChineseArtistDecision{Preview: *artistConversion, PriorCorrection: artistBefore, PriorFieldSource: artistSource, AcceptedAt: at})
	}
	if genreConversion != nil {
		j.PublishedChineseGenreHistory = append(slices.Clone(j.PublishedChineseGenreHistory), PublishedChineseGenreDecision{Preview: *genreConversion, PriorCorrection: genreBefore, PriorFieldSource: genreSource, AcceptedAt: at})
	}
	j.Refresh, j.LyricRefresh, j.RelationshipPreview = nil, nil, nil
	j.queue()
	j.Message = "Direct correction approved: " + strings.Join(fields, ", ") + ". Separate original-credit evidence and confirmation of unchanged recording and exact edition saved. Other metadata and the output profile stay unchanged. The published copy stays until the replacement is validated. Waiting for the worker."
	if conversion != nil {
		j.Message = "Traditional Chinese title conversion approved from the saved title. Separate language evidence and confirmation of unchanged recording and exact edition saved. The published copy stays until the replacement is validated. Waiting for the worker."
	}
	if artistConversion != nil {
		j.Message = "Chinese artist conversion approved with separate language evidence and identity and replacement consents. The published copy stays until validated replacement."
	}
	if genre {
		j.Warning = m.Warnings()
		j.Message = "Direct correction approved: GENRE. Independent descriptive rationale, unchanged recording and exact edition confirmation, and replacement consent saved. This replaces the complete canonical genre set without classification or credit authority. Other metadata and the output profile stay unchanged. The published copy stays until the replacement is validated. Waiting for the worker."
		if err = checkPublishedArtistSize(j); err != nil {
			return err
		}
	}
	if genreConversion != nil {
		j.Message = "Chinese genre conversion approved with separate language evidence and identity and replacement consents. The published copy stays until validated replacement."
	}
	if len(j.ChineseTitleHistory) > 0 || len(j.ChineseArtistHistory) > 0 || len(j.PublishedChineseGenreHistory) > 0 {
		if err = checkRecordingObservationSize(j); err != nil {
			return fmt.Errorf("correction was not saved: %w", err)
		}
	}
	return s.save(&j)
}
