package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// RecordingGenreDecision is separate from identity and processing authority.
// It retains the exact observation and the identity that authorized observing it.
type RecordingGenreDecision struct {
	Identity       AcceptedRecordingIdentity
	Observation    RecordingGenres
	Index          int
	Genre          RecordingGenre
	Note           string
	ConsentAt      time.Time
	ReviewRevision int
	Before         []string
	Present        bool
	Seal           string
}

func (d RecordingGenreDecision) reference() string { d.Seal = ""; return recordingRelationshipHash(d) }

func (d *RecordingGenreDecision) UnmarshalJSON(raw []byte) error {
	type plain RecordingGenreDecision
	if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(RecordingGenreDecision{}), 0) != nil || readSavedMediumFormat(raw, []string{"Identity", "Observation", "Index", "Genre", "Note", "ConsentAt", "ReviewRevision", "Before", "Present", "Seal"}, "Before", (*plain)(d)) != nil || d.check() != nil {
		return &recordingGenreEvidenceError{}
	}
	return nil
}

func (d RecordingGenreDecision) check() error {
	o, a := d.Observation, d.Identity
	b := a.Binding
	p := RecordingObservation{Source: b.Source, SourceHash: b.SourceHash, ListToken: b.ListToken, Result: a.Result, Revision: a.Revision, At: b.SelectedAt, Inspection: a.Inspection, IdentityDraft: &a.RecordingIdentityDraft, GenreObservation: &o}
	if checkRecordingGenreSelection(p) != nil || o.Preview == nil || d.Index < 0 || d.Index >= len(o.Preview.Genres) || o.Preview.Genres[d.Index] != d.Genre || validateFirstGenre(d.Genre.Name, d.Note) != nil || d.ConsentAt.IsZero() || d.ConsentAt.Before(o.Preview.At) || d.ReviewRevision < o.RequestRevision || d.Seal == "" || d.Seal != d.reference() {
		return &recordingGenreEvidenceError{}
	}
	for _, note := range []string{a.RecordingNote, a.EditionReference, a.InventoryNote} {
		if strings.EqualFold(strings.TrimSpace(note), strings.TrimSpace(d.Note)) {
			return errors.New("genre rationale must be independent of identity evidence")
		}
	}
	return nil
}

// GenreResolution records an explicit priority review of the current decisions.
// It changes no independent provider consent and grants no processing authority.
type GenreResolution struct {
	Source, SourceHash, Recording, ITunes, Manual, Winner string
	Order                                                 []string
	Revision                                              int
	ConsentAt                                             time.Time
	Seal                                                  string
}

func (r GenreResolution) reference() string { r.Seal = ""; return recordingRelationshipHash(r) }

func (r *GenreResolution) UnmarshalJSON(raw []byte) error {
	type plain GenreResolution
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(GenreResolution{}), 0) != nil || readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Recording", "ITunes", "Manual", "Winner", "Order", "Revision", "ConsentAt", "Seal"}, "", (*plain)(r)) != nil || r.Source == "" || r.SourceHash == "" || r.Recording == "" || len(r.Order) == 0 || r.Revision < 1 || r.ConsentAt.IsZero() || r.Seal == "" || r.Seal != r.reference() || r.Winner != "manual" && r.Winner != "MusicBrainz" && r.Winner != "iTunes" {
		return &recordingGenreEvidenceError{}
	}
	return nil
}

func genreManualReference(d *FirstGenre) string {
	if d == nil {
		return ""
	}
	return recordingRelationshipHash(d)
}

func genreWinner(order []string, manual *FirstGenre, mb *RecordingGenreDecision, it *ITunesGenreReview) (string, error) {
	if manual != nil {
		return "manual", nil
	}
	for _, source := range order {
		if source == "MusicBrainz" && mb != nil {
			return source, nil
		}
		if source == "iTunes" && it != nil {
			return source, nil
		}
	}
	return "", errors.New("current source order has no eligible reviewed genre provider")
}

