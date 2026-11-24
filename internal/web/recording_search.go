package web

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) recordingSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#recording-search", func(n int64, rev int, draft map[string]string) (int, error) {
		if r.URL.RawQuery != "" {
			return rev, errors.New("submit recording search fields in the form only")
		}
		for _, key := range append([]string{"csrf", "id", "revision", "note"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("recording search field %s is missing or repeated; reload the review", key)
			}
		}
		search, fingerprint, imported := r.PostForm["recording_search"], r.PostForm["recording_fingerprint"], r.PostForm["recording_imported"]
		for key, values := range r.PostForm {
			if key != "relationship_field" && key != "release_field" && !(key == "conditional_relationship_field" && len(imported) == 1) && len(values) != 1 {
				return rev, fmt.Errorf("recording search field %s is repeated; submit each field once", key)
			}
		}
		if len(search)+len(fingerprint)+len(imported) != 1 {
			return rev, errors.New("select exactly one recording search; reload the review")
		}
		j, err := s.store.Get(n)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely; correct them before recording search: %w", err)
		}
		if len(imported) == 1 {
			parts := strings.Split(imported[0], ":")
			if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
				return rev, errors.New("imported recording search consent is invalid; reload the review")
			}
			return s.store.SearchImportedRecording(r.Context(), n, rev, parts[0], parts[1], draft)
		}
		if len(fingerprint) == 1 {
			return s.store.SearchFingerprintRecordings(r.Context(), n, rev, fingerprint[0], draft)
		}
		return s.store.SearchMusicBrainzRecordings(r.Context(), n, rev, search[0], draft)
	})
}
