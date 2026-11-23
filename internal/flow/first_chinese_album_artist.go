package flow

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// FirstChineseAlbumArtist preserves the entire independently reviewed provider decision.
type FirstChineseAlbumArtist struct {
	Preview    ChineseArtistPreview
	Choice     ReleaseArtistChoice
	ITunes     *ITunesAlbumArtistReview   `json:",omitempty"`
	Imported   *ImportedAlbumArtistCredit `json:",omitempty"`
	AcceptedAt time.Time
}

// HistoricalAlbumArtistDecision preserves prior evidence without granting authority.
type HistoricalAlbumArtistDecision struct {
	Credit     *ReleaseArtistChoice
	Conversion *FirstChineseAlbumArtist
}

func (j Job) firstChineseAlbumArtistEligible() error {
	if !j.CanPrepareInitial() {
		return errors.New("conversion requires first approval")
	}
	if j.Classical != nil || j.DraftClassical != nil || j.DraftClassification != nil {
		return errors.New("classical mapping requires separate review before album artist conversion")
	}
	if r := j.ITunesAlbumArtistReview(); r != nil && r.Provider == "iTunes" {
		if !slices.Equal(r.Values, []string{r.Artist}) || r.Conversion != "" {
			return errors.New("the independently reviewed iTunes album artist must win the saved order")
		}
	} else if j.RecordingAlbumArtistChoice() == nil && r == nil {
		if err := j.checkImportedAlbumArtistValues(); err != nil {
			return err
		}
	} else if j.RecordingAlbumArtistChoice() == nil || (r != nil && r.Provider != "MusicBrainz" && !(r.Provider == "manual" && j.FirstChineseAlbumArtist != nil && j.FirstChineseAlbumArtist.ITunes == nil)) {
		return errors.New("the saved order must select a separately reviewed album artist")
	}
	if _, ok := j.Draft["ALBUMARTIST"]; ok {
		return errors.New("remove the manual album artist draft before conversion")
	}
	if j.DraftRelease != nil && slices.Contains(j.DraftRelease.Keys, "ALBUMARTIST") {
		return errors.New("release artist selection conflicts with conversion")
	}
	for _, fields := range []map[string][]string{j.Proposed.Tags} {
		for k := range fields {
			if normalized(k) == "ALBUMARTIST" && k != "ALBUMARTIST" {
				return errors.New("album artist aliases require separate review")
			}
		}
	}
	for k := range j.Proposed.Designated {
		if normalized(k) == "ALBUMARTIST" {
			return errors.New("album artist designation requires separate review")
		}
	}
	for k := range j.Proposed.Verified {
		if normalized(k) == "ALBUMARTIST" {
			return errors.New("album artist identifier decision requires separate review")
		}
	}
	return j.checkConditionalAlbumArtist(artistMetadata(j, j.Shown))
}

// FirstChineseAlbumArtistValues shows the saved winning original credit.
func (j Job) FirstChineseAlbumArtistValues() []string {
	if r := j.ITunesAlbumArtistReview(); r != nil && r.Provider == "iTunes" {
		return []string{r.Artist}
	}
	if c := j.RecordingAlbumArtistChoice(); c != nil {
		return slices.Clone(c.Values)
	}
	if j.ITunesAlbumArtistReview() == nil {
		return slices.Clone(j.Proposed.Tags["ALBUMARTIST"])
	}
	return nil
}

func (d *FirstChineseAlbumArtist) matchesOriginal(j Job) bool {
	p := d.Preview
	if d.Imported != nil {
		return d.validImported(j) && d.ITunes == nil && reflect.DeepEqual(d.Choice, ReleaseArtistChoice{}) && j.RecordingAlbumArtistChoice() == nil && j.ITunesAlbumArtistReview() == nil && slices.Equal(p.Originals, j.Proposed.Tags["ALBUMARTIST"]) && p.Index >= 0 && p.Index < len(p.Originals) && p.Original == p.Originals[p.Index]
	}
	if d.ITunes != nil {
		return reflect.DeepEqual(d.Choice, ReleaseArtistChoice{}) && j.ITunesAlbumArtistReview() != nil && reflect.DeepEqual(d.ITunes, j.ITunesAlbumArtistReview()) && d.ITunes.Provider == "iTunes" && slices.Equal(p.Originals, []string{d.ITunes.Artist}) && p.Index == 0 && p.Original == d.ITunes.Artist
	}
	return j.RecordingAlbumArtistChoice() != nil && reflect.DeepEqual(&d.Choice, j.RecordingAlbumArtistChoice()) && slices.Equal(p.Originals, d.Choice.Values) && p.Index >= 0 && p.Index < len(p.Originals) && p.Original == p.Originals[p.Index] && (j.ITunesAlbumArtistReview() == nil || j.ITunesAlbumArtistReview().Provider != "iTunes")
}

