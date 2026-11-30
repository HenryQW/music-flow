package web

import (
	"fmt"
	"net/http"
	"strconv"
)

func (s *Server) discardInstrumentalDraft(w http.ResponseWriter, r *http.Request, _ string) {
	fields := []string{"csrf", "id", "revision", "source", "action"}
	if r.URL.RawQuery != "" || len(r.PostForm) != len(fields) || r.PostForm.Get("action") != "discard" {
		http.Error(w, "Use the discard button on the current review.", http.StatusBadRequest)
		return
	}
	for _, key := range fields {
		if len(r.PostForm[key]) != 1 {
			http.Error(w, "Incomplete or repeated discard fields. Reload the review.", http.StatusBadRequest)
			return
		}
	}
	n, err := id(r)
	rev, revErr := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || revErr != nil || rev < 1 {
		http.Error(w, "Invalid track or revision. Reload the review.", http.StatusBadRequest)
		return
	}
	if err = s.store.DiscardInstrumentalDraft(n, rev, r.PostForm.Get("source")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/review?id=%d&notice=Instrumental+draft+discarded.", n), http.StatusSeeOther)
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
			if e = s.store.SetInstrumental(n, rev, action == "verify", p.Note, true); e != nil {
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
