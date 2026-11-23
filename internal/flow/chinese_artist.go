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

// ChineseArtistPreview binds one converted value to the complete approved array.
type ChineseArtistPreview struct {
	ChineseTitlePreview
	Index     int
	Originals []string
}

func (p ChineseArtistPreview) Position() int { return p.Index + 1 }

type ChineseArtistDecision struct {
	FirstApproval    *FirstChineseArtist `json:",omitempty"`
	Preview          ChineseArtistPreview
	PriorCorrection  *TrackCorrection `json:",omitempty"`
	PriorFieldSource string
	AcceptedAt       time.Time
}

func (s *Store) CanConvertChineseArtist(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	return s.checkChineseArtist(j)
}

// Caller holds the store lock when checking release authority.
func (s *Store) checkChineseArtist(j Job) error {
	if err := j.CanCorrectTrack(); err != nil {
		return err
	}
	if j.Classical != nil || j.DraftClassical != nil || j.DraftClassification != nil || j.FieldSources["ARTIST"] == classicalSource {
		return errors.New("classical mappings and unresolved classification require separate review")
	}
	if err := s.checkTrackArtistClassical(j); err != nil {
		return err
	}
	for _, m := range []Metadata{j.Proposed, *j.Approved} {
		for k := range m.Tags {
			if normalized(k) == "ARTIST" && k != "ARTIST" {
				return errors.New("artist aliases require separate review")
			}
		}
	}
	for k := range j.Approved.Designated {
		if normalized(k) == "ARTIST" {
			return errors.New("artist designation requires separate review")
		}
	}
	for k := range j.Approved.Verified {
		if normalized(k) == "ARTIST" {
			return errors.New("artist identifier decision requires separate review")
		}
	}
	for k := range j.FieldSources {
		if normalized(k) == "ARTIST" && k != "ARTIST" {
			return errors.New("artist provenance alias requires separate review")
		}
	}
	return nil
}

func (p *ChineseArtistPreview) matches(j Job, tags map[string][]string, rev int) bool {
	if j.Approved == nil || j.ChineseArtistPreview == nil || !reflect.DeepEqual(j.ChineseArtistPreview, p) || p.Revision != rev || p.Source != j.Source || p.SourceHash != j.SourceHash || !slices.Equal(p.Originals, j.Approved.Tags["ARTIST"]) || p.Index < 0 || p.Index >= len(p.Originals) || p.Originals[p.Index] != p.Original || len(tags) != 1 {
		return false
	}
	values := slices.Clone(p.Originals)
	values[p.Index] = p.Converted
	return slices.Equal(tags["ARTIST"], values)
}

func (s *Store) PreviewChineseArtistConversion(ctx context.Context, id int64, rev, index int, evidence string, chinese bool) (result error) {
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.ChineseArtistRequest == nil || j.ChineseArtistRequest.InputRevision != rev || j.ChineseArtistRequest.Revision != j.Revision) {
		err = errors.New("track changed; reload before previewing conversion")
	}
	if err == nil {
		err = s.checkChineseArtist(j)
	}
	if err == nil {
		err = s.checkTitleSource(j)
	}
	if err == nil {
		err = checkOwned(s.output, j.Owned)
	}
	if err == nil {
		j.ChineseArtistPreview = nil
		j.ChineseArtistRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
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
		if e == nil && current.Revision == reserved && current.ChineseArtistRequest != nil && current.ChineseArtistRequest.Revision == reserved {
			current.ChineseArtistRequest = nil
			e = s.save(&current)
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", e))
		}
	}()
	evidence = strings.TrimSpace(evidence)
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return errors.New("identify the exact selected artist as Chinese and provide written language evidence")
	}
	originals := slices.Clone(j.Approved.Tags["ARTIST"])
	if index < 0 || index >= len(originals) {
		return errors.New("select an existing artist value")
	}
	if len(j.ChineseArtistHistory) >= maxChineseTitleHistory {
		return errors.New("artist conversion history is full")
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
		return errors.New("conversion did not change the selected artist")
	}
	values := slices.Clone(originals)
	values[index] = converted
	if err = validateTags(map[string][]string{"ARTIST": values}); err != nil {
		return fmt.Errorf("converted artists are invalid: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(id)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.ChineseArtistRequest == nil || current.ChineseArtistRequest.Revision != reserved || current.Source != j.Source || current.SourceHash != j.SourceHash || current.Approved == nil || !slices.Equal(current.Approved.Tags["ARTIST"], originals) {
		return errors.New("track changed during conversion; preview again")
	}
	if err = s.checkChineseArtist(current); err != nil {
		return err
	}
	if err = s.checkTitleSource(current); err != nil {
		return err
	}
	if err = checkOwned(s.output, current.Owned); err != nil {
		return err
	}
	current.ChineseArtistRequest = nil
	current.ChineseArtistPreview = &ChineseArtistPreview{ChineseTitlePreview: ChineseTitlePreview{Revision: current.Revision + 1, Source: j.Source, SourceHash: j.SourceHash, Original: originals[index], Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}, Index: index, Originals: originals}
	if err = checkRecordingObservationSize(current); err != nil {
		return fmt.Errorf("conversion preview was not saved: %w", err)
	}
	return s.save(&current)
}

func (s *Store) ApplyChineseArtistConversion(id int64, rev int, sameIdentity, confirmed bool) error {
	j, err := s.Get(id)
	if err != nil {
		return err
	}
	p := j.ChineseArtistPreview
	if p == nil || p.Revision != rev || p.Index < 0 || p.Index >= len(p.Originals) {
		return errors.New("no current artist conversion preview; preview again")
	}
	values := slices.Clone(p.Originals)
	values[p.Index] = p.Converted
	return s.correctTrack(id, rev, map[string][]string{"ARTIST": values}, p.LanguageEvidence, sameIdentity, confirmed, nil, p, nil)
}
