package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ITunesDateReview is independent field evidence, not edition or processing consent.
// The exact native collection response remains in the separately reviewed edition.
type ITunesDateReview struct {
	Source, SourceHash, Edition, Timestamp, Date, Note, Prior string
	DateBefore, YearBefore                                    []string
	DatePresent, YearPresent                                  bool
	ReviewRevision                                            int
	ConsentAt                                                 time.Time
	Resolution                                                *ITunesDateResolution `json:",omitempty"`
	Seal                                                      string
}

type ITunesDateResolution struct {
	Source, SourceHash, Edition, Review, Winner string
	Order                                       []string
	MusicBrainz                                 *ReleaseDateChoice `json:",omitempty"`
	Manual                                      *FirstDate         `json:",omitempty"`
	Revision                                    int
	ConsentAt                                   time.Time
	Seal                                        string
}

func (r ITunesDateReview) reference() string {
	r.Seal, r.Resolution = "", nil
	return recordingRelationshipHash(r)
}
func (r ITunesDateResolution) reference() string { r.Seal = ""; return recordingRelationshipHash(r) }

func (r *ITunesDateReview) UnmarshalJSON(raw []byte) error {
	type plain ITunesDateReview
	if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesDateReview{}), 0) != nil || readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Edition", "Timestamp", "Date", "Note", "Prior", "DatePresent", "YearPresent", "ReviewRevision", "ConsentAt", "Seal"}, "", (*plain)(r)) != nil {
		return ErrEditionUnsupported
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrEditionUnsupported
	}
	for _, name := range []string{"DateBefore", "YearBefore"} {
		found := false
		for k := range fields {
			found = found || k == name
		}
		if !found {
			return ErrEditionUnsupported
		}
	}
	if v, ok := fields["Resolution"]; ok && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return ErrEditionUnsupported
	}
	if r.Source == "" || r.SourceHash == "" || r.Edition == "" || r.Prior == "" || r.ReviewRevision < 1 || r.ConsentAt.IsZero() || validateFirstDate(r.Date, r.Note) != nil || r.Seal == "" || r.Seal != r.reference() {
		return ErrEditionUnsupported
	}
	if r.Resolution != nil && validateITunesDateResolution(r, r.Resolution) != nil {
		return ErrEditionUnsupported
	}
	return nil
}

func (r *ITunesDateResolution) UnmarshalJSON(raw []byte) error {
	type plain ITunesDateResolution
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesDateResolution{}), 0) != nil || readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Edition", "Review", "Winner", "Order", "Revision", "ConsentAt", "Seal"}, "", (*plain)(r)) != nil {
		return ErrEditionUnsupported
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrEditionUnsupported
	}
	for _, name := range []string{"MusicBrainz", "Manual"} {
		for k, v := range fields {
			if strings.EqualFold(k, name) && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
				return ErrEditionUnsupported
			}
		}
	}
	if r.Source == "" || r.SourceHash == "" || r.Edition == "" || r.Review == "" || len(r.Order) == 0 || r.Revision < 1 || r.ConsentAt.IsZero() || r.Seal == "" || r.Seal != r.reference() {
		return ErrEditionUnsupported
	}
	return nil
}

func (j Job) ITunesDateReview() *ITunesDateReview {
	if j.RecordingSearch == nil || j.RecordingSearch.Selected == nil {
		return nil
	}
	return j.RecordingSearch.Selected.ITunesDateReview
}

// datePriorReference binds earlier date decisions, including retired evidence.
// Draft manual and provider choices are bound separately by the resolution.
func datePriorReference(j Job) string {
	var correction *TrackCorrection
	if c, ok := j.TrackCorrections["DATE"]; ok {
		correction = &c
	}
	var accepted *ITunesDateReview
	if j.AcceptedITunesEdition != nil {
		accepted = j.AcceptedITunesEdition.DateReview
	}
	var history []*ITunesDateReview
	for _, e := range j.HistoricalITunesEditions {
		if e.DateReview != nil {
			history = append(history, e.DateReview)
		}
	}
	return recordingRelationshipHash(struct {
		Source             string
		Correction         *TrackCorrection
		Corrections        []TrackCorrection
		MusicBrainz        *ReleaseDateChoice
		MusicBrainzHistory []ReleaseDateChoice
		ITunes             *ITunesDateReview
		ITunesHistory      []*ITunesDateReview
	}{j.FieldSources["DATE"], correction, j.DateCorrectionHistory, j.AcceptedReleaseDate, j.HistoricalReleaseDates, accepted, history})
}

func dateWinner(order []string, manual *FirstDate, mb *ReleaseDateChoice) (string, error) {
	if manual != nil {
		return "manual", nil
	}
	for _, source := range order {
		if source == "iTunes" || source == "MusicBrainz" && mb != nil {
			return source, nil
		}
	}
	return "", errors.New("source order has no independently reviewed date provider")
}

