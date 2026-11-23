package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) recordingGenres(w http.ResponseWriter, r *http.Request, csrf string) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	allowed := []string{"id"}
	if r.Method == "POST" {
		values = r.PostForm
		allowed = []string{"csrf", "id", "revision", "consent", "action"}
		switch values.Get("action") {
		case "observe":
			allowed = append(allowed, "binding")
		case "choose":
			allowed = append(allowed, "binding", "index", "note")
		case "resolve":
			allowed = append(allowed, "order")
		case "discard":
		default:
			err = errors.New("choose an explicit recording genre action")
		}
		if r.URL.RawQuery != "" {
			err = errors.New("recording genre submissions require body fields only")
		}
	}
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
		if len(values[key]) != 1 {
			err = errors.New("recording genre fields must occur exactly once")
		}
	}
	for key, v := range values {
		if !known[key] || len(v) != 1 || !utf8.ValidString(v[0]) {
			err = errors.New("recording genre fields must be known and occur exactly once")
		}
	}
	id, idErr := flow.ParseCollectionID(values.Get("id"))
	if idErr != nil {
		err = errors.New("choose one canonical job identifier")
	}
	p := Page{Title: "MusicBrainz recording genre observation", CSRF: csrf, Settings: s.store.Settings()}
	if err == nil && r.Method == "POST" {
		rev, e := strconv.Atoi(values.Get("revision"))
		switch {
		case e != nil || rev < 1 || strconv.Itoa(rev) != values.Get("revision"):
			err = errors.New("choose one canonical review revision")
		case values.Get("consent") != "yes":
			err = errors.New("separate consent for this recording genre action is required")
		default:
			switch values.Get("action") {
			case "observe":
				err = s.store.ObserveRecordingGenres(r.Context(), id, rev, values.Get("binding"), true)
			case "choose":
				index, e := strconv.Atoi(values.Get("index"))
				if e != nil || index < 0 || strconv.Itoa(index) != values.Get("index") {
					err = errors.New("choose one exact observed genre")
				} else {
					err = s.store.ReviewRecordingGenre(id, rev, values.Get("binding"), index, values.Get("note"), true)
				}
			case "resolve":
				err = s.store.ResolveRecordingGenres(id, rev, values.Get("order"), true)
			case "discard":
				err = s.store.DiscardRecordingGenre(id, rev, true)
			}
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review/recordings/genres?id=%d", id), http.StatusSeeOther)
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
	if err == nil && p.Job.RecordingGenreToken() == "" && p.Job.DraftRecordingGenre == nil {
		err = errors.New("save a separate current recording identity draft before requesting recording genres")
	}
	status := http.StatusOK
	if err != nil {
		p.Error = err.Error()
		status = http.StatusBadRequest
	}
	s.render(w, p, status, "recording-genres")
}
