package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ITunesGenreReview records a separate descriptive decision for the selected song.
type ITunesGenreReview struct {
	Source, SourceHash, Edition, Genre, Note string
	ReviewRevision                           int
	ConsentAt                                time.Time
	Before                                   []string
	Present                                  bool
	Order                                    []string
	Seal                                     string
}

func (r ITunesGenreReview) reference() string { r.Seal = ""; return recordingRelationshipHash(r) }

func (r *ITunesGenreReview) UnmarshalJSON(raw []byte) error {
	type plain ITunesGenreReview
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ITunesGenreReview{}), 0) != nil {
		return ErrEditionUnsupported
	}
	if err := readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Edition", "Genre", "Note", "ReviewRevision", "ConsentAt", "Before", "Present", "Order", "Seal"}, "Before", (*plain)(r)); err != nil {
		return err
	}
	if r.Source == "" || r.SourceHash == "" || r.Edition == "" || validateFirstGenre(r.Genre, r.Note) != nil || r.ReviewRevision < 1 || r.ConsentAt.IsZero() || len(r.Order) == 0 || r.Seal == "" || r.Seal != r.reference() {
		return ErrEditionUnsupported
	}
	return nil
}

func (j Job) ITunesGenreReview() *ITunesGenreReview {
	if j.RecordingSearch == nil || j.RecordingSearch.Selected == nil {
		return nil
	}
	return j.RecordingSearch.Selected.ITunesGenreReview
}

// Only the selected song in the retained collection wire can provide this value.
func itunesSelectedGenre(e *ITunesEditionEligibility) (string, error) {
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
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &row) != nil || json.Unmarshal(raw, &fields) != nil {
			return "", errors.New("invalid selected song")
		}
		if row.WrapperType == "track" && row.TrackID == snap.Selection.TrackID {
			value := fields["primaryGenreName"]
			var genre string
			if len(value) == 0 || string(value) == "null" || json.Unmarshal(value, &genre) != nil || validateFirstGenre(genre, "descriptive review") != nil {
				return "", errors.New("selected song has no unambiguous valid primaryGenreName")
			}
			return genre, nil
		}
	}
	return "", errors.New("selected song is missing from the retained collection")
}

// ErrITunesGenreRead indicates that saved jobs could not be read for genre review.
var ErrITunesGenreRead = errors.New("cannot read jobs for iTunes genre review")

// ErrITunesGenreSource indicates that the saved source could not be verified.
var ErrITunesGenreSource = errors.New("cannot verify source for iTunes genre review")

func (s *Store) ITunesGenrePage(id int64) (Job, string, string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return j, "", "", nil, fmt.Errorf("%w: %v", ErrITunesGenreRead, err)
	}
	if !j.CanReviewFirstGenre() {
		return j, "", "", nil, errors.New("first approval review is required")
	}
	if err = s.checkTitleSource(j); err != nil {
		return j, "", "", nil, fmt.Errorf("%w: %v", ErrITunesGenreSource, err)
	}
	jobs, err := s.list()
	if err != nil {
		return j, "", "", nil, fmt.Errorf("%w: %v", ErrITunesGenreRead, err)
	}
	e, err := prospectiveITunesEdition(j, artistMetadata(j, j.Shown), jobs)
	if err != nil {
		return j, "", "", nil, err
	}
	genre, err := itunesSelectedGenre(e)
	if err != nil {
		return j, "", "", nil, err
	}
	return j, e.Binding, genre, slices.Clone(s.settings.Priority), nil
}

