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

// FirstChineseAlbumTitle preserves the independently reviewed original title decision.
type FirstChineseAlbumTitle struct {
	Preview    ChineseTitlePreview
	Choice     AlbumTitleChoice
	ITunes     *ITunesAlbumReview  `json:",omitempty"`
	Imported   *ImportedAlbumTitle `json:",omitempty"`
	AcceptedAt time.Time
}

// HistoricalAlbumTitleDecision preserves prior evidence without granting authority.
type HistoricalAlbumTitleDecision struct {
	Title      *AlbumTitleChoice
	Conversion *FirstChineseAlbumTitle
	ReviewOnly bool `json:",omitempty"`
}

var errImportedAlbumHistoryFull = errors.New("album title evidence history is full; the imported review was retained")

// Retained imported review evidence grants no title or processing authority.
func (j *Job) retainUnapprovedImportedAlbumTitle(d *FirstChineseAlbumTitle) error {
	if d == nil || d.Imported == nil {
		return nil
	}
	if len(j.HistoricalAlbumTitles) >= maxChineseTitleHistory {
		return errImportedAlbumHistoryFull
	}
	j.HistoricalAlbumTitles = append(slices.Clone(j.HistoricalAlbumTitles), HistoricalAlbumTitleDecision{Conversion: d, ReviewOnly: true})
	return nil
}

func (j *Job) retainUnapprovedImportedAlbumTitles() error {
	for _, d := range []*FirstChineseAlbumTitle{j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview} {
		if err := j.retainUnapprovedImportedAlbumTitle(d); err != nil {
			return err
		}
	}
	return nil
}

// Retiring an observation leaves imported evidence for the save to retain.
func (j *Job) retireRecordingAlbumTitleConversion() {
	if j.FirstChineseAlbumTitle == nil || j.FirstChineseAlbumTitle.Imported == nil {
		j.FirstChineseAlbumTitle = nil
	}
	if j.FirstChineseAlbumTitlePreview == nil || j.FirstChineseAlbumTitlePreview.Imported == nil {
		j.FirstChineseAlbumTitlePreview = nil
	}
	j.FirstChineseAlbumTitleRequest = nil
}

func (j Job) firstChineseAlbumTitleEligible(imported bool) error {
	if !j.CanPrepareInitial() || (!imported && j.RecordingAlbumTitleChoice() == nil && j.ITunesAlbumReview() == nil) {
		return errors.New("conversion requires a separately reviewed album title")
	}
	if j.Classical != nil || j.DraftClassical != nil {
		return errors.New("classical mapping requires separate review before album title conversion")
	}
	if _, ok := j.Draft["ALBUM"]; ok {
		return errors.New("remove the manual album title draft before conversion")
	}
	if j.DraftRelease != nil && slices.Contains(j.DraftRelease.Keys, "ALBUM") {
		return errors.New("release selection conflicts with album title conversion")
	}
	for k := range j.Proposed.Tags {
		if normalized(k) == "ALBUM" && k != "ALBUM" {
			return errors.New("album title aliases require separate review")
		}
	}
	for k := range j.Proposed.Designated {
		if normalized(k) == "ALBUM" {
			return errors.New("album title designation requires separate review")
		}
	}
	for k := range j.Proposed.Verified {
		if normalized(k) == "ALBUM" {
			return errors.New("album title identifier decision requires separate review")
		}
	}
	if imported {
		if j.RecordingAlbumTitleChoice() != nil || j.ITunesAlbumReview() != nil {
			return errors.New("a reviewed provider album title takes precedence over the imported title")
		}
		values := j.Proposed.Tags["ALBUM"]
		if len(values) != 1 || !text(values[0]) || values[0] != strings.TrimSpace(values[0]) || strings.ContainsAny(values[0], "\r\n") {
			return errors.New("conversion requires exactly one valid imported ALBUM value")
		}
		return nil
	}
	if r := j.ITunesAlbumReview(); r != nil && r.Provider == "iTunes" {
		if r.Value != r.Title || r.Conversion != "" {
			return errors.New("the independently reviewed iTunes album title must win the saved order")
		}
	} else if j.RecordingAlbumTitleChoice() == nil || (r != nil && r.Provider != "MusicBrainz" && !(r.Provider == "manual" && j.FirstChineseAlbumTitle != nil && j.FirstChineseAlbumTitle.ITunes == nil)) {
		return errors.New("the saved order must select a separately reviewed album title")
	}
	return j.checkConditionalAlbumTitle(j.Shown)
}

