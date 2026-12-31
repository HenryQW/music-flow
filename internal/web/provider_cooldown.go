package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
)

// recoverProviderCooldown handles recovery from the Repair page. It
// changes only the saved cooldown and sends no provider request.
func (s *Server) recoverProviderCooldown(w http.ResponseWriter, r *http.Request, csrf string) {
	var err error
	for key, values := range r.PostForm {
		if !slices.Contains([]string{"csrf", "provider", "observed"}, key) || len(values) != 1 {
			err = errors.New("cooldown recovery fields must be known and occur at most once; nothing was changed")
		}
	}
	if err == nil && (!r.PostForm.Has("provider") || !r.PostForm.Has("observed")) {
		err = errors.New("reload Repair and choose one listed provider; nothing was changed")
	}
	notice := ""
	if err == nil {
		notice, err = s.store.RecoverProviderCooldown(r.PostForm.Get("provider"), r.PostForm.Get("observed"), true)
	}
	if err != nil {
		p := s.repairPage(csrf)
		p.Error = err.Error()
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	http.Redirect(w, r, "/repair?notice="+url.QueryEscape(notice), http.StatusSeeOther)
}
