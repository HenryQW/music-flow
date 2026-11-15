package web

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) discardITunesArtist(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#itunes-artist-review", func(n int64, rev int, draft map[string]string) (int, error) {
		if len(r.URL.Query()) != 0 {
			return rev, errors.New("submit iTunes artist discard fields in the form only")
		}
		for _, key := range append([]string{"csrf", "id", "revision", "itunes_artist_source", "note"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("review field %s is missing or repeated; reload before discarding the iTunes artist decision", key)
			}
		}
		if len(r.PostForm["discard_itunes_artist"]) != 1 || r.PostForm.Get("discard_itunes_artist") != "yes" {
			return rev, errors.New("iTunes artist discard consent is required once for this separate action")
		}
		err := s.store.DiscardITunesArtist(n, rev, r.PostForm.Get("itunes_artist_source"), draft, true)
		if err == nil {
			rev++
		}
		return rev, err
	})
}
