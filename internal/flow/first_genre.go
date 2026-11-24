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

// FirstGenre is an unapproved, source-bound descriptive decision.
type FirstGenre struct {
	Correction TrackCorrection
	Present    bool
}

type firstGenreEvidenceError struct{}

func (*firstGenreEvidenceError) Error() string { return "unsupported saved genre evidence" }

func (g *FirstGenre) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, "Correction", "Present") != nil {
		return &firstGenreEvidenceError{}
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
			return &firstGenreEvidenceError{}
		}
	}
	type wire FirstGenre
	var value wire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil {
		return &firstGenreEvidenceError{}
	}
	*g = FirstGenre(value)
	return nil
}

func (j Job) FirstGenreTags() map[string][]string {
	out := map[string][]string{}
	for key, values := range j.Proposed.Tags {
		if normalized(key) == "GENRE" {
			out[key] = values
		}
	}
	return out
}

func (j Job) CanReviewFirstGenre() bool {
	return j.CanLookup() && j.Approved == nil && j.ApprovedSourceHash == "" && j.Replaces == 0
}

func checkFirstGenreBoundary(j Job, m Metadata) error {
	for _, metadata := range []Metadata{j.Proposed, m} {
		for k := range metadata.Tags {
			if normalized(k) == "GENRE" && k != "GENRE" {
				return errors.New("GENRE has a noncanonical raw alias; the genre decision is ambiguous")
			}
		}
		for k := range metadata.Designated {
			if normalized(k) == "GENRE" {
				return errors.New("GENRE has an identifier or uncertain designation; review that decision separately")
			}
		}
		for k := range metadata.Verified {
			if normalized(k) == "GENRE" {
				return errors.New("GENRE has a verified identifier decision; review that decision separately")
			}
		}
	}
	for k := range j.FieldSources {
		if normalized(k) == "GENRE" {
			return errors.New("GENRE already has field provenance; the first decision cannot replace it")
		}
	}
	for k := range j.TrackCorrections {
		if normalized(k) == "GENRE" {
			return errors.New("GENRE already has correction evidence; the first decision cannot replace it")
		}
	}
	return nil
}

func validateFirstGenre(value, note string) error {
	if !utf8.ValidString(note) || strings.TrimSpace(note) == "" || len(strings.TrimSpace(note)) > 2000 {
		return errors.New("genre rationale must contain 1 to 2000 bytes of independent descriptive judgement or usable evidence")
	}
	if !utf8.ValidString(value) || strings.TrimSpace(value) == "" || strings.TrimSpace(value) != value || strings.ContainsAny(value, "\r\n") {
		return errors.New("GENRE needs one nonempty scalar without padding or line breaks")
	}
	return validateTags(map[string][]string{"GENRE": {value}})
}

// SetFirstGenre saves or discards only an unapproved genre decision.
func (s *Store) SetFirstGenre(id int64, rev int, sourceHash, value, note string, save, confirmed bool) error {
	if !confirmed {
		return errors.New("separate genre decision consent is required")
	}
	if save {
		if strings.ContainsRune(note, 0) {
			return errors.New("genre rationale cannot contain a null character")
		}
		if err := validateFirstGenre(value, note); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.SourceHash != sourceHash || !j.CanReviewFirstGenre() {
		return errors.New("first review or source changed; reload before changing GENRE")
	}
	if save && j.DraftGenre != nil {
		return errors.New("discard the saved genre decision before replacing it")
	}
	if !save && j.DraftGenre == nil {
		return errors.New("no genre decision exists to discard")
	}
	if save {
		if err = checkFirstGenreBoundary(j, j.Proposed); err != nil {
			return err
		}
		if reflect.DeepEqual(j.Proposed.Tags["GENRE"], []string{value}) {
			return errors.New("GENRE is unchanged")
		}
	}
	h, err := rootHash(s.input, j.Source)
	if err != nil {
		return err
	}
	if h != j.SourceHash {
		return errors.New("source changed; scan and review it before changing GENRE")
	}
	if save {
		before, present := j.Proposed.Tags["GENRE"]
		j.DraftGenre = &FirstGenre{Correction: TrackCorrection{Before: slices.Clone(before), Values: []string{value}, Source: j.Source, SourceHash: h, Note: strings.TrimSpace(note), At: time.Now().UTC()}, Present: present}
		j.decision = "Unapproved manual GENRE decision saved with separate descriptive rationale and consent."
	} else {
		j.DraftGenre = nil
		j.decision = "Unapproved manual GENRE decision discarded."
	}
	return s.save(&j)
}

func (j Job) applyFirstGenre(base *Metadata) error {
	d := j.DraftGenre
	if d == nil {
		return nil
	}
	c := d.Correction
	if !j.CanReviewFirstGenre() || c.Source != j.Source || c.SourceHash != j.SourceHash || c.At.IsZero() || len(c.Values) != 1 || c.Conversion != nil || c.ArtistConversion != nil {
		return errors.New("unapproved genre decision does not match this first review")
	}
	if err := validateFirstGenre(c.Values[0], c.Note); err != nil {
		return err
	}
	if err := checkFirstGenreBoundary(j, *base); err != nil {
		return err
	}
	before, present := j.Proposed.Tags["GENRE"]
	if present != d.Present || !reflect.DeepEqual(before, c.Before) || !reflect.DeepEqual(base.Tags["GENRE"], c.Before) || slices.Equal(c.Values, before) {
		return errors.New("imported GENRE changed; review the decision again")
	}
	base.Tags = maps.Clone(base.Tags)
	base.Tags["GENRE"] = slices.Clone(c.Values)
	if !slices.Equal(base.Published()["GENRE"], c.Values) {
		return errors.New("GENRE would be omitted by publication policy")
	}
	return nil
}
