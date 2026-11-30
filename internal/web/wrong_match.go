package web

import (
	"fmt"
	"net/http"
	"strconv"
)

func (s *Server) wrongMatchPage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Correct wrong match", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		if r.URL.RawQuery != "" || len(r.PostForm) != 3 || len(r.PostForm["id"]) != 1 || len(r.PostForm["revision"]) != 1 || len(r.PostForm["csrf"]) != 1 {
			err = fmt.Errorf("invalid correction form; reload before trying again")
		} else if rev, e := strconv.Atoi(r.PostForm.Get("revision")); e != nil || rev < 1 {
			err = fmt.Errorf("invalid track revision; reload before trying again")
		} else {
			err = s.store.ReopenWrongMatch(n, rev)
		}
		if err == nil {
			http.Redirect(w, r, fmt.Sprintf("/review?id=%d#identity", n), http.StatusSeeOther)
			return
		}
		p.Error, status = err.Error(), http.StatusBadRequest
	}
	if err = j.CanReopenWrongMatch(); err != nil {
		p.Blocked = err.Error()
	}
	s.render(w, p, status, "wrong-match-page")
}