// Caller holds the store lock.
func (s *Store) checkFirstAlbumArtistITunes(j Job) error {
	r := j.ITunesAlbumArtistReview()
	if r == nil || r.Provider != "iTunes" {
		return nil
	}
	jobs, err := s.list()
	if err != nil {
		return err
	}
	m := artistMetadata(j, j.Shown)
	e, err := prospectiveITunesEdition(j, m, jobs)
	if err != nil {
		return err
	}
	if e == nil {
		return errors.New("separately reviewed iTunes digital edition is required")
	}
	return j.checkITunesAlbumArtistReview(s.settings.Priority, e, m)
}

func (s *Store) PreviewFirstChineseAlbumArtist(ctx context.Context, id int64, rev, index int, evidence string, chinese bool) error {
	return s.previewFirstChineseAlbumArtist(ctx, id, rev, index, evidence, chinese, nil)
}

// PreviewImportedFirstChineseAlbumArtist records three independent original-credit reviews.
func (s *Store) PreviewImportedFirstChineseAlbumArtist(ctx context.Context, id int64, rev, index int, evidence string, chinese bool, credit, nonMixed, applicability string, creditConsent, nonMixedConsent, applicabilityConsent bool) error {
	return s.previewFirstChineseAlbumArtist(ctx, id, rev, index, evidence, chinese, &importedAlbumArtistInput{credit, nonMixed, applicability, creditConsent, nonMixedConsent, applicabilityConsent})
}

func (s *Store) previewFirstChineseAlbumArtist(ctx context.Context, id int64, rev, index int, evidence string, chinese bool, imported *importedAlbumArtistInput) (result error) {
	s.mu.Lock()
	order := slices.Clone(s.settings.Priority)
	priorityEpoch := s.settings.PriorityEpoch
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.FirstChineseAlbumArtistRequest == nil || j.FirstChineseAlbumArtistRequest.InputRevision != rev || j.FirstChineseAlbumArtistRequest.Revision != j.Revision) {
		err = errors.New("review changed; reload before previewing conversion")
	}
	// A replacement attempt retires existing imported authority first. Even an
	// invalid replacement must not leave earlier consent available to approve.
	if err == nil && ((j.FirstChineseAlbumArtist != nil && j.FirstChineseAlbumArtist.Imported != nil) || (j.FirstChineseAlbumArtistPreview != nil && j.FirstChineseAlbumArtistPreview.Imported != nil)) {
		j.FirstChineseAlbumArtist = nil
		j.FirstChineseAlbumArtistPreview = nil
		err = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
	}
	if err == nil && j.FirstChineseAlbumArtist != nil {
		err = errors.New("discard the saved conversion before previewing again")
	}
	if err == nil {
		err = j.firstChineseAlbumArtistEligible()
	}
	if err == nil {
		err = s.checkFirstAlbumArtistITunes(j)
	}
	if err == nil {
		err = s.checkTrackArtistClassical(j)
	}
	if err == nil && j.RecordingAlbumArtistChoice() == nil && j.ITunesAlbumArtistReview() == nil {
		err = s.checkImportedAlbumArtistRaw(j.ID)
		if err == nil && imported == nil {
			err = errors.New("imported credit requires three separate reviews")
		}
	}
	if err == nil && imported != nil && (j.RecordingAlbumArtistChoice() != nil || j.ITunesAlbumArtistReview() != nil) {
		err = errors.New("imported evidence requires the imported winning credit")
	}
	if err == nil {
		j.FirstChineseAlbumArtistPreview = nil
		j.FirstChineseAlbumArtistRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
		err = checkTrackCreditSize(j)
		if err == nil {
			err = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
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
		if e == nil && current.Revision == reserved && current.FirstChineseAlbumArtistRequest != nil && current.FirstChineseAlbumArtistRequest.Revision == reserved {
			current.FirstChineseAlbumArtistRequest = nil
			e = checkTrackCreditSize(current)
			if e == nil {
				e = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
			}
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", e))
		}
	}()
	if imported != nil && (!imported.creditConsent || !imported.nonMixedConsent || !imported.applicabilityConsent || !independentAlbumArtistNotes(imported.credit, imported.nonMixed, imported.applicability)) {
		return errors.New("provide three independent written reviews and separate consents for original credit, non-mixed language and non-classical applicability")
	}
	evidence = strings.TrimSpace(evidence)
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return errors.New("identify the selected artist as Chinese and provide written language evidence")
	}
	if imported != nil && slices.Contains([]string{strings.TrimSpace(imported.credit), strings.TrimSpace(imported.nonMixed), strings.TrimSpace(imported.applicability)}, evidence) {
		return errors.New("Chinese language evidence must be independent of the original-credit reviews")
	}
	var originals []string
	if r := j.ITunesAlbumArtistReview(); r != nil && r.Provider == "iTunes" {
		originals = []string{r.Artist}
	} else if c := j.RecordingAlbumArtistChoice(); c != nil {
		originals = slices.Clone(c.Values)
	} else {
		originals = slices.Clone(j.Proposed.Tags["ALBUMARTIST"])
	}
	if index < 0 || index >= len(originals) {
		return errors.New("select an existing artist value")
	}
	a, err := j.prospectiveRecordingIdentity(artistMetadata(j, j.Shown))
	if err != nil {
		return err
	}
	if err = s.checkArtistSource(j, a); err != nil {
		return err
	}
	var credit *ImportedAlbumArtistCredit
	if imported != nil {
		identity := ""
		if a != nil {
			identity = a.Reference()
		}
		now := time.Now().UTC()
		credit = &ImportedAlbumArtistCredit{Source: j.Source, SourceHash: j.SourceHash, Identity: identity, Order: order, PriorityEpoch: priorityEpoch, Revision: rev, OriginalEvidence: imported.credit, NonMixedEvidence: imported.nonMixed, ApplicabilityEvidence: imported.applicability, OriginalAt: now, NonMixedAt: now, ApplicabilityAt: now}
		reserved, err = s.recordImportedAlbumArtistAttempt(j, reserved, index, originals, evidence, credit)
		if err != nil {
			return err
		}
	}
	if err = ctx.Err(); err != nil {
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
	if err = validateTags(map[string][]string{"ALBUMARTIST": values}); err != nil {
		return fmt.Errorf("converted artists are invalid: %w", err)
	}
	if converted != strings.TrimSpace(converted) || slices.Contains(values[:index], converted) || slices.Contains(values[index+1:], converted) {
		return errors.New("converted artist is padded or conflicts with another credit")
	}
	p := ChineseArtistPreview{ChineseTitlePreview: ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: originals[index], Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}, Index: index, Originals: originals}
	return s.saveImportedAlbumArtistPreview(j, reserved, p, credit)
}

