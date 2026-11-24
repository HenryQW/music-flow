package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// A missing iTunes snapshot is an older MusicBrainz decision. A present null,
// duplicate, or differently spelled field must not disappear on a later save.
func checkOptionalSnapshot(raw []byte, field string) error {
	if rejectRepeatedLayoutFields(raw, field) != nil {
		return ErrEditionUnsupported
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ErrEditionUnsupported
	}
	for name, value := range fields {
		if strings.EqualFold(name, field) && (name != field || bytes.Equal(bytes.TrimSpace(value), []byte("null"))) {
			return ErrEditionUnsupported
		}
	}
	return nil
}

type importedAlbumEvidenceError struct{}

func (*importedAlbumEvidenceError) Error() string {
	return "invalid imported album conversion evidence"
}
func (*importedAlbumEvidenceError) Is(target error) bool { return target == ErrEditionUnsupported }

func (d *FirstChineseAlbumTitle) UnmarshalJSON(raw []byte) error {
	type plain FirstChineseAlbumTitle
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	imported := false
	for key := range fields {
		if strings.EqualFold(key, "Imported") {
			imported = true
		}
	}
	invalid := func() error {
		if imported {
			return &importedAlbumEvidenceError{}
		}
		return ErrEditionUnsupported
	}
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(FirstChineseAlbumTitle{}), 0) != nil || checkOptionalSnapshot(raw, "ITunes") != nil || checkOptionalSnapshot(raw, "Imported") != nil {
		return invalid()
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(d)); err != nil {
		return invalid()
	}
	if d.Imported != nil && (d.ITunes != nil || !reflect.DeepEqual(d.Choice, AlbumTitleChoice{})) {
		return invalid()
	}
	if d.Imported == nil && d.ITunes == nil && reflect.DeepEqual(d.Choice, AlbumTitleChoice{}) {
		return &importedAlbumEvidenceError{}
	}
	return nil
}

func (d *HistoricalAlbumTitleDecision) UnmarshalJSON(raw []byte) error {
	type plain HistoricalAlbumTitleDecision
	if !validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(HistoricalAlbumTitleDecision{}), 0) != nil || checkOptionalSnapshot(raw, "ReviewOnly") != nil {
		return ErrEditionUnsupported
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(d)); err != nil {
		var imported *importedAlbumEvidenceError
		if errors.As(err, &imported) {
			return err
		}
		return ErrEditionUnsupported
	}
	if d.ReviewOnly && (d.Title != nil || d.Conversion == nil || d.Conversion.Imported == nil) {
		return ErrEditionUnsupported
	}
	return nil
}

func (d *FirstChineseAlbumArtist) UnmarshalJSON(raw []byte) error {
	type plain FirstChineseAlbumArtist
	if err := checkImportedAlbumArtistDecision(raw); err != nil {
		return err
	}
	if err := checkOptionalSnapshot(raw, "ITunes"); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode((*plain)(d)); err != nil {
		var imported *importedAlbumArtistWireError
		if errors.As(err, &imported) {
			return err
		}
		return ErrEditionUnsupported
	}
	return nil
}
