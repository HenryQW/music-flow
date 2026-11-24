package web

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) lrclibSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#lrclib", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "lrclib_search"); err != nil {
			return rev, err
		}
		for _, key := range append([]string{"csrf", "id", "revision", "note", "lrclib_search", "lrclib_consent"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("LRCLIB field %s is missing or repeated", key)
			}
		}
		for key, values := range r.PostForm {
			if key != "relationship_field" && key != "release_field" && key != "conditional_relationship_field" && len(values) != 1 {
				return rev, fmt.Errorf("LRCLIB field %s is repeated", key)
			}
		}
		if r.PostForm.Get("lrclib_consent") != "yes" {
			return rev, errors.New("confirm the LRCLIB search before sending title and artist")
		}
		j, err := s.store.Get(id)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely: %w", err)
		}
		return s.store.SearchLRCLIB(r.Context(), id, rev, r.PostForm.Get("lrclib_search"), draft, true)
	})
}
