package flow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// FirstChineseGenreBridge records only conversion authority. Provider decisions
// remain independent, and their original revisions are never rewritten.
type FirstChineseGenreBridge struct {
	Source, SourceHash, Recording, ITunes, Resolution, Identity, Edition string
	Winner, Original, Phase                                              string
	Order                                                                []string
	OriginalRevision, ExpectedRevision, InputRevision, Reservations      int
	PriorityEpoch                                                        *uint64 `json:",omitempty"`
	Preview                                                              ChineseTitlePreview
	ManualReview                                                         *FirstGenre          `json:",omitempty"`
	ImportedReview                                                       *ImportedGenreReview `json:",omitempty"`
	LanguageInput                                                        string               `json:",omitempty"`
	ReviewOnly                                                           bool                 `json:",omitempty"`
	AcceptedAt                                                           time.Time
}

const (
	genreConversionReserved = "reserved"
	genreConversionPreview  = "preview"
	genreConversionAccepted = "accepted"
	genreConversionInitial  = "initial"
)

// firstChineseGenreWinner performs the existing provider checks with the actual
// job, substituting revision only inside the two freshness predicates.
func (s *Store) firstChineseGenreWinner(j Job, revision int, order []string) (FirstChineseGenreBridge, error) {
	var imported *ImportedGenreReview
	if j.FirstChineseGenre != nil {
		imported = j.FirstChineseGenre.ImportedReview
	}
	return s.firstChineseGenreWinnerFor(j, revision, order, imported)
}

func (s *Store) firstChineseGenreWinnerFor(j Job, revision int, order []string, imported *ImportedGenreReview) (FirstChineseGenreBridge, error) {
	var b FirstChineseGenreBridge
	if !j.CanReviewFirstGenre() || j.LinkPrior != nil {
		return b, errors.New("conversion requires a currently reviewed genre")
	}
	if err := s.checkTitleSource(j); err != nil {
		return b, err
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		return b, err
	}
	jobs, err := s.list()
	if err != nil {
		return b, err
	}
	m := artistMetadata(j, j.Shown)
	if err = j.applyFirstGenre(&m); err != nil {
		return b, err
	}
	identity, err := j.prospectiveRecordingIdentity(m)
	if err != nil {
		return b, err
	}
	edition, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return b, err
	}
	winner, err := j.applyRecordingGenreResolutionRevision(&m, identity, edition, order, revision, false)
	if err != nil {
		return b, err
	}
	if imported != nil {
		if j.DraftGenre != nil || j.DraftRecordingGenre != nil || j.ITunesGenreReview() != nil || j.DraftGenreResolution != nil || !imported.matches(j) || !reflect.DeepEqual(m.Tags["GENRE"], imported.Values) {
			return b, errors.New("imported genre or its independent review changed")
		}
		winner = "imported"
		copy := *imported
		b.ImportedReview = &copy
	} else if j.DraftGenre != nil {
		winner = "manual"
		copy := *j.DraftGenre
		b.ManualReview = &copy
	} else if winner == "" && j.ITunesGenreReview() != nil {
		winner = "iTunes"
	}
	if winner != "MusicBrainz" && winner != "iTunes" && winner != "manual" && winner != "imported" || len(m.Tags["GENRE"]) != 1 {
		return b, errors.New("conversion requires a winning independently reviewed provider genre")
	}
	b.Source, b.SourceHash, b.Winner, b.Original = j.Source, j.SourceHash, winner, m.Tags["GENRE"][0]
	b.Order, b.OriginalRevision = slices.Clone(order), revision
	epoch := s.settings.PriorityEpoch
	b.PriorityEpoch = &epoch
	if identity != nil {
		b.Identity = identity.Reference()
	}
	if edition != nil {
		b.Edition = edition.Binding
	}
	if d := j.DraftRecordingGenre; d != nil {
		b.Recording = d.Seal
	}
	if d := j.ITunesGenreReview(); d != nil {
		b.ITunes = d.Seal
	}
	if r := j.DraftGenreResolution; r != nil {
		b.Resolution = r.Seal
	}
	return b, nil
}

