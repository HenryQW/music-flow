package flow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// ImportedArtistCredit records a separate review of an imported ordered credit.
type ImportedArtistCredit struct {
	Source, SourceHash, Evidence string
	Revision                     int
	ConsentAt                    time.Time
}

// FirstChineseArtist preserves the entire independently reviewed artist decision.
type FirstChineseArtist struct {
	Preview        ChineseArtistPreview
	Resolution     ArtistResolution
	ImportedCredit *ImportedArtistCredit `json:",omitempty"`
	AcceptedAt     time.Time
}

func (j Job) firstChineseArtistEligible(order []string) error {
	if !j.CanPrepareInitial() || j.DraftArtistResolution == nil || j.DraftClassical != nil || j.DraftClassification != nil {
		return errors.New("conversion requires a first review with a winning independently reviewed artist credit and no competing classification")
	}
	switch j.DraftArtistResolution.Provider {
	case "imported":
		values := j.Proposed.Tags["ARTIST"]
		if !slices.Equal(j.DraftArtistResolution.Values, values) || len(values) == 0 {
			return errors.New("imported artist values changed")
		}
		for i, value := range values {
			if !utf8.ValidString(value) || strings.TrimSpace(value) != value || value == "" || strings.ContainsAny(value, "\r\n") || slices.Contains(values[:i], value) {
				return errors.New("imported artist values are ambiguous or unsupported")
			}
		}
	case "MusicBrainz":
		if j.TrackArtistChoice() == nil || !slices.Equal(j.DraftArtistResolution.Values, j.TrackArtistChoice().Values) {
			return errors.New("winning MusicBrainz artist credit changed")
		}
	case "iTunes":
		c := j.DraftITunesArtist
		if c == nil || c.Source != j.Source || !slices.Equal(j.DraftArtistResolution.Values, []string{c.Selection.Artist}) {
			return errors.New("winning iTunes artist credit changed")
		}
	default:
		return errors.New("the saved artist order must select a separately reviewed artist credit")
	}
	if _, ok := j.Draft["ARTIST"]; ok {
		return errors.New("remove the manual artist draft before conversion")
	}
	if j.DraftRelease != nil && slices.Contains(j.DraftRelease.Keys, "ARTIST") {
		return errors.New("release artist selection conflicts with conversion")
	}
	for k := range j.Proposed.Tags {
		if normalized(k) == "ARTIST" && k != "ARTIST" {
			return errors.New("artist aliases require separate review")
		}
	}
	for k := range j.Proposed.Designated {
		if normalized(k) == "ARTIST" {
			return errors.New("artist designation requires separate review")
		}
	}
	for k := range j.Proposed.Verified {
		if normalized(k) == "ARTIST" {
			return errors.New("artist identifier decision requires separate review")
		}
	}
	// Check the original values, even when a converted proposal is displayed.
	m := artistMetadata(j, j.Shown)
	m.Tags["ARTIST"] = slices.Clone(j.DraftArtistResolution.Values)
	return j.checkArtistResolution(order, m)
}

func (d *FirstChineseArtist) matchesOriginal(j Job) bool {
	p := d.Preview
	return j.DraftArtistResolution != nil && reflect.DeepEqual(&d.Resolution, j.DraftArtistResolution) && (d.Resolution.Provider == "MusicBrainz" || d.Resolution.Provider == "iTunes" || d.Resolution.Provider == "imported" && d.validImportedCredit(j)) && slices.Equal(p.Originals, d.Resolution.Values) && p.Index >= 0 && p.Index < len(p.Originals) && p.Original == p.Originals[p.Index]
}

func (d *FirstChineseArtist) validImportedCredit(j Job) bool {
	c := d.ImportedCredit
	return c != nil && c.Source == j.Source && c.SourceHash == j.SourceHash && c.Revision > 0 && c.Revision < d.Preview.Revision && !c.ConsentAt.IsZero() && utf8.ValidString(c.Evidence) && strings.TrimSpace(c.Evidence) != "" && len(c.Evidence) <= 2000 && !strings.ContainsRune(c.Evidence, 0)
}

// PreviewFirstChineseArtist retains the existing provider-only entry point.
func (s *Store) PreviewFirstChineseArtist(ctx context.Context, id int64, rev, index int, evidence string, chinese bool) error {
	return s.previewFirstChineseArtist(ctx, id, rev, index, evidence, chinese, "", false)
}

