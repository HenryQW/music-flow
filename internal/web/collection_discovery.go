package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

// collectionDiscovery uses a separate small form. It consumes no main-review
// fields, candidate selection, title/artist evidence or processing consent.
func (s *Server) collectionDiscovery(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := []string{"id"}
	if r.Method == "POST" {
		values = r.PostForm
		allowed = []string{"csrf", "id", "revision", "binding", "store", "collection", "action", "consent"}
		if r.URL.RawQuery != "" {
			err = errors.New("collection submissions require body fields only")
		}
	}
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
		if len(values[key]) != 1 {
			err = errors.New("collection fields must occur exactly once")
		}
	}
	for key, entries := range values {
		if !known[key] || len(entries) != 1 {
			err = errors.New("collection fields must be known and occur exactly once")
		}
	}
	n, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "Numeric collection discovery", CSRF: csrf}
	if err == nil && r.Method == "POST" {
		rev, revErr := strconv.Atoi(values.Get("revision"))
		switch {
		case revErr != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision"):
			err = errors.New("choose one canonical review revision")
		case values.Get("action") != "find" && values.Get("action") != "retry":
			err = errors.New("choose one collection discovery action")
		case values.Get("consent") != "yes":
			err = errors.New("separate collection lookup consent is required")
		default:
			err = s.store.DiscoverCollection(r.Context(), n, rev, values.Get("binding"), values.Get("store"), values.Get("collection"), values.Get("action") == "retry")
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review?id=%d#lookup", n), http.StatusSeeOther)
			return
		}
	}
	if idErr == nil {
		p.Job, idErr = s.store.Get(n)
		if idErr != nil && err == nil {
			err = idErr
		}
		if err == nil && !p.Job.CanLookup() {
			err = errors.New("numeric collection discovery requires an unapproved Review")
		}
	}
	status := http.StatusOK
	if err != nil {
		p.Error, p.Blocked, status = err.Error(), "Submitted values are read-only. Reload the separate page before a new request.", http.StatusBadRequest
		p.CollectionSubmitted = url.Values{}
		for key, entries := range values {
			if key != "csrf" && key != "binding" {
				p.CollectionSubmitted[key] = entries
			}
		}
	}
	s.render(w, p, status, "")
}
