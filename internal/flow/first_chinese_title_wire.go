package flow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
)

// checkFirstChineseTitleWire refuses title evidence a typed rewrite would lose.
// Missing historical optional fields remain valid; fields that exist must survive.
func checkFirstChineseTitleWire(raw []byte) (bool, error) {
	found := false
	fields := func(raw []byte, visit func(string, json.RawMessage) error) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token != json.Delim('{') {
			return nil
		}
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return err
			}
			var value json.RawMessage
			if err = d.Decode(&value); err != nil {
				return err
			}
			if err = visit(name.(string), value); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	check := func(value json.RawMessage, target any) error {
		found = true
		v := bytes.TrimSpace(value)
		if bytes.Equal(v, []byte("null")) || bytes.Equal(v, []byte("[]")) {
			return ErrEditionUnsupported
		}
		if json.Unmarshal(v, target) != nil {
			return ErrEditionUnsupported
		}
		validDecision := func(d FirstChineseTitle) bool {
			return d.Resolution.Provider != "imported" || d.Imported != nil && validImportedTitleEvidence(d.Imported.Evidence) && !d.Imported.At.IsZero()
		}
		switch d := target.(type) {
		case *FirstChineseTitle:
			if !validDecision(*d) {
				return ErrEditionUnsupported
			}
		case *[]FirstChineseTitle:
			for _, item := range *d {
				if !validDecision(item) {
					return ErrEditionUnsupported
				}
			}
		case *[]ChineseTitleDecision:
			for _, item := range *d {
				if item.FirstApproval != nil && !validDecision(*item.FirstApproval) {
					return ErrEditionUnsupported
				}
			}
		}
		encoded, err := json.Marshal(target)
		if err != nil {
			return ErrEditionUnsupported
		}
		var before, after any
		a, b := json.NewDecoder(bytes.NewReader(v)), json.NewDecoder(bytes.NewReader(encoded))
		a.UseNumber()
		b.UseNumber()
		if a.Decode(&before) != nil || b.Decode(&after) != nil || !preservesPublishedValues(before, after) {
			return ErrEditionUnsupported
		}
		return nil
	}
	var inspect func([]byte, bool) error
	inspect = func(record []byte, linked bool) error {
		return fields(record, func(name string, value json.RawMessage) error {
			switch {
			case strings.EqualFold(name, "FirstChineseTitle"), strings.EqualFold(name, "FirstChinesePreview"):
				return check(value, new(FirstChineseTitle))
			case strings.EqualFold(name, "FirstChineseRequest"):
				if linked {
					found = true
					return ErrEditionUnsupported
				}
				return check(value, new(ChineseTitleRequest))
			case strings.EqualFold(name, "ChineseTitleHistory"):
				return check(value, new([]ChineseTitleDecision))
			case strings.EqualFold(name, "RetiredImportedTitles"):
				return check(value, new([]FirstChineseTitle))
			case !linked && strings.EqualFold(name, "LinkPrior"):
				return fields(value, func(name string, review json.RawMessage) error {
					if strings.EqualFold(name, "Review") {
						return inspect(review, true)
					}
					return nil
				})
			}
			return nil
		})
	}
	if err := inspect(raw, false); err != nil {
		return found, err
	}
	if found && (!validJSONUnicode(raw) || checkEditionRawEvidence(raw, reflect.TypeOf(Job{}), 0) != nil) {
		return true, ErrEditionUnsupported
	}
	return found, nil
}
