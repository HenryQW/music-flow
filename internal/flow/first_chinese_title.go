package flow

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// FirstChineseTitle binds conversion consent to the complete original decision.
type FirstChineseTitle struct {
	Preview     ChineseTitlePreview
	Resolution  TitleResolution
	Choice      ITunesTitleChoice
	MusicBrainz *TitleChoice         `json:",omitempty"`
	Imported    *ImportedTitleCredit `json:",omitempty"`
	AcceptedAt  time.Time
}

// ImportedTitleCredit records only original-title and credit consent.
type ImportedTitleCredit struct {
	Evidence string
	At       time.Time
}

// discardConditionalTitleConversion retires only decisions tied to the identity draft.
func (j *Job) discardConditionalTitleConversion() {
	if d := j.FirstChineseTitle; d != nil && d.MusicBrainz != nil && d.MusicBrainz.Origin == recordingDraftTitleOrigin {
		j.FirstChineseTitle = nil
	}
	if d := j.FirstChinesePreview; d != nil && d.MusicBrainz != nil && d.MusicBrainz.Origin == recordingDraftTitleOrigin {
		j.FirstChinesePreview = nil
	}
}

// firstChineseMusicBrainzChoice follows the same precedence as title resolution.
func (j Job) firstChineseMusicBrainzChoice() *TitleChoice {
	if choice := j.RecordingTitleChoice(); choice != nil {
		return choice
	}
	return j.DraftTitle
}

// firstChineseEligible requires a separately reviewed winning title.
// Manual titles stay outside this action.
func (j Job) firstChineseEligible(order []string) error {
	if !j.CanPrepareInitial() || j.DraftResolution == nil {
		return errors.New("conversion requires a never-approved review with a separately reviewed title")
	}
	if _, ok := j.Draft["TITLE"]; ok {
		return errors.New("remove the manual title correction before requesting a conversion")
	}
	switch j.DraftResolution.Provider {
	case "iTunes":
		if j.DraftITunesTitle == nil || j.DraftResolution.Value != j.DraftITunesTitle.Selection.Title {
			return errors.New("the independently reviewed iTunes title must win the saved title order")
		}
	case "imported":
		if len(j.Proposed.Tags["TITLE"]) != 1 || j.Proposed.Tags["TITLE"][0] != j.DraftResolution.Value || !text(j.DraftResolution.Value) {
			return errors.New("imported conversion requires exactly one unchanged imported title")
		}
	case "MusicBrainz":
		choice := j.firstChineseMusicBrainzChoice()
		if choice == nil || j.DraftResolution.Value != choice.Evidence.TrackTitle {
			return errors.New("the independently reviewed release-track title must win the saved title order")
		}
	default:
		return errors.New("the saved title order must select a separately reviewed title")
	}
	if err := j.checkTitleResolution(order, j.Shown); err != nil {
		return err
	}
	return nil
}

// matchesOriginal keeps each provider's exact independent title decision.
func (d *FirstChineseTitle) matchesOriginal(j Job) bool {
	if !reflect.DeepEqual(&d.Resolution, j.DraftResolution) || d.Resolution.Value != d.Preview.Original {
		return false
	}
	switch d.Resolution.Provider {
	case "iTunes":
		return d.Imported == nil && d.MusicBrainz == nil && j.DraftITunesTitle != nil && reflect.DeepEqual(&d.Choice, j.DraftITunesTitle) && d.Choice.Selection.Title == d.Preview.Original
	case "MusicBrainz":
		return d.Imported == nil && d.MusicBrainz != nil && reflect.DeepEqual(d.Choice, ITunesTitleChoice{}) && reflect.DeepEqual(d.MusicBrainz, j.firstChineseMusicBrainzChoice()) && d.MusicBrainz.Evidence.TrackTitle == d.Preview.Original
	case "imported":
		return d.Imported != nil && !d.Imported.At.IsZero() && validImportedTitleEvidence(d.Imported.Evidence) && d.MusicBrainz == nil && reflect.DeepEqual(d.Choice, ITunesTitleChoice{}) && slices.Equal(j.Proposed.Tags["TITLE"], []string{d.Preview.Original})
	default:
		return false
	}
}

func validImportedTitleEvidence(evidence string) bool {
	return utf8.ValidString(evidence) && strings.TrimSpace(evidence) != "" && len(evidence) <= 2000 && !strings.ContainsRune(evidence, 0)
}

