package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ImportedAlbumArtistCredit records the independently reviewed original credit.
// It grants neither identity nor processing authority.
type ImportedAlbumArtistCredit struct {
	Source, SourceHash, Identity                              string
	Order                                                     []string
	PriorityEpoch                                             uint64
	Revision                                                  int
	OriginalEvidence, NonMixedEvidence, ApplicabilityEvidence string
	OriginalAt, NonMixedAt, ApplicabilityAt                   time.Time
}

type importedAlbumArtistWireError struct{}

func (*importedAlbumArtistWireError) Error() string {
	return "unsupported imported album artist evidence"
}
func (*importedAlbumArtistWireError) Unwrap() error { return ErrEditionUnsupported }

type importedAlbumArtistInput struct {
	credit, nonMixed, applicability                      string
	creditConsent, nonMixedConsent, applicabilityConsent bool
}

func (c *ImportedAlbumArtistCredit) UnmarshalJSON(raw []byte) error {
	type plain ImportedAlbumArtistCredit
	required := []string{"Source", "SourceHash", "Identity", "Order", "PriorityEpoch", "Revision", "OriginalEvidence", "NonMixedEvidence", "ApplicabilityEvidence", "OriginalAt", "NonMixedAt", "ApplicabilityAt"}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != len(required) || checkEditionRawEvidence(raw, reflect.TypeOf(plain{}), 0) != nil {
		return &importedAlbumArtistWireError{}
	}
	for _, key := range required {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return &importedAlbumArtistWireError{}
		}
	}
	var order []json.RawMessage
	if json.Unmarshal(fields["Order"], &order) != nil || len(order) == 0 {
		return &importedAlbumArtistWireError{}
	}
	for _, item := range order {
		if bytes.Equal(bytes.TrimSpace(item), []byte("null")) {
			return &importedAlbumArtistWireError{}
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode((*plain)(c)) != nil {
		return &importedAlbumArtistWireError{}
	}
	return nil
}

func (j Job) checkImportedAlbumArtistValues() error {
	values, ok := j.Proposed.Tags["ALBUMARTIST"]
	if !ok || len(values) == 0 {
		return errors.New("imported album artist credit is missing")
	}
	if err := validateTags(map[string][]string{"ALBUMARTIST": values}); err != nil {
		return err
	}
	for i, value := range values {
		if value == "" || value != strings.TrimSpace(value) || strings.ContainsAny(value, "\r\n") || slices.Contains(values[:i], value) {
			return errors.New("imported album artist credit has ambiguous values")
		}
	}
	return nil
}

func (d *FirstChineseAlbumArtist) validImported(j Job) bool {
	c := d.Imported
	if c == nil || j.checkImportedAlbumArtistValues() != nil || c.Source != j.Source || c.SourceHash != j.SourceHash || c.Revision < 1 || len(c.Order) == 0 || c.OriginalAt.IsZero() || c.NonMixedAt.IsZero() || c.ApplicabilityAt.IsZero() || !independentAlbumArtistNotes(c.OriginalEvidence, c.NonMixedEvidence, c.ApplicabilityEvidence) {
		return false
	}
	if slices.Contains([]string{strings.TrimSpace(c.OriginalEvidence), strings.TrimSpace(c.NonMixedEvidence), strings.TrimSpace(c.ApplicabilityEvidence)}, strings.TrimSpace(d.Preview.LanguageEvidence)) {
		return false
	}
	a, err := j.prospectiveRecordingIdentity(artistMetadata(j, j.Shown))
	if err != nil {
		return false
	}
	identity := ""
	if a != nil {
		identity = a.Reference()
	}
	return identity == c.Identity
}

// Reserve space for retirement while the decision is actionable.
func reserveImportedAlbumArtist(j Job, d *FirstChineseAlbumArtist) error {
	if d == nil || d.Imported == nil {
		return nil
	}
	if len(j.HistoricalAlbumArtists) >= maxChineseTitleHistory {
		return errors.New("album artist evidence history is full; no conversion preview was saved")
	}
	j.HistoricalAlbumArtists = append(slices.Clone(j.HistoricalAlbumArtists), HistoricalAlbumArtistDecision{Conversion: d})
	return checkTrackCreditSize(j)
}

func sameImportedAlbumArtist(a, b *FirstChineseAlbumArtist) bool {
	return a != nil && b != nil && a.Imported != nil && b.Imported != nil && (b.AcceptedAt.IsZero() || reflect.DeepEqual(a.AcceptedAt, b.AcceptedAt)) && reflect.DeepEqual(a.Imported, b.Imported) && reflect.DeepEqual(a.Preview, b.Preview)
}

func hasImportedAlbumArtist(j Job, d *FirstChineseAlbumArtist) bool {
	for _, x := range []*FirstChineseAlbumArtist{j.FirstChineseAlbumArtist, j.FirstChineseAlbumArtistPreview, j.AcceptedChineseAlbumArtist} {
		if sameImportedAlbumArtist(x, d) {
			return true
		}
	}
	for _, h := range j.HistoricalAlbumArtists {
		if sameImportedAlbumArtist(h.Conversion, d) {
			return true
		}
	}
	if j.LinkPrior != nil {
		r := j.LinkPrior.Review
		for _, x := range []*FirstChineseAlbumArtist{r.FirstChineseAlbumArtist, r.FirstChineseAlbumArtistPreview} {
			if sameImportedAlbumArtist(x, d) {
				return true
			}
		}
		for _, h := range r.HistoricalAlbumArtists {
			if sameImportedAlbumArtist(h.Conversion, d) {
				return true
			}
		}
	}
	return false
}

// Protect consent before jobForSave invalidates a preview. All changes and the
// corresponding history event commit together, or the save fails.
func guardImportedAlbumArtistSaves(tx holdQuery, jobs ...*Job) error {
	for _, j := range jobs {
		if j.ID == 0 {
			continue
		}
		var raw string
		if err := tx.QueryRow("SELECT body FROM jobs WHERE id=?", j.ID).Scan(&raw); err != nil {
			return err
		}
		if !hasInspectionNative([]byte(raw), importedAlbumArtistPaths()) && !jobHasImportedAlbumArtist(*j) {
			continue
		}
		if err := checkInspectionJobWire([]byte(raw)); err != nil {
			return err
		}
		var old Job
		if err := unmarshalJob([]byte(raw), &old); err != nil {
			return err
		}
		projected := jobForSave(*j)
		var prior []*FirstChineseAlbumArtist
		prior = append(prior, old.FirstChineseAlbumArtist, old.FirstChineseAlbumArtistPreview, old.AcceptedChineseAlbumArtist)
		for _, h := range old.HistoricalAlbumArtists {
			prior = append(prior, h.Conversion)
		}
		if old.LinkPrior != nil {
			r := old.LinkPrior.Review
			prior = append(prior, r.FirstChineseAlbumArtist, r.FirstChineseAlbumArtistPreview)
			for _, h := range r.HistoricalAlbumArtists {
				prior = append(prior, h.Conversion)
			}
		}
		for _, d := range prior {
			if d == nil || d.Imported == nil || hasImportedAlbumArtist(projected, d) {
				continue
			}
			// A cancelled link restores the incoming review and the target in the
			// same transaction. Target-only evidence remains on the target.
			if old.LinkPrior != nil && j.LinkPrior == nil && old.Replaces == old.LinkPrior.Target && j.Replaces == 0 {
				r := old.LinkPrior.Review
				incoming := reflect.DeepEqual(r.FirstChineseAlbumArtist, d) || reflect.DeepEqual(r.FirstChineseAlbumArtistPreview, d)
				for _, h := range r.HistoricalAlbumArtists {
					incoming = incoming || reflect.DeepEqual(h.Conversion, d)
				}
				if !incoming {
					for _, target := range jobs {
						if target.ID != old.LinkPrior.Target || target.State != "published" || target.ReplacedBy != 0 {
							continue
						}
						var targetRaw string
						if err := tx.QueryRow("SELECT body FROM jobs WHERE id=?", target.ID).Scan(&targetRaw); err != nil {
							return err
						}
						var before Job
						if err := unmarshalJob([]byte(targetRaw), &before); err != nil {
							return err
						}
						if before.ReplacedBy != old.ID {
							continue
						}
						retained := reflect.DeepEqual(before.AcceptedChineseAlbumArtist, d) && reflect.DeepEqual(target.AcceptedChineseAlbumArtist, d)
						for _, h := range before.HistoricalAlbumArtists {
							if reflect.DeepEqual(h.Conversion, d) && slices.ContainsFunc(target.HistoricalAlbumArtists, func(after HistoricalAlbumArtistDecision) bool { return reflect.DeepEqual(after, h) }) {
								retained = true
							}
						}
						if retained {
							d = nil
							break
						}
					}
					if d == nil {
						continue
					}
				}
			}
			if len(j.HistoricalAlbumArtists) >= maxChineseTitleHistory {
				return errors.Join(ErrEditionRecipientCapacity, errors.New("album artist evidence history is full; no changes saved"))
			}
			j.HistoricalAlbumArtists = append(slices.Clone(j.HistoricalAlbumArtists), HistoricalAlbumArtistDecision{Conversion: d})
			projected = jobForSave(*j)
		}
		for _, d := range []*FirstChineseAlbumArtist{projected.FirstChineseAlbumArtist, projected.FirstChineseAlbumArtistPreview} {
			if err := reserveImportedAlbumArtist(projected, d); err != nil {
				return errors.Join(ErrEditionRecipientCapacity, err)
			}
		}
		if err := checkTrackCreditSize(projected); err != nil {
			return errors.Join(ErrEditionRecipientCapacity, err)
		}
	}
	return nil
}

func checkImportedAlbumArtistDecision(raw []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrEditionUnsupported
	}
	// Classify only the imported credit itself. The held-record check still
	// independently validates every other field and duplicate.
	if value, ok := fields["Imported"]; ok {
		var credit ImportedAlbumArtistCredit
		if json.Unmarshal(value, &credit) != nil {
			return &importedAlbumArtistWireError{}
		}
	}
	if checkEditionRawEvidence(raw, reflect.TypeOf(FirstChineseAlbumArtist{}), 0) != nil {
		return ErrEditionUnsupported
	}
	for name, value := range fields {
		if strings.EqualFold(name, "Imported") {
			if name != "Imported" || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return ErrEditionUnsupported
			}
			if len(fields) != 4 || fields["Preview"] == nil || fields["Choice"] == nil || fields["AcceptedAt"] == nil || bytes.Equal(bytes.TrimSpace(fields["Choice"]), []byte("null")) || bytes.Equal(bytes.TrimSpace(fields["AcceptedAt"]), []byte("null")) {
				return ErrEditionUnsupported
			}
			var preview map[string]json.RawMessage
			if json.Unmarshal(fields["Preview"], &preview) != nil {
				return ErrEditionUnsupported
			}
			keys := []string{"Revision", "Source", "SourceHash", "Original", "Converted", "LanguageEvidence", "ExecutableSHA256", "ConfigSHA256", "PhraseSHA256", "CharacterSHA256", "LibrarySHA256", "MarisaSHA256", "PackageVersions", "ReportedVersion", "At", "Index", "Originals"}
			if len(preview) != len(keys) {
				return ErrEditionUnsupported
			}
			for _, key := range keys {
				if v, ok := preview[key]; !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
					return ErrEditionUnsupported
				}
			}
			var originals []json.RawMessage
			if json.Unmarshal(preview["Originals"], &originals) != nil || len(originals) == 0 {
				return ErrEditionUnsupported
			}
			for _, item := range originals {
				if bytes.Equal(bytes.TrimSpace(item), []byte("null")) {
					return ErrEditionUnsupported
				}
			}
		}
	}
	return nil
}