func validateITunesDateResolution(r *ITunesDateReview, v *ITunesDateResolution) error {
	if v == nil || v.Source != r.Source || v.SourceHash != r.SourceHash || v.Edition != r.Edition || v.Review != r.Seal || v.Revision <= r.ReviewRevision || v.ConsentAt.Before(r.ConsentAt) || v.Seal == "" || v.Seal != v.reference() {
		return errors.New("date priority consent or review changed")
	}
	if v.MusicBrainz != nil && (v.MusicBrainz.Seal == "" || v.MusicBrainz.Seal != v.MusicBrainz.reference() || v.MusicBrainz.ConsentAt.IsZero() || v.ConsentAt.Before(v.MusicBrainz.ConsentAt)) {
		return errors.New("MusicBrainz date evidence changed")
	}
	if v.Manual != nil {
		c := v.Manual.Correction
		if c.Source != r.Source || c.SourceHash != r.SourceHash || len(c.Values) != 1 || validateFirstDate(c.Values[0], c.Note) != nil || c.At.IsZero() || v.ConsentAt.Before(c.At) || c.Conversion != nil || c.ArtistConversion != nil {
			return errors.New("manual date evidence changed")
		}
	}
	winner, err := dateWinner(v.Order, v.Manual, v.MusicBrainz)
	if err != nil || winner != v.Winner {
		return errors.New("date priority winner changed")
	}
	return nil
}

func validateITunesDateForEdition(r *ITunesDateReview, e *ITunesEditionEligibility) error {
	if r == nil || e == nil {
		return errors.New("separately reviewed iTunes edition date is missing")
	}
	timestamp, day, err := itunesEditionDate(e)
	if err != nil {
		return err
	}
	if r.Source != e.Identity.Binding.Source || r.SourceHash != e.Identity.Binding.SourceHash || r.Edition != e.Binding || r.Timestamp != timestamp || r.Date != day || r.ReviewRevision <= e.ReviewRevision || r.ConsentAt.Before(e.ConsentAt) || validateFirstDate(r.Date, r.Note) != nil || !strings.Contains(r.Note, r.Date) || r.Seal == "" || r.Seal != r.reference() {
		return errors.New("iTunes date, edition, source or independent consent changed")
	}
	for _, note := range []string{e.Reference, e.Note, e.Identity.RecordingNote, e.Identity.EditionReference, e.Identity.InventoryNote} {
		if strings.EqualFold(strings.TrimSpace(note), strings.TrimSpace(r.Note)) {
			return errors.New("date evidence must be distinct from edition and identity evidence")
		}
	}
	return nil
}

func (j Job) checkITunesDateEvidence(e *ITunesEditionEligibility) error {
	r := j.ITunesDateReview()
	if r == nil {
		return nil
	}
	if !j.CanReviewFirstDate() || r.ReviewRevision >= j.Revision || r.Prior != datePriorReference(j) {
		return errors.New("iTunes date review is not current for this first approval")
	}
	if err := validateITunesDateForEdition(r, e); err != nil {
		return err
	}
	for _, m := range []Metadata{j.Proposed} {
		for key := range m.Tags {
			if (normalized(key) == "DATE" || normalized(key) == "YEAR") && key != normalized(key) {
				return errors.New("DATE or YEAR has a noncanonical alias")
			}
		}
	}
	date, datePresent := j.Proposed.Tags["DATE"]
	year, yearPresent := j.Proposed.Tags["YEAR"]
	if datePresent != r.DatePresent || yearPresent != r.YearPresent || !reflect.DeepEqual(date, r.DateBefore) || !reflect.DeepEqual(year, r.YearBefore) {
		return errors.New("imported DATE or YEAR changed; review the date again")
	}
	if mb := j.RecordingDateChoice(); mb != nil && strings.EqualFold(strings.TrimSpace(mb.Note), strings.TrimSpace(r.Note)) {
		return errors.New("iTunes date evidence must be independent of MusicBrainz date evidence")
	}
	if d := j.DraftDate; d != nil && strings.EqualFold(strings.TrimSpace(d.Correction.Note), strings.TrimSpace(r.Note)) {
		return errors.New("iTunes date evidence must be independent of the manual date rationale")
	}
	return nil
}

// ITunesDatePage reconstructs eligibility without making a provider request.
func (s *Store) ITunesDatePage(id int64) (Job, string, string, string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, "", "", "", nil, err
	}
	if err = s.checkTitleSource(j); err != nil {
		return j, "", "", "", nil, err
	}
	jobs, err := s.list()
	if err != nil {
		return j, "", "", "", nil, err
	}
	e, err := prospectiveITunesEdition(j, artistMetadata(j, j.Shown), jobs)
	if err != nil {
		return j, "", "", "", nil, err
	}
	timestamp, day, err := itunesEditionDate(e)
	if err != nil {
		return j, "", "", "", nil, err
	}
	return j, e.Binding, timestamp, day, slices.Clone(s.settings.Priority), nil
}

