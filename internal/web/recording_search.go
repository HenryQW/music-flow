package web

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) recordingSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#recording-search", func(n int64, rev int, draft map[string]string) (int, error) {
		if r.URL.RawQuery != "" {
			return rev, errors.New("submit recording search fields in the form only")
		}
		for _, key := range append([]string{"csrf", "id", "revision", "recording_search", "note"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("recording search field %s is missing or repeated; reload the review", key)
			}
		}
		for key, values := range r.PostForm {
			if key != "relationship_field" && key != "release_field" && len(values) != 1 {
				return rev, fmt.Errorf("recording search field %s is repeated; submit each field once", key)
			}
		}
		j, err := s.store.Get(n)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely; correct them before recording search: %w", err)
		}
		return s.store.SearchMusicBrainzRecordings(r.Context(), n, rev, r.PostForm.Get("recording_search"), draft)
	})
}
