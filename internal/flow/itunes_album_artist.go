package flow

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ITunesAlbumArtistReview is a separate field decision on one opaque wrapper value.
type ITunesAlbumArtistReview struct {
	Source, SourceHash, Edition, Artist   string
	Note, LanguageNote, ApplicabilityNote string
	ReviewRevision                        int
	CreditAt, NonMixedAt, ApplicabilityAt time.Time
	Order                                 []string
	Provider                              string
	Values                                []string
	MusicBrainz, Conversion, Seal         string
}

func (r ITunesAlbumArtistReview) reference() string { r.Seal = ""; return recordingRelationshipHash(r) }

func (r *ITunesAlbumArtistReview) UnmarshalJSON(raw []byte) error {
	type plain ITunesAlbumArtistReview
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesAlbumArtistReview{}), 0) != nil {
		return ErrEditionUnsupported
	}
	if err := readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Edition", "Artist", "Note", "LanguageNote", "ApplicabilityNote", "ReviewRevision", "CreditAt", "NonMixedAt", "ApplicabilityAt", "Order", "Provider", "Values", "MusicBrainz", "Conversion", "Seal"}, "", (*plain)(r)); err != nil {
		return err
	}
	if r.Source == "" || r.SourceHash == "" || r.Edition == "" || !text(r.Artist) || r.Artist != strings.TrimSpace(r.Artist) || !independentAlbumArtistNotes(r.Note, r.LanguageNote, r.ApplicabilityNote) || r.ReviewRevision < 1 || r.CreditAt.IsZero() || r.NonMixedAt.IsZero() || r.ApplicabilityAt.IsZero() || len(r.Order) == 0 || len(r.Values) == 0 || r.Seal == "" || r.Seal != r.reference() {
		return ErrEditionUnsupported
	}
	for _, value := range r.Values {
		if !text(value) || value != strings.TrimSpace(value) {
			return ErrEditionUnsupported
		}
	}
	switch r.Provider {
	case "iTunes":
		if !slices.Equal(r.Values, []string{r.Artist}) || r.Conversion != "" {
			return ErrEditionUnsupported
		}
	case "MusicBrainz":
		if r.MusicBrainz == "" || r.Conversion != "" {
			return ErrEditionUnsupported
		}
	case "manual":
		if r.MusicBrainz == "" || r.Conversion == "" {
			return ErrEditionUnsupported
		}
	default:
		return ErrEditionUnsupported
	}
	return nil
}

func independentAlbumArtistNotes(note, language, applicability string) bool {
	if originalRecordingTitleNote(note) != nil || originalRecordingTitleNote(language) != nil || originalRecordingTitleNote(applicability) != nil {
		return false
	}
	a, b, c := strings.TrimSpace(note), strings.TrimSpace(language), strings.TrimSpace(applicability)
	return a != b && a != c && b != c
}

func (j Job) ITunesAlbumArtistReview() *ITunesAlbumArtistReview {
	if j.RecordingSearch == nil || j.RecordingSearch.Selected == nil {
		return nil
	}
	return j.RecordingSearch.Selected.ITunesAlbumArtistReview
}

func itunesAlbumArtistWrapper(e *ITunesEditionEligibility) (string, error) {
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
			if !text(row.ArtistName) || row.ArtistName != strings.TrimSpace(row.ArtistName) {
				return "", errors.New("the exact collection wrapper artist is invalid")
			}
			return row.ArtistName, nil
		}
	}
	return "", errors.New("the collection wrapper is missing")
}

