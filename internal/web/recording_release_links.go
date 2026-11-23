package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) recordingReleaseLinks(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := []string{"id"}
	if r.Method == "POST" {
		values = r.PostForm
		allowed = []string{"csrf", "id", "revision", "binding", "consent", "action"}
		if r.URL.RawQuery != "" {
			err = errors.New("URL observation submissions require body fields only")
		}
	}
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
		if len(values[key]) != 1 {
			err = errors.New("URL observation fields must occur exactly once")
		}
	}
	for key, v := range values {
		if !known[key] || len(v) != 1 {
			err = errors.New("URL observation fields must be known and occur exactly once")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "MusicBrainz release URL observation", CSRF: csrf}
	if err == nil && r.Method == "POST" {
		rev, e := strconv.Atoi(values.Get("revision"))
		switch {
		case e != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision"):
			err = errors.New("choose one canonical review revision")
		case values.Get("action") != "observe":
			err = errors.New("choose the explicit URL observation action")
		case values.Get("consent") != "yes":
			err = errors.New("separate MusicBrainz URL observation consent is required")
		default:
			err = s.store.ObserveRecordingReleaseLinks(r.Context(), id, rev, values.Get("binding"), true)
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/recordings/links?id=%d", id), http.StatusSeeOther)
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
	if err == nil && (p.Job.RecordingObservation() == nil || p.Job.RecordingObservation().Inspection.Preview == nil) {
		err = errors.New("select a recording and inspect a release before requesting URL relationships")
	}
	status := http.StatusOK
	if err != nil {
		p.Error = err.Error()
		status = http.StatusBadRequest
		p.CollectionSubmitted = url.Values{}
		for k, v := range values {
			if k != "csrf" && k != "binding" {
				p.CollectionSubmitted[k] = v
			}
		}
	}
	s.render(w, p, status, "recording-release-links")
}
