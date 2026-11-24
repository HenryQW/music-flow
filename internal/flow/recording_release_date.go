package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ReleaseDateObservation is evidence from one inspection, not a metadata choice.
type ReleaseDateObservation struct {
	Source, SourceHash, Selection, Release string
	Number, Revision                       int
	InspectedAt                            time.Time
	Status, Precision                      string
	Fields                                 []ReleaseDateField
}

// Key and Value retain the original JSON spelling, including invalid values.
type ReleaseDateField struct{ Key, Value string }

func captureReleaseDate(body []byte, j Job, preview *RecordingReleaseObservation) (*ReleaseDateObservation, error) {
	o, err := parseReleaseDate(body)
	if err != nil {
		return nil, err
	}
	p := j.RecordingSearch.Selected
	o.Source, o.SourceHash, o.Selection = j.Source, j.SourceHash, p.token()
	o.Release, o.Number, o.Revision, o.InspectedAt = preview.Layout.Release, preview.Number, p.Revision, preview.At
	return o, nil
}

// parseReleaseDate retains the native date fields without granting authority
// to use them. The caller must bind the evidence to a request and identity.
func parseReleaseDate(body []byte) (*ReleaseDateObservation, error) {
	if !validJSONUnicode(body) {
		return nil, errors.New("release date response contains invalid Unicode")
	}
	o := &ReleaseDateObservation{Status: "missing"}
	d := json.NewDecoder(bytes.NewReader(body))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("release date response must contain an object")
	}
	ambiguous := false
	for d.More() {
		start := d.InputOffset()
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		end := d.InputOffset()
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		name := key.(string)
		if strings.EqualFold(name, "date") {
			rawKey := strings.TrimLeft(string(body[start:end]), " \t\r\n,")
			o.Fields = append(o.Fields, ReleaseDateField{Key: rawKey, Value: string(value)})
			ambiguous = ambiguous || name != "date"
		}
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if len(o.Fields) == 0 {
		return o, nil
	}
	if len(o.Fields) != 1 || ambiguous {
		o.Status = "ambiguous"
		return o, nil
	}
	raw := o.Fields[0].Value
	if raw == "null" {
		o.Status = "null"
		return o, nil
	}
	var date string
	if json.Unmarshal([]byte(raw), &date) != nil {
		o.Status = "invalid"
		return o, nil
	}
	layout, precision := "", ""
	switch len(date) {
	case 4:
		layout, precision = "2006", "year"
	case 7:
		layout, precision = "2006-01", "month"
	case 10:
		layout, precision = "2006-01-02", "day"
	}
	parsed, err := time.Parse(layout, date)
	if layout == "" || err != nil || parsed.Year() == 0 || parsed.Format(layout) != date {
		o.Status = "invalid"
		return o, nil
	}
	o.Status, o.Precision = "supplied", precision
	return o, nil
}
