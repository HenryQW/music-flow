package flow

import (
	"encoding/json"
	"fmt"
	"strings"
)

// checkSavedProfileRecord checks a saved record without trusting a proposed
// replacement profile. Other saved fields are checked by their own guards.
func checkSavedProfileRecord(raw []byte, source string) error {
	var saved struct{ Profile int }
	if err := json.Unmarshal(raw, &saved); err != nil {
		return fmt.Errorf("%s: saved output profile is malformed", source)
	}
	return checkSavedProfile(raw, Job{Source: source, Profile: saved.Profile})
}

// checkSavedProfile validates the original bytes before a job can be rewritten.
// A missing field is a supported legacy profile zero; an explicit null is not.
func checkSavedProfile(raw []byte, j Job) error {
	if rejectRepeatedLayoutFields(raw, "Profile") != nil {
		return fmt.Errorf("%s: saved output profile is malformed", j.Source)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key, value := range fields {
		if !strings.EqualFold(key, "Profile") {
			continue
		}
		var profile int
		if key != "Profile" || strings.TrimSpace(string(value)) == "null" || json.Unmarshal(value, &profile) != nil || profile != j.Profile {
			return fmt.Errorf("%s: saved output profile is malformed", j.Source)
		}
	}
	if j.Profile < 0 || j.Profile >= len(Profiles) {
		return fmt.Errorf("%s: saved output profile is out of range", j.Source)
	}
	return nil
}