// validateFirstChineseGenreBridge rechecks every provider dependency on every
// transition. An unrelated revision can never advance this bridge.
func (s *Store) validateFirstChineseGenreBridge(j Job, b FirstChineseGenreBridge, phase string) error {
	if err := s.validateFirstChineseGenreShape(j, b, phase); err != nil {
		return err
	}
	now, err := s.firstChineseGenreWinner(j, b.OriginalRevision, b.Order)
	if err != nil {
		return err
	}
	if now.Source != b.Source || now.SourceHash != b.SourceHash || now.Recording != b.Recording || now.ITunes != b.ITunes || now.Resolution != b.Resolution || now.Identity != b.Identity || now.Edition != b.Edition || now.Winner != b.Winner || now.Original != b.Original || !reflect.DeepEqual(now.ManualReview, b.ManualReview) || !reflect.DeepEqual(now.ImportedReview, b.ImportedReview) {
		return errors.New("genre conversion dependencies changed; review the provider genre again")
	}
	return nil
}

// validateFirstChineseGenreShape checks the saved transition, without deriving
// metadata from the displayed draft. Approval must use its submitted metadata.
func (s *Store) validateFirstChineseGenreShape(j Job, b FirstChineseGenreBridge, phase string) error {
	if b.ReviewOnly || b.Phase != phase || b.ExpectedRevision != j.Revision || b.PriorityEpoch == nil || *b.PriorityEpoch != s.settings.PriorityEpoch || !slices.Equal(b.Order, s.settings.Priority) || b.OriginalRevision <= 0 || b.InputRevision != b.OriginalRevision || (phase == genreConversionInitial && (j.InitialReview == nil || j.InitialReview.Revision != j.Revision)) || (phase != genreConversionInitial && j.InitialReview != nil) {
		return errors.New("genre conversion review changed; review the provider genre again")
	}
	offset, ok := map[string]int{genreConversionReserved: 0, genreConversionPreview: 1, genreConversionAccepted: 2, genreConversionInitial: 3}[phase]
	if !ok || b.Reservations <= 0 || (b.ExpectedRevision <= b.OriginalRevision || b.ExpectedRevision-b.OriginalRevision-offset != b.Reservations) {
		return errors.New("genre conversion transition is invalid")
	}
	if b.ManualReview != nil && (validateChineseGenreLanguage(b.LanguageInput, true) != nil || b.LanguageInput != strings.TrimSpace(b.LanguageInput) || strings.EqualFold(b.LanguageInput, strings.TrimSpace(b.ManualReview.Correction.Note))) {
		return errors.New("independent manual genre language evidence changed")
	}
	if phase != genreConversionReserved {
		p := b.Preview
		if b.ImportedReview != nil && p.LanguageEvidence != b.LanguageInput || b.ManualReview != nil && (p.LanguageEvidence != b.LanguageInput || strings.EqualFold(strings.TrimSpace(p.LanguageEvidence), strings.TrimSpace(b.ManualReview.Correction.Note))) || b.ImportedReview == nil && b.ManualReview == nil && b.LanguageInput != "" && p.LanguageEvidence != b.LanguageInput {
			return errors.New("independent language evidence changed")
		}
		if p.Revision != b.OriginalRevision+b.Reservations+1 || p.Source != b.Source || p.SourceHash != b.SourceHash || p.Original != b.Original || p.Converted == p.Original || p.At.IsZero() || validateFirstGenre(p.Converted, p.LanguageEvidence) != nil || !validGenreConverterIdentity(p) {
			return errors.New("genre conversion preview evidence changed")
		}
	}
	if (phase == genreConversionAccepted || phase == genreConversionInitial) && (b.AcceptedAt.IsZero() || b.AcceptedAt.Before(b.Preview.At)) {
		return errors.New("genre conversion consent is missing")
	}
	return nil
}