func (j Job) resolveITunesAlbumArtist(r ITunesAlbumArtistReview, order []string) (ITunesAlbumArtistReview, error) {
	r.Order = slices.Clone(order)
	r.Provider, r.Values = "iTunes", []string{r.Artist}
	r.MusicBrainz, r.Conversion = "", ""
	if c := j.RecordingAlbumArtistChoice(); c != nil {
		r.MusicBrainz = c.reference()
	}
	if c := j.FirstChineseAlbumArtist; c != nil && c.ITunes == nil {
		r.Conversion = recordingRelationshipHash(c)
	}
	for _, source := range order {
		if source == "iTunes" {
			break
		}
		if source == "MusicBrainz" && j.RecordingAlbumArtistChoice() != nil {
			r.Provider, r.Values = "MusicBrainz", slices.Clone(j.RecordingAlbumArtistChoice().Values)
			if c := j.FirstChineseAlbumArtist; c != nil {
				if c.ITunes != nil {
					return r, errors.New("the saved iTunes conversion conflicts with the new album artist source order")
				}
				if !c.matchesOriginal(j) {
					return r, errors.New("saved album artist conversion no longer matches its original credit")
				}
				r.Provider, r.Values = "manual", slices.Clone(c.Preview.Originals)
				r.Values[c.Preview.Index] = c.Preview.Converted
			}
			break
		}
	}
	if r.Provider == "iTunes" && j.FirstChineseAlbumArtist != nil && j.FirstChineseAlbumArtist.ITunes == nil {
		return r, errors.New("iTunes album artist priority conflicts with the saved MusicBrainz conversion; resolve the conversion or source order separately")
	}
	r.Seal = r.reference()
	return r, nil
}

func (j Job) checkITunesAlbumArtistEligibility(m Metadata) error {
	if j.Approved != nil || !j.CanLookup() || j.Classical != nil || j.DraftClassical != nil || j.DraftClassification != nil {
		return errors.New("iTunes album artist requires first approval without a classical mapping or unresolved classification")
	}
	for key := range m.Tags {
		if normalized(key) == "ALBUMARTIST" && key != "ALBUMARTIST" {
			return errors.New("album artist conflicts with a raw tag alias")
		}
	}
	return nil
}

func (j Job) checkITunesAlbumArtistEvidence(e *ITunesEditionEligibility, m Metadata) error {
	r := j.ITunesAlbumArtistReview()
	if r == nil {
		return nil
	}
	if err := j.checkITunesAlbumArtistEligibility(m); err != nil {
		return err
	}
	artist, err := itunesAlbumArtistWrapper(e)
	if err != nil {
		return err
	}
	if r.Source != j.Source || r.SourceHash != j.SourceHash || r.Edition != e.Binding || r.Artist != artist || r.ReviewRevision <= e.ReviewRevision || r.ReviewRevision >= j.Revision || r.CreditAt.IsZero() || r.NonMixedAt.IsZero() || r.ApplicabilityAt.IsZero() || !independentAlbumArtistNotes(r.Note, r.LanguageNote, r.ApplicabilityNote) || r.Seal == "" || r.Seal != r.reference() {
		return errors.New("iTunes album artist evidence or separate consents changed; discard and review again")
	}
	return nil
}

func (j Job) checkITunesAlbumArtistReview(order []string, e *ITunesEditionEligibility, m Metadata) error {
	r := j.ITunesAlbumArtistReview()
	if r == nil {
		return nil
	}
	if err := j.checkITunesAlbumArtistEvidence(e, m); err != nil {
		return err
	}
	expected, err := j.resolveITunesAlbumArtist(*r, order)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, *r) {
		return errors.New("album artist source order or reviewed choices changed; explicitly resolve album artists again")
	}
	return nil
}