func importedAlbumArtistPaths() [][]string {
	return [][]string{
		{"FirstChineseAlbumArtist", "Imported"}, {"FirstChineseAlbumArtistPreview", "Imported"}, {"AcceptedChineseAlbumArtist", "Imported"},
		{"HistoricalAlbumArtists", "Conversion", "Imported"},
		{"LinkPrior", "Review", "FirstChineseAlbumArtist", "Imported"}, {"LinkPrior", "Review", "FirstChineseAlbumArtistPreview", "Imported"},
		{"LinkPrior", "Review", "HistoricalAlbumArtists", "Conversion", "Imported"},
	}
}

func jobHasImportedAlbumArtist(j Job) bool {
	b, err := json.Marshal(j)
	return err != nil || hasInspectionNative(b, importedAlbumArtistPaths())
}

// Record the separate reviews before calling the converter. A failed converter
// leaves this record in history, without granting any field authority.
func (s *Store) recordImportedAlbumArtistAttempt(before Job, reserved, index int, originals []string, language string, credit *ImportedAlbumArtistCredit) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, err := s.get(before.ID)
	if err != nil {
		return reserved, err
	}
	if current.Revision != reserved || current.FirstChineseAlbumArtistRequest == nil || current.FirstChineseAlbumArtistRequest.Revision != reserved || current.Source != before.Source || current.SourceHash != before.SourceHash || !reflect.DeepEqual(current.RecordingSearch, before.RecordingSearch) || !slices.Equal(current.Proposed.Tags["ALBUMARTIST"], originals) || !slices.Equal(s.settings.Priority, credit.Order) || s.settings.PriorityEpoch != credit.PriorityEpoch {
		return reserved, errors.New("album artist review changed; preview again")
	}
	if err = current.firstChineseAlbumArtistEligible(); err != nil {
		return reserved, err
	}
	if len(current.HistoricalAlbumArtists) >= maxChineseTitleHistory-1 {
		return reserved, errors.New("album artist evidence history has no retirement capacity")
	}
	now := time.Now().UTC()
	attempt := &FirstChineseAlbumArtist{Imported: credit, Preview: ChineseArtistPreview{ChineseTitlePreview: ChineseTitlePreview{Revision: reserved + 1, Source: before.Source, SourceHash: before.SourceHash, Original: originals[index], LanguageEvidence: language, At: now}, Index: index, Originals: slices.Clone(originals)}}
	if !attempt.validImported(current) {
		return reserved, errors.New("imported album artist evidence changed")
	}
	current.HistoricalAlbumArtists = append(slices.Clone(current.HistoricalAlbumArtists), HistoricalAlbumArtistDecision{Conversion: attempt})
	current.FirstChineseAlbumArtistRequest.Revision = reserved + 1
	current.decision = "Imported album artist original credit, release language and non-classical applicability reviewed; conversion and processing remain separate."
	if err = checkTrackCreditSize(current); err != nil {
		return reserved, err
	}
	if err = s.update(func(tx *sql.Tx) error { return checkInitialReplacement(tx, &current) }, &current); err != nil {
		return reserved, err
	}
	return current.Revision, nil
}

