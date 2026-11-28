package web

import (
	"mime"
	"net/http"
)

func (s *Server) matchTerm(w http.ResponseWriter, r *http.Request, _ string) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/x-www-form-urlencoded" || r.URL.RawQuery != "" {
		http.Error(w, "Submit a URL-encoded form without query fields.", http.StatusBadRequest)
		return
	}
	if len(r.PostForm) != 3 || len(r.PostForm["csrf"]) != 1 || len(r.PostForm["value"]) != 1 || len(r.PostForm["operation"]) != 1 {
		http.Error(w, "Submit one CSRF token, one value and one operation.", http.StatusBadRequest)
		return
	}
	result, err := s.store.MatchTerm(r.Context(), r.PostForm.Get("value"), r.PostForm.Get("operation"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(result))
}
