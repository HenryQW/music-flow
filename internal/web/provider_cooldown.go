package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
)

// recoverProviderCooldown handles recovery from the Jobs hold notice. It
// changes only the saved cooldown and sends no provider request.
func (s *Server) recoverProviderCooldown(w http.ResponseWriter, r *http.Request, csrf string) {
	var err error
	for key, values := range r.PostForm {
		if !slices.Contains([]string{"csrf", "provider", "observed", "consent"}, key) || len(values) != 1 {
			err = errors.New("cooldown recovery fields must be known and occur at most once; nothing was changed")
		}
	}
	if err == nil && (!r.PostForm.Has("provider") || !r.PostForm.Has("observed")) {
		err = errors.New("reload Jobs and choose one listed provider; nothing was changed")
	}
	notice := ""
	if err == nil {
		notice, err = s.store.RecoverProviderCooldown(r.PostForm.Get("provider"), r.PostForm.Get("observed"), r.PostForm.Get("consent") == "yes")
	}
	if err != nil {
		p, _ := s.jobPage(csrf)
		p.Error = err.Error()
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, "/jobs?notice="+url.QueryEscape(notice), http.StatusSeeOther)
}
