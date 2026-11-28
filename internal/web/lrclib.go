package web

import (
	"fmt"
	"net/http"
)

func (s *Server) lrclibSearch(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#lrclib", func(id int64, rev int, draft map[string]string) (int, error) {
		if err := recordingObservationFields(r, "lrclib_search"); err != nil {
			return rev, err
		}
		j, err := s.store.Get(id)
		if err != nil {
			return rev, err
		}
		if _, _, err = decisions(r, j, &Page{}); err != nil {
			return rev, fmt.Errorf("tag choices cannot be retained safely: %w", err)
		}
		return s.store.SearchLRCLIB(r.Context(), id, rev, r.PostForm.Get("lrclib_search"), draft, true, matchTerms(r))
	})
}