func (d *FirstChineseAlbumTitle) matchesOriginal(j Job) bool {
	if d.Imported != nil {
		return d.ITunes == nil && reflect.DeepEqual(d.Choice, AlbumTitleChoice{}) && d.Imported.check(j, d.Preview) == nil
	}
	if d.ITunes != nil {
		return reflect.DeepEqual(d.Choice, AlbumTitleChoice{}) && j.ITunesAlbumReview() != nil && reflect.DeepEqual(d.ITunes, j.ITunesAlbumReview()) && d.ITunes.Provider == "iTunes" && d.ITunes.Value == d.ITunes.Title && d.Preview.Original == d.ITunes.Title
	}
	return j.RecordingAlbumTitleChoice() != nil && reflect.DeepEqual(&d.Choice, j.RecordingAlbumTitleChoice()) && d.Preview.Original == d.Choice.Title && (j.ITunesAlbumReview() == nil || j.ITunesAlbumReview().Provider != "iTunes")
}

// checkFirstAlbumITunes revalidates the independent edition and saved order.
// Call with the store lock held.
func (s *Store) checkFirstAlbumITunes(j Job) error {
	r := j.ITunesAlbumReview()
	if r == nil || r.Provider != "iTunes" {
		return nil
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
		return errors.New("separately reviewed iTunes digital edition is required")
	}
	return j.checkITunesAlbumReview(s.settings.Priority, e)
}

func (s *Store) PreviewFirstChineseAlbumTitle(ctx context.Context, id int64, rev int, evidence string, chinese bool) error {
	return s.previewFirstChineseAlbumTitle(ctx, id, rev, evidence, chinese, nil, true)
}

// PreviewImportedChineseAlbumTitle records two independent reviews for the
// exact imported value. Conversion consent remains a separate later action.
func (s *Store) PreviewImportedChineseAlbumTitle(ctx context.Context, id int64, rev int, titleNote, nonMixedNote string, titleConsent, nonMixedConsent bool, evidence string, chinese bool) error {
	return s.previewFirstChineseAlbumTitle(ctx, id, rev, evidence, chinese, &ImportedAlbumTitle{Note: titleNote, NonMixedNote: nonMixedNote}, titleConsent && nonMixedConsent)
}

