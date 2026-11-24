package flow

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ImportedAlbumTitle records independent evidence for one imported value.
// It grants neither identity nor processing authority.
type ImportedAlbumTitle struct {
	Source, SourceHash, Title, Note, NonMixedNote string
	IdentityReference                             string
	ReviewRevision                                int
	Order                                         []string
	PriorityEpoch                                 *uint64
	TitleAt, NonMixedAt                           time.Time
	Stale                                         bool `json:",omitempty"`
	Seal                                          string
}

func (d ImportedAlbumTitle) reference() string {
	d.Seal = ""
	return recordingRelationshipHash(d)
}

func importedAlbumIdentityReference(j Job) string {
	return recordingRelationshipHash(struct {
		Recording *RecordingIdentityDraft
		Release   *Membership
	}{j.RecordingIdentityDraft(), j.Release})
}

func (d *ImportedAlbumTitle) UnmarshalJSON(raw []byte) error {
	type plain ImportedAlbumTitle
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return ErrEditionUnsupported
	}
	for _, name := range []string{"Source", "SourceHash", "Title", "Note", "NonMixedNote", "IdentityReference", "ReviewRevision", "Order", "PriorityEpoch", "TitleAt", "NonMixedAt", "Seal"} {
		if _, ok := fields[name]; !ok {
			return ErrEditionUnsupported
		}
	}
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(ImportedAlbumTitle{}), 0) != nil || checkOptionalSnapshot(raw, "Stale") != nil || readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Title", "Note", "NonMixedNote", "IdentityReference", "ReviewRevision", "Order", "PriorityEpoch", "TitleAt", "NonMixedAt", "Seal"}, "", (*plain)(d)) != nil || d.Source == "" || d.SourceHash == "" || d.Title == "" || d.IdentityReference == "" || d.ReviewRevision < 1 || len(d.Order) == 0 || d.PriorityEpoch == nil || d.TitleAt.IsZero() || d.NonMixedAt.IsZero() || originalRecordingTitleNote(d.Note) != nil || originalRecordingTitleNote(d.NonMixedNote) != nil || d.Note == d.NonMixedNote || d.Seal == "" || d.Seal != d.reference() {
		return ErrEditionUnsupported
	}
	return nil
}

func (d *ImportedAlbumTitle) check(j Job, p ChineseTitlePreview) error {
	if d.Stale || j.firstChineseAlbumTitleEligible(true) != nil || d.Source != j.Source || d.SourceHash != j.SourceHash || p.Source != d.Source || p.SourceHash != d.SourceHash || !slices.Equal(j.Proposed.Tags["ALBUM"], []string{d.Title}) || p.Original != d.Title || d.IdentityReference != importedAlbumIdentityReference(j) || d.ReviewRevision < 1 || d.ReviewRevision >= j.Revision || d.TitleAt.IsZero() || d.NonMixedAt.IsZero() || originalRecordingTitleNote(d.Note) != nil || originalRecordingTitleNote(d.NonMixedNote) != nil || d.Note == d.NonMixedNote || strings.TrimSpace(p.LanguageEvidence) == d.Note || strings.TrimSpace(p.LanguageEvidence) == d.NonMixedNote || d.Seal == "" || d.Seal != d.reference() {
		return errors.New("imported album title or its independent review changed; preview again")
	}
	return nil
}

// PriorityChanged reports staleness without changing the recorded decision.
func (d ImportedAlbumTitle) PriorityChanged(settings Settings) bool {
	return d.PriorityEpoch == nil || *d.PriorityEpoch != settings.PriorityEpoch || !slices.Equal(d.Order, settings.Priority)
}

func (s *Store) checkImportedAlbumTitle(j Job, d *ImportedAlbumTitle, p ChineseTitlePreview) error {
	if err := d.check(j, p); err != nil {
		return err
	}
	if d.PriorityChanged(s.settings) {
		return errors.New("album source priority changed; review the imported title again")
	}
	return nil
}
