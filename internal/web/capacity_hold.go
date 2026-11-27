package web

import (
	"net/http"
	"net/url"
	"strconv"
)

func (s *Server) capacityHold(w http.ResponseWriter, r *http.Request, csrf string) {
	p := Page{Title: "Review capacity hold", CSRF: csrf}
	var status = http.StatusOK
	var n int64
	if r.Method == http.MethodPost {
		form := r.PostForm
		n, _ = strconv.ParseInt(form.Get("id"), 10, 64)
		if n < 1 || r.URL.RawQuery != "" || len(form["id"]) != 1 || len(form["csrf"]) != 1 ||
			len(form["token"]) != 1 || len(form["rationale"]) != 1 || len(form["confirm"]) > 1 {
			http.Error(w, "Invalid capacity hold form. Reload Jobs and review the hold again.", http.StatusBadRequest)
			return
		}
		restart, err := s.store.ReleaseCapacityHold(n, form.Get("token"), form.Get("rationale"), form.Get("confirm") == "yes")
		if err == nil {
			notice := "Capacity hold released. History records your decision."
			if restart {
				notice += " Restart the service to recover the interrupted job."
			}
			target := "/jobs?notice=" + url.QueryEscape(notice)
			if r.Header.Get("HX-Request") == "true" {
				w.Header().Set("HX-Redirect", target)
				w.WriteHeader(http.StatusNoContent)
			} else {
				http.Redirect(w, r, target, http.StatusSeeOther)
			}
			return
		}
		p.Blocked = "Release refused. " + err.Error()
		status = http.StatusBadRequest
	} else {
		var err error
		n, err = id(r)
		if err != nil {
			http.Error(w, "Choose a job with a capacity hold.", http.StatusBadRequest)
			return
		}
	}
	p.Job.ID = n
	review, err := s.store.CapacityHoldReview(n)
	if err != nil {
		if p.Blocked == "" {
			p.Blocked = err.Error()
		}
		status = http.StatusBadRequest
	}
	p.CapacityHold = review
	fragment := ""
	if r.Header.Get("HX-Request") == "true" {
		fragment = "capacity-hold-panel"
	}
	s.render(w, p, status, fragment)
}