func (s *Store) ReviewITunesGenre(id int64, rev int, binding, order, note string, consent bool) error {
	if !consent {
		return errors.New("separate iTunes genre consent is required")
	}
	if validateFirstGenre("valid", note) != nil {
		return errors.New("independent written descriptive genre rationale is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstGenre() || j.ITunesGenreReview() != nil {
		return errors.New("genre review changed, is frozen, or already has an iTunes decision")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("source order changed; reload")
	}
	if err = checkFirstGenreBoundary(j, j.Proposed); err != nil {
		return err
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
	genre, err := itunesSelectedGenre(e)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(note), strings.TrimSpace(e.Note)) || strings.EqualFold(strings.TrimSpace(note), strings.TrimSpace(e.Reference)) {
		return errors.New("genre rationale must be independent of edition eligibility evidence")
	}
	if binding == "" || binding != e.Binding {
		return errors.New("edition evidence changed; reload")
	}
	if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
		return err
	}
	before, present := j.Proposed.Tags["GENRE"]
	r := ITunesGenreReview{Source: j.Source, SourceHash: j.SourceHash, Edition: binding, Genre: genre, Note: strings.TrimSpace(note), ReviewRevision: rev, ConsentAt: time.Now().UTC(), Before: slices.Clone(before), Present: present, Order: slices.Clone(s.settings.Priority)}
	r.Seal = r.reference()
	j.RecordingSearch.Selected.ITunesGenreReview = &r
	j.decision = "iTunes selected-song genre independently reviewed, unapproved; no identity, classification or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) DiscardITunesGenre(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("separate genre discard consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstGenre() || j.ITunesGenreReview() == nil {
		return errors.New("genre review changed or is frozen")
	}
	j.RecordingSearch.Selected.ITunesGenreReview = nil
	j.discardITunesGenre = true
	j.decision = "Unapproved iTunes genre decision discarded; edition eligibility remains separate."
	return s.save(&j)
}

func (j Job) applyITunesGenre(base *Metadata, e *ITunesEditionEligibility, order []string) error {
	return j.checkITunesGenre(base, e, order, true, true)
}

// An explicit new priority resolution may revalidate an older independent
// consent against all current dependencies, without replacing that consent.
func (j Job) checkITunesGenre(base *Metadata, e *ITunesEditionEligibility, order []string, requireRevision, apply bool) error {
	return j.checkITunesGenreRevision(base, e, order, requireRevision, apply, j.Revision, j.InitialReview != nil && j.InitialReview.Revision == j.Revision)
}

// revision is used only for the provider freshness predicate.
func (j Job) checkITunesGenreRevision(base *Metadata, e *ITunesEditionEligibility, order []string, requireRevision, apply bool, revision int, initial bool) error {
	r := j.ITunesGenreReview()
	if r == nil {
		return nil
	}
	genre, err := itunesSelectedGenre(e)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(r.Note), strings.TrimSpace(e.Note)) || strings.EqualFold(strings.TrimSpace(r.Note), strings.TrimSpace(e.Reference)) {
		return errors.New("genre rationale must be independent of edition eligibility evidence")
	}
	before, present := j.Proposed.Tags["GENRE"]
	current := revision == r.ReviewRevision+1
	if initial && revision == r.ReviewRevision+2 {
		current = true
	}
	if !j.CanReviewFirstGenre() || requireRevision && !current || r.Source != j.Source || r.SourceHash != j.SourceHash || r.Edition != e.Binding || r.Genre != genre || r.ReviewRevision <= e.ReviewRevision || r.Seal != r.reference() || validateFirstGenre(r.Genre, r.Note) != nil || r.ConsentAt.IsZero() || present != r.Present || !reflect.DeepEqual(before, r.Before) || !slices.Equal(order, r.Order) {
		return errors.New("iTunes genre evidence, revision, imported order or source order changed; discard and review again")
	}
	if err = checkFirstGenreBoundary(j, *base); err != nil {
		return err
	}
	if apply && j.DraftGenre == nil {
		baseBefore, basePresent := base.Tags["GENRE"]
		if basePresent != r.Present || !reflect.DeepEqual(baseBefore, r.Before) {
			return errors.New("imported GENRE changed; review again")
		}
		base.Tags["GENRE"] = []string{r.Genre}
		if !slices.Equal(base.Published()["GENRE"], []string{r.Genre}) {
			return errors.New("GENRE would be omitted by publication policy")
		}
	}
	return nil
}
