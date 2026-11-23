package flow

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ITunesAlbumReview records field-specific consent independently of edition eligibility.
// Order, MusicBrainz and conversion bind the proposal shown at explicit resolution.
type ITunesAlbumReview struct {
	Source, SourceHash, Edition, Title, Note, LanguageNote string
	ReviewRevision                                         int
	TitleAt, NonMixedAt                                    time.Time
	Order                                                  []string
	Provider, Value, MusicBrainz, Conversion, Seal         string
}

func (r *ITunesAlbumReview) UnmarshalJSON(raw []byte) error {
	type plain ITunesAlbumReview
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesAlbumReview{}), 0) != nil {
		return ErrEditionUnsupported
	}
	if err := readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Edition", "Title", "Note", "LanguageNote", "ReviewRevision", "TitleAt", "NonMixedAt", "Order", "Provider", "Value", "MusicBrainz", "Conversion", "Seal"}, "", (*plain)(r)); err != nil {
		return err
	}
	if r.Source == "" || r.SourceHash == "" || r.Edition == "" || !text(r.Title) || r.Title != strings.TrimSpace(r.Title) || originalRecordingTitleNote(r.Note) != nil || originalRecordingTitleNote(r.LanguageNote) != nil || strings.TrimSpace(r.Note) == strings.TrimSpace(r.LanguageNote) || r.ReviewRevision < 1 || r.TitleAt.IsZero() || r.NonMixedAt.IsZero() || len(r.Order) == 0 || r.Seal == "" || r.Seal != r.reference() {
		return ErrEditionUnsupported
	}
	return nil
}

func (r ITunesAlbumReview) reference() string { r.Seal = ""; return recordingRelationshipHash(r) }
func (j Job) ITunesAlbumReview() *ITunesAlbumReview {
	if j.RecordingSearch == nil || j.RecordingSearch.Selected == nil {
		return nil
	}
	return j.RecordingSearch.Selected.ITunesAlbumReview
}

// The collection wrapper, not the selected song's collectionName, supplies the title.
func itunesAlbumWrapper(e *ITunesEditionEligibility) (string, error) {
	if e == nil || e.Collection.Retained == nil {
		return "", errors.New("separately reviewed current iTunes edition eligibility is required")
	}
	snap := e.Collection.Retained
	wire := collectionWire{selected: snap.Selection}
	if err := wire.parse(snap.Wire); err != nil {
		return "", err
	}
	var root struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(snap.Wire, &root); err != nil {
		return "", err
	}
	for _, raw := range root.Results {
		var row itunesResult
		if err := json.Unmarshal(raw, &row); err != nil {
			return "", err
		}
		if row.WrapperType == "collection" {
			if row.CollectionName != strings.TrimSpace(row.CollectionName) || !text(row.CollectionName) {
				return "", errors.New("the exact collection wrapper title is invalid")
			}
			return row.CollectionName, nil
		}
	}
	return "", errors.New("the collection wrapper is missing")
}

func (j Job) resolveITunesAlbum(r ITunesAlbumReview, order []string) (ITunesAlbumReview, error) {
	r.Order = slices.Clone(order)
	r.Provider, r.Value = "iTunes", r.Title
	r.MusicBrainz, r.Conversion = "", ""
	if c := j.RecordingAlbumTitleChoice(); c != nil {
		r.MusicBrainz = c.reference()
	}
	if c := j.FirstChineseAlbumTitle; c != nil && c.ITunes == nil && c.Imported == nil {
		r.Conversion = recordingRelationshipHash(c)
	}
	for _, source := range order {
		if source == "iTunes" {
			break
		}
		if source == "MusicBrainz" && j.RecordingAlbumTitleChoice() != nil {
			r.Provider, r.Value = "MusicBrainz", j.RecordingAlbumTitleChoice().Title
			if j.FirstChineseAlbumTitle != nil && j.FirstChineseAlbumTitle.ITunes == nil && j.FirstChineseAlbumTitle.Imported == nil {
				r.Provider, r.Value = "manual", j.FirstChineseAlbumTitle.Preview.Converted
			}
			break
		}
	}
	if r.Provider == "iTunes" && j.FirstChineseAlbumTitle != nil && j.FirstChineseAlbumTitle.ITunes == nil && j.FirstChineseAlbumTitle.Imported == nil {
		return r, errors.New("iTunes album priority conflicts with the saved MusicBrainz conversion; retain the evidence and resolve the conversion or source order separately")
	}
	r.Seal = r.reference()
	return r, nil
}

