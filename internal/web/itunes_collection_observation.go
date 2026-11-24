package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

// This form cannot submit review choices or authorize processing.
func (s *Server) itunesCollectionObservation(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := []string{"id"}
	if r.Method == "POST" {
		values = r.PostForm
		allowed = []string{"csrf", "id", "revision", "binding", "consent"}
		if r.URL.RawQuery != "" {
			err = errors.New("observation submissions require body fields only")
		}
	}
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
		if len(values[key]) != 1 {
			err = errors.New("observation fields must occur exactly once")
		}
	}
	for key, entries := range values {
		if !known[key] || len(entries) != 1 {
			err = errors.New("observation fields must be known and occur exactly once")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "iTunes collection observation", CSRF: csrf}
	if err == nil && r.Method == "POST" {
		rev, revErr := strconv.Atoi(values.Get("revision"))
		switch {
		case revErr != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision"):
			err = errors.New("choose one canonical review revision")
		case values.Get("consent") != "yes":
			err = errors.New("separate iTunes collection observation consent is required")
		default:
			err = s.store.ObserveITunesCollection(r.Context(), id, rev, values.Get("binding"), true)
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/collection-observation?id=%d", id), http.StatusSeeOther)
			return
		}
	}
	if idErr == nil {
		p.Job, idErr = s.store.Get(id)
		if idErr != nil {
			jobReadError(w, r, idErr)
			return
		}
	}
	status := http.StatusOK
	if err != nil {
		p.Error, p.Blocked, status = err.Error(), "Reload this page before a new request. Earlier evidence remains separate.", http.StatusBadRequest
	}
	s.render(w, p, status, "")
}
