package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MediumFormatObservation retains provider fields only. It grants no edition authority.
type MediumFormatObservation struct {
	Source, SourceHash, Selection, Release        string
	Number, SelectionRevision, InspectionRevision int
	InspectedAt                                   time.Time
	Media                                         []ObservedMediumFormat
}

type ObservedMediumFormat struct {
	Position         int
	Format, FormatID ObservedMediumFormatField
}

type ObservedMediumFormatField struct {
	Status string
	Fields []ObservedMediumFormatValue
}

// Key and Value preserve the original JSON spelling and every occurrence.
type ObservedMediumFormatValue struct{ Key, Value string }

type mediumFormatEvidenceError struct{}

func (*mediumFormatEvidenceError) Error() string        { return "unsupported saved medium format evidence" }
func (*mediumFormatEvidenceError) Is(target error) bool { return target == ErrEditionUnsupported }

// Null and missing scalar fields must not become zero values on a later save.
func readSavedMediumFormat(raw []byte, required []string, nullable string, dst any) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil || rejectRepeatedLayoutFields(raw, required...) != nil {
		return &mediumFormatEvidenceError{}
	}
	for _, name := range required {
		found := false
		for key, value := range fields {
			if strings.EqualFold(key, name) {
				found = len(value) != 0 && (name == nullable || !bytes.Equal(bytes.TrimSpace(value), []byte("null")))
				break
			}
		}
		if !found {
			return &mediumFormatEvidenceError{}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(dst) != nil {
		return &mediumFormatEvidenceError{}
	}
	return nil
}

func (o *MediumFormatObservation) UnmarshalJSON(raw []byte) error {
	type plain MediumFormatObservation
	return readSavedMediumFormat(raw, []string{"Source", "SourceHash", "Selection", "Release", "Number", "SelectionRevision", "InspectionRevision", "InspectedAt", "Media"}, "", (*plain)(o))
}

func (m *ObservedMediumFormat) UnmarshalJSON(raw []byte) error {
	type plain ObservedMediumFormat
	return readSavedMediumFormat(raw, []string{"Position", "Format", "FormatID"}, "", (*plain)(m))
}

func (f *ObservedMediumFormatField) UnmarshalJSON(raw []byte) error {
	type plain ObservedMediumFormatField
	return readSavedMediumFormat(raw, []string{"Status", "Fields"}, "Fields", (*plain)(f))
}

func (v *ObservedMediumFormatValue) UnmarshalJSON(raw []byte) error {
	type plain ObservedMediumFormatValue
	return readSavedMediumFormat(raw, []string{"Key", "Value"}, "", (*plain)(v))
}

func captureMediumFormats(body []byte, j Job, preview *RecordingReleaseObservation, release mbRelease) (*MediumFormatObservation, error) {
	if !validJSONUnicode(body) {
		return nil, errors.New("release medium format response contains invalid Unicode")
	}
	var raw struct{ Media []json.RawMessage }
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	if len(raw.Media) != len(release.Media) || len(raw.Media) != preview.Layout.Media {
		return nil, errors.New("release medium format evidence does not match the inspected layout")
	}
	p := j.RecordingSearch.Selected
	o := &MediumFormatObservation{Source: j.Source, SourceHash: j.SourceHash, Selection: p.token(), Release: preview.Layout.Release, Number: preview.Number, SelectionRevision: p.Revision, InspectionRevision: j.Revision, InspectedAt: preview.At}
	for i, medium := range raw.Media {
		format, id, err := captureMediumFormatFields(medium)
		if err != nil {
			return nil, err
		}
		o.Media = append(o.Media, ObservedMediumFormat{Position: release.Media[i].Position, Format: format, FormatID: id})
	}
	return o, nil
}

func captureMediumFormatFields(raw []byte) (ObservedMediumFormatField, ObservedMediumFormatField, error) {
	var format, id ObservedMediumFormatField
	ambiguous := [2]bool{}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return format, id, errors.New("release medium format evidence must contain an object")
	}
	for d.More() {
		start := d.InputOffset()
		key, err := d.Token()
		if err != nil {
			return format, id, err
		}
		end := d.InputOffset()
		var value json.RawMessage
		if err = d.Decode(&value); err != nil {
			return format, id, err
		}
		name := key.(string)
		for i, field := range []struct {
			name string
			dest *ObservedMediumFormatField
		}{{"format", &format}, {"format-id", &id}} {
			if strings.EqualFold(name, field.name) {
				field.dest.Fields = append(field.dest.Fields, ObservedMediumFormatValue{Key: strings.TrimLeft(string(raw[start:end]), " \t\r\n,"), Value: string(value)})
				ambiguous[i] = ambiguous[i] || name != field.name
			}
		}
	}
	if _, err := d.Token(); err != nil {
		return format, id, err
	}
	format.Status = mediumFormatFieldStatus(format.Fields, ambiguous[0], false)
	id.Status = mediumFormatFieldStatus(id.Fields, ambiguous[1], true)
	return format, id, nil
}

func mediumFormatFieldStatus(fields []ObservedMediumFormatValue, ambiguous, identifier bool) string {
	if len(fields) == 0 {
		return "missing"
	}
	if len(fields) > 1 {
		return "duplicate"
	}
	if ambiguous {
		return "ambiguous"
	}
	raw := fields[0].Value
	if raw == "null" {
		return "null"
	}
	var value string
	if json.Unmarshal([]byte(raw), &value) != nil {
		return "malformed"
	}
	if value == "" {
		return "empty"
	}
	if identifier && !mbid.MatchString(strings.ToLower(value)) {
		return "malformed"
	}
	return "supplied"
}

// ObservedMediumFormats displays only evidence bound to the retained preview.
// It does not read the source or establish a digital edition.
func (p RecordingObservation) ObservedMediumFormats() *MediumFormatObservation {
	o, preview := p.MediumFormatObservation, p.Inspection.Preview
	if o == nil || preview == nil || o.Source != p.Source || o.SourceHash != p.SourceHash || o.Selection != p.token() ||
		o.Release != preview.Layout.Release || o.Number != preview.Number || o.Number < 1 || o.SelectionRevision != p.Revision ||
		o.InspectionRevision <= o.SelectionRevision || o.InspectedAt.IsZero() || !o.InspectedAt.Equal(preview.At) || len(o.Media) != preview.Layout.Media {
		return nil
	}
	seen := make(map[int]bool, len(o.Media))
	for _, medium := range o.Media {
		if medium.Position < 1 || medium.Position > preview.Layout.Media || seen[medium.Position] {
			return nil
		}
		seen[medium.Position] = true
	}
	return o
}