func (j Job) checkITunesAlbumEvidence(e *ITunesEditionEligibility) error {
	r := j.ITunesAlbumReview()
	if r == nil {
		return nil
	}
	title, err := itunesAlbumWrapper(e)
	if err != nil {
		return err
	}
	if r.Source != j.Source || r.SourceHash != j.SourceHash || r.Edition != e.Binding || r.Title != title || r.ReviewRevision <= e.ReviewRevision || r.ReviewRevision >= j.Revision || r.TitleAt.IsZero() || r.NonMixedAt.IsZero() || originalRecordingTitleNote(r.Note) != nil || originalRecordingTitleNote(r.LanguageNote) != nil || strings.TrimSpace(r.Note) == strings.TrimSpace(r.LanguageNote) || r.Seal == "" || r.Seal != r.reference() {
		return errors.New("iTunes album evidence or separate consents changed; discard and review again")
	}
	return nil
}
func (j Job) checkITunesAlbumReview(order []string, e *ITunesEditionEligibility) error {
	r := j.ITunesAlbumReview()
	if r == nil {
		return nil
	}
	if err := j.checkITunesAlbumEvidence(e); err != nil {
		return err
	}
	expected, err := j.resolveITunesAlbum(*r, order)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, *r) {
		return errors.New("album source order or reviewed choices changed; explicitly resolve album titles again")
	}
	return nil
}

// ErrITunesAlbumRead indicates saved jobs could not be read for an album review.
var ErrITunesAlbumRead = errors.New("cannot read jobs for iTunes album review")

// ErrITunesAlbumSource indicates the source or owned output could not be verified.
var ErrITunesAlbumSource = errors.New("cannot verify source for iTunes album review")

// ITunesAlbumPage checks the source and reconstructs the complete eligibility.
func (s *Store) ITunesAlbumPage(id int64) (Job, string, string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, "", "", nil, errors.Join(ErrITunesAlbumRead, err)
	}
	if err = s.checkTitleSource(j); err != nil {
		return j, "", "", nil, errors.Join(ErrITunesAlbumSource, err)
	}
	jobs, err := s.list()
	if err != nil {
		return j, "", "", nil, errors.Join(ErrITunesAlbumRead, err)
	}
	e, err := prospectiveITunesEdition(j, artistMetadata(j, j.Shown), jobs)
	if err != nil {
		return j, "", "", nil, err
	}
	title, err := itunesAlbumWrapper(e)
	if err != nil {
		return j, "", "", nil, err
	}
	return j, e.Binding, title, slices.Clone(s.settings.Priority), nil
}

func (s *Store) ReviewITunesAlbum(id int64, rev int, binding, order, note, languageNote string, titleConsent, nonMixedConsent bool) error {
	if !titleConsent || !nonMixedConsent {
		return errors.New("separate album title and non-mixed release consents are required")
	}
	if originalRecordingTitleNote(note) != nil || originalRecordingTitleNote(languageNote) != nil || strings.TrimSpace(note) == strings.TrimSpace(languageNote) {
		return errors.New("independent written original-title and non-mixed-release evidence is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesAlbumReview() != nil {
		return errors.New("review changed, is frozen, or already has an album decision")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("album source order changed; reload")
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
	title, err := itunesAlbumWrapper(e)
	if err != nil {
		return err
	}
	if binding == "" || binding != e.Binding {
		return errors.New("edition evidence changed; reload")
	}
	if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
		return err
	}
	now := time.Now().UTC()
	r, err := j.resolveITunesAlbum(ITunesAlbumReview{Source: j.Source, SourceHash: j.SourceHash, Edition: binding, Title: title, Note: note, LanguageNote: languageNote, ReviewRevision: rev, TitleAt: now, NonMixedAt: now}, s.settings.Priority)
	if err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesAlbumReview = &r
	j.decision = "iTunes original album title and non-mixed release independently reviewed, unapproved. No identity or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) ResolveITunesAlbum(id int64, rev int, order string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesAlbumReview() == nil {
		return errors.New("album review changed or is frozen")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("album source order changed; reload")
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
	if e == nil {
		return errors.New("edition eligibility is missing")
	}
	old := *j.ITunesAlbumReview()
	if err = j.checkITunesAlbumEvidence(e); err != nil {
		return err
	}
	r, err := j.resolveITunesAlbum(old, s.settings.Priority)
	if err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesAlbumReview = &r
	j.decision = "Album title source order explicitly resolved; no identity or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) DiscardITunesAlbum(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("separate album decision discard consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesAlbumReview() == nil {
		return errors.New("album review changed or is frozen")
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesAlbumReview = nil
	j.discardITunesAlbum = true
	j.decision = "Unapproved iTunes album title decision discarded. Edition eligibility remains separate."
	return s.save(&j)
}

// Resolution may change, but its original consent cannot be silently replaced.
func sameITunesAlbumConsent(a, b *ITunesAlbumReview) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.Order, y.Order = nil, nil
	x.Provider, y.Provider, x.Value, y.Value = "", "", "", ""
	x.MusicBrainz, y.MusicBrainz, x.Conversion, y.Conversion, x.Seal, y.Seal = "", "", "", "", "", ""
	return reflect.DeepEqual(x, y)
}
