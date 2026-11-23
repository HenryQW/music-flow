package web

import (
	"net/http"
	"strconv"
)

func (s *Server) publishedChineseGenrePage(w http.ResponseWriter, r *http.Request, csrf string) {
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
	p := Page{Title: "Convert Chinese genre", CSRF: csrf, Job: j}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		rev, action, e := artistConversionFields(r)
		if e == nil {
			switch action {
			case "preview":
				index, parseErr := strconv.Atoi(r.PostForm.Get("index"))
				if parseErr != nil {
					index = -1
				}
				e = s.store.PreviewPublishedChineseGenreConversion(r.Context(), n, rev, index, r.PostForm.Get("evidence"), r.PostForm.Get("chinese") == "yes")
			case "apply":
				e = s.store.ApplyPublishedChineseGenreConversion(n, rev, r.PostForm.Get("same_identity") == "yes", r.PostForm.Get("accept") == "yes")
			}
		}
		if e == nil {
			target := "/convert-genre?id=" + strconv.FormatInt(n, 10)
			if action == "apply" {
				target = "/jobs#job-" + strconv.FormatInt(n, 10)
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
	if err = s.store.CanConvertPublishedChineseGenre(n); err != nil {
		p.Blocked = err.Error()
	}
	s.render(w, p, status, "")
}
