package flow

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
)

var errUnsupportedSettings = errors.New("saved settings are unsupported, damaged or changed; they were preserved")

func defaultSettings() Settings { return Settings{Priority: slices.Clone(defaultPriorityOrder)} }

// Missing fields are supported historical settings and inherit the same defaults
// used when opening the store. Present null, unknown and duplicate fields are not.
func readSettingsUsing(q albumReadQuery) (Settings, bool, error) {
	settings := defaultSettings()
	var raw sql.NullString
	err := q.QueryRow("SELECT CASE WHEN length(CAST(body AS BLOB)) <= ? THEN body END FROM settings WHERE id=1", 4096).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, false, nil
	}
	if err != nil {
		return Settings{}, false, err
	}
	if !raw.Valid || !validJSONUnicode([]byte(raw.String)) || checkEditionRawEvidence([]byte(raw.String), reflect.TypeOf(settings), 0) != nil || readSavedMediumFormat([]byte(raw.String), nil, "", &settings) != nil {
		return Settings{}, true, errUnsupportedSettings
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw.String), &fields) != nil || fields == nil {
		return Settings{}, true, errUnsupportedSettings
	}
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return Settings{}, true, errUnsupportedSettings
		}
	}
	seen := map[string]bool{}
	for _, name := range settings.Priority {
		if !slices.Contains(defaultPriorityOrder, name) || seen[name] {
			return Settings{}, true, errUnsupportedSettings
		}
		seen[name] = true
	}
	if settings.Profile < 0 || settings.Profile >= len(Profiles) || len(settings.Priority) != len(defaultPriorityOrder) {
		return Settings{}, true, errUnsupportedSettings
	}
	return settings, true, nil
}