// ReviewRecordingGenre selects one indexed item from the saved observation.
func (s *Store) ReviewRecordingGenre(id int64, rev int, token string, index int, note string, consent bool) error {
	if !consent {
		return errors.New("separate MusicBrainz genre choice consent is required")
	}
	if validateFirstGenre("valid", note) != nil {
		return errors.New("independent written genre rationale is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstGenre() || j.DraftRecordingGenre != nil || token == "" || token != j.RecordingGenreToken() {
		return errors.New("recording genre review changed, is frozen, or already has a choice")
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
	a, err := j.recordingGenreIdentity()
	if err != nil {
		return err
	}
	p := j.RecordingObservation()
	if p == nil || p.GenreObservation == nil || p.GenreObservation.Preview == nil || index < 0 || index >= len(p.GenreObservation.Preview.Genres) {
		return errors.New("choose an exact item from the retained recording genre observation")
	}
	before, present := j.Proposed.Tags["GENRE"]
	d := RecordingGenreDecision{Identity: *a, Observation: *p.GenreObservation, Index: index, Genre: p.GenreObservation.Preview.Genres[index], Note: strings.TrimSpace(note), ConsentAt: time.Now().UTC(), ReviewRevision: rev, Before: slices.Clone(before), Present: present}
	d.Seal = d.reference()
	if err = d.check(); err != nil {
		return fmt.Errorf("recording genre choice: %w", err)
	}
	j.DraftRecordingGenre = &d
	j.DraftGenreResolution = nil
	j.decision = "Exact MusicBrainz recording genre independently reviewed, unapproved; no identity, classification or processing authority."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (s *Store) DiscardRecordingGenre(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("separate recording genre discard consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstGenre() || j.DraftRecordingGenre == nil {
		return errors.New("recording genre review changed or is frozen")
	}
	j.DraftRecordingGenre, j.DraftGenreResolution = nil, nil
	j.discardRecordingGenre = true
	j.decision = "Unapproved MusicBrainz recording genre choice explicitly discarded."
	return s.save(&j)
}

func (j Job) checkRecordingGenreDecision(identity *AcceptedRecordingIdentity) error {
	d := j.DraftRecordingGenre
	if d == nil {
		return nil
	}
	before, present := j.Proposed.Tags["GENRE"]
	current := j.RecordingObservation()
	if !j.CanReviewFirstGenre() || d.check() != nil || identity == nil || !reflect.DeepEqual(*identity, d.Identity) || current == nil || current.GenreObservation == nil || !reflect.DeepEqual(current.GenreObservation.Preview, d.Observation.Preview) || j.Source != d.Observation.Source || j.SourceHash != d.Observation.SourceHash || present != d.Present || !reflect.DeepEqual(before, d.Before) {
		return errors.New("recording genre evidence, identity, source or imported GENRE changed; discard and review again")
	}
	return nil
}

// RecordingGenreApproval keeps the independent choice and its priority review.
type RecordingGenreApproval struct {
	Decision     RecordingGenreDecision
	Resolution   GenreResolution
	ITunesReview *ITunesGenreReview `json:",omitempty"`
	ManualReview *FirstGenre        `json:",omitempty"`
}

func (a *RecordingGenreApproval) UnmarshalJSON(raw []byte) error {
	type plain RecordingGenreApproval
	if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(RecordingGenreApproval{}), 0) != nil || readSavedMediumFormat(raw, []string{"Decision", "Resolution"}, "", (*plain)(a)) != nil || a.Resolution.Recording != a.Decision.Seal || a.Resolution.Source != a.Decision.Observation.Source || a.Resolution.SourceHash != a.Decision.Observation.SourceHash || a.Resolution.Revision <= a.Decision.ReviewRevision || a.Resolution.ConsentAt.Before(a.Decision.ConsentAt) {
		return &recordingGenreEvidenceError{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &recordingGenreEvidenceError{}
	}
	for key, value := range fields {
		if (strings.EqualFold(key, "ITunesReview") || strings.EqualFold(key, "ManualReview")) && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return &recordingGenreEvidenceError{}
		}
	}
	itunes := ""
	if a.ITunesReview != nil {
		if a.Resolution.Revision <= a.ITunesReview.ReviewRevision || a.Resolution.ConsentAt.Before(a.ITunesReview.ConsentAt) {
			return &recordingGenreEvidenceError{}
		}
		itunes = a.ITunesReview.Seal
	}
	if a.Resolution.ITunes != itunes || a.Resolution.Manual != genreManualReference(a.ManualReview) {
		return &recordingGenreEvidenceError{}
	}
	winner, err := genreWinner(a.Resolution.Order, a.ManualReview, &a.Decision, a.ITunesReview)
	if err != nil || winner != a.Resolution.Winner {
		return &recordingGenreEvidenceError{}
	}
	return nil
}

// ResolveRecordingGenres explicitly reviews current provider decisions and order.
func (s *Store) ResolveRecordingGenres(id int64, rev int, order string, consent bool) error {
	if !consent {
		return errors.New("separate genre source priority consent is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.InitialReview != nil || !j.CanReviewFirstGenre() || j.DraftRecordingGenre == nil {
		return errors.New("genre review changed or is frozen")
	}
	if order != strings.Join(s.settings.Priority, "|") {
		return errors.New("source order changed; reload")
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
	if err = j.applyFirstGenre(&m); err != nil {
		return err
	}
	identity, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return err
	}
	if err = j.checkRecordingGenreDecision(identity); err != nil {
		return err
	}
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return err
	}
	if err = j.checkITunesGenre(&m, e, s.settings.Priority, false, false); err != nil {
		return err
	}
	if e != nil && j.ITunesGenreReview() != nil {
		if err = s.recordingIdentityRelease(j, e.Identity.Binding); err != nil {
			return err
		}
	}
	winner, err := genreWinner(s.settings.Priority, j.DraftGenre, j.DraftRecordingGenre, j.ITunesGenreReview())
	if err != nil {
		return err
	}
	r := GenreResolution{Source: j.Source, SourceHash: j.SourceHash, Recording: j.DraftRecordingGenre.Seal, Manual: genreManualReference(j.DraftGenre), Winner: winner, Order: slices.Clone(s.settings.Priority), Revision: rev, ConsentAt: time.Now().UTC()}
	if it := j.ITunesGenreReview(); it != nil {
		r.ITunes = it.Seal
	}
	r.Seal = r.reference()
	j.DraftGenreResolution = &r
	j.replaceGenreResolution = true
	j.decision = "Genre source priority explicitly reviewed, unapproved; independent provider consents are unchanged."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.save(&j)
}

func (j Job) applyRecordingGenreResolution(base *Metadata, identity *AcceptedRecordingIdentity, edition *ITunesEditionEligibility, order []string) (string, error) {
	return j.applyRecordingGenreResolutionRevision(base, identity, edition, order, j.Revision, j.InitialReview != nil && j.InitialReview.Revision == j.Revision)
}

// revision is used only for the provider freshness predicate.
func (j Job) applyRecordingGenreResolutionRevision(base *Metadata, identity *AcceptedRecordingIdentity, edition *ITunesEditionEligibility, order []string, revision int, initial bool) (string, error) {
	d, r := j.DraftRecordingGenre, j.DraftGenreResolution
	if d == nil {
		if r != nil {
			return "", errors.New("genre priority resolution has no recording genre choice")
		}
		return "", j.checkITunesGenreRevision(base, edition, order, true, true, revision, initial)
	}
	if err := j.checkRecordingGenreDecision(identity); err != nil {
		return "", err
	}
	if err := checkFirstGenreBoundary(j, *base); err != nil {
		return "", err
	}
	if err := j.checkITunesGenre(base, edition, order, false, false); err != nil {
		return "", err
	}
	winner, err := genreWinner(order, j.DraftGenre, d, j.ITunesGenreReview())
	if err != nil {
		return "", err
	}
	it := ""
	if v := j.ITunesGenreReview(); v != nil {
		it = v.Seal
	}
	current := r != nil && revision == r.Revision+1
	if r != nil && initial && revision == r.Revision+2 {
		current = true
	}
	if r == nil || !current || r.Seal != r.reference() || r.Source != j.Source || r.SourceHash != j.SourceHash || r.Recording != d.Seal || r.ITunes != it || r.Manual != genreManualReference(j.DraftGenre) || r.Winner != winner || !slices.Equal(r.Order, order) || r.ConsentAt.IsZero() || r.ConsentAt.Before(d.ConsentAt) || r.Revision <= d.ReviewRevision {
		return "", errors.New("genre decisions or priority changed; resolve the displayed source order again")
	}
	if winner == "iTunes" {
		if err = j.checkITunesGenre(base, edition, order, false, true); err != nil {
			return "", err
		}
	}
	if winner == "MusicBrainz" {
		before, present := base.Tags["GENRE"]
		if present != d.Present || !reflect.DeepEqual(before, d.Before) {
			return "", errors.New("imported GENRE changed; review again")
		}
		base.Tags["GENRE"] = []string{d.Genre.Name}
		if !slices.Equal(base.Published()["GENRE"], []string{d.Genre.Name}) {
			return "", errors.New("GENRE would be omitted by publication policy")
		}
	}
	return winner, nil
}
