package flow

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ReleaseDateChoice is independent evidence for one exact observed release date.
type ReleaseDateChoice struct {
	Date, Identity, Note, Seal string
	Observation                ReleaseDateObservation
	Imported                   *DateOriginalSnapshot `json:",omitempty"`
	ConsentAt                  time.Time
}

// DateOriginalSnapshot preserves exact imported DATE and YEAR, including absence.
type DateOriginalSnapshot struct {
	Date, Year               []string
	DatePresent, YearPresent bool
}

func (d *DateOriginalSnapshot) UnmarshalJSON(raw []byte) error {
	type plain DateOriginalSnapshot
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(DateOriginalSnapshot{}), 0) != nil || readSavedMediumFormat(raw, []string{"DatePresent", "YearPresent"}, "", (*plain)(d)) != nil {
		return ErrEditionUnsupported
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields["Date"] == nil || fields["Year"] == nil {
		return ErrEditionUnsupported
	}
	return nil
}

func (c *ReleaseDateChoice) UnmarshalJSON(raw []byte) error {
	type plain ReleaseDateChoice
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrEditionUnsupported
	}
	for k, v := range fields {
		if strings.EqualFold(k, "Imported") && (k != "Imported" || bytes.Equal(bytes.TrimSpace(v), []byte("null"))) {
			return ErrEditionUnsupported
		}
	}
	return json.Unmarshal(raw, (*plain)(c))
}

func originalDates(j Job) (*DateOriginalSnapshot, error) {
	for key := range j.Proposed.Tags {
		if (normalized(key) == "DATE" || normalized(key) == "YEAR") && key != normalized(key) {
			return nil, errors.New("DATE or YEAR has a noncanonical alias")
		}
	}
	date, dp := j.Proposed.Tags["DATE"]
	year, yp := j.Proposed.Tags["YEAR"]
	return &DateOriginalSnapshot{Date: slices.Clone(date), Year: slices.Clone(year), DatePresent: dp, YearPresent: yp}, nil
}