func (s *Store) ITunesAlbumArtistPage(id int64) (Job, string, string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, "", "", nil, errors.Join(ErrITunesAlbumRead, err)
	}
	m := artistMetadata(j, j.Shown)
	if err = j.checkITunesAlbumArtistEligibility(m); err != nil {
		return j, "", "", nil, err
	}
	if err = s.checkArtistSource(j, nil); err != nil {
		return j, "", "", nil, errors.Join(ErrITunesAlbumSource, err)
	}
	if err = s.checkTrackArtistClassical(j); err != nil {
		if errors.Is(err, errComposerRecordRead) {
			err = errors.Join(ErrITunesAlbumRead, err)
		}
		return j, "", "", nil, err
	}
	jobs, err := s.list()
	if err != nil {
		return j, "", "", nil, errors.Join(ErrITunesAlbumRead, err)
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return j, "", "", nil, err
	}
	artist, err := itunesAlbumArtistWrapper(e)
	if err != nil {
		return j, "", "", nil, err
	}
	return j, e.Binding, artist, slices.Clone(s.settings.Priority), nil
}

func (s *Store) ReviewITunesAlbumArtist(id int64, rev int, binding, order, note, language, applicability string, creditConsent, nonMixedConsent, applicabilityConsent bool) error {
	if !creditConsent || !nonMixedConsent || !applicabilityConsent {
		return errors.New("separate original-credit, non-mixed and non-classical consents are required")
	}
	if !independentAlbumArtistNotes(note, language, applicability) {
		return errors.New("separate written original-credit, non-mixed and non-classical evidence is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesAlbumArtistReview() != nil {
		return errors.New("album artist review changed, is frozen, or already has a decision")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("album artist source order changed; reload")
	}
	m := artistMetadata(j, j.Shown)
	if err = j.checkITunesAlbumArtistEligibility(m); err != nil {
		return err
	}
	if err = s.checkArtistSource(j, nil); err != nil {
		return err
	}
	if err = s.checkTrackArtistClassical(j); err != nil {
		return err
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return err
	}
	artist, err := itunesAlbumArtistWrapper(e)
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
	r, err := j.resolveITunesAlbumArtist(ITunesAlbumArtistReview{Source: j.Source, SourceHash: j.SourceHash, Edition: binding, Artist: artist, Note: note, LanguageNote: language, ApplicabilityNote: applicability, ReviewRevision: rev, CreditAt: now, NonMixedAt: now, ApplicabilityAt: now}, s.settings.Priority)
	if err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesAlbumArtistReview = &r
	j.decision = "iTunes original album artist, non-mixed release and non-classical applicability independently reviewed, unapproved. No identity or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) ResolveITunesAlbumArtist(id int64, rev int, order string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesAlbumArtistReview() == nil {
		return errors.New("album artist review changed or is frozen")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("album artist source order changed; reload")
	}
	m := artistMetadata(j, j.Shown)
	if err = s.checkArtistSource(j, nil); err != nil {
		return err
	}
	if err = s.checkTrackArtistClassical(j); err != nil {
		return err
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return err
	}
	if err = j.checkITunesAlbumArtistEvidence(e, m); err != nil {
		return err
	}
	r, err := j.resolveITunesAlbumArtist(*j.ITunesAlbumArtistReview(), s.settings.Priority)
	if err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesAlbumArtistReview = &r
	j.decision = "Album artist source order explicitly resolved; no identity or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) DiscardITunesAlbumArtist(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("separate album artist discard consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || j.ITunesAlbumArtistReview() == nil {
		return errors.New("album artist review changed or is frozen")
	}
	if err = checkOwned(s.output, j.Owned); err != nil {
		return err
	}
	j.RecordingSearch.Selected.ITunesAlbumArtistReview = nil
	j.discardITunesAlbumArtist = true
	j.decision = "Unapproved iTunes album artist decision discarded. Edition eligibility remains separate."
	return s.save(&j)
}

func sameITunesAlbumArtistConsent(a, b *ITunesAlbumArtistReview) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := *a, *b
	x.Order, y.Order, x.Values, y.Values = nil, nil, nil, nil
	x.Provider, y.Provider, x.MusicBrainz, y.MusicBrainz, x.Conversion, y.Conversion, x.Seal, y.Seal = "", "", "", "", "", "", "", ""
	return reflect.DeepEqual(x, y)
}