// scrubHeldImported replaces only malformed imported credits in an in-memory
// copy. All other raw bytes, including duplicate fields, remain visible to
// the independent checks. Array items share the same remaining paths.
func scrubHeldImported(raw []byte, paths [][]string, placeholder []byte, depth int) ([]byte, bool, error) {
	if depth > 100 {
		return nil, false, ErrEditionUnsupported
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	token, err := d.Token()
	if err != nil {
		return nil, false, err
	}
	container, ok := token.(json.Delim)
	if !ok || (container != '{' && container != '[') {
		return raw, false, nil
	}
	var result []byte
	cursor := 0
	changed := false
	for d.More() {
		var next [][]string
		leaf := false
		if container == '{' {
			key, err := d.Token()
			if err != nil {
				return nil, false, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, false, ErrEditionUnsupported
			}
			for _, path := range paths {
				if len(path) != 0 && strings.EqualFold(path[0], name) {
					if len(path) == 1 {
						leaf = true
					} else {
						next = append(next, path[1:])
					}
				}
			}
		} else {
			next = paths
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, false, err
		}
		end := int(d.InputOffset())
		start := end - len(value)
		if start < cursor || end > len(raw) || !bytes.Equal(raw[start:end], value) {
			return nil, false, ErrEditionUnsupported
		}
		replacement := []byte(value)
		replaced := false
		if leaf {
			var credit ImportedAlbumArtistCredit
			if json.Unmarshal(value, &credit) != nil {
				replacement, replaced = placeholder, true
			}
		} else if len(next) != 0 {
			replacement, replaced, err = scrubHeldImported(value, next, placeholder, depth+1)
			if err != nil {
				return nil, false, err
			}
		}
		if replaced {
			result = append(result, raw[cursor:start]...)
			result = append(result, replacement...)
			cursor = end
			changed = true
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, false, err
	}
	if !changed {
		return raw, false, nil
	}
	return append(result, raw[cursor:]...), true, nil
}

// checkImportedHeldRemainder validates the rest of a held record without
// trusting malformed imported evidence or rewriting the saved bytes.
func checkImportedHeldRemainder(id int64, raw string) error {
	if !json.Valid([]byte(raw)) {
		return ErrEditionUnsupported
	}
	placeholder, err := json.Marshal(ImportedAlbumArtistCredit{Order: []string{"held"}})
	if err != nil {
		return err
	}
	clean, changed, err := scrubHeldImported([]byte(raw), importedAlbumArtistPaths(), placeholder, 0)
	if err != nil || !changed {
		return ErrEditionUnsupported
	}
	if err = checkEditionRawEvidence(clean, reflect.TypeOf(Job{}), 0); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(clean, &fields) != nil || fields["ID"] == nil || fields["Pending"] == nil {
		return ErrEditionUnsupported
	}
	strict := json.NewDecoder(bytes.NewReader(clean))
	strict.DisallowUnknownFields()
	var j Job
	if err = strict.Decode(&j); err != nil || j.ID != id {
		return ErrEditionUnsupported
	}
	return checkInspectionJobWire(clean)
}

func (s *Store) checkImportedAlbumArtistRaw(id int64) error {
	var raw string
	if err := s.db.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&raw); err != nil {
		return err
	}
	if len(raw) > MaxInitialRecordBytes || !validJSONUnicode([]byte(raw)) || checkEditionRawEvidence([]byte(raw), reflect.TypeOf(Job{}), 0) != nil {
		return ErrEditionUnsupported
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(new(Job)) != nil {
		return ErrEditionUnsupported
	}
	return nil
}
