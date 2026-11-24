package flow

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Do not turn explicitly saved null or empty protected values into absent fields.
func checkEligibilityMarkerValues(raw []byte) error {
	paths := [][]string{{"PublishedChineseGenrePreview"}, {"PublishedChineseGenreRequest"}, {"PublishedChineseGenreHistory"}, {"LinkPrior", "Review", "PublishedChineseGenreHistory"}, {"FirstChineseGenre"}, {"LinkPrior", "Review", "FirstChineseGenre"}, {"ChineseGenreHistory"}, {"LinkPrior", "Review", "ChineseGenreHistory"}, {"DraftRecordingGenre"}, {"DraftGenreResolution"}, {"AcceptedRecordingGenre"}, {"HistoricalRecordingGenres"}, {"LinkPrior", "Review", "DraftRecordingGenre"}, {"LinkPrior", "Review", "DraftGenreResolution"}, {"LinkPrior", "Review", "HistoricalRecordingGenres"}, {"AcceptedITunesEdition"}, {"HistoricalITunesEditions"}, {"LinkPrior", "Review", "HistoricalITunesEditions"}, {"RecordingSearch", "Selected", "ITunesDateReview"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesDateReview"}, {"RecordingSearch", "Selected", "ITunesGenreReview"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesGenreReview"}, {"RecordingSearch", "Selected", "ITunesEditionDraft"}, {"LinkPrior", "Review", "RecordingSearch", "Selected", "ITunesEditionDraft"}}
	var check func([]byte, []string) bool
	check = func(value []byte, path []string) bool {
		if len(path) == 0 {
			v := bytes.TrimSpace(value)
			return bytes.Equal(v, []byte("null")) || bytes.Equal(v, []byte("[]"))
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(value, &fields) != nil {
			return false
		}
		for name, child := range fields {
			if strings.EqualFold(name, path[0]) && check(child, path[1:]) {
				return true
			}
		}
		return false
	}
	for _, path := range paths {
		if check(raw, path) {
			return ErrEditionUnsupported
		}
	}
	return nil
}