// PreviewImportedFirstChineseArtist requires a separate review of the imported credit.
func (s *Store) PreviewImportedFirstChineseArtist(ctx context.Context, id int64, rev, index int, evidence string, chinese bool, credit string, consent bool) error {
	return s.previewFirstChineseArtist(ctx, id, rev, index, evidence, chinese, credit, consent)
}

func (s *Store) previewFirstChineseArtist(ctx context.Context, id int64, rev, index int, evidence string, chinese bool, credit string, consent bool) (result error) {
	s.mu.Lock()
	j, err := s.get(id)
	if err == nil && j.Revision != rev && (j.FirstChineseArtistRequest == nil || j.FirstChineseArtistRequest.InputRevision != rev || j.FirstChineseArtistRequest.Revision != j.Revision) {
		err = errors.New("review changed; reload before previewing conversion")
	}
	if err == nil && j.FirstChineseArtist != nil {
		err = errors.New("discard the saved conversion before previewing again")
	}
	if err == nil {
		err = j.firstChineseArtistEligible(s.settings.Priority)
	}
	if err == nil && j.DraftArtistResolution.Provider == "imported" {
		err = s.checkImportedArtistRaw(j.ID)
	}
	if err == nil {
		err = s.checkTrackArtistClassical(j)
	}
	if err == nil && j.FirstChineseArtistPreview != nil && j.FirstChineseArtistPreview.ImportedCredit != nil {
		err = j.retireImportedArtists()
	}
	if err == nil {
		j.FirstChineseArtistPreview = nil
		j.FirstChineseArtistRequest = &ChineseTitleRequest{Revision: j.Revision + 1, InputRevision: rev}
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
		if e == nil && current.Revision == reserved && current.FirstChineseArtistRequest != nil && current.FirstChineseArtistRequest.Revision == reserved {
			current.FirstChineseArtistRequest = nil
			e = checkTrackCreditSize(current)
			if e == nil {
				e = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
			}
		}
		if e != nil {
			result = errors.Join(result, fmt.Errorf("cannot clear conversion request: %w", e))
		}
	}()
	if j.DraftArtistResolution.Provider == "imported" {
		if !consent || !utf8.ValidString(credit) || strings.TrimSpace(credit) == "" || len(credit) > 2000 || strings.ContainsRune(credit, 0) {
			return errors.New("provide independent written original or performance-credit evidence and confirm the imported credit separately")
		}
	} else {
		if credit != "" || consent {
			return errors.New("imported credit evidence applies only to imported credits")
		}
		evidence = strings.TrimSpace(evidence)
	}
	if !chinese || !utf8.ValidString(evidence) || strings.TrimSpace(evidence) == "" || len(evidence) > 2000 || strings.ContainsRune(evidence, 0) {
		return errors.New("identify the selected artist as Chinese and provide written language evidence")
	}
	originals := slices.Clone(j.DraftArtistResolution.Values)
	if index < 0 || index >= len(originals) {
		return errors.New("select an existing artist value")
	}
	if len(j.ChineseArtistHistory) >= maxChineseTitleHistory {
		return errors.New("artist conversion history is full")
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
	if converted != strings.TrimSpace(converted) || slices.Contains(values[:index], converted) || slices.Contains(values[index+1:], converted) {
		return errors.New("converted artist is padded or conflicts with another credit")
	}
	p := ChineseArtistPreview{ChineseTitlePreview: ChineseTitlePreview{Source: j.Source, SourceHash: j.SourceHash, Original: originals[index], Converted: converted, LanguageEvidence: evidence, ExecutableSHA256: before[0], ConfigSHA256: before[1], PhraseSHA256: before[2], CharacterSHA256: before[3], LibrarySHA256: before[4], MarisaSHA256: before[5], PackageVersions: packages, ReportedVersion: version, At: time.Now().UTC()}, Index: index, Originals: originals}
	var imported *ImportedArtistCredit
	if j.DraftArtistResolution.Provider == "imported" {
		imported = &ImportedArtistCredit{Source: j.Source, SourceHash: j.SourceHash, Evidence: credit, Revision: rev, ConsentAt: time.Now().UTC()}
	}
	return s.saveFirstChineseArtistPreview(j, reserved, p, imported)
}

func (s *Store) saveFirstChineseArtistPreview(j Job, reserved int, p ChineseArtistPreview, imported *ImportedArtistCredit) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(j.ID)
	if err != nil {
		return err
	}
	if current.Revision != reserved || current.FirstChineseArtistRequest == nil || current.FirstChineseArtistRequest.Revision != reserved || current.FirstChineseArtist != nil || !reflect.DeepEqual(current.DraftArtistResolution, j.DraftArtistResolution) || !reflect.DeepEqual(current.RecordingSearch, j.RecordingSearch) || current.Source != j.Source || current.SourceHash != j.SourceHash {
		return errors.New("review changed during conversion; preview again")
	}
	if err = current.firstChineseArtistEligible(s.settings.Priority); err != nil {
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
	current.FirstChineseArtistRequest = nil
	current.FirstChineseArtistPreview = &FirstChineseArtist{Preview: p, Resolution: *j.DraftArtistResolution, ImportedCredit: imported}
	if err = checkTrackCreditSize(current); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current)
}