func (s *Store) ReviewITunesDate(id int64, rev int, binding, note string, consent bool) error {
	if !consent {
		return errors.New("separate exact-edition date consent is required")
	}
	if originalRecordingTitleNote(note) != nil {
		return errors.New("independent written evidence for the exact edition date is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstDate() || j.ITunesDateReview() != nil {
		return errors.New("date review changed, is frozen, or already exists")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	e, err := prospectiveITunesEdition(j, artistMetadata(j, j.Shown), jobs)
	if err != nil {
		return err
	}
	if e == nil || binding == "" || binding != e.Binding {
		return errors.New("edition evidence changed; reload")
	}
	if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
		return err
	}
	timestamp, day, err := itunesEditionDate(e)
	if err != nil {
		return err
	}
	if !strings.Contains(note, day) {
		return errors.New("the independent exact-edition evidence must state the displayed UTC calendar day")
	}
	date, datePresent := j.Proposed.Tags["DATE"]
	year, yearPresent := j.Proposed.Tags["YEAR"]
	r := &ITunesDateReview{Source: j.Source, SourceHash: j.SourceHash, Edition: e.Binding, Timestamp: timestamp, Date: day, Note: strings.TrimSpace(note), Prior: datePriorReference(j), DateBefore: slices.Clone(date), YearBefore: slices.Clone(year), DatePresent: datePresent, YearPresent: yearPresent, ReviewRevision: rev, ConsentAt: time.Now().UTC()}
	r.Seal = r.reference()
	if err = validateITunesDateForEdition(r, e); err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesDateReview = r
	// The saved revision advances by one; validate against that future revision.
	j.Revision++
	err = j.checkITunesDateEvidence(e)
	j.Revision--
	if err != nil {
		return err
	}
	j.decision = "iTunes collection UTC calendar day independently reviewed, unapproved. No identity, import or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) ResolveITunesDates(id int64, rev int, order string, consent bool) error {
	if !consent {
		return errors.New("separate date source priority consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstDate() || j.ITunesDateReview() == nil {
		return errors.New("date review changed or is frozen")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("date source order changed; reload")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	m := artistMetadata(j, j.Shown)
	if err = j.checkRecordingDate(m); err != nil {
		return err
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return err
	}
	if err = j.checkITunesDateEvidence(e); err != nil {
		return err
	}
	if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
		return err
	}
	r := *j.ITunesDateReview()
	winner, err := dateWinner(s.settings.Priority, j.DraftDate, j.RecordingDateChoice())
	if err != nil {
		return err
	}
	v := &ITunesDateResolution{Source: j.Source, SourceHash: j.SourceHash, Edition: e.Binding, Review: r.Seal, Winner: winner, Order: slices.Clone(s.settings.Priority), MusicBrainz: j.RecordingDateChoice(), Manual: j.DraftDate, Revision: rev, ConsentAt: time.Now().UTC()}
	v.Seal = v.reference()
	if err = validateITunesDateResolution(&r, v); err != nil {
		return err
	}
	r.Resolution = v
	j.RecordingSearch.Selected.ITunesDateReview = &r
	j.replaceITunesDateResolution = true
	j.decision = "Date source order explicitly reviewed; independent evidence remains unapproved."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) DiscardITunesDate(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("separate date discard consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesDateReview() == nil {
		return errors.New("date review changed or is frozen")
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesDateReview = nil
	j.discardITunesDate = true
	j.decision = "Unapproved iTunes date decision explicitly discarded; other evidence remains."
	return s.save(&j)
}

func (j Job) applyITunesDate(base *Metadata, e *ITunesEditionEligibility, order []string) (string, error) {
	r := j.ITunesDateReview()
	if r == nil {
		if j.DraftDate != nil {
			return "manual", nil
		}
		if c := j.RecordingDateChoice(); c != nil {
			if err := checkFirstDateBoundary(j, *base); err != nil {
				return "", err
			}
			base.Tags["DATE"] = []string{c.Date}
			if !slices.Equal(base.Published()["DATE"], base.Tags["DATE"]) {
				return "", errors.New("DATE would be omitted by publication policy")
			}
			return "MusicBrainz", nil
		}
		return "", nil
	}
	if err := j.checkITunesDateEvidence(e); err != nil {
		return "", err
	}
	v := r.Resolution
	if err := validateITunesDateResolution(r, v); err != nil {
		return "", err
	}
	if !slices.Equal(v.Order, order) || !reflect.DeepEqual(v.Manual, j.DraftDate) || !reflect.DeepEqual(v.MusicBrainz, j.RecordingDateChoice()) {
		return "", errors.New("date decisions or priority changed; resolve the displayed source order again")
	}
	if err := checkFirstDateBoundary(j, *base); err != nil {
		return "", err
	}
	year, present := base.Tags["YEAR"]
	if present != r.YearPresent || !reflect.DeepEqual(year, r.YearBefore) {
		return "", errors.New("outgoing YEAR changed; review the date again")
	}
	if v.Winner != "manual" {
		date, present := base.Tags["DATE"]
		if present != r.DatePresent || !reflect.DeepEqual(date, r.DateBefore) {
			return "", errors.New("outgoing DATE changed; review the date again")
		}
		if v.Winner == "iTunes" {
			base.Tags["DATE"] = []string{r.Date}
		} else {
			base.Tags["DATE"] = []string{v.MusicBrainz.Date}
		}
	}
	if !slices.Equal(base.Published()["DATE"], base.Tags["DATE"]) {
		return "", errors.New("DATE would be omitted by publication policy")
	}
	return v.Winner, nil
}
