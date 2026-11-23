package flow

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// PublishedChineseGenrePreview binds one converted value to the complete approved array.
type PublishedChineseGenrePreview struct {
	ChineseTitlePreview
	Index     int
	Originals []string
}

func (p PublishedChineseGenrePreview) Position() int { return p.Index + 1 }

type PublishedChineseGenreDecision struct {
	Preview          PublishedChineseGenrePreview
	PriorCorrection  *TrackCorrection `json:",omitempty"`
	PriorFieldSource string
	AcceptedAt       time.Time
}

func (s *Store) CanConvertPublishedChineseGenre(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	return s.checkPublishedChineseGenre(j)
}

// Caller holds the store lock when checking release authority.
func (s *Store) checkPublishedChineseGenre(j Job) error {
	if err := j.CanCorrectGenre(); err != nil {
		return err
	}
	for key := range j.TrackCorrections {
		if normalized(key) == "GENRE" && key != "GENRE" {
			return errors.New("GENRE has noncanonical correction evidence; resolve it separately before conversion")
		}
	}
	return nil
}

func (p *PublishedChineseGenrePreview) matches(j Job, tags map[string][]string, rev int) bool {
	if j.Approved == nil || j.PublishedChineseGenrePreview == nil || !reflect.DeepEqual(j.PublishedChineseGenrePreview, p) || p.Revision != rev || p.Source != j.Source || p.SourceHash != j.SourceHash || !slices.Equal(p.Originals, j.Approved.Tags["GENRE"]) || p.Index < 0 || p.Index >= len(p.Originals) || p.Originals[p.Index] != p.Original || len(tags) != 1 {
		return false
	}
	values := slices.Clone(p.Originals)
	values[p.Index] = p.Converted
	return slices.Equal(tags["GENRE"], values)
}

func (s *Store) PreviewPublishedChineseGenreConversion(ctx context.Context, id int64, rev, index int, evidence string, chinese bool) (result error) {
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.PublishedChineseGenreRequest == nil || j.PublishedChineseGenreRequest.InputRevision != rev || j.PublishedChineseGenreRequest.Revision != j.Revision) {
		err = errors.New("track changed; reload before previewing conversion")
	}
	if err == nil {
		err = s.checkPublishedChineseGenre(j)
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	if err == nil {
		j.PublishedChineseGenrePreview = nil
		j.PublishedChineseGenreRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
		err = checkRecordingObservationSize(j)
		if err == nil {
			err = s.save(&j)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	reserved := j.Revision
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		current, e := s.get(id)
		if e == nil && current.Revision == reserved && current.PublishedChineseGenreRequest != nil && current.PublishedChineseGenreRequest.Revision == reserved {
			current.PublishedChineseGenreRequest = nil
			e = s.save(&current)
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", e))
		}
	}()
	evidence = strings.TrimSpace(evidence)
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return errors.New("identify the exact selected genre as Chinese and provide written language evidence")
	}
	originals := slices.Clone(j.Approved.Tags["GENRE"])
	if index < 0 || index >= len(originals) {
		return errors.New("select an existing genre value")
	}
	if len(j.PublishedChineseGenreHistory) >= maxChineseTitleHistory {
		return errors.New("genre conversion history is full")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return errors.New("metadata work is busy; try conversion again")
	}
	before, packages, version, err := conversionIdentity(ctx)
	if err != nil {
		return err
	}
	converted, err := convertChineseTitle(ctx, originals[index])
	if err != nil {
		return err
	}
	after, packagesAfter, versionAfter, err := conversionIdentity(ctx)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return errors.New("converter components changed during conversion; preview again")
	}
	if originals[index] == converted {
		return errors.New("conversion did not change the selected genre")
	}
	values := slices.Clone(originals)
	values[index] = converted
	if err = validateTags(map[string][]string{"GENRE": values}); err != nil {
		return fmt.Errorf("converted genres are invalid: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(id)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.PublishedChineseGenreRequest == nil || current.PublishedChineseGenreRequest.Revision != reserved || current.Source != j.Source || current.SourceHash != j.SourceHash || current.Approved == nil || !slices.Equal(current.Approved.Tags["GENRE"], originals) {
		return errors.New("track changed during conversion; preview again")
	}
	if err = s.checkPublishedChineseGenre(current); err != nil {
		return err
	}
	if err = s.checkTitleSource(current); err != nil {
		return err
	}
	if err = checkOwned(s.output, current.Owned); err != nil {
		return err
	}
	current.PublishedChineseGenreRequest = nil
	current.PublishedChineseGenrePreview = &PublishedChineseGenrePreview{ChineseTitlePreview: ChineseTitlePreview{Revision: current.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Original: originals[index], Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}, Index: index, Originals: originals}
	if err = checkRecordingObservationSize(current); err != nil {
		return fmt.Errorf("conversion preview was not saved: %w", err)
	}
	return s.save(&current)
}

func (s *Store) ApplyPublishedChineseGenreConversion(id int64, rev int, sameIdentity, confirmed bool) error {
	j, err := s.Get(id)
	if err != nil {
		return err
	}
	p := j.PublishedChineseGenrePreview
	if p == nil || p.Revision != rev || p.Index < 0 || p.Index >= len(p.Originals) {
		return errors.New("no current genre conversion preview; preview again")
	}
	values := slices.Clone(p.Originals)
	values[p.Index] = p.Converted
	return s.correctTrack(id, rev, map[string][]string{"GENRE": values}, p.LanguageEvidence, sameIdentity, confirmed, nil, nil, p)
}