func (s *Store) SaveFirstChineseArtist(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm the exact conversion separately")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	d := j.FirstChineseArtistPreview
	if j.Revision != rev || d == nil || d.Preview.Revision != rev || j.FirstChineseArtist != nil {
		return errors.New("conversion preview changed; preview again")
	}
	if err = j.firstChineseArtistEligible(s.settings.Priority); err != nil {
		return err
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
	if len(j.ChineseArtistHistory) >= maxChineseTitleHistory {
		return errors.New("artist conversion history is full")
	}
	copy := *d
	copy.AcceptedAt = time.Now().UTC()
	j.FirstChineseArtist, j.FirstChineseArtistPreview = &copy, nil
	j.decision = "Chinese artist conversion consent saved unapproved with independent language evidence and the original artist decision."
	if err = checkTrackCreditSize(j); err != nil {
		return err
	}
	return s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &j) }, &j)
}

func (s *Store) DiscardFirstChineseArtist(id int64, rev int, consent bool) error {
	if !consent {
		return errors.New("confirm discarding the unapproved conversion")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, err := s.get(id)
	if err != nil {
		return err
	}
	if j.Revision != rev || !j.CanPrepareInitial() || (j.FirstChineseArtist == nil && j.FirstChineseArtistPreview == nil) {
		return errors.New("conversion review changed; reload")
	}
	if err := j.retireImportedArtists(); err != nil {
		return err
	}
	j.FirstChineseArtist, j.FirstChineseArtistPreview = nil, nil
	j.decision = "Unapproved artist conversion discarded; original artist evidence retained."
	return s.save(&j)
}

func (j Job) checkFirstChineseArtist(order []string, m Metadata) error {
	d := j.FirstChineseArtist
	if d == nil {
		return nil
	}
	p := d.Preview
	if err := j.firstChineseArtistEligible(order); err != nil {
		return err
	}
	if !d.matchesOriginal(j) || d.AcceptedAt.IsZero() || p.At.IsZero() || p.Source != j.Source || p.SourceHash != j.SourceHash || p.Converted == p.Original || strings.TrimSpace(p.LanguageEvidence) == "" || len(p.LanguageEvidence) > 2000 || !utf8.ValidString(p.LanguageEvidence) || len(j.ChineseArtistHistory) >= maxChineseTitleHistory {
		return errors.New("saved artist conversion or original evidence changed; discard and review again")
	}
	values := slices.Clone(p.Originals)
	values[p.Index] = p.Converted
	if !slices.Equal(m.Tags["ARTIST"], values) || p.Converted != strings.TrimSpace(p.Converted) || slices.Contains(values[:p.Index], p.Converted) || slices.Contains(values[p.Index+1:], p.Converted) {
		return errors.New("saved artist conversion or output changed; discard and review again")
	}
	return nil
}

// Before admitting imported authority, refuse raw data a typed save could lose.
func (s *Store) checkImportedArtistRaw(id int64) error {
	var raw string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); err != nil {
		return err
	}
	if len(raw) > MaxInitialRecordBytes || !validJSONUnicode([]byte(raw)) || checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0) != nil {
		return ErrEditionUnsupported
	}
	var wire struct {
		Proposed struct{ Tags map[string]json.RawMessage }
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	// Full strict decoding protects unrelated structured evidence too.
	var full Job
	if err := dec.Decode(&full); err != nil {
		return ErrEditionUnsupported
	}
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return ErrEditionUnsupported
	}
	var values []*string
	if err := json.Unmarshal(wire.Proposed.Tags["ARTIST"], &values); err != nil || len(values) == 0 {
		return ErrEditionUnsupported
	}
	for _, v := range values {
		if v == nil {
			return ErrEditionUnsupported
		}
	}
	return nil
}

