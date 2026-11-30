package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

func (s *Server) recordingSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#recording-search", func(n int64, rev int, draft map[string]string) (int, error) {
		var action string
		for _, name := range []string{"recording_search", "recording_fingerprint", "recording_imported"} {
			if r.PostForm.Has(name) {
				if action != "" {
					return rev, errors.New("select exactly one recording search; reload the review")
				}
				action = name
			}
		}
		if action == "" {
			return rev, errors.New("select exactly one recording search; reload the review")
		}
		if err := recordingObservationFields(r, action); err != nil {
			return rev, err
		}
		j, err := s.store.Get(n)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely; correct them before recording search: %w", err)
		}
		value := r.PostForm.Get(action)
		switch action {
		case "recording_imported":
			parts := strings.Split(value, ":")
			if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
				return rev, errors.New("imported recording search consent is invalid; reload the review")
			}
			return s.store.SearchImportedRecording(r.Context(), n, rev, parts[0], parts[1], draft)
		case "recording_fingerprint":
			return s.store.SearchFingerprintRecordings(r.Context(), n, rev, value, draft)
		default:
			return s.store.SearchMusicBrainzRecordings(r.Context(), n, rev, value, draft, matchTerms(r))
		}
	})
}