func (s *Store) previewFirstChineseAlbumTitle(ctx context.Context, id int64, rev int, evidence string, chinese bool, imported *ImportedAlbumTitle, importedConsents bool) (result error) {
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.FirstChineseAlbumTitleRequest == nil || j.FirstChineseAlbumTitleRequest.InputRevision != rev || j.FirstChineseAlbumTitleRequest.Revision != j.Revision) {
		err = errors.New("review changed; reload before previewing conversion")
	}
	if err == nil && j.FirstChineseAlbumTitle != nil {
		err = errors.New("discard the saved conversion before previewing again")
	}
	// A valid replacement request retires separately consented imported
	// evidence even when the requested provider is no longer eligible.
	if err == nil && j.FirstChineseAlbumTitlePreview != nil && j.FirstChineseAlbumTitlePreview.Imported != nil {
		eligibility := j.firstChineseAlbumTitleEligible(imported != nil)
		if eligibility != nil && j.CanPrepareInitial() {
			if e := j.retainUnapprovedImportedAlbumTitle(j.FirstChineseAlbumTitlePreview); e != nil {
				err = errors.Join(eligibility, e)
			} else {
				j.FirstChineseAlbumTitlePreview = nil
				j.FirstChineseAlbumTitleRequest = nil
				if e := checkRecordingObservationSize(j); e == nil {
					e = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
					if e != nil {
						err = errors.Join(eligibility, e)
					} else {
						err = eligibility
					}
				} else {
					err = errors.Join(eligibility, e)
				}
			}
		}
	}
	if err == nil {
		err = j.firstChineseAlbumTitleEligible(imported != nil)
	}
	if err == nil {
		err = s.checkFirstAlbumITunes(j)
	}
	if err == nil {
		err = s.checkTrackArtistClassical(j)
	}
	if err == nil && imported != nil {
		needed := 1 // A new imported review must have a future retirement slot.
		if j.FirstChineseAlbumTitlePreview != nil && j.FirstChineseAlbumTitlePreview.Imported != nil {
			needed++
		}
		if len(j.HistoricalAlbumTitles)+needed > maxChineseTitleHistory {
			err = errImportedAlbumHistoryFull
		}
	}
	if err == nil && imported != nil {
		imported.Source, imported.SourceHash, imported.Title = j.Source, j.SourceHash, j.Proposed.Tags["ALBUM"][0]
		imported.IdentityReference = importedAlbumIdentityReference(j)
		imported.ReviewRevision = rev
		imported.Order = slices.Clone(s.settings.Priority)
		epoch := s.settings.PriorityEpoch
		imported.PriorityEpoch = &epoch
		imported.TitleAt, imported.NonMixedAt = time.Now().UTC(), time.Now().UTC()
		imported.Seal = imported.reference()
	}
	if err == nil {
		err = j.retainUnapprovedImportedAlbumTitle(j.FirstChineseAlbumTitlePreview)
	}
	if err == nil {
		j.FirstChineseAlbumTitlePreview = nil
		j.FirstChineseAlbumTitleRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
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
		current, e := s.get(id)
		if e == nil && current.Revision == reserved && current.FirstChineseAlbumTitleRequest != nil && current.FirstChineseAlbumTitleRequest.Revision == reserved {
			current.FirstChineseAlbumTitleRequest = nil
			e = checkRecordingObservationSize(current)
			if e == nil {
				e = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
			}
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", e))
		}
	}()
	evidence = strings.TrimSpace(evidence)
	if imported != nil && (!importedConsents || originalRecordingTitleNote(imported.Note) != nil || originalRecordingTitleNote(imported.NonMixedNote) != nil || imported.Note == imported.NonMixedNote || evidence == imported.Note || evidence == imported.NonMixedNote) {
		return errors.New("independent original-title, non-mixed-release and language evidence and separate consents are required")
	}
	if strings.ContainsRune(evidence, 0) {
		return errors.New("language evidence cannot contain a null character")
	}
	if !chinese || !utf8.ValidString(evidence) || evidence == "" || len(evidence) > 2000 {
		return errors.New("identify this exact album title as Chinese and provide written language evidence")
	}
	var original string
	if imported != nil {
		original = imported.Title
	} else if r := j.ITunesAlbumReview(); r != nil && r.Provider == "iTunes" {
		original = r.Title
	} else {
		original = j.RecordingAlbumTitleChoice().Title
	}
	a, err := j.prospectiveRecordingIdentity(artistMetadata(j, j.Shown))
	if err != nil {
		return err
	}
	if err = s.checkArtistSource(j, a); err != nil {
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
	converted, err := convertChineseTitle(ctx, original)
	if err != nil {
		return err
	}
	after, packagesAfter, versionAfter, err := conversionIdentity(ctx)
	if err != nil || before != after || packages != packagesAfter || version != versionAfter {
		return errors.New("converter components changed during conversion; preview again")
	}
	if original == converted {
		return errors.New("conversion did not change the album title")
	}
	if err = validateTags(map[string][]string{"ALBUM": {converted}}); err != nil {
		return fmt.Errorf("converted album title is invalid: %w", err)
	}
	if converted != strings.TrimSpace(converted) {
		return errors.New("converted album title is padded")
	}
	p := ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: original, Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}
	return s.saveFirstChineseAlbumTitlePreview(j, reserved, p, imported)
}

