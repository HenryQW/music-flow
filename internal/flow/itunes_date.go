package flow

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// itunesEditionDate reads only the collection wrapper retained by the caller's
// separately reviewed prospective edition. It accepts only canonical whole-second
// UTC timestamps with a valid nonzero calendar year. The
// UTC calendar day is only a candidate; the timestamp does not prove the
// edition's date or define Apple's timezone semantics.
func itunesEditionDate(e *ITunesEditionEligibility) (string, string, error) {
	bad := func() (string, string, error) {
		return "", "", errors.New("the retained collection wrapper has no supported canonical UTC releaseDate")
	}
	if e == nil || e.Collection.Retained == nil {
		return bad()
	}
	snap := e.Collection.Retained
	wire := collectionWire{selected: snap.Selection}
	if err := wire.parse(snap.Wire); err != nil {
		return "", "", err
	}
	var root struct {
		Results []json.RawMessage `json:"results"`
	}
	if json.Unmarshal(snap.Wire, &root) != nil {
		return bad()
	}
	var timestamp, day string
	var songDays []string
	for _, raw := range root.Results {
		var row itunesResult
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &row) != nil || json.Unmarshal(raw, &fields) != nil {
			return bad()
		}
		for key := range fields {
			if strings.EqualFold(key, "releaseDate") && key != "releaseDate" {
				return bad()
			}
		}
		value, ok := fields["releaseDate"]
		if !ok && row.WrapperType != "collection" {
			continue
		}
		var observed string
		if !ok || json.Unmarshal(value, &observed) != nil || string(value) != strconv.Quote(observed) || len(observed) != len("2006-01-02T00:00:00Z") || !strings.HasSuffix(observed, "Z") || strings.HasPrefix(observed, "0000") {
			return bad()
		}
		const layout = "2006-01-02T15:04:05Z"
		parsed, err := time.Parse(layout, observed)
		if err != nil || parsed.Format(layout) != observed {
			return bad()
		}
		if row.WrapperType == "collection" {
			timestamp, day = observed, parsed.Format("2006-01-02")
		} else {
			songDays = append(songDays, parsed.Format("2006-01-02"))
		}
	}
	if timestamp == "" {
		return bad()
	}
	for _, observed := range songDays {
		if observed != day {
			return "", "", errors.New("a song timestamp has a different UTC day; the collection date observation is contradictory")
		}
	}
	return timestamp, day, nil
}
