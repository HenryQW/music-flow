package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) partialIdentifierReview(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := []string{"id"}
	if r.Method == "POST" {
		values = r.PostForm
		allowed = []string{"csrf", "id", "revision", "source", "consent"}
		if r.URL.RawQuery != "" {
			err = errors.New("candidate requests require body fields only")
		}
	}
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
		if len(values[key]) != 1 {
			err = errors.New("candidate request fields must occur exactly once")
		}
	}
	for key, v := range values {
		if !known[key] || len(v) != 1 || !utf8.ValidString(v[0]) {
			err = errors.New("candidate request fields must be known and occur exactly once")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "MusicBrainz identifier candidates", CSRF: csrf}
	if idErr == nil {
		p.Job, idErr = s.store.Get(id)
		if idErr != nil {
			jobReadError(w, r, idErr)
			return
		}
	}
	if err == nil && r.Method == "POST" {
		rev, e := strconv.Atoi(values.Get("revision"))
		switch {
		case e != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision"):
			err = errors.New("choose one canonical review revision")
		case values.Get("consent") != "yes":
			err = errors.New("separate consent to request candidates is required")
		default:
			var result flow.PartialIdentifierCandidates
			result, err = s.store.ReviewPartialIdentifiers(r.Context(), id, rev, values.Get("source"), true)
			if err == nil {
				p.PartialIdentifierCandidates = &result
			}
		}
	}
	status := http.StatusOK
	if err != nil {
		p.Error = err.Error()
		status = http.StatusBadRequest
	}
	s.render(w, p, status, "partial-identifier-review")
}
