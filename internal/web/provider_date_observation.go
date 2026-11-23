package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) providerDate(w http.ResponseWriter, r *http.Request, csrf string) {
	if r.Method == "GET" && len(r.URL.Query()["release"]) != 1 || r.Method == "POST" && (len(r.PostForm["release"]) != 1 || len(r.PostForm["snapshot"]) != 1 || len(r.PostForm["csrf"]) != 1 || len(r.PostForm["consent"]) > 1 || r.URL.RawQuery != "") {
		http.Error(w, "Choose one release and request.", http.StatusBadRequest)
		return
	}
	n, err := number(r, "release")
	if err != nil {
		http.Error(w, "Choose a release.", http.StatusBadRequest)
		return
	}
	var requestErr error
	if r.Method == "POST" {
		requestErr = s.store.ObserveProviderDate(r.Context(), n, r.PostForm.Get("snapshot"), len(r.PostForm["consent"]) == 1 && r.PostForm.Get("consent") == "yes")
		if requestErr == nil {
			http.Redirect(w, r, fmt.Sprintf("/release/date-observation?release=%d", n), http.StatusSeeOther)
			return
		}
		if errors.Is(requestErr, flow.ErrProviderDateOutcomeNotSaved) {
			http.Error(w, flow.ErrProviderDateOutcomeNotSaved.Error(), http.StatusInternalServerError)
			return
		}
		if r.Context().Err() != nil || errors.Is(requestErr, context.Canceled) || errors.Is(requestErr, context.DeadlineExceeded) {
			http.Error(w, "The request was canceled or timed out. Reload to review saved evidence.", http.StatusRequestTimeout)
			return
		}
	}
	observation, err := s.store.ProviderDate(n)
	if err != nil {
		releaseReadError(w, r, err)
		return
	}
	p := Page{Title: "Observe release date", CSRF: csrf, ProviderDate: observation}
	status := http.StatusOK
	if requestErr != nil {
		p.Error, status = requestErr.Error(), http.StatusBadRequest
	}
	s.render(w, p, status, "")
}