func (c ReleaseDateChoice) reference() string {
	c.Seal = ""
	b, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (j Job) RecordingDateChoice() *ReleaseDateChoice {
	if j.RecordingSearch != nil && j.RecordingSearch.Selected != nil {
		return j.RecordingSearch.Selected.DateChoice
	}
	return nil
}
func (j Job) observedDate() (string, error) {
	p := j.RecordingObservation()
	if p == nil || p.Inspection.Preview == nil || p.ReleaseDateObservation == nil {
		return "", errors.New("inspect the exact edition date first")
	}
	o, preview := p.ReleaseDateObservation, p.Inspection.Preview
	if o.Source != j.Source || o.SourceHash != j.SourceHash || o.Selection != p.token() || o.Release != preview.Layout.Release || o.Number != preview.Number || o.Revision != p.Revision || !o.InspectedAt.Equal(preview.At) {
		return "", errors.New("release date observation is stale")
	}
	if len(o.Fields) != 1 {
		return "", errors.New("release date is missing or ambiguous")
	}
	raw := []byte("{" + o.Fields[0].Key + ":" + o.Fields[0].Value + "}")
	parsed, err := captureReleaseDate(raw, j, preview)
	if err != nil || parsed.Status != "supplied" || !reflect.DeepEqual(parsed, o) {
		return "", errors.New("release date observation is invalid or ambiguous")
	}
	var value string
	if json.Unmarshal([]byte(o.Fields[0].Value), &value) != nil {
		return "", errors.New("release date is invalid")
	}
	return value, nil
}
func (j Job) RecordingDateToken() string {
	if j.Approved != nil || !j.CanLookup() || j.RecordingIdentityDraft() == nil {
		return ""
	}
	m := Metadata{Tags: map[string][]string{}}
	for _, k := range Core {
		m.Tags[k] = strings.Split(j.Shown(k), "\n")
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil || a == nil {
		return ""
	}
	if _, err = j.observedDate(); err != nil {
		return ""
	}
	before, err := originalDates(j)
	if err != nil {
		return ""
	}
	c := ReleaseDateChoice{Identity: a.Reference(), Observation: *j.RecordingObservation().ReleaseDateObservation, Imported: before}
	return c.reference()
}
func (j Job) checkRecordingDate(m Metadata) error {
	c := j.RecordingDateChoice()
	if c == nil {
		return nil
	}
	if j.Approved != nil || !j.CanLookup() {
		return errors.New("reviewed release date requires a first approval")
	}
	before, err := originalDates(j)
	if err != nil {
		return err
	}
	if c.Imported == nil {
		if len(j.Proposed.Tags["DATE"]) != 0 {
			return errors.New("legacy date evidence did not bind an imported DATE")
		}
	} else if !reflect.DeepEqual(c.Imported, before) {
		return errors.New("imported DATE or YEAR changed since the MusicBrainz review")
	}
	if c.ConsentAt.IsZero() || c.Seal == "" || c.Seal != c.reference() {
		return errors.New("release date evidence or consent changed")
	}
	if err := originalRecordingTitleNote(c.Note); err != nil {
		return err
	}
	date, err := j.observedDate()
	if err != nil {
		return err
	}
	a, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return err
	}
	if a == nil || a.Reference() != c.Identity || date != c.Date || !reflect.DeepEqual(c.Observation, *j.RecordingObservation().ReleaseDateObservation) {
		return errors.New("release date or exact recording and edition identity changed")
	}
	return nil
}
func (s *Store) ReviewRecordingDate(id int64, rev int, token string, draft map[string]string, note string, consent bool) (int, error) {
	if !consent {
		return rev, errors.New("confirm independent release date evidence")
	}
	if err := originalRecordingTitleNote(note); err != nil {
		return rev, err
	}
	j, err := s.beginReview(id, rev, draft, func(j *Job) error {
		if token == "" || token != j.RecordingDateToken() {
			return errors.New("release date observation or identity changed; reload")
		}
		if j.RecordingDateChoice() != nil {
			return errors.New("discard the identity draft before replacing its release date choice")
		}
		if err := s.checkTitleSource(*j); err != nil {
			return err
		}
		if err := checkOwned(s.output, j.Owned); err != nil {
			return err
		}
		m := Metadata{Tags: map[string][]string{}}
		for _, k := range Core {
			m.Tags[k] = strings.Split(j.Shown(k), "\n")
		}
		a, err := j.prospectiveRecordingIdentity(m)
		if err != nil {
			return err
		}
		if err = s.recordingIdentityRelease(*j, a.Binding); err != nil {
			return err
		}
		date, err := j.observedDate()
		if err != nil {
			return err
		}
		before, err := originalDates(*j)
		if err != nil {
			return err
		}
		c := &ReleaseDateChoice{Date: date, Identity: a.Reference(), Note: note, Observation: *j.RecordingObservation().ReleaseDateObservation, Imported: before, ConsentAt: time.Now().UTC()}
		c.Seal = c.reference()
		j.RecordingSearch.Selected.DateChoice = c
		j.decision = "Release date evidence saved UNAPPROVED. Processing requires separate approval."
		return checkRecordingObservationSize(*j)
	})
	if err != nil {
		return rev, err
	}
	return j.Revision, nil
}

// A manual DATE correction carries the same group constraint as a reviewed provider date.
func (j Job) hasReviewedDate() bool {
	for key := range j.TrackCorrections {
		if normalized(key) == "DATE" {
			return true
		}
	}
	return j.DraftDate != nil || j.RecordingDateChoice() != nil || j.ITunesDateReview() != nil || j.AcceptedReleaseDate != nil || j.AcceptedITunesEdition != nil && j.AcceptedITunesEdition.DateReview != nil || j.FieldSources["DATE"] == "MusicBrainz" || j.FieldSources["DATE"] == "iTunes"
}

// Check approved members when either side carries reviewed date evidence.
func checkReviewedDateMembers(jobs []Job) error {
	for i, j := range jobs {
		if j.Approved == nil || j.State == "replaced" || strings.TrimSpace(j.Approved.Value("DATE")) == "" {
			continue
		}
		for _, other := range jobs[i+1:] {
			if other.Approved == nil || other.State == "replaced" || strings.TrimSpace(other.Approved.Value("DATE")) == "" || (!j.hasReviewedDate() && !other.hasReviewedDate()) {
				continue
			}
			if !reflect.DeepEqual(j.Approved.Tags["DATE"], other.Approved.Tags["DATE"]) {
				return fmt.Errorf("release date conflicts with approved track %s", other.Source)
			}
		}
	}
	return nil
}

// Validate saved group evidence before typed decoding can hide a reviewed date.
// Legacy groups without reviewed dates keep their existing behavior.
func (s *Store) checkReviewedDateEvidence(jobs []Job, ignoreSavedDate int64) error {
	return s.checkReviewedDateEvidenceSnapshot(jobs, ignoreSavedDate, nil)
}

func (s *Store) checkReviewedDateEvidenceSnapshot(jobs []Job, ignoreSavedDate int64, bodies map[int64]reviewJobBody) error {
	return s.checkReviewedDateEvidenceBounded(jobs, ignoreSavedDate, bodies, 0)
}

// A positive limit applies only to callers with bounded admission.
func (s *Store) checkReviewedDateEvidenceBounded(jobs []Job, ignoreSavedDate int64, bodies map[int64]reviewJobBody, limit int) error {
	return checkReviewedDateEvidenceUsing(jobs, ignoreSavedDate, s.reviewedDateBody(bodies, limit))
}

func (s *Store) reviewedDateBody(bodies map[int64]reviewJobBody, limit int) func(int64) (string, error) {
	return func(id int64) (string, error) {
		var raw string
		if limit > 0 {
			var bounded sql.NullString
			if err := s.db.QueryRow("SELECT CASE WHEN octet_length(body) <= ? THEN body END FROM jobs WHERE id=?", limit, id).Scan(&bounded); err != nil {
				return "", err
			}
			if !bounded.Valid {
				return "", ErrInitialCapacity
			}
			raw = bounded.String
		} else if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); err != nil {
			return "", err
		}
		if bodies != nil {
			if body, ok := bodies[id]; !ok || body.hash != sha256.Sum256([]byte(raw)) {
				return "", errors.New("a track changed during review; reload and try again")
			}
		}
		return raw, nil
	}
}

