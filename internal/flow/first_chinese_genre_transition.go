package flow

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// These transitions prepare value copies only. The caller must commit each
// result with the corresponding job revision in the same guarded transaction.
func (s *Store) reserveFirstChineseGenre(j Job, order []string) (FirstChineseGenreBridge, error) {
	if j.InitialReview != nil || !slices.Equal(order, s.settings.Priority) {
		return FirstChineseGenreBridge{}, errors.New("genre review or source order changed")
	}
	b, err := s.firstChineseGenreWinner(j, j.Revision, order)
	if err != nil {
		return b, err
	}
	b.Phase, b.ExpectedRevision, b.InputRevision, b.Reservations = genreConversionReserved, j.Revision+1, j.Revision, 1
	return b, nil
}

// A newer request from the same input supersedes only an active reservation.
func (s *Store) supersedeFirstChineseGenre(j Job, b FirstChineseGenreBridge, inputRevision int) (FirstChineseGenreBridge, error) {
	if inputRevision != b.InputRevision && inputRevision != j.Revision {
		return b, errors.New("conversion request changed; reload")
	}
	if err := s.validateFirstChineseGenreBridge(j, b, genreConversionReserved); err != nil {
		return b, err
	}
	b.Reservations++
	b.ExpectedRevision = j.Revision + 1
	return b, nil
}

func (s *Store) advanceFirstChineseGenre(j Job, b FirstChineseGenreBridge, next string, p *ChineseTitlePreview, consent bool) (FirstChineseGenreBridge, error) {
	if err := s.validateFirstChineseGenreBridge(j, b, b.Phase); err != nil {
		return b, err
	}
	switch {
	case b.Phase == genreConversionReserved && next == genreConversionPreview:
		if p == nil || p.Source != b.Source || p.SourceHash != b.SourceHash || p.Original != b.Original || p.Converted == p.Original || p.At.IsZero() || p.Revision != 0 || validateFirstGenre(p.Converted, p.LanguageEvidence) != nil || !validGenreConverterIdentity(*p) {
			return b, errors.New("conversion preview does not match the reviewed genre")
		}
		b.Preview = *p
		b.Preview.Revision = j.Revision + 1
	case b.Phase == genreConversionPreview && next == genreConversionAccepted:
		if p != nil || !consent || b.Preview.Revision != j.Revision || b.Preview.At.IsZero() {
			return b, errors.New("conversion preview changed; preview again")
		}
		b.AcceptedAt = time.Now().UTC()
	case b.Phase == genreConversionAccepted && next == genreConversionInitial:
		if p != nil || !consent || b.AcceptedAt.IsZero() {
			return b, errors.New("conversion consent is required")
		}
	default:
		return b, errors.New("invalid genre conversion transition")
	}
	b.Phase, b.ExpectedRevision = next, j.Revision+1
	return b, nil
}

func validGenreConverterIdentity(p ChineseTitlePreview) bool {
	if p.ConfigSHA256 != chineseConfigSHA256 || p.PhraseSHA256 != chinesePhraseSHA256 || p.CharacterSHA256 != chineseCharacterSHA256 || p.PackageVersions != chinesePackageVersions || p.ReportedVersion != chineseReportedVersion {
		return false
	}
	for _, h := range []string{p.ExecutableSHA256, p.LibrarySHA256, p.MarisaSHA256} {
		decoded, err := hex.DecodeString(h)
		if err != nil || len(decoded) != 32 {
			return false
		}
	}
	return true
}

// PreviewFirstChineseGenre reserves the exact current provider decisions before
// invoking the converter. A competing request from the same input supersedes it.
// A failed conversion retains its exact reservation for a guarded retry.
func (s *Store) PreviewFirstChineseGenre(ctx context.Context, id int64, rev int, evidence string, chinese bool) error {
	return s.previewFirstChineseGenre(ctx, id, rev, evidence, chinese, "", false)
}

// PreviewImportedChineseGenre requires separate review and consent for the exact original.
func (s *Store) PreviewImportedChineseGenre(ctx context.Context, id int64, rev int, evidence string, chinese bool, originalNote string, originalConsent bool) error {
	if strings.ContainsRune(originalNote, 0) {
		return errors.New("original genre review cannot contain a null character")
	}
	if !originalConsent || validateFirstGenre("review", originalNote) != nil || strings.EqualFold(strings.TrimSpace(evidence), strings.TrimSpace(originalNote)) {
		return errors.New("independent written original genre review and separate consent are required")
	}
	return s.previewFirstChineseGenre(ctx, id, rev, evidence, chinese, strings.TrimSpace(originalNote), true)
}

