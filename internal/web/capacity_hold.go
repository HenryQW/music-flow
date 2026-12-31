package web

import (
	"errors"
	"log"
	"net/http"
	"net/url"

	"github.com/HenryQW/music-flow/internal/flow"
)

func capacityHoldReason(id int64, err error) string {
	log.Printf("capacity hold for job %d: %v", id, err)
	var refusal flow.CapacityHoldRefusal
	if errors.As(err, &refusal) {
		return refusal.Reason
	}
	return "The capacity hold could not be checked or updated. See the server log."
}

func (s *Server) capacityHold(w http.ResponseWriter, r *http.Request, csrf string) {
	p := Page{Title: "Review capacity hold", CSRF: csrf}
	var status = http.StatusOK
	n, err := id(r)
	if r.Method == http.MethodPost {
		form := r.PostForm
		if err != nil || r.URL.RawQuery != "" || len(form["id"]) != 1 || len(form["csrf"]) != 1 ||
			len(form["token"]) != 1 || len(form["rationale"]) != 1 || len(form["confirm"]) > 1 ||
			len(form["action"]) != 1 || form.Get("action") != "release" {
			http.Error(w, "Invalid capacity hold form. Reload Songs and review the hold again.", http.StatusBadRequest)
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
		p.Blocked = "Release refused. " + capacityHoldReason(n, err)
		status = http.StatusBadRequest
	} else if err != nil {
		http.Error(w, "Choose a job with a capacity hold.", http.StatusBadRequest)
		return
	}
	p.Job.ID = n
	review, err := s.store.CapacityHoldReview(n)
	if err != nil {
		reason := capacityHoldReason(n, err)
		var refusal flow.CapacityHoldRefusal
		p.HoldFinal = errors.As(err, &refusal) && refusal.Final
		if p.Blocked == "" {
			p.Blocked = reason
		}
		if review.Token == "" {
			status = http.StatusBadRequest
		}
	}
	p.CapacityHold = review
	fragment := ""
	if r.Header.Get("HX-Request") == "true" {
		fragment = "capacity-hold-panel"
	}
	s.render(w, p, status, fragment)
}