func (s *Store) applyFirstChineseGenre(j Job, base *Metadata, submitted Metadata, identity *AcceptedRecordingIdentity, edition *ITunesEditionEligibility) (string, error) {
	b := j.FirstChineseGenre
	if b == nil {
		return j.applyRecordingGenreResolution(base, identity, edition, s.settings.Priority)
	}
	phase := genreConversionAccepted
	if j.InitialReview != nil {
		phase = genreConversionInitial
	}
	if err := s.validateFirstChineseGenreShape(j, *b, phase); err != nil {
		return "", err
	}
	if !j.CanReviewFirstGenre() || j.LinkPrior != nil || !reflect.DeepEqual(j.DraftGenre, b.ManualReview) || j.Source != b.Source || j.SourceHash != b.SourceHash {
		return "", errors.New("genre conversion source or manual review changed")
	}
	if err := checkFirstGenreBoundary(j, submitted); err != nil {
		return "", err
	}
	submittedGenre, submittedPresent := submitted.Tags["GENRE"]
	originalGenre, originalPresent := j.Proposed.Tags["GENRE"]
	if submittedPresent && (!originalPresent || !reflect.DeepEqual(submittedGenre, originalGenre)) {
		return "", errors.New("submitted GENRE differs from the reviewed original")
	}
	if err := s.checkTitleSource(j); err != nil {
		return "", err
	}
	if err := checkOwned(s.output, j.Owned); err != nil {
		return "", err
	}
	var recording, itunes, resolution, identityRef, editionRef string
	if d := j.DraftRecordingGenre; d != nil {
		recording = d.Seal
	}
	if d := j.ITunesGenreReview(); d != nil {
		itunes = d.Seal
	}
	if r := j.DraftGenreResolution; r != nil {
		resolution = r.Seal
	}
	if identity != nil {
		identityRef = identity.Reference()
	}
	if edition != nil {
		editionRef = edition.Binding
	}
	if recording != b.Recording || itunes != b.ITunes || resolution != b.Resolution || identityRef != b.Identity || editionRef != b.Edition {
		return "", errors.New("genre conversion dependencies changed")
	}
	if b.ImportedReview != nil && (j.DraftRecordingGenre != nil || j.ITunesGenreReview() != nil || j.DraftGenreResolution != nil || !b.ImportedReview.matches(j) || !reflect.DeepEqual(base.Tags["GENRE"], b.ImportedReview.Values) || b.LanguageInput != b.Preview.LanguageEvidence || strings.EqualFold(b.LanguageInput, b.ImportedReview.Note)) {
		return "", errors.New("imported genre review changed")
	}
	winner, err := j.applyRecordingGenreResolutionRevision(base, identity, edition, b.Order, b.OriginalRevision, false)
	if err != nil {
		return "", err
	}
	if b.ImportedReview != nil {
		winner = "imported"
	} else if j.DraftGenre != nil {
		winner = "manual"
	} else if winner == "" && j.ITunesGenreReview() != nil {
		winner = "iTunes"
	}
	if winner != b.Winner || !reflect.DeepEqual(base.Tags["GENRE"], []string{b.Original}) {
		return "", errors.New("reviewed genre winner changed")
	}
	base.Tags["GENRE"] = []string{b.Preview.Converted}
	return winner, nil
}

// previewFirstChineseGenreText uses the same pinned converter as title review.
// The caller must separately reserve and save the preview in guarded transactions.
func validateChineseGenreLanguage(evidence string, chinese bool) error {
	evidence = strings.TrimSpace(evidence)
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 {
		return errors.New("identify this exact genre as Chinese and provide written language evidence")
	}
	return nil
}

func previewFirstChineseGenreText(ctx context.Context, b FirstChineseGenreBridge, evidence string, chinese bool) (ChineseTitlePreview, error) {
	var p ChineseTitlePreview
	if err := validateChineseGenreLanguage(evidence, chinese); err != nil {
		return p, err
	}
	evidence = strings.TrimSpace(evidence)
	before, packages, version, err := conversionIdentity(ctx)
	if err != nil {
		return p, err
	}
	converted, err := convertChineseTitle(ctx, b.Original)
	if err != nil {
		return p, err
	}
	after, packagesAfter, versionAfter, err := conversionIdentity(ctx)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return p, errors.New("converter components changed during conversion; preview again")
	}
	if converted == b.Original {
		return p, errors.New("conversion did not change the genre")
	}
	if err := validateFirstGenre(converted, evidence); err != nil {
		return p, fmt.Errorf("converted genre is invalid: %w", err)
	}
	return ChineseTitlePreview{Source: b.Source, SourceHash: b.SourceHash, Original: b.Original, Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}, nil
}

