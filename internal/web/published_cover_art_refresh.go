package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

func positiveCanonicalInt(value string) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || strconv.Itoa(n) != value {
		return 0, errors.New("invalid number")
	}
	return n, nil
}

func (s *Server) publishedCoverArtRefresh(w http.ResponseWriter, r *http.Request, csrf string) {
	apply := r.URL.Path == "/refresh/cover-art/apply"
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true}
	if apply {
		allowed["preview"], allowed["digest"], allowed["embed"] = true, true, true
	} else {
		allowed["retention"] = true
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "Artwork refresh accepts body fields only.", http.StatusBadRequest)
		return
	}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			http.Error(w, "Artwork refresh fields must be known and occur once.", http.StatusBadRequest)
			return
		}
	}
	for key := range allowed {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, "Artwork refresh fields must occur once.", http.StatusBadRequest)
			return
		}
	}
	id, idErr := flow.ParseCollectionID(r.PostForm.Get("id"))
	rev, revErr := positiveCanonicalInt(r.PostForm.Get("revision"))
	var number int
	var err error
	if apply {
		number, err = positiveCanonicalInt(r.PostForm.Get("preview"))
	}
	if idErr != nil || revErr != nil || err != nil {
		http.Error(w, "Invalid artwork track, revision or preview.", http.StatusBadRequest)
		return
	}
	if apply {
		err = s.store.ApplyPublishedCoverArt(id, rev, number, r.PostForm.Get("digest"), r.PostForm.Get("embed"))
	} else {
		err = s.store.PreviewPublishedCoverArt(r.Context(), id, rev, r.PostForm.Get("retention"))
	}
	if err == nil {
		next := fmt.Sprintf("/refresh?id=%d#cover-art-refresh", id)
		if apply {
			next = jobURLWithNotice(id, "Artwork saved. Use Rebuild to queue a new listening copy.")
		}
		http.Redirect(w, r, next, http.StatusSeeOther)
		return
	}
	p, getErr := s.refreshView(csrf, id)
	if getErr != nil {
		jobReadError(w, r, getErr)
		return
	}
	p.Error = err.Error()
	p.CoverArtRefreshError = true
	s.render(w, p, http.StatusBadRequest, "")
}

func (s *Server) publishedCoverArtImage(w http.ResponseWriter, r *http.Request, _ string) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 3 || len(query["id"]) != 1 || len(query["revision"]) != 1 || len(query["preview"]) != 1 {
		http.Error(w, "Invalid artwork request.", http.StatusBadRequest)
		return
	}
	id, idErr := flow.ParseCollectionID(query.Get("id"))
	rev, revErr := positiveCanonicalInt(query.Get("revision"))
	number, numberErr := positiveCanonicalInt(query.Get("preview"))
	if idErr != nil || revErr != nil || numberErr != nil {
		http.Error(w, "Invalid artwork request.", http.StatusBadRequest)
		return
	}
	j, err := s.store.Get(id)
	if err != nil || j.Revision != rev || j.CoverArtRefresh == nil || j.CoverArtRefresh.Number != number || j.CoverArtRefresh.Revision != rev {
		http.NotFound(w, r)
		return
	}
	which := "old"
	if r.URL.Path == "/refresh/cover-art/new" {
		which = "new"
	}
	data, mediaType, err := s.store.PublishedCoverArtBytes(id, which)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	j, err = s.store.Get(id)
	if err != nil || j.Revision != rev || j.CoverArtRefresh == nil || j.CoverArtRefresh.Number != number || j.CoverArtRefresh.Revision != rev {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