func (s *Store) saveFirstChineseAlbumArtistPreview(j Job, reserved int, p ChineseArtistPreview) error {
	return s.saveImportedAlbumArtistPreview(j, reserved, p, nil)
}

func (s *Store) saveImportedAlbumArtistPreview(j Job, reserved int, p ChineseArtistPreview, imported *ImportedAlbumArtistCredit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(j.ID)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.FirstChineseAlbumArtistRequest == nil || current.FirstChineseAlbumArtistRequest.Revision != reserved || current.FirstChineseAlbumArtist != nil || !reflect.DeepEqual(current.RecordingSearch, j.RecordingSearch) || current.Source != j.Source || current.SourceHash != j.SourceHash {
		return errors.New("review changed during conversion; preview again")
	}
	if err = current.firstChineseAlbumArtistEligible(); err != nil {
		return err
	}
	if err = s.checkFirstAlbumArtistITunes(current); err != nil {
		return err
	}
	if err = s.checkTrackArtistClassical(current); err != nil {
		return err
	}
	a, err := current.prospectiveRecordingIdentity(artistMetadata(current, current.Shown))
	if err != nil {
		return err
	}
	if err = s.checkArtistSource(current, a); err != nil {
		return err
	}
	p.Revision = current.Revision + 1
	current.FirstChineseAlbumArtistRequest = nil
	decision := &FirstChineseAlbumArtist{Preview: p, Imported: imported}
	if r := j.ITunesAlbumArtistReview(); r != nil && r.Provider == "iTunes" {
		copy := *r
		copy.Order = slices.Clone(r.Order)
		copy.Values = slices.Clone(r.Values)
		decision.ITunes = &copy
	} else if c := j.RecordingAlbumArtistChoice(); c != nil {
		decision.Choice = *c
	}
	current.FirstChineseAlbumArtistPreview = decision
	if imported != nil {
		if !decision.validImported(current) || !slices.Equal(imported.Order, s.settings.Priority) || imported.PriorityEpoch != s.settings.PriorityEpoch {
			return errors.New("imported credit or priority changed; preview again")
		}
		if err = reserveImportedAlbumArtist(current, decision); err != nil {
			return err
		}
	}
	if err = checkTrackCreditSize(current); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
}

