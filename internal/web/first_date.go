package web

import (
	"errors"
	"net/http"
	"strconv"
	"unicode/utf8"
)

func (s *Server) firstDatePage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Review first date", CSRF: csrf, Job: j}
	if tags := j.FirstDateTags(); len(tags) == 1 && len(tags["DATE"]) == 1 {
		p.DateValue = tags["DATE"][0]
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		p.DateValue, p.Note = r.PostForm.Get("date"), r.PostForm.Get("rationale")
		allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "source": true, "action": true, "date": true, "rationale": true}
		if r.URL.RawQuery != "" {
			err = errors.New("date form must not include query fields")
		}
		for k, values := range r.PostForm {
			if !allowed[k] || len(values) != 1 || !utf8.ValidString(values[0]) {
				err = errors.New("date form contains an unexpected, repeated or invalid field")
			}
		}
		for _, k := range []string{"csrf", "id", "revision", "source", "action"} {
			if len(r.PostForm[k]) != 1 {
				err = errors.New("date form is incomplete")
			}
		}
		rev, parseErr := strconv.Atoi(r.PostForm.Get("revision"))
		action := r.PostForm.Get("action")
		if parseErr != nil || rev < 1 || (action != "save" && action != "discard") {
			err = errors.New("choose a current date decision and give separate consent")
		}
		if action == "save" && (len(r.PostForm["date"]) != 1 || len(r.PostForm["rationale"]) != 1) {
			err = errors.New("date selection and rationale are required")
		}
		if action == "discard" && (len(r.PostForm["date"]) != 0 || len(r.PostForm["rationale"]) != 0) {
			err = errors.New("discard must not include a replacement selection")
		}
		if err == nil {
			err = s.store.SetFirstDate(n, rev, r.PostForm.Get("source"), p.DateValue, p.Note, action == "save", true)
		}
		if err == nil {
			target := "/review?id=" + strconv.FormatInt(n, 10)
			if action == "save" {
				target += "#approval"
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		p.Error, status = err.Error(), http.StatusBadRequest
		if current, e := s.store.Get(n); e == nil {
			p.Job = current
		}
	}
	s.render(w, p, status, "")
}
