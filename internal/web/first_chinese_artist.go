package web

import (
	"errors"
	"net/http"
	"strconv"
)

func firstArtistConversionFields(r *http.Request) (int, string, error) {
	if r.URL.RawQuery != "" {
		return 0, "", errors.New("conversion form must not include query fields")
	}
	allowed := map[string]bool{"csrf": true, "id": true, "revision": true, "action": true, "evidence": true, "chinese": true, "accept": true, "index": true, "credit_evidence": true, "credit_consent": true}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			return 0, "", errors.New("conversion form contains an unexpected or repeated field")
		}
	}
	for _, key := range []string{"csrf", "id", "revision", "action"} {
		if len(r.PostForm[key]) != 1 {
			return 0, "", errors.New("conversion form is incomplete")
		}
	}
	rev, err := strconv.Atoi(r.PostForm.Get("revision"))
	if err != nil || rev < 1 {
		return 0, "", errors.New("invalid track revision; reload before conversion")
	}
	action := r.PostForm.Get("action")
	switch action {
	case "preview":
		if len(r.PostForm["index"]) != 1 || len(r.PostForm["evidence"]) != 1 || len(r.PostForm["accept"]) != 0 {
			return 0, "", errors.New("invalid conversion preview fields")
		}
	case "save", "discard":
		if len(r.PostForm["index"]) != 0 || len(r.PostForm["evidence"]) != 0 || len(r.PostForm["chinese"]) != 0 || len(r.PostForm["credit_evidence"]) != 0 || len(r.PostForm["credit_consent"]) != 0 {
			return 0, "", errors.New("invalid conversion decision fields")
		}
	default:
		return 0, "", errors.New("choose a conversion action")
	}
	return rev, action, nil
}

func (s *Server) firstChineseArtistPage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Convert first artist", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, action, e := firstArtistConversionFields(r)
		if e == nil {
			switch action {
			case "preview":
				index, parseErr := strconv.Atoi(r.PostForm.Get("index"))
				if parseErr != nil {
					index = -1
				}
				if j.DraftArtistResolution != nil && j.DraftArtistResolution.Provider == "imported" {
					e = s.store.PreviewImportedFirstChineseArtist(r.Context(), n, rev, index, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes", r.PostForm.Get("credit_evidence"), r.PostForm.Get("credit_consent") == "yes")
				} else if len(r.PostForm["credit_evidence"]) != 0 || len(r.PostForm["credit_consent"]) != 0 {
					e = errors.New("imported credit fields require an imported winner")
				} else {
					e = s.store.PreviewFirstChineseArtist(r.Context(), n, rev, index, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
				}
			case "save":
				e = s.store.SaveFirstChineseArtist(n, rev, r.PostForm.Get("accept") == "yes")
			case "discard":
				e = s.store.DiscardFirstChineseArtist(n, rev, r.PostForm.Get("accept") == "yes")
			}
		}
		if e == nil {
			target := "/review/convert-artist?id=" + strconv.FormatInt(n, 10)
			if action == "save" || action == "discard" {
				target = "/review?id=" + strconv.FormatInt(n, 10)
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		p.Error, status = e.Error(), http.StatusBadRequest
		if action == "preview" {
			p.Note = r.PostForm.Get("evidence")
		}
		if current, getErr := s.store.Get(n); getErr == nil {
			j = current
			p.Job = current
		}
	}
	s.render(w, p, status, "")
}
