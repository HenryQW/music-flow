package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/HenryQW/music-flow/internal/flow"
)

func (s *Server) firstGenrePage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, err := id(r)
	if err != nil {
		http.Error(w, "Choose a track.", http.StatusBadRequest)
		return
	}
	j, err := s.store.Get(n)
	if err != nil {
		jobReadError(w, r, err)
		return
	}
	p := Page{Title: "Review first genre", CSRF: csrf, Job: j}
	if tags := j.FirstGenreTags(); len(tags) == 1 && len(tags["GENRE"]) == 1 {
		p.GenreValue = tags["GENRE"][0]
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		p.GenreValue, p.Note = r.PostForm.Get("genre"), r.PostForm.Get("rationale")
		action := r.PostForm.Get("action")
		allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "action": true}
		if action == "save" || action == "discard" {
			allowed["source"], allowed["genre"], allowed["rationale"] = true, true, true
		} else if action == "itunes-save" {
			allowed["binding"], allowed["order"], allowed["rationale"] = true, true, true
		}
		if r.URL.RawQuery != "" {
			err = errors.New("genre form must not include query fields")
		}
		for k, values := range r.PostForm {
			if !allowed[k] || len(values) != 1 || !utf8.ValidString(values[0]) {
				err = errors.New("genre form contains an unexpected, repeated or invalid field")
			}
		}
		for _, k := range []string{"csrf", "id", "revision", "action"} {
			if len(r.PostForm[k]) != 1 {
				err = errors.New("genre form is incomplete")
			}
		}
		rev, parseErr := strconv.Atoi(r.PostForm.Get("revision"))
		if parseErr != nil || rev < 1 || (action != "save" && action != "discard" && action != "itunes-save" && action != "itunes-discard") {
			err = errors.New("choose a current genre decision and give separate consent")
		}
		if action == "save" && (len(r.PostForm["genre"]) != 1 || len(r.PostForm["rationale"]) != 1) {
			err = errors.New("genre selection and rationale are required")
		}
		if action == "discard" && (len(r.PostForm["genre"]) != 0 || len(r.PostForm["rationale"]) != 0) {
			err = errors.New("discard must not include a replacement selection")
		}
		if (action == "save" || action == "discard") && len(r.PostForm["source"]) != 1 {
			err = errors.New("source is required")
		}
		if action == "itunes-save" && (len(r.PostForm["binding"]) != 1 || len(r.PostForm["order"]) != 1 || len(r.PostForm["rationale"]) != 1) {
			err = errors.New("edition, source order and descriptive rationale are required")
		}
		if err == nil {
			switch action {
			case "itunes-save":
				err = s.store.ReviewITunesGenre(n, rev, r.PostForm.Get("binding"), r.PostForm.Get("order"), p.Note, true)
			case "itunes-discard":
				err = s.store.DiscardITunesGenre(n, rev, true)
			default:
				err = s.store.SetFirstGenre(n, rev, r.PostForm.Get("source"), p.GenreValue, p.Note, action == "save", true)
			}
		}
		if err == nil {
			http.Redirect(w, r, "/review?id="+strconv.FormatInt(n, 10), http.StatusSeeOther)
			return
		}
		p.Error, status = err.Error(), http.StatusBadRequest
		if current, e := s.store.Get(n); e == nil {
			p.Job = current
		}
	}
	if _, binding, genre, order, e := s.store.ITunesGenrePage(n); e == nil {
		p.ITunesEditionToken, p.ITunesGenre, p.ITunesGenreOrder = binding, genre, strings.Join(order, "|")
		p.ITunesGenreAvailable = true
	} else if errors.Is(e, flow.ErrITunesGenreRead) {
		p.Error = "Cannot check iTunes genre evidence because saved jobs could not be read."
		status = http.StatusInternalServerError
	} else if errors.Is(e, flow.ErrITunesGenreSource) {
		p.Error = "Cannot verify the current source. Check the source and scan it again before reviewing iTunes genre."
		status = http.StatusConflict
	}
	s.render(w, p, status, "")
}
