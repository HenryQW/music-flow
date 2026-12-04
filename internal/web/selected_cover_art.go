package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) selectedCoverArt(w http.ResponseWriter, r *http.Request, csrf string) {
	v := r.PostForm
	action := v.Get("action")
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "action": true}
	if action == "request" {
		for _, k := range []string{"binding", "image", "edition", "rights"} {
			allowed[k] = true
		}
	}
	if action == "authorize" {
		allowed["digest"], allowed["embed"] = true, true
	}
	var err error
	if r.URL.RawQuery != "" {
		err = errors.New("artwork submissions require body fields only")
	}
	for key := range allowed {
		if len(v[key]) != 1 {
			err = errors.New("artwork fields must occur exactly once")
		}
	}
	for key, values := range v {
		if !allowed[key] || len(values) != 1 {
			err = errors.New("artwork fields must be known and occur exactly once")
		}
	}
	id, idErr := flow.ParseCollectionID(v.Get("id"))
	rev, revErr := strconv.Atoi(v.Get("revision"))
	if idErr != nil || revErr != nil || rev < 1 || strconv.Itoa(rev) != v.Get("revision") {
		err = errors.New("choose a valid job and review revision")
	}
	if err == nil {
		switch action {
		case "request":
			err = s.store.RequestSelectedCoverArt(r.Context(), id, rev, v.Get("binding"), v.Get("image"), v.Get("edition"), v.Get("rights"))
		case "authorize":
			err = s.store.AuthorizeSelectedCoverArt(id, rev, v.Get("digest"), v.Get("embed"))
		case "discard":
			err = s.store.DiscardSelectedCoverArt(id, rev)
		default:
			err = errors.New("choose a valid artwork action")
		}
	}
	if err == nil {
		http.Redirect(w, r, fmt.Sprintf("/review/recordings/cover-art?id=%d", id), http.StatusSeeOther)
		return
	}
	p := Page{Title: "Cover Art Archive image", CSRF: csrf, Error: err.Error(), CollectionSubmitted: map[string][]string{}}
	for key, values := range v {
		if key != "csrf" && key != "binding" {
			p.CollectionSubmitted[key] = values
		}
	}
	if idErr == nil {
		p.Job, idErr = s.store.Get(id)
		if idErr != nil {
			jobReadError(w, r, idErr)
			return
		}
	}
	s.render(w, p, http.StatusBadRequest, "recording-cover-art")
}

func (s *Server) selectedCoverArtImage(w http.ResponseWriter, r *http.Request, _ string) {
	query, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil || len(query) != 1 || len(query["id"]) != 1 {
		http.Error(w, "Invalid artwork request.", http.StatusBadRequest)
		return
	}
	id, err := flow.ParseCollectionID(query.Get("id"))
	if err != nil {
		http.Error(w, "Invalid artwork request.", http.StatusBadRequest)
		return
	}
	data, mediaType, err := s.store.SelectedCoverArtBytes(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
