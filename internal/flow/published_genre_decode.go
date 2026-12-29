package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// checkPublishedGenreDecode isolates only published genre evidence while
// diagnosing a failed decode. The original bytes are never saved through this
// diagnostic copy. All other fields must still decode before a hold is safe.
func checkPublishedGenreDecode(raw []byte) (bool, error) {
	if len(raw) > MaxInitialRecordBytes {
		return false, errors.New("saved job is too large to classify a published genre decode error")
	}
	if !validJSONUnicode(raw) {
		return false, errors.New("saved job has invalid JSON Unicode")
	}
	found, genreErr := checkPublishedGenreWire(raw)
	if !found || genreErr == nil {
		return false, nil
	}
	filtered, err := genreDiagnosticCopy(raw, "job")
	if err != nil {
		return false, err
	}
	var other Job
	decoder := json.NewDecoder(bytes.NewReader(filtered))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&other); err != nil {
		return false, err
	}
	return true, nil
}

// genreDiagnosticCopy retains each object occurrence and masks only paths
// checked by checkPublishedGenreWire. It is bounded by the job size above.
func genreDiagnosticCopy(raw []byte, scope string) ([]byte, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	if token == json.Delim('[') && scope == "corrections" {
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil {
			return nil, err
		}
		for i, value := range values {
			values[i], err = genreDiagnosticCopy(value, "correction")
			if err != nil {
				return nil, err
			}
		}
		return json.Marshal(values)
	}
	if token != json.Delim('{') {
		return raw, nil
	}
	var out bytes.Buffer
	out.WriteByte('{')
	first := true
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		name := key.(string)
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		matches := func(field string) bool { return strings.EqualFold(name, field) }
		if scope == "job" && (matches("PublishedChineseGenrePreview") || matches("PublishedChineseGenreRequest") || matches("PublishedChineseGenreHistory")) ||
			scope == "review" && matches("PublishedChineseGenreHistory") || scope == "correction" && matches("GenreConversion") {
			continue
		}
		child := ""
		switch {
		case scope == "job" && matches("LinkPrior"):
			child = "link"
		case scope == "job" && matches("TrackCorrections"):
			child = "correction-map"
		case scope == "link" && matches("Review"):
			child = "review"
		case scope == "review" && matches("DateCorrection"):
			child = "correction"
		case scope == "review" && matches("DateCorrectionHistory"):
			child = "corrections"
		case scope == "correction-map":
			child = "correction"
		}
		if child != "" {
			value, err = genreDiagnosticCopy(value, child)
			if err != nil {
				return nil, err
			}
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		encoded, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		out.Write(encoded)
		out.WriteByte(':')
		out.Write(value)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
