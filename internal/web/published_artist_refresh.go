package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Separate ordinary forms cannot consume title, identity or historic consent.
func (s *Server) publishedArtistRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	apply := r.URL.Path == "/refresh/artists/apply"
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "artist_order": true}
	required := []string{"csrf", "id", "revision", "artist_order"}
	if apply {
		for _, key := range []string{"preview", "artist_preview", "artist_note", "applicability_note", "artist_accept", "representation_accept", "applicability_accept"} {
			allowed[key] = true
		}
		required = append(required, "preview", "artist_preview", "artist_note")
	} else {
		allowed["lookup_accept"] = true
	}
	var err error
	if r.URL.RawQuery != "" {
		err = errors.New("artist refresh accepts body-only fields; reload the exact preview")
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			err = fmt.Errorf("artist refresh field %s is unexpected or repeated", key)
		}
	}
	for _, key := range required {
		if len(r.PostForm[key]) != 1 {
			err = fmt.Errorf("artist refresh field %s is required once", key)
		}
	}
	n, idErr := strconv.ParseInt(r.PostForm.Get("id"), 10, 64)
	rev, revErr := strconv.Atoi(r.PostForm.Get("revision"))
	if idErr != nil || n < 1 || revErr != nil || rev < 1 {
		err = errors.New("invalid artist track or revision")
	}
	if err == nil {
		if apply {
			number, e := strconv.Atoi(r.PostForm.Get("preview"))
			if e != nil || number < 1 {
				err = errors.New("invalid artist preview generation")
			} else {
				err = s.store.ApplyPriorityArtistRefresh(n, rev, number, r.PostForm.Get("artist_order"), r.PostForm.Get("artist_preview"), r.PostForm.Get("artist_note"), r.PostForm.Get("applicability_note"), r.PostForm.Get("artist_accept") == "yes", r.PostForm.Get("representation_accept") == "yes", r.PostForm.Get("applicability_accept") == "yes")
			}
		} else if r.PostForm.Get("lookup_accept") != "yes" {
			err = errors.New("confirm the explicit fresh artist lookup separately")
		} else {
			err = s.store.PreviewPriorityArtistRefresh(r.Context(), n, rev, r.PostForm.Get("artist_order"))
		}
	}
	if err == nil {
		next := fmt.Sprintf("/refresh?id=%d#artist-preview", n)
		if apply {
			next = "/jobs?notice=" + url.QueryEscape("Artist refresh approved and queued. Previous files stay until validated replacement.")
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	p, getErr := s.refreshView(csrf, n)
	p.Error = err.Error()
	p.ArtistRefreshSubmitted = url.Values{}
	for key, values := range r.PostForm {
		if key != "csrf" {
			p.ArtistRefreshSubmitted[key] = values
		}
	}
	if getErr != nil {
		s.render(w, p, http.StatusBadRequest, "published-artist-refusal")
		return
	}
	s.render(w, p, http.StatusBadRequest, "")
}
