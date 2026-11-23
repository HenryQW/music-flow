package flow

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// providerAlbumArtistCredit reads the release credit without changing the native
// response. Each name is one outgoing value; join phrases remain review evidence.
func providerAlbumArtistCredit(body []byte) ([]TrackCreditEntry, []string, error) {
	if len(body) == 0 || len(body) > maxReleaseInspectionWireBytes || !json.Valid(body) || !validJSONUnicode(body) {
		return nil, nil, errors.New("invalid MusicBrainz release response")
	}
	if err := canonicalCreditKeys(body, "artist-credit"); err != nil {
		return nil, nil, err
	}
	var release map[string]json.RawMessage
	if err := json.Unmarshal(body, &release); err != nil || release == nil {
		return nil, nil, errors.New("MusicBrainz release is not an object")
	}
	raw := release["artist-credit"]
	status, err := checkTrackCredit(raw)
	if err != nil || status != "supplied" {
		return nil, nil, errors.New("MusicBrainz release artist credit is missing or invalid")
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, nil, err
	}
	var credits []TrackCreditEntry
	var values []string
	ids := map[string]bool{}
	for i, rawEntry := range entries {
		if err := canonicalCreditKeys(rawEntry, "name", "joinphrase", "artist"); err != nil {
			return nil, nil, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rawEntry, &fields); err != nil {
			return nil, nil, err
		}
		if err := canonicalCreditKeys(fields["artist"], "id"); err != nil {
			return nil, nil, err
		}
		var c TrackCreditEntry
		if err := json.Unmarshal(rawEntry, &c); err != nil || c.Name != strings.TrimSpace(c.Name) || ids[c.Artist.ID] || slices.Contains(values, c.Name) || i == len(entries)-1 && c.Joinphrase != "" {
			return nil, nil, errors.New("MusicBrainz release artist credit cannot be represented safely")
		}
		ids[c.Artist.ID] = true
		credits = append(credits, c)
		values = append(values, c.Name)
	}
	return credits, values, nil
}

// Require canonical spellings before encoding/json can match case aliases.
func canonicalCreditKeys(raw []byte, names ...string) error {
	if err := rejectRepeatedLayoutFields(raw, names...); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return errors.New("artist credit contains a non-object")
	}
	for key := range fields {
		for _, name := range names {
			if strings.EqualFold(key, name) && key != name {
				return errors.New("artist credit contains an ambiguous field name")
			}
		}
	}
	return nil
}
