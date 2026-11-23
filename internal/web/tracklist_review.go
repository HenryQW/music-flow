package web

import (
	"net/http"
	"net/url"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) tracklistReview(w http.ResponseWriter, r *http.Request, csrf string) {
	p := Page{Title: "Tracklist evidence", CSRF: csrf}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err == nil && (len(values) != 1 || len(values["id"]) != 1) {
		err = http.ErrNotSupported
	}
	var id int64
	if err == nil {
		id, err = flow.ParseCollectionID(values.Get("id"))
	}
	if err == nil {
		p.TracklistEvidence, err = s.store.TracklistReview(id)
	}
	if err != nil {
		p.Error = "Tracklist evidence is unavailable: " + err.Error()
		s.render(w, p, http.StatusBadRequest, "")
		return
	}
	p.Job.ID = id
	s.render(w, p, http.StatusOK, "")
}
