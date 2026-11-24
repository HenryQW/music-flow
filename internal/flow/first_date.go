package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// FirstDate is an unapproved, source-bound release-date decision.
type FirstDate struct {
	Correction TrackCorrection
	Present    bool
}

type firstDateEvidenceError struct{}

func (*firstDateEvidenceError) Error() string { return "unsupported saved date evidence" }

func (g *FirstDate) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, "Correction", "Present") != nil {
		return &firstDateEvidenceError{}
	}
	for _, name := range []string{"Correction", "Present"} {
		found := false
		for key, value := range fields {
			if strings.EqualFold(key, name) {
				found = len(value) > 0 && !bytes.Equal(bytes.TrimSpace(value), []byte("null"))
				break
			}
		}
		if !found {
			return &firstDateEvidenceError{}
		}
	}
	type wire FirstDate
	var value wire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil {
		return &firstDateEvidenceError{}
	}
	*g = FirstDate(value)
	return nil
}

func (j Job) FirstDateTags() map[string][]string {
	out := map[string][]string{}
	for key, values := range j.Proposed.Tags {
		if normalized(key) == "DATE" {
			out[key] = values
		}
	}
	return out
}

func (j Job) CanReviewFirstDate() bool {
	return j.CanLookup() && j.Approved == nil && j.ApprovedSourceHash == "" && j.Replaces == 0
}

func checkFirstDateBoundary(j Job, m Metadata) error {
	for _, metadata := range []Metadata{j.Proposed, m} {
		for k := range metadata.Tags {
			if normalized(k) == "DATE" && k != "DATE" {
				return errors.New("DATE has a noncanonical raw alias; the date decision is ambiguous")
			}
		}
		for k := range metadata.Designated {
			if normalized(k) == "DATE" {
				return errors.New("DATE has an identifier or uncertain designation; review that decision separately")
			}
		}
		for k := range metadata.Verified {
			if normalized(k) == "DATE" {
				return errors.New("DATE has a verified identifier decision; review that decision separately")
			}
		}
	}
	for k := range j.FieldSources {
		if normalized(k) == "DATE" {
			return errors.New("DATE already has field provenance; the first decision cannot replace it")
		}
	}
	for k := range j.TrackCorrections {
		if normalized(k) == "DATE" {
			return errors.New("DATE already has correction evidence; the first decision cannot replace it")
		}
	}
	return nil
}

func validateFirstDate(value, note string) error {
	if !utf8.ValidString(note) || strings.TrimSpace(note) == "" || len(strings.TrimSpace(note)) > 2000 {
		return errors.New("date rationale must contain 1 to 2000 bytes of independent evidence")
	}
	layout := ""
	switch len(value) {
	case 4:
		layout = "2006"
	case 7:
		layout = "2006-01"
	case 10:
		layout = "2006-01-02"
	}
	if layout == "" || strings.HasPrefix(value, "0000") {
		return errors.New("DATE must be a valid year, year-month or calendar date")
	}
	t, err := time.Parse(layout, value)
	if err != nil || t.Format(layout) != value {
		return errors.New("DATE must be a valid year, year-month or calendar date")
	}
	return nil
}

func (j Job) requireManualDateDiscard() error {
	if j.DraftDate != nil {
		return errors.New("discard the separate manual DATE decision before changing its review")
	}
	return nil
}

// SetFirstDate saves or discards only an unapproved date decision.
func (s *Store) SetFirstDate(id int64, rev int, sourceHash, value, note string, save, confirmed bool) error {
	if !confirmed {
		return errors.New("separate date decision consent is required")
	}
	if save {
		if strings.ContainsRune(note, 0) {
			return errors.New("date rationale cannot contain a null character")
		}
		if err := validateFirstDate(value, note); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.SourceHash != sourceHash || !j.CanReviewFirstDate() {
		return errors.New("first review or source changed; reload before changing DATE")
	}
	if save && j.DraftDate != nil {
		return errors.New("discard the saved date decision before replacing it")
	}
	if !save && j.DraftDate == nil {
		return errors.New("no date decision exists to discard")
	}
	if save {
		if err = checkFirstDateBoundary(j, j.Proposed); err != nil {
			return err
		}
	}
	if save {
		h, err := rootHash(s.input, j.Source)
		if err != nil {
			return err
		}
		if h != j.SourceHash {
			return errors.New("source changed; scan and review it before changing DATE")
		}
		before, present := j.Proposed.Tags["DATE"]
		j.DraftDate = &FirstDate{Correction: TrackCorrection{Before: slices.Clone(before), Values: []string{value}, Source: j.Source, SourceHash: h, Note: strings.TrimSpace(note), At: time.Now().UTC()}, Present: present}
		j.decision = "Unapproved manual DATE decision saved with separate date rationale and consent."
	} else {
		j.DraftDate = nil
		j.discardFirstDate = true
		j.decision = "Unapproved manual DATE decision discarded."
	}
	return s.save(&j)
}

func (j Job) applyFirstDate(base *Metadata) error {
	d := j.DraftDate
	if d == nil {
		return nil
	}
	c := d.Correction
	if !j.CanReviewFirstDate() || c.Source != j.Source || c.SourceHash != j.SourceHash || c.At.IsZero() || len(c.Values) != 1 || c.Conversion != nil || c.ArtistConversion != nil {
		return errors.New("unapproved date decision does not match this first review")
	}
	if err := validateFirstDate(c.Values[0], c.Note); err != nil {
		return err
	}
	if err := checkFirstDateBoundary(j, *base); err != nil {
		return err
	}
	before, present := j.Proposed.Tags["DATE"]
	if present != d.Present || !reflect.DeepEqual(before, c.Before) || !reflect.DeepEqual(base.Tags["DATE"], c.Before) {
		return errors.New("imported DATE changed; review the decision again")
	}
	base.Tags = maps.Clone(base.Tags)
	base.Tags["DATE"] = slices.Clone(c.Values)
	if !slices.Equal(base.Published()["DATE"], c.Values) {
		return errors.New("DATE would be omitted by publication policy")
	}
	return nil
}