func (s *Store) saveFirstChineseAlbumTitlePreview(j Job, reserved int, p ChineseTitlePreview, imported *ImportedAlbumTitle) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(j.ID)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.FirstChineseAlbumTitleRequest == nil || current.FirstChineseAlbumTitleRequest.Revision != reserved || current.FirstChineseAlbumTitle != nil || !reflect.DeepEqual(current.RecordingSearch, j.RecordingSearch) || current.Source != j.Source || current.SourceHash != j.SourceHash {
		return errors.New("review changed during conversion; preview again")
	}
	if err = current.firstChineseAlbumTitleEligible(imported != nil); err != nil {
		return err
	}
	if imported != nil {
		if err = s.checkImportedAlbumTitle(current, imported, p); err != nil {
			return err
		}
	}
	if err = s.checkFirstAlbumITunes(current); err != nil {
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
	current.FirstChineseAlbumTitleRequest = nil
	decision := &FirstChineseAlbumTitle{Preview: p, Imported: imported}
	if imported != nil {
		// The imported evidence is already bound to this exact preview.
	} else if r := j.ITunesAlbumReview(); r != nil && r.Provider == "iTunes" {
		copy := *r
		copy.Order = slices.Clone(r.Order)
		decision.ITunes = &copy
	} else {
		decision.Choice = *j.RecordingAlbumTitleChoice()
	}
	current.FirstChineseAlbumTitlePreview = decision
	if err = checkRecordingObservationSize(current); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
}

func (s *Store) SaveFirstChineseAlbumTitle(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm the exact conversion separately")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	d := j.FirstChineseAlbumTitlePreview
	if j.Revision != rev || d == nil || d.Preview.Revision != rev || j.FirstChineseAlbumTitle != nil {
		return errors.New("conversion preview changed; preview again")
	}
	if err = j.firstChineseAlbumTitleEligible(d.Imported != nil); err != nil {
		return err
	}
	if err = s.checkFirstAlbumITunes(j); err != nil {
		return err
	}
	if d.Imported != nil {
		if err = s.checkImportedAlbumTitle(j, d.Imported, d.Preview); err != nil {
			return err
		}
	}
	if !d.matchesOriginal(j) || d.Preview.Source != j.Source || d.Preview.SourceHash != j.SourceHash {
		return errors.New("album title evidence changed; preview again")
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
	j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview = &copy, nil
	j.decision = "Chinese album title conversion consent saved unapproved with independent language evidence and the original title."
	if err = checkRecordingObservationSize(j); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
}

func (s *Store) DiscardFirstChineseAlbumTitle(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm discarding the unapproved conversion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanPrepareInitial() || (j.FirstChineseAlbumTitle == nil && j.FirstChineseAlbumTitlePreview == nil) {
		return errors.New("conversion review changed; reload")
	}
	if err = j.retainUnapprovedImportedAlbumTitles(); err != nil {
		return err
	}
	j.FirstChineseAlbumTitle, j.FirstChineseAlbumTitlePreview = nil, nil
	j.decision = "Unapproved album title conversion discarded; original title evidence retained."
	return s.save(&j)
}

func (j Job) checkFirstChineseAlbumTitle(m Metadata) error {
	d := j.FirstChineseAlbumTitle
	if d == nil {
		return nil
	}
	p := d.Preview
	if err := j.firstChineseAlbumTitleEligible(d.Imported != nil); err != nil {
		return err
	}
	if !d.matchesOriginal(j) || d.AcceptedAt.IsZero() || p.At.IsZero() || p.Source != j.Source || p.SourceHash != j.SourceHash || p.Converted == p.Original || strings.TrimSpace(p.LanguageEvidence) == "" || len(p.LanguageEvidence) > 2000 || !utf8.ValidString(p.LanguageEvidence) {
		return errors.New("saved album title conversion or original evidence changed; discard and review again")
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
	if err := validateTags(map[string][]string{"ALBUM": {p.Converted}}); err != nil {
		return err
	}
	if d.Imported != nil {
		for k := range m.Designated {
			if normalized(k) == "ALBUM" {
				return errors.New("album designation conflicts with conversion")
			}
		}
		for k := range m.Verified {
			if normalized(k) == "ALBUM" {
				return errors.New("album identifier decision conflicts with conversion")
			}
		}
	}
	if !slices.Equal(m.Tags["ALBUM"], []string{p.Converted}) || p.Converted != strings.TrimSpace(p.Converted) {
		return errors.New("saved album title conversion or output changed; discard and review again")
	}
	return nil
}
