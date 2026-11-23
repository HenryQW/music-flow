package flow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
)

// checkPublishedGenreWire checks only the new published-genre evidence. A
// typed rewrite must retain every saved value, including explicit markers.
func checkPublishedGenreWire(raw []byte) (bool, error) {
	found := false
	type field struct {
		name  string
		value json.RawMessage
	}
	fields := func(raw []byte) []field {
		d := json.NewDecoder(bytes.NewReader(raw))
		tok, err := d.Token()
		if err != nil || tok != json.Delim('{') {
			return nil
		}
		var result []field
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return nil
			}
			var v json.RawMessage
			if d.Decode(&v) != nil {
				return nil
			}
			result = append(result, field{k.(string), v})
		}
		return result
	}
	check := func(raw json.RawMessage, target any, omittedWhenEmpty bool) error {
		found = true
		v := bytes.TrimSpace(raw)
		if bytes.Equal(v, []byte("null")) || omittedWhenEmpty && bytes.Equal(v, []byte("[]")) {
			return ErrEditionUnsupported
		}
		if err := json.Unmarshal(v, target); err != nil {
			return ErrEditionUnsupported
		}
		out, err := json.Marshal(target)
		if err != nil {
			return ErrEditionUnsupported
		}
		var before, after any
		a := json.NewDecoder(bytes.NewReader(v))
		a.UseNumber()
		b := json.NewDecoder(bytes.NewReader(out))
		b.UseNumber()
		if a.Decode(&before) != nil || b.Decode(&after) != nil || !preservesPublishedValues(before, after) {
			return ErrEditionUnsupported
		}
		return nil
	}
	var correction func(json.RawMessage) error
	correction = func(raw json.RawMessage) error {
		for _, f := range fields(raw) {
			k, v := f.name, f.value
			if strings.EqualFold(k, "GenreConversion") {
				if err := check(v, new(PublishedChineseGenrePreview), false); err != nil {
					return err
				}
				if err := validatePublishedPreviewNulls(v); err != nil {
					return err
				}
			}
		}
		return nil
	}
	inspect := func(raw []byte, linked bool) error {
		for _, f := range fields(raw) {
			k, v := f.name, f.value
			switch {
			case strings.EqualFold(k, "PublishedChineseGenrePreview"):
				if err := check(v, new(PublishedChineseGenrePreview), false); err != nil {
					return err
				}
				if err := validatePublishedPreviewNulls(v); err != nil {
					return err
				}
			case strings.EqualFold(k, "PublishedChineseGenreRequest"):
				if err := check(v, new(ChineseTitleRequest), false); err != nil {
					return err
				}
				if err := validatePublishedPreviewNulls(v); err != nil {
					return err
				}
			case strings.EqualFold(k, "PublishedChineseGenreHistory"):
				var history []PublishedChineseGenreDecision
				if err := check(v, &history, true); err != nil {
					return err
				}
				var entries []json.RawMessage
				if json.Unmarshal(v, &entries) != nil {
					return ErrEditionUnsupported
				}
				for _, entry := range entries {
					for _, f := range fields(entry) {
						name, value := f.name, f.value
						if strings.EqualFold(name, "Preview") {
							if err := validatePublishedPreviewNulls(value); err != nil {
								return err
							}
						}
						if strings.EqualFold(name, "PriorCorrection") {
							if err := correction(value); err != nil {
								return err
							}
						}
					}
				}
			case !linked && strings.EqualFold(k, "TrackCorrections"):
				for _, c := range fields(v) {
					if err := correction(c.value); err != nil {
						return err
					}
				}
			case linked && strings.EqualFold(k, "TrackCorrections"):
				// LinkReview cannot retain a corrections map. Refuse a saved
				// conversion rather than silently dropping unknown evidence.
				for _, c := range fields(v) {
					for _, entry := range fields(c.value) {
						if strings.EqualFold(entry.name, "GenreConversion") {
							found = true
							return ErrEditionUnsupported
						}
					}
				}
			case linked && strings.EqualFold(k, "DateCorrection"):
				if err := correction(v); err != nil {
					return err
				}
			case linked && strings.EqualFold(k, "DateCorrectionHistory"):
				var a []json.RawMessage
				if json.Unmarshal(v, &a) == nil {
					for _, c := range a {
						if err := correction(c); err != nil {
							return err
						}
					}
				}
			}
		}
		return nil
	}
	if err := inspect(raw, false); err != nil {
		return found, err
	}
	for _, link := range fields(raw) {
		if strings.EqualFold(link.name, "LinkPrior") {
			for _, review := range fields(link.value) {
				if strings.EqualFold(review.name, "Review") {
					if err := inspect(review.value, true); err != nil {
						return found, err
					}
				}
			}
		}
	}
	if found {
		if err := checkEditionRawEvidence(raw, reflect.TypeOf(Job{}), 0); err != nil {
			return true, err
		}
	}
	return found, nil
}

// The source may omit historical optional fields. Every field it does contain
// must survive a typed decode and encode, including nested arrays and nulls.
func preservesPublishedValues(before, after any) bool {
	switch v := before.(type) {
	case map[string]any:
		out, ok := after.(map[string]any)
		if !ok {
			return false
		}
		for k, child := range v {
			matched := false
			for name, result := range out {
				if strings.EqualFold(name, k) {
					matched = true
					if !preservesPublishedValues(child, result) {
						return false
					}
					break
				}
			}
			if !matched {
				return false
			}
		}
		return true
	case []any:
		out, ok := after.([]any)
		if !ok || len(v) != len(out) {
			return false
		}
		for i := range v {
			if !preservesPublishedValues(v[i], out[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(before, after)
	}
}

func validatePublishedPreviewNulls(raw []byte) error {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ErrEditionUnsupported
	}
	var valid func(any) bool
	valid = func(value any) bool {
		switch x := value.(type) {
		case nil:
			return false
		case map[string]any:
			for _, v := range x {
				if !valid(v) {
					return false
				}
			}
		case []any:
			for _, v := range x {
				if !valid(v) {
					return false
				}
			}
		}
		return true
	}
	if !valid(v) {
		return ErrEditionUnsupported
	}
	return nil
}