func checkReviewedDateEvidenceUsing(jobs []Job, ignoreSavedDate int64, readBody func(int64) (string, error)) error {
	if len(jobs) < 2 {
		return nil
	}
	count := 0
	var evidenceErr error
	reviewed := false
	for _, j := range jobs {
		if j.Approved == nil || j.State == "replaced" {
			continue
		}
		reviewed = reviewed || j.hasReviewedDate()
		raw, err := readBody(j.ID)
		if err != nil {
			return err
		}
		count++
		if evidenceErr == nil {
			evidenceErr = checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0)
		}
		d := json.NewDecoder(strings.NewReader(raw))
		if _, err := d.Token(); err != nil {
			return err
		}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return err
			}
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			if name, ok := key.(string); ok && j.ID != ignoreSavedDate && strings.EqualFold(name, "AcceptedReleaseDate") && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				reviewed = true
			}
			if name, ok := key.(string); ok && j.ID != ignoreSavedDate && strings.EqualFold(name, "AcceptedITunesEdition") && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				// Inspect every effective occurrence before typed decoding can hide one.
				edition := json.NewDecoder(bytes.NewReader(value))
				start, err := edition.Token()
				if err != nil || start != json.Delim('{') {
					return errors.New("unsupported saved iTunes edition")
				}
				for edition.More() {
					field, err := edition.Token()
					if err != nil {
						return err
					}
					var child json.RawMessage
					if err = edition.Decode(&child); err != nil {
						return err
					}
					if f, ok := field.(string); ok && strings.EqualFold(f, "DateReview") {
						reviewed = true
					}
				}
			}
			if name, ok := key.(string); ok && j.ID != ignoreSavedDate && strings.EqualFold(name, "FieldSources") && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				sources := json.NewDecoder(bytes.NewReader(value))
				start, err := sources.Token()
				if err != nil {
					return err
				}
				if start != json.Delim('{') {
					return errors.New("unsupported saved field sources")
				}
				for sources.More() {
					field, err := sources.Token()
					if err != nil {
						return err
					}
					var rawSource json.RawMessage
					if err = sources.Decode(&rawSource); err != nil {
						return err
					}
					if f, ok := field.(string); ok && normalized(f) == "DATE" {
						if f != "DATE" {
							return errors.New("DATE has noncanonical provenance")
						}
						var source string
						if json.Unmarshal(rawSource, &source) == nil && (source == "MusicBrainz" || source == "iTunes") {
							reviewed = true
						}
					}
				}
			}
			if name, ok := key.(string); ok && j.ID != ignoreSavedDate && strings.EqualFold(name, "TrackCorrections") && !bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				var corrections map[string]json.RawMessage
				if err := json.Unmarshal(value, &corrections); err != nil {
					return err
				}
				for field := range corrections {
					if strings.EqualFold(field, "DATE") {
						reviewed = true
					}
				}
			}
		}
	}
	if reviewed && count > 1 {
		return evidenceErr
	}
	return nil
}