// PreviewFirstChineseTitle preserves the separately reviewed provider path.
func (s *Store) PreviewFirstChineseTitle(ctx context.Context, id int64, rev int, evidence string, chinese bool) error {
	return s.previewFirstChineseTitle(ctx, id, rev, evidence, chinese, "", false)
}

// PreviewFirstImportedChineseTitle requires separate original-credit consent.
func (s *Store) PreviewFirstImportedChineseTitle(ctx context.Context, id int64, rev int, evidence string, chinese bool, creditEvidence string, creditConsent bool) error {
	return s.previewFirstChineseTitle(ctx, id, rev, evidence, chinese, creditEvidence, creditConsent)
}

// previewFirstChineseTitle retires an earlier preview before native work.
// Eligibility is checked first so a refused linked track keeps its cancellation window.
func (s *Store) previewFirstChineseTitle(ctx context.Context, id int64, rev int, evidence string, chinese bool, creditEvidence string, creditConsent bool) (result error) {
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.FirstChineseRequest == nil || j.FirstChineseRequest.InputRevision != rev || j.FirstChineseRequest.Revision != j.Revision) {
		err = errors.New("review changed; reload before previewing conversion")
	}
	if err == nil && j.FirstChineseTitle != nil {
		err = errors.New("discard the saved conversion decision before previewing again")
	}
	if err == nil {
		err = j.firstChineseEligible(s.settings.Priority)
	}
	if err == nil && j.FirstChinesePreview != nil && j.FirstChinesePreview.Imported != nil {
		err = j.retireImportedTitles()
	}
	if err == nil {
		j.FirstChinesePreview = nil
		j.FirstChineseRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
		err = checkRecordingObservationSize(j)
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
		current, err := s.get(id)
		if err == nil && current.Revision == reserved && current.FirstChineseRequest != nil && current.FirstChineseRequest.Revision == reserved {
			current.FirstChineseRequest = nil
			err = checkRecordingObservationSize(current)
			if err == nil {
				err = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
			}
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", err))
		}
	}()
	var imported *ImportedTitleCredit
	if j.DraftResolution.Provider == "imported" {
		if !creditConsent || !validImportedTitleEvidence(creditEvidence) {
			return errors.New("provide independent written original-title and credit evidence and confirm it separately")
		}
		imported = &ImportedTitleCredit{Evidence: creditEvidence, At: time.Now().UTC()}
	} else {
		if creditEvidence != "" || creditConsent {
			return errors.New("imported title credit applies only to an imported title")
		}
		evidence = strings.TrimSpace(evidence)
	}
	if !chinese || !utf8.ValidString(evidence) || strings.TrimSpace(evidence) == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return errors.New("identify this exact title as Chinese and provide written language evidence")
	}
	if len(j.ChineseTitleHistory) >= maxChineseTitleHistory {
		return errors.New("conversion history is full")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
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
	original := j.DraftResolution.Value
	converted, err := convertChineseTitle(ctx, original)
	if err != nil {
		return err
	}
	after, packagesAfter, versionAfter, err := conversionIdentity(ctx)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return errors.New("converter components changed during conversion; preview again")
	}
	if original == converted {
		return errors.New("conversion did not change the title")
	}
	if err = validateTags(map[string][]string{"TITLE": {converted}}); err != nil {
		return fmt.Errorf("converted title is invalid: %w", err)
	}
	if converted != strings.TrimSpace(converted) {
		return errors.New("converted title has surrounding whitespace")
	}
	p := ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: original, Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}
	return s.saveFirstChinesePreview(j, reserved, p, imported)
}

