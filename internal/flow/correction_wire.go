package flow

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// The surrounding guard checks duplicate and unknown fields before a save.
// Check values that encoding/json would silently convert to zero values.
func checkCorrectionWire(raw []byte) error {
	field := func(m map[string]json.RawMessage, name string) json.RawMessage {
		for key, value := range m {
			if strings.EqualFold(key, name) {
				return value
			}
		}
		return nil
	}
	check := func(raw json.RawMessage) error {
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return nil
		}
		var record map[string]json.RawMessage
		if err := json.Unmarshal(raw, &record); err != nil || record == nil {
			return fmt.Errorf("%w: invalid release correction", ErrEditionUnsupported)
		}
		for _, name := range []string{"Release", "Fields", "Note", "At"} {
			v := field(record, name)
			if len(v) == 0 || bytes.Equal(v, []byte("null")) {
				return fmt.Errorf("%w: invalid release correction %s", ErrEditionUnsupported, name)
			}
		}
		var fields []json.RawMessage
		if err := json.Unmarshal(field(record, "Fields"), &fields); err != nil || fields == nil {
			return fmt.Errorf("%w: invalid release correction fields", ErrEditionUnsupported)
		}
		for _, v := range fields {
			var value string
			if bytes.Equal(v, []byte("null")) || json.Unmarshal(v, &value) != nil {
				return fmt.Errorf("%w: invalid release correction field", ErrEditionUnsupported)
			}
		}
		return nil
	}
	checkHistory := func(raw json.RawMessage) error {
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return nil
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(raw, &entries); err != nil || entries == nil {
			return fmt.Errorf("%w: invalid album conversion history", ErrEditionUnsupported)
		}
		for _, entry := range entries {
			var decision map[string]json.RawMessage
			if err := json.Unmarshal(entry, &decision); err != nil || decision == nil {
				return fmt.Errorf("%w: invalid album conversion history", ErrEditionUnsupported)
			}
			if err := check(field(decision, "PriorCorrection")); err != nil {
				return err
			}
		}
		return nil
	}
	var job map[string]json.RawMessage
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	if err := check(field(job, "Correction")); err != nil {
		return err
	}
	if err := checkHistory(field(job, "ChineseAlbumHistory")); err != nil {
		return err
	}
	var prior map[string]json.RawMessage
	if raw := field(job, "LinkPrior"); len(raw) != 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &prior); err != nil {
			return err
		}
		var review map[string]json.RawMessage
		if raw = field(prior, "Review"); len(raw) != 0 {
			if err := json.Unmarshal(raw, &review); err != nil {
				return err
			}
			return checkHistory(field(review, "ChineseAlbumHistory"))
		}
	}
	return nil
}
