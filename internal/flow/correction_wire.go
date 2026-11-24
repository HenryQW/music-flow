package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

var errUnknownCorrectionField = errors.New("unknown release correction field")

// The surrounding guard checks duplicate fields before a save.
// Check values that encoding/json would silently convert to zero values.
func checkCorrectionWire(raw []byte) error {
	unknown, invalid := correctionWireIssues(raw)
	return errors.Join(invalid, unknown)
}

// Keep at most one diagnostic of each kind while checking every correction.
// The job size is bounded before this check. Unknown fields do not stop a
// separate malformed correction from being reported.
func correctionWireIssues(raw []byte) (unknown, invalid error) {
	field := func(m map[string]json.RawMessage, name string) json.RawMessage {
		for key, value := range m {
			if strings.EqualFold(key, name) {
				return value
			}
		}
		return nil
	}
	bad := func(err error) {
		if invalid == nil {
			invalid = err
		}
	}
	check := func(raw json.RawMessage) {
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return
		}
		if err := checkEditionRawEvidence(raw, reflect.TypeOf(Correction{}), 0); err != nil {
			bad(err)
		}
		var record map[string]json.RawMessage
		if err := json.Unmarshal(raw, &record); err != nil || record == nil {
			bad(fmt.Errorf("%w: invalid release correction", ErrEditionUnsupported))
			return
		}
		for name := range record {
			if !strings.EqualFold(name, "Release") && !strings.EqualFold(name, "Fields") && !strings.EqualFold(name, "Note") && !strings.EqualFold(name, "At") && unknown == nil {
				unknown = fmt.Errorf("%w: %w %q", ErrEditionUnsupported, errUnknownCorrectionField, name)
			}
		}
		for _, name := range []string{"Release", "Fields", "Note", "At"} {
			v := field(record, name)
			if len(v) == 0 || bytes.Equal(v, []byte("null")) {
				bad(fmt.Errorf("%w: invalid release correction %s", ErrEditionUnsupported, name))
			}
		}
		var fields []json.RawMessage
		if err := json.Unmarshal(field(record, "Fields"), &fields); err != nil || fields == nil {
			bad(fmt.Errorf("%w: invalid release correction fields", ErrEditionUnsupported))
		} else {
			for _, v := range fields {
				var value string
				if bytes.Equal(v, []byte("null")) || json.Unmarshal(v, &value) != nil {
					bad(fmt.Errorf("%w: invalid release correction field", ErrEditionUnsupported))
				}
			}
		}
		var correction Correction
		if err := json.Unmarshal(raw, &correction); err != nil {
			bad(fmt.Errorf("%w: invalid release correction: %v", ErrEditionUnsupported, err))
		}
	}
	checkHistory := func(raw json.RawMessage) {
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
			bad(fmt.Errorf("%w: invalid album conversion history", ErrEditionUnsupported))
			return
		}
		for _, entry := range entries {
			var decision map[string]json.RawMessage
			if err := json.Unmarshal(entry, &decision); err != nil || decision == nil {
				bad(fmt.Errorf("%w: invalid album conversion history", ErrEditionUnsupported))
				continue
			}
			check(field(decision, "PriorCorrection"))
		}
	}
	var job map[string]json.RawMessage
	if err := json.Unmarshal(raw, &job); err != nil {
		bad(err)
		return
	}
	check(field(job, "Correction"))
	checkHistory(field(job, "ChineseAlbumHistory"))
	var prior map[string]json.RawMessage
	if raw := field(job, "LinkPrior"); len(raw) != 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &prior); err != nil {
			bad(err)
			return
		}
		var review map[string]json.RawMessage
		if raw = field(prior, "Review"); len(raw) != 0 {
			if err := json.Unmarshal(raw, &review); err != nil {
				bad(err)
				return
			}
			checkHistory(field(review, "ChineseAlbumHistory"))
		}
	}
	return
}