func (s *Store) saveFirstChinesePreview(j Job, reserved int, p ChineseTitlePreview, credit ...*ImportedTitleCredit) error {
	var imported *ImportedTitleCredit
	if len(credit) > 0 {
		imported = credit[0]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(j.ID)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.FirstChineseRequest == nil || current.FirstChineseRequest.Revision != reserved || current.FirstChineseTitle != nil || !reflect.DeepEqual(current.DraftITunesTitle, j.DraftITunesTitle) || !reflect.DeepEqual(current.DraftTitle, j.DraftTitle) || !reflect.DeepEqual(current.DraftResolution, j.DraftResolution) {
		return errors.New("review changed during conversion; preview again")
	}
	if err = current.firstChineseEligible(s.settings.Priority); err != nil {
		return err
	}
	if err = s.checkTitleSource(current); err != nil {
		return err
	}
	p.Revision = current.Revision + 1
	current.FirstChineseRequest = nil
	decision := &FirstChineseTitle{Preview: p, Resolution: *j.DraftResolution, Imported: imported}
	if j.DraftResolution.Provider == "iTunes" {
		decision.Choice = *j.DraftITunesTitle
	} else if j.DraftResolution.Provider == "MusicBrainz" {
		choice := *j.firstChineseMusicBrainzChoice()
		decision.MusicBrainz = &choice
	}
	if !decision.matchesOriginal(current) {
		return errors.New("original title or credit changed during conversion; preview again")
	}
	current.FirstChinesePreview = decision
	if err = checkRecordingObservationSize(current); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
}

// SaveFirstChineseTitle records separate consent without approving processing.
func (s *Store) SaveFirstChineseTitle(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm the exact conversion separately")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	p := j.FirstChinesePreview
	if j.Revision != rev || p == nil || p.Preview.Revision != rev || j.FirstChineseTitle != nil {
		return errors.New("conversion preview changed; preview again")
	}
	if err = j.firstChineseEligible(s.settings.Priority); err != nil {
		return err
	}
	if !p.matchesOriginal(j) || p.Preview.Source != j.Source || p.Preview.SourceHash != j.SourceHash {
		return errors.New("title evidence changed; preview again")
	}
	if err = s.checkTitleSource(j); err != nil {
		return err
	}
	if len(j.ChineseTitleHistory) >= maxChineseTitleHistory {
		return errors.New("conversion history is full")
	}
	d := *p
	d.AcceptedAt = time.Now().UTC()
	j.FirstChineseTitle, j.FirstChinesePreview = &d, nil
	j.decision = "Chinese title conversion consent saved unapproved, with independent language evidence and the exact original title decision."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
}

// DiscardFirstChineseTitle removes only the unapproved conversion decision.
func (s *Store) DiscardFirstChineseTitle(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm discarding the unapproved conversion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanPrepareInitial() || (j.FirstChineseTitle == nil && j.FirstChinesePreview == nil) {
		return errors.New("conversion review changed; reload")
	}
	if err := j.retireImportedTitles(); err != nil {
		return err
	}
	j.FirstChineseTitle, j.FirstChinesePreview = nil, nil
	j.decision = "Unapproved Chinese title conversion discarded; original title evidence retained."
	return s.save(&j)
}

// checkFirstChineseTitle never generates text or timestamps during approval.
func (j Job) checkFirstChineseTitle(order []string, m Metadata) error {
	d := j.FirstChineseTitle
	if d == nil {
		return nil
	}
	if !j.CanPrepareInitial() || d.AcceptedAt.IsZero() || d.Preview.At.IsZero() || d.Preview.Source != j.Source || d.Preview.SourceHash != j.SourceHash || d.Preview.Converted == d.Preview.Original || !slices.Equal(m.Tags["TITLE"], []string{d.Preview.Converted}) || strings.TrimSpace(d.Preview.LanguageEvidence) == "" || len(d.Preview.LanguageEvidence) > 2000 || !utf8.ValidString(d.Preview.LanguageEvidence) {
		return errors.New("saved Chinese conversion is stale or incomplete; discard and review again")
	}
	if _, ok := j.Draft["TITLE"]; ok {
		return errors.New("a manual title supersedes the conversion; discard and review again")
	}
	if len(j.ChineseTitleHistory) >= maxChineseTitleHistory || !d.matchesOriginal(j) {
		return errors.New("saved Chinese conversion or original title evidence changed; discard and review again")
	}
	originalValue := func(k string) string {
		if k == "TITLE" {
			return d.Preview.Original
		}
		return m.Value(k)
	}
	if !slices.Equal(d.Resolution.Order, order) || !reflect.DeepEqual(j.DraftResolution, j.resolveTitles(order, originalValue)) {
		return errors.New("original title evidence or order changed; discard and review again")
	}
	return nil
}

// Retired imported decisions are historical only and never authorize a conversion.
func (j *Job) retireImportedTitles() error {
	for _, d := range []*FirstChineseTitle{j.FirstChineseTitle, j.FirstChinesePreview} {
		if d == nil || d.Imported == nil {
			continue
		}
		if slices.ContainsFunc(j.RetiredImportedTitles, func(v FirstChineseTitle) bool { return reflect.DeepEqual(v, *d) }) {
			continue
		}
		if len(j.RetiredImportedTitles) >= maxChineseTitleHistory {
			return errors.New("imported title evidence history is full")
		}
		j.RetiredImportedTitles = append(slices.Clone(j.RetiredImportedTitles), *d)
	}
	if len(j.RetiredImportedTitles) != 0 {
		return checkTrackCreditSize(*j)
	}
	return nil
}