func (s *Store) SaveFirstChineseAlbumArtist(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm the exact conversion separately")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	d := j.FirstChineseAlbumArtistPreview
	if j.Revision != rev || d == nil || d.Preview.Revision != rev || j.FirstChineseAlbumArtist != nil {
		return errors.New("conversion preview changed; preview again")
	}
	if err = j.firstChineseAlbumArtistEligible(); err != nil {
		return err
	}
	if err = s.checkFirstAlbumArtistITunes(j); err != nil {
		return err
	}
	if d.Imported != nil && (!slices.Equal(d.Imported.Order, s.settings.Priority) || d.Imported.PriorityEpoch != s.settings.PriorityEpoch) {
		return errors.New("album artist priority changed; preview again")
	}
	if !d.matchesOriginal(j) || d.Preview.Source != j.Source || d.Preview.SourceHash != j.SourceHash {
		return errors.New("artist evidence changed; preview again")
	}
	if err = s.checkTrackArtistClassical(j); err != nil {
		return err
	}
	a, err := j.prospectiveRecordingIdentity(artistMetadata(j, j.Shown))
	if err != nil {
		return err
	}
	if err = s.checkArtistSource(j, a); err != nil {
		return err
	}
	copy := *d
	copy.AcceptedAt = time.Now().UTC()
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview = &copy, nil
	j.decision = "Chinese album artist conversion consent saved unapproved with independent language evidence and the original credit."
	if err = checkTrackCreditSize(j); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
}

func (s *Store) DiscardFirstChineseAlbumArtist(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm discarding the unapproved conversion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanPrepareInitial() || (j.FirstChineseAlbumArtist == nil && j.FirstChineseAlbumArtistPreview == nil) {
		return errors.New("conversion review changed; reload")
	}
	j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview = nil, nil
	j.decision = "Unapproved artist conversion discarded; original artist evidence retained."
	return s.save(&j)
}

func (j Job) checkFirstChineseAlbumArtist(m Metadata) error {
	d := j.FirstChineseAlbumArtist
	if d == nil {
		return nil
	}
	p := d.Preview
	if err := j.firstChineseAlbumArtistEligible(); err != nil {
		return err
	}
	if !d.matchesOriginal(j) || d.AcceptedAt.IsZero() || p.At.IsZero() || p.Source != j.Source || p.SourceHash != j.SourceHash || p.Converted == p.Original || strings.TrimSpace(p.LanguageEvidence) == "" || len(p.LanguageEvidence) > 2000 || !utf8.ValidString(p.LanguageEvidence) {
		return errors.New("saved artist conversion or original evidence changed; discard and review again")
	}
	for _, hash := range []string{p.ExecutableSHA256, p.ConfigSHA256, p.PhraseSHA256, p.CharacterSHA256, p.LibrarySHA256, p.MarisaSHA256} {
		if len(hash) != 64 {
			return errors.New("invalid converter hash")
		}
		if _, err := hex.DecodeString(hash); err != nil {
			return errors.New("invalid converter hash")
		}
	}
	if strings.TrimSpace(p.PackageVersions) == "" || strings.TrimSpace(p.ReportedVersion) == "" {
		return errors.New("missing converter version")
	}
	if d.Preview.Revision < 1 || d.Preview.ConfigSHA256 != chineseConfigSHA256 || d.Preview.PhraseSHA256 != chinesePhraseSHA256 || d.Preview.CharacterSHA256 != chineseCharacterSHA256 || d.Preview.PackageVersions != chinesePackageVersions || d.Preview.ReportedVersion != chineseReportedVersion {
		return errors.New("unsupported converter identity")
	}
	values := slices.Clone(p.Originals)
	values[p.Index] = p.Converted
	if err := validateTags(map[string][]string{"ALBUMARTIST": values}); err != nil {
		return err
	}
	if !slices.Equal(m.Tags["ALBUMARTIST"], values) || p.Converted != strings.TrimSpace(p.Converted) || slices.Contains(values[:p.Index], p.Converted) || slices.Contains(values[p.Index+1:], p.Converted) {
		return errors.New("saved artist conversion or output changed; discard and review again")
	}
	return nil
}