func (s *Store) previewFirstChineseGenre(ctx context.Context, id int64, rev int, evidence string, chinese bool, originalNote string, imported bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.ContainsRune(evidence, 0) {
		return errors.New("language evidence cannot contain a null character")
	}
	if err := validateChineseGenreLanguage(evidence, chinese); err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return errors.New("metadata work is busy; try conversion again")
	}
	s.mu.Lock()
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return err
	}
	j, err := s.get(id)
	var bridge FirstChineseGenreBridge
	if err == nil {
		switch {
		case j.Revision == rev && j.FirstChineseGenre == nil:
			if imported {
				if len(j.Proposed.Tags["GENRE"]) != 1 {
					err = errors.New("imported genre needs exactly one complete reviewed value")
					break
				}
				d := &ImportedGenreReview{Source: j.Source, SourceHash: j.SourceHash, Values: slices.Clone(j.Proposed.Tags["GENRE"]), Note: originalNote, At: time.Now().UTC()}
				d.Seal = d.reference()
				bridge, err = s.firstChineseGenreWinnerFor(j, j.Revision, s.settings.Priority, d)
				if err == nil && j.InitialReview != nil {
					err = errors.New("genre review is frozen")
				}
				if err == nil {
					bridge.Phase, bridge.ExpectedRevision, bridge.InputRevision, bridge.Reservations = genreConversionReserved, j.Revision+1, j.Revision, 1
					bridge.LanguageInput = strings.TrimSpace(evidence)
				}
			} else {
				bridge, err = s.reserveFirstChineseGenre(j, s.settings.Priority)
				if err == nil {
					bridge.LanguageInput = strings.TrimSpace(evidence)
				}
			}
		case j.FirstChineseGenre != nil:
			if imported != (j.FirstChineseGenre.ImportedReview != nil) || imported && (originalNote != j.FirstChineseGenre.ImportedReview.Note || strings.TrimSpace(evidence) != j.FirstChineseGenre.LanguageInput) || j.FirstChineseGenre.ManualReview != nil && strings.TrimSpace(evidence) != j.FirstChineseGenre.LanguageInput {
				err = errors.New("discard the current imported genre review before changing evidence")
				break
			}
			bridge, err = s.supersedeFirstChineseGenre(j, *j.FirstChineseGenre, rev)
			if err == nil && bridge.ImportedReview == nil && bridge.ManualReview == nil {
				bridge.LanguageInput = strings.TrimSpace(evidence)
			}
		default:
			err = errors.New("genre review changed; reload")
		}
	}
	if err == nil && bridge.ManualReview != nil && strings.EqualFold(strings.TrimSpace(evidence), strings.TrimSpace(bridge.ManualReview.Correction.Note)) {
		err = errors.New("independent language evidence must differ from the manual genre review")
	}
	if err == nil && len(j.ChineseGenreHistory) >= maxChineseTitleHistory {
		err = errors.New("genre conversion history is full")
	}
	if err == nil {
		j.FirstChineseGenre = &bridge
		j.genreConversionTransition = true
		if err = checkRecordingObservationSize(j); err == nil {
			err = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	reserved := j.Revision
	p, err := previewFirstChineseGenreText(ctx, bridge, evidence, chinese)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(id)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.FirstChineseGenre == nil || !reflect.DeepEqual(*current.FirstChineseGenre, bridge) {
		return errors.New("genre review changed during conversion")
	}
	next, err := s.advanceFirstChineseGenre(current, bridge, genreConversionPreview, &p, false)
	if err != nil {
		return err
	}
	current.FirstChineseGenre, current.genreConversionTransition = &next, true
	if err = checkRecordingObservationSize(current); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
}

// SaveFirstChineseGenre records consent to the exact saved conversion only.
func (s *Store) SaveFirstChineseGenre(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm the exact genre conversion separately")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || j.FirstChineseGenre == nil {
		return errors.New("genre conversion preview changed")
	}
	next, err := s.advanceFirstChineseGenre(j, *j.FirstChineseGenre, genreConversionAccepted, nil, consent)
	if err != nil {
		return err
	}
	j.FirstChineseGenre, j.genreConversionTransition = &next, true
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
}

// DiscardFirstChineseGenre removes unapproved conversion authority only.
// The original provider decisions remain stale after any intervening save.
func (s *Store) DiscardFirstChineseGenre(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm discarding the genre conversion review")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanReviewFirstGenre() || j.FirstChineseGenre == nil {
		return errors.New("genre conversion review changed")
	}
	if err := j.retireFirstChineseGenreReview(j.FirstChineseGenre); err != nil {
		return err
	}
	j.FirstChineseGenre, j.genreConversionTransition = nil, true
	if err := checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
}