type reviewedDateGroupKey struct {
	release int64
	folder  string
	linked  bool
}

func dateGroupKey(j Job) reviewedDateGroupKey {
	if j.Release != nil {
		return reviewedDateGroupKey{release: j.Release.ID, linked: true}
	}
	return reviewedDateGroupKey{folder: filepath.Dir(j.Source)}
}

// Check an approval against its resulting group when either side carries a reviewed date.
func (s *Store) checkReviewedDateGroup(jobs []Job, j Job, base Metadata) error {
	return s.checkReviewedDateGroupSnapshot(jobs, j, base, nil)
}

func (s *Store) checkReviewedDateGroupSnapshot(jobs []Job, j Job, base Metadata, bodies map[int64]reviewJobBody) error {
	return checkReviewedDateGroupUsing(jobs, j, base, s.reviewedDateBody(bodies, 0))
}

func checkReviewedDateGroupUsing(jobs []Job, j Job, base Metadata, readBody func(int64) (string, error)) error {
	if strings.TrimSpace(base.Value("DATE")) == "" {
		return nil
	}
	group := []Job{}
	for _, other := range jobs {
		if other.ID == j.ID || other.Approved == nil || other.State == "replaced" {
			continue
		}
		same := j.Release != nil && other.Release != nil && j.Release.ID == other.Release.ID || j.Release == nil && other.Release == nil && filepath.Dir(j.Source) == filepath.Dir(other.Source)
		if same {
			group = append(group, other)
		}
	}
	prospective := j
	prospective.Approved = &base
	ignoreSavedDate := int64(0)
	if j.Fresh() {
		prospective.AcceptedReleaseDate = nil
		prospective.TrackCorrections = maps.Clone(prospective.TrackCorrections)
		delete(prospective.TrackCorrections, "DATE")
		ignoreSavedDate = j.ID
	}
	if err := checkReviewedDateEvidenceUsing(append(group, prospective), ignoreSavedDate, readBody); err != nil {
		return err
	}
	return checkReviewedDateValues(group, j, base)
}

func checkReviewedDateValues(group []Job, j Job, base Metadata) error {
	for _, other := range group {
		if other.ID == j.ID || other.Approved == nil || other.State == "replaced" ||
			(!(j.DraftDate != nil || j.RecordingDateChoice() != nil || j.ITunesDateReview() != nil || !j.Fresh() && j.hasReviewedDate()) && !other.hasReviewedDate()) {
			continue
		}
		if strings.TrimSpace(other.Approved.Value("DATE")) != "" && !reflect.DeepEqual(base.Tags["DATE"], other.Approved.Tags["DATE"]) {
			return fmt.Errorf("release date conflicts with approved track %s", other.Source)
		}
	}
	return nil
}
