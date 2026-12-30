package web

import (
	"net/http"
)

// sourceCover shows the cover of the source file in Review.
func (s *Server) sourceCover(w http.ResponseWriter, r *http.Request, _ string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	art, mediaType, err := s.store.SourceCover(n)
	if err != nil {
		http.Error(w, "Cover not available: "+err.Error()+".", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(art)
}