// UnmarshalJSON refuses unsupported conversion evidence before a typed save.
func (b *FirstChineseGenreBridge) UnmarshalJSON(raw []byte) error {
	type plain FirstChineseGenreBridge
	required := []string{"Source", "SourceHash", "Recording", "ITunes", "Resolution", "Identity", "Edition", "Winner", "Original", "Phase", "Order", "OriginalRevision", "ExpectedRevision", "InputRevision", "Reservations", "Preview", "AcceptedAt"}
	if len(raw) > maxRecordingObservationBytes || !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(FirstChineseGenreBridge{}), 0) != nil || readSavedMediumFormat(raw, required, "", (*plain)(b)) != nil {
		return &recordingGenreEvidenceError{}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return &recordingGenreEvidenceError{}
	}
	var previewRaw json.RawMessage
	for key, value := range fields {
		if strings.EqualFold(key, "Preview") {
			previewRaw = value
		}
	}
	previewFields := []string{"Revision", "Source", "SourceHash", "Original", "Converted", "LanguageEvidence", "ExecutableSHA256", "ConfigSHA256", "PhraseSHA256", "CharacterSHA256", "LibrarySHA256", "MarisaSHA256", "PackageVersions", "ReportedVersion", "At"}
	var preview ChineseTitlePreview
	if readSavedMediumFormat(previewRaw, previewFields, "", &preview) != nil {
		return &recordingGenreEvidenceError{}
	}
	offset, ok := map[string]int{genreConversionReserved: 0, genreConversionPreview: 1, genreConversionAccepted: 2, genreConversionInitial: 3}[b.Phase]
	if !ok || b.Source == "" || b.SourceHash == "" || (b.Winner != "MusicBrainz" && b.Winner != "iTunes" && b.Winner != "manual" && b.Winner != "imported") || (b.Winner == "manual") != (b.ManualReview != nil) || (b.Winner == "imported") != (b.ImportedReview != nil) || b.ReviewOnly && b.ImportedReview == nil && b.ManualReview == nil || checkOptionalSnapshot(raw, "PriorityEpoch") != nil || checkOptionalSnapshot(raw, "ManualReview") != nil || checkOptionalSnapshot(raw, "ImportedReview") != nil || checkOptionalSnapshot(raw, "LanguageInput") != nil || checkOptionalSnapshot(raw, "ReviewOnly") != nil || b.Original == "" || len(b.Order) == 0 || b.OriginalRevision <= 0 || b.InputRevision != b.OriginalRevision || b.Reservations <= 0 || (b.ExpectedRevision <= b.OriginalRevision || b.ExpectedRevision-b.OriginalRevision-offset != b.Reservations) {
		return &recordingGenreEvidenceError{}
	}
	if b.ImportedReview != nil && (b.ImportedReview.Source != b.Source || b.ImportedReview.SourceHash != b.SourceHash || !slices.Equal(b.ImportedReview.Values, []string{b.Original}) || validateChineseGenreLanguage(b.LanguageInput, true) != nil || b.LanguageInput != strings.TrimSpace(b.LanguageInput) || strings.EqualFold(b.LanguageInput, b.ImportedReview.Note)) {
		return &recordingGenreEvidenceError{}
	}
	if b.ManualReview != nil && (validateChineseGenreLanguage(b.LanguageInput, true) != nil || b.LanguageInput != strings.TrimSpace(b.LanguageInput) || strings.EqualFold(b.LanguageInput, strings.TrimSpace(b.ManualReview.Correction.Note))) {
		return &recordingGenreEvidenceError{}
	}
	if b.Phase == genreConversionReserved && b.Preview != (ChineseTitlePreview{}) {
		return &recordingGenreEvidenceError{}
	}
	if b.Phase != genreConversionReserved {
		p := b.Preview
		if b.ImportedReview != nil && p.LanguageEvidence != b.LanguageInput || b.ManualReview != nil && (p.LanguageEvidence != b.LanguageInput || strings.EqualFold(strings.TrimSpace(p.LanguageEvidence), strings.TrimSpace(b.ManualReview.Correction.Note))) || b.ImportedReview == nil && b.ManualReview == nil && b.LanguageInput != "" && p.LanguageEvidence != b.LanguageInput {
			return &recordingGenreEvidenceError{}
		}
		if p.Revision != b.OriginalRevision+b.Reservations+1 || p.Source != b.Source || p.SourceHash != b.SourceHash || p.Original != b.Original || p.Converted == p.Original || p.At.IsZero() || validateFirstGenre(p.Converted, p.LanguageEvidence) != nil || !validGenreConverterIdentity(p) {
			return &recordingGenreEvidenceError{}
		}
	}
	if (b.Phase == genreConversionAccepted || b.Phase == genreConversionInitial) != !b.AcceptedAt.IsZero() || !b.AcceptedAt.IsZero() && b.AcceptedAt.Before(b.Preview.At) {
		return &recordingGenreEvidenceError{}
	}
	return nil
}
