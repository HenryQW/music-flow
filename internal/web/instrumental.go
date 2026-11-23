package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/HenryQW/music-flow/internal/flow"
)

// instrumentalDraft uses the ordinary review form, without approval consent.
// The store saves the edits and decision together only after every check.
func (s *Server) instrumentalDraft(w http.ResponseWriter, r *http.Request, csrf string) {
	s.reviewRevisionStep(w, r, csrf, "/review?id=%d#instrumental-draft", func(n int64, rev int, draft map[string]string) (int, error) {
		for _, key := range append([]string{"csrf", "id", "revision", "instrumental_source", "instrumental_action", "note"}, flow.Core...) {
			if len(r.PostForm[key]) != 1 {
				return rev, fmt.Errorf("review field %s is missing or repeated; reload before changing the instrumental draft", key)
			}
		}
		action := r.PostForm.Get("instrumental_action")
		if action != "save" && action != "discard" {
			return rev, errors.New("choose save or discard for the instrumental draft")
		}
		if len(r.PostForm["instrumental_accept"]) != 1 || r.PostForm.Get("instrumental_accept") != "yes" {
			return rev, errors.New("instrumental draft consent is required once for this separate draft action")
		}
		if len(r.PostForm["instrumental_note"]) != 1 {
			return rev, errors.New("instrumental draft evidence is missing or repeated")
		}
		err := s.store.SetInstrumentalDraft(n, rev, r.PostForm.Get("instrumental_source"), draft, action == "save", r.PostForm.Get("instrumental_note"), true)
		if err == nil {
			rev++
		}
		return rev, err
	})
}

func (s *Server) instrumentalPage(w http.ResponseWriter, r *http.Request, csrf string) {
	n, e := id(r)
	if e != nil {
		http.Error(w, "Choose a track.", 400)
		return
	}
	j, e := s.store.Get(n)
	if e != nil {
		jobReadError(w, r, e)
		return
	}
	p := Page{Title: "Instrumental status", CSRF: csrf, Job: j, Notice: r.URL.Query().Get("notice")}
	status := 200
	if r.Method == http.MethodPost {
		p.Note = r.FormValue("note")
		rev, err := strconv.Atoi(r.FormValue("revision"))
		action := r.FormValue("action")
		switch {
		case err != nil:
			p.Error = "Invalid track version. Reload before continuing."
		case action != "verify" && action != "withdraw":
			p.Error = "Choose verification or withdrawal."
		default:
			if e = s.store.SetInstrumental(n, rev, action == "verify", p.Note, r.FormValue("accept") == "yes"); e != nil {
				p.Error = e.Error()
			}
		}
		if p.Error == "" {
			http.Redirect(w, r, "/instrumental?id="+strconv.FormatInt(n, 10)+"&notice=Instrumental+status+saved.+No+media+changed+or+work+queued.", 303)
			return
		}
		status = 400
	}
	if e = j.CanSetInstrumental(); e != nil {
		p.Blocked = e.Error()
	}
	s.render(w, p, status, "")
}