type importedArtistEvidenceError struct{}

func (*importedArtistEvidenceError) Error() string {
	return "invalid imported artist conversion evidence"
}

// Imported decisions require every saved evidence field to be present and non-null.
func (d *FirstChineseArtist) UnmarshalJSON(raw []byte) error {
	type plain FirstChineseArtist
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return errors.New("invalid first artist decision")
	}
	imported := false
	for key, value := range fields {
		if strings.EqualFold(key, "ImportedCredit") {
			imported = true
			var c ImportedArtistCredit
			if readSavedMediumFormat(value, []string{"Source", "SourceHash", "Evidence", "Revision", "ConsentAt"}, "", &c) != nil {
				return &importedArtistEvidenceError{}
			}
		}
	}
	if !imported {
		var choice struct {
			Resolution struct{ Provider string }
		}
		if json.Unmarshal(raw, &choice) == nil && choice.Resolution.Provider == "imported" {
			return &importedArtistEvidenceError{}
		}
	}
	if imported {
		var parts struct {
			Preview    json.RawMessage
			Resolution json.RawMessage
		}
		var preview ChineseArtistPreview
		var resolution ArtistResolution
		if json.Unmarshal(raw, &parts) != nil ||
			readSavedMediumFormat(parts.Preview, []string{"Revision", "Source", "SourceHash", "Original", "Converted", "LanguageEvidence", "ExecutableSHA256", "ConfigSHA256", "PhraseSHA256", "CharacterSHA256", "LibrarySHA256", "MarisaSHA256", "PackageVersions", "ReportedVersion", "At", "Index", "Originals"}, "", &preview) != nil ||
			readSavedMediumFormat(parts.Resolution, []string{"Order", "Provider", "Values", "Outcomes"}, "", &resolution) != nil ||
			!nonNullStringArray(parts.Preview, "Originals") || !nonNullStringArray(parts.Resolution, "Order") || !nonNullStringArray(parts.Resolution, "Values") || !nonNullObjectArray(parts.Resolution, "Outcomes") {
			return &importedArtistEvidenceError{}
		}
		if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(FirstChineseArtist{}), 0) != nil || readSavedMediumFormat(raw, []string{"Preview", "Resolution", "ImportedCredit", "AcceptedAt"}, "", (*plain)(d)) != nil || !preservesImportedArtist(raw, d) {
			return &importedArtistEvidenceError{}
		}
		return nil
	}
	return json.Unmarshal(raw, (*plain)(d))
}

func preservesImportedArtist(raw []byte, decision *FirstChineseArtist) bool {
	encoded, err := json.Marshal(decision)
	if err != nil {
		return false
	}
	var before, after any
	return json.Unmarshal(raw, &before) == nil && json.Unmarshal(encoded, &after) == nil && preservesPublishedValues(before, after)
}

// Retire imported evidence without giving it authority over a new source or link.
func (j *Job) retireImportedArtists() error {
	for _, d := range []*FirstChineseArtist{j.FirstChineseArtist, j.FirstChineseArtistPreview} {
		if d == nil || d.ImportedCredit == nil {
			continue
		}
		if len(j.RetiredImportedArtists) >= maxChineseTitleHistory {
			return errors.New("imported artist evidence history is full")
		}
		j.RetiredImportedArtists = append(slices.Clone(j.RetiredImportedArtists), *d)
	}
	if len(j.RetiredImportedArtists) != 0 {
		return checkTrackCreditSize(*j)
	}
	return nil
}

func nonNullObjectArray(raw []byte, name string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	for key, value := range fields {
		if strings.EqualFold(key, name) {
			var items []json.RawMessage
			if json.Unmarshal(value, &items) != nil || items == nil {
				return false
			}
			for _, item := range items {
				var object map[string]json.RawMessage
				if json.Unmarshal(item, &object) != nil || object == nil {
					return false
				}
			}
			return true
		}
	}
	return false
}

func nonNullStringArray(raw []byte, name string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return false
	}
	for k, value := range fields {
		if strings.EqualFold(k, name) {
			var entries []*string
			if json.Unmarshal(value, &entries) != nil || entries == nil {
				return false
			}
			for _, entry := range entries {
				if entry == nil {
					return false
				}
			}
			return true
		}
	}
	return false
}
