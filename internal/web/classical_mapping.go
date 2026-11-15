package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) classicalMapping(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := []string{"id"}
	if r.Method == "POST" {
		values = r.PostForm
		allowed = append(allowed, "csrf", "revision", "source", "authority", "principals", "performer_consent", "mapping_consent")
		if r.URL.RawQuery != "" {
			err = errors.New("classical mapping submissions require body fields only")
		}
	}
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
		if len(values[key]) != 1 {
			err = fmt.Errorf("mapping field %s is required exactly once", key)
		}
	}
	for key, entries := range values {
		if !known[key] || len(entries) != 1 {
			err = errors.New("mapping fields must be known and supplied exactly once")
		}
	}
	n, idErr := strconv.ParseInt(values.Get("id"), 10, 64)
	if idErr != nil || n < 1 {
		err = errors.New("choose one exact job for classical mapping")
	}
	if r.Method == "POST" && err == nil {
		var revision int
		revision, err = strconv.Atoi(values.Get("revision"))
		if err == nil && revision < 1 {
			err = errors.New("invalid mapping review revision")
		}
		var principals []flow.PrincipalCredit
		if err == nil {
			principals, err = flow.ParsePrincipalCredits(values.Get("principals"))
		}
		if err == nil {
			err = s.store.SaveClassicalMapping(n, revision, values.Get("source"), values.Get("authority"), principals, values.Get("performer_consent") == "yes", values.Get("mapping_consent") == "yes")
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review?id=%d", n), http.StatusSeeOther)
			return
		}
	}
	p := Page{Title: "Classical mapping", CSRF: csrf}
	if n > 0 && idErr == nil {
		var readErr error
		p.ClassicalMapping, readErr = s.store.ClassicalMappingPreview(n)
		if readErr != nil {
			p.ClassicalMapping.Problem = readErr.Error()
			if err == nil {
				err = readErr
			}
		}
	}
	status := http.StatusOK
	if err != nil {
		p.Error, status = err.Error(), http.StatusBadRequest
		p.MappingSubmitted = url.Values{}
		for key, entries := range values {
			if key != "csrf" {
				p.MappingSubmitted[key] = entries
			}
		}
	}
	s.render(w, p, status, "")
}
