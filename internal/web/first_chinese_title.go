package web

import (
	"errors"
	"net/http"
	"strconv"
)

// firstChineseFields admits only body-only, singleton controls for this action.
func firstChineseFields(r *http.Request) (int, string, error) {
	if r.URL.RawQuery != "" {
		return 0, "", errors.New("conversion form must not include query fields")
	}
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "action": true, "evidence": true, "chinese": true, "credit_evidence": true, "credit_consent": true, "accept": true}
	for k, values := range r.PostForm {
		if !allowed[k] || len(values) != 1 {
			return 0, "", errors.New("conversion form contains an unexpected or repeated field")
		}
	}
	for _, k := range []string{"csrf", "id", "revision", "action"} {
		if len(r.PostForm[k]) != 1 {
			return 0, "", errors.New("conversion form is incomplete")
		}
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev < 1 {
		return 0, "", errors.New("invalid review revision")
	}
	action := r.PostForm.Get("action")
	switch action {
	case "preview":
		if len(r.PostForm["evidence"]) != 1 || len(r.PostForm["accept"]) != 0 {
			return 0, "", errors.New("invalid preview fields")
		}
	case "save", "discard":
		if len(r.PostForm["evidence"]) != 0 || len(r.PostForm["chinese"]) != 0 || len(r.PostForm["credit_evidence"]) != 0 || len(r.PostForm["credit_consent"]) != 0 {
			return 0, "", errors.New("invalid conversion decision fields")
		}
	default:
		return 0, "", errors.New("choose a conversion action")
	}
	return rev, action, nil
}

func (s *Server) firstChineseTitlePage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Convert first title", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, action, e := firstChineseFields(r)
		if e == nil {
			switch action {
			case "preview":
				e = s.store.PreviewFirstImportedChineseTitle(r.Context(), n, rev, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes", r.PostForm.Get("credit_evidence"), r.PostForm.Get("credit_consent") == "yes")
			case "save":
				e = s.store.SaveFirstChineseTitle(n, rev, r.PostForm.Get("accept") == "yes")
			case "discard":
				e = s.store.DiscardFirstChineseTitle(n, rev, r.PostForm.Get("accept") == "yes")
			}
		}
		if e == nil {
			target := "/review/convert-title?id=" + strconv.FormatInt(n, 10)
			if action == "save" || action == "discard" {
				target = "/review?id=" + strconv.FormatInt(n, 10)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		p.Error, p.Note, p.TitleNote, status = e.Error(), r.PostForm.Get("evidence"), r.PostForm.Get("credit_evidence"), http.StatusBadRequest
		if current, e := s.store.Get(n); e == nil {
			p.Job = current
		}
	}
	s.render(w, p, status, "")
}
